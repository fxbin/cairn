// [INPUT]: 已全部验收的本地目标交接、候选项上限及每项新的建议预算。
// [OUTPUT]: 绑定已核验交接及验收证据的子任务简报，不是可执行计划。
// [POS]: 只读本地事实，无 Provider、创建任务、批准或启动动作。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"fmt"
	"strings"

	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
)

// GoalDraftSource 标明已核验的上一批尾项证据，不返回正文或访问凭据。
type GoalDraftSource struct {
	TaskID    TaskID       `json:"task_id"`
	RunID     domain.RunID `json:"run_id"`
	Sequence  uint64       `json:"sequence"`
	EventHash string       `json:"event_hash"`
}

// GoalBatchDraft 是待人工选择的本地草案，不能作为任务创建或执行输入。
type GoalBatchDraft struct {
	Version           int                  `json:"version"`
	ReviewOnly        bool                 `json:"review_only"`
	Status            string               `json:"status"`
	GoalTaskID        TaskID               `json:"goal_task_id"`
	GoalRevision      uint64               `json:"goal_revision"`
	SequenceDigest    string               `json:"sequence_digest"`
	AcceptedPrefix    int                  `json:"accepted_prefix"`
	LastAccepted      GoalDraftSource      `json:"last_accepted"`
	RemainingRequired int                  `json:"remaining_required"`
	Items             []GoalBatchDraftItem `json:"items"`
}

// GoalBatchDraftItem 保留精确的原验收标准，并提供可复核的交付和停止条件。
type GoalBatchDraftItem struct {
	Goal                     string                       `json:"goal"`
	Deliverable              string                       `json:"deliverable"`
	StopCondition            string                       `json:"stop_condition"`
	Criterion                contract.AcceptanceCriterion `json:"criterion"`
	ProposedMaxModelRequests uint64                       `json:"proposed_max_model_requests"`
	MissingChecks            []string                     `json:"missing_checks,omitempty"`
}

// DraftGoalNextBatch 按目标合同顺序选取必需缺项，不调用模型或复用旧限额。
func (service Service) DraftGoalNextBatch(ctx context.Context, scope TaskScope, handoff []byte, limit int, proposedRequests uint64) (GoalBatchDraft, error) {
	if scope.Workspace == "" || scope.StateDir == "" || limit < 1 || limit > goalNextMaxBatchCandidates || proposedRequests == 0 {
		return GoalBatchDraft{}, fmt.Errorf("%w: explicit scope, one to %d items and a fresh positive request limit are required", ErrTaskConflict, goalNextMaxBatchCandidates)
	}
	scan, err := service.scanGoalHandoff(ctx, scope, handoff)
	if err != nil {
		return GoalBatchDraft{}, err
	}
	p := scan.preview
	if p.Status != goalNextListAccepted || scan.predecessor == nil || scan.predecessor.Completion == nil {
		return GoalBatchDraft{}, fmt.Errorf("%w: drafting requires every listed item to be accepted", ErrTaskConflict)
	}
	goal, err := service.GetTask(ctx, scope, p.GoalTaskID)
	if err != nil {
		return GoalBatchDraft{}, err
	}
	if goal.Revision != p.GoalRevision {
		return GoalBatchDraft{}, ErrTaskConflict
	}
	frozen, structured, err := goal.Definition.Contract()
	if err != nil {
		return GoalBatchDraft{}, err
	}
	if !structured {
		return GoalBatchDraft{}, ErrTaskConflict
	}
	covered := make(map[string]bool, len(scan.candidates))
	for _, item := range scan.candidates {
		covered[item.CriterionID] = true
	}
	prior := scan.predecessor.Completion
	result := GoalBatchDraft{
		Version: 1, ReviewOnly: true, Status: "no_required_gaps", GoalTaskID: goal.ID,
		GoalRevision: p.GoalRevision, SequenceDigest: p.SequenceDigest, AcceptedPrefix: p.AcceptedPrefix,
		LastAccepted: GoalDraftSource{TaskID: scan.predecessor.ID, RunID: prior.RunID, Sequence: prior.Sequence, EventHash: prior.EventHash},
		Items:        make([]GoalBatchDraftItem, 0),
	}
	for _, criterion := range frozen.Criteria {
		if criterion.Required && !covered[criterion.ID] {
			result.RemainingRequired++
		}
	}
	if result.RemainingRequired == 0 {
		return result, nil
	}
	capacity := min(limit, goalSequenceMaxCandidates-p.AcceptedPrefix)
	if capacity == 0 {
		return GoalBatchDraft{}, fmt.Errorf("%w: accepted handoff has no remaining sequence capacity", ErrTaskConflict)
	}
	commands, err := verificationCommands(scope.Config.Verification)
	if err != nil {
		return GoalBatchDraft{}, err
	}
	known := make(map[string]bool, len(commands))
	for _, command := range commands {
		known[command.ID] = true
	}
	result.Status = "drafted"
	for _, criterion := range frozen.Criteria {
		if !criterion.Required || covered[criterion.ID] {
			continue
		}
		item := GoalBatchDraftItem{
			Goal:          fmt.Sprintf("只处理目标 %s 的验收标准 %s；保留已验收交付。", goal.ID, criterion.ID),
			Deliverable:   fmt.Sprintf("为 %s 分别附上可复核的验证证据。若现状已满足，只交证据，不改文件；若确需修正，只做本项所需的最小改动。", strings.Join(criterion.Checks, "、")),
			StopCondition: "需要扩大范围、改变既有权限或无法取得验证证据时，停下交人工判断；独立人工验收仍须另行完成。",
			Criterion:     criterion, ProposedMaxModelRequests: proposedRequests,
		}
		for _, check := range criterion.Checks {
			if !known[check] {
				item.MissingChecks = append(item.MissingChecks, check)
			}
		}
		result.Items = append(result.Items, item)
		if len(result.Items) == capacity {
			break
		}
	}
	return result, nil
}
