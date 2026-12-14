// [INPUT]: 已确认系列的精确摘要、所属任务和当前工作区配置。
// [OUTPUT]: 首启前只读核验、顺序与限额约定及两段模型的数据范围，不返回领取键。
// [POS]: 核验不启动 Provider、Task、Run，不授予权限。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

// RecurringStartSlot 是可供人审阅的未来窗口，不含内部领取身份。
type RecurringStartSlot struct {
	Index     int       `json:"index"`
	At        time.Time `json:"at"`
	ExpiresAt time.Time `json:"expires_at"`
}

// RecurringStartProvider 显示每个模型阶段的有效目的地和资料类别。
type RecurringStartProvider struct {
	StepID         string   `json:"step_id"`
	BaseURL        string   `json:"base_url"`
	Model          string   `json:"model"`
	Protocol       string   `json:"protocol"`
	Admitted       bool     `json:"admitted"`
	DataCategories []string `json:"data_categories"`
}

// RecurringStartReview 绑定指定任务、配方、有限窗口与模型审阅；不会发放启动权。
type RecurringStartReview struct {
	SeriesID                string                   `json:"series_id"`
	ConsentDigest           string                   `json:"consent_digest"`
	TaskID                  TaskID                   `json:"task_id"`
	TaskRevision            uint64                   `json:"task_revision"`
	DefinitionID            string                   `json:"definition_id"`
	DefinitionRevision      uint64                   `json:"definition_revision"`
	DefinitionDigest        string                   `json:"definition_digest"`
	DraftID                 string                   `json:"draft_id,omitempty"`
	DraftRevision           uint64                   `json:"draft_revision,omitempty"`
	DraftDigest             string                   `json:"draft_digest,omitempty"`
	Sequential              bool                     `json:"sequential,omitempty"`
	MaxModelRequestsPerSlot uint64                   `json:"max_model_requests_per_slot,omitempty"`
	Slots                   []RecurringStartSlot     `json:"slots"`
	Providers               []RecurringStartProvider `json:"providers"`
	StartBlockers           []string                 `json:"start_blockers,omitempty"`
	Digest                  string                   `json:"digest"`
}

// checkRecurringNoClaims 复用前台首启的禁止接管规则，缺失和损坏不能混为一类。
func (service Service) checkRecurringNoClaims(ctx context.Context, scope TaskScope, consent RecurringScheduleView) error {
	return service.checkRecurringNoClaimsFrom(ctx, scope, consent, 1)
}

// checkRecurringNoClaimsFrom 拒绝续跑范围内已有领取或无法核验的历史。
func (service Service) checkRecurringNoClaimsFrom(ctx context.Context, scope TaskScope, consent RecurringScheduleView, from int) error {
	for _, slot := range consent.Slots[from-1:] {
		_, err := service.ReadRecurringSlotPreparation(ctx, scope, consent.Terms.Schedule.ID, slot.Index)
		if err == nil {
			return fmt.Errorf("%w: recurring series already has a claim; inspect before continuing", workflow.ErrConflict)
		}
		if !errors.Is(err, ErrWorkflowNotFound) {
			return err
		}
	}
	return nil
}

// checkRecurringSource 重验原草案及任务配方。只读检查不绑定或启动任务。
func (service Service) checkRecurringSource(ctx context.Context, scope TaskScope, terms RecurringScheduleTerms) (ReviewedTaskExecutionAdmission, error) {
	if err := service.checkRecurringDraft(ctx, scope, terms.recurringDraftAnchor()); err != nil {
		return ReviewedTaskExecutionAdmission{}, err
	}
	ready, err := service.CheckReviewedTaskExecution(ctx, scope, terms.TaskID, terms.Anchor)
	if err != nil {
		return ReviewedTaskExecutionAdmission{}, err
	}
	if ready.Definition != terms.Definition {
		return ReviewedTaskExecutionAdmission{}, ErrTaskConflict
	}
	return ready, nil
}

// ReviewRecurringForegroundStart 解析真实运行会使用的固定节点与模型配置，不创建运行时对象。
func (service Service) ReviewRecurringForegroundStart(ctx context.Context, scope TaskScope, id string, taskID TaskID, expected string) (RecurringStartReview, error) {
	scope, hash, err := scope.resolve()
	if err != nil {
		return RecurringStartReview{}, err
	}
	consent, err := service.liveRecurringForegroundConsent(ctx, scope, id, expected)
	if err != nil {
		return RecurringStartReview{}, err
	}
	if taskID != consent.Terms.TaskID {
		return RecurringStartReview{}, workflow.ErrConflict
	}
	if err := service.checkRecurringNoClaims(ctx, scope, consent); err != nil {
		return RecurringStartReview{}, err
	}
	ready, err := service.checkRecurringSource(ctx, scope, consent.Terms)
	if err != nil {
		return RecurringStartReview{}, err
	}
	definition, err := readWorkflowDefinitionArtifact(scope.StateDir, hash, ready.Definition)
	if err != nil {
		return RecurringStartReview{}, err
	}
	view := RecurringStartReview{
		SeriesID: id, ConsentDigest: consent.Digest, TaskID: taskID, TaskRevision: consent.Terms.Anchor.TaskRevision,
		DefinitionID: string(ready.Definition.ID), DefinitionRevision: ready.Definition.Revision, DefinitionDigest: ready.Definition.Artifact.SHA256,
		DraftID: consent.Terms.DraftID, DraftRevision: consent.Terms.DraftRevision, DraftDigest: consent.Terms.DraftDigest, Sequential: consent.Terms.Sequential, MaxModelRequestsPerSlot: consent.Terms.MaxModelRequestsPerSlot,
	}
	now := time.Now()
	for _, slot := range consent.Slots {
		if consent.Terms.Sequential && !now.Before(slot.At) {
			return RecurringStartReview{}, fmt.Errorf("%w: sequential series cannot skip slot %d", workflow.ErrConflict, slot.Index)
		}
		if now.Before(slot.At) {
			view.Slots = append(view.Slots, RecurringStartSlot{Index: slot.Index, At: slot.At, ExpiresAt: slot.ExpiresAt})
		}
	}
	if len(view.Slots) == 0 {
		return RecurringStartReview{}, fmt.Errorf("%w: no future recurring slot", workflow.ErrConflict)
	}
	for _, node := range definition.Nodes {
		var sources []string
		switch node.Kind {
		case workflow.StepKindExecute:
			sources = []string{"task_and_criteria", "policy_visible_context", "permitted_tool_results"}
		case workflow.StepKindReview:
			sources = []string{"task_and_criteria", "verification_and_changes", "permitted_workspace_reads"}
		default:
			continue
		}
		cfg, err := workflowConfiguredNode(scope.Config, &definition, node)
		if err != nil {
			return RecurringStartReview{}, err
		}
		admission, admissionErr := checkAdmissionGate(scope.StateDir, hash, cfg)
		view.Providers = append(view.Providers, RecurringStartProvider{
			StepID: node.ID, BaseURL: cfg.Provider.BaseURL, Model: cfg.Provider.Model, Protocol: cfg.Provider.Protocol,
			Admitted: admissionErr == nil && admission.Admitted, DataCategories: sources,
		})
	}
	if err := ctx.Err(); err != nil {
		return RecurringStartReview{}, err
	}
	view.StartBlockers = recurringStartBlockers(scope.Config, view.Providers)
	body, err := json.Marshal(view)
	if err != nil {
		return RecurringStartReview{}, err
	}
	sum := sha256.Sum256(append([]byte("cairn-recurring-start-review-v1\x00"), body...))
	view.Digest = fmt.Sprintf("sha256:%x", sum)
	return view, nil
}
