// [INPUT]: 当前工作区、明确选择的登记和独立续跑授权摘要。
// [OUTPUT]: 续跑范围预览及独立回执状态，不启动任何运行。
// [POS]: Studio 桥委托 App 在锁下复核与持久化，不接执行控制器。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package desktop

import (
	"context"
	"errors"
	"time"

	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

// studioContinuationWindow 是桌面对本次人审授权建议的有效期。
const studioContinuationWindow = 30 * time.Minute

// ScheduleContinuationRequest 携带待确认或撤销的精确摘要，不用于首启授权。
type ScheduleContinuationRequest struct {
	ScheduleDetailRequest
	Digest    string    `json:"digest"`
	ExpiresAt time.Time `json:"expires_at,omitempty"`
}

// ScheduleContinuationView 只向桌面暴露必要的作用域、步骤和回执状态。
type ScheduleContinuationView struct {
	CanRun       bool                                   `json:"can_run,omitempty"`
	State        string                                 `json:"state"`
	Digest       string                                 `json:"digest,omitempty"`
	FirstRunID   string                                 `json:"first_run_id,omitempty"`
	TaskID       string                                 `json:"task_id,omitempty"`
	TaskRevision uint64                                 `json:"task_revision,omitempty"`
	Steps        []app.WorkflowScheduleContinuationStep `json:"steps,omitempty"`
	ExpiresAt    *time.Time                             `json:"expires_at,omitempty"`
}

// scheduleContinuationScope 解析所选登记与当前工作区，不从摘要推断它们。
func scheduleContinuationScope(request ScheduleDetailRequest) (app.TaskScope, error) {
	if !workflow.DefinitionID(request.ScheduleID).Valid() {
		return app.TaskScope{}, errInvalid("invalid schedule_id")
	}
	scope, _, err := desktopWorkflowScope(request.Workspace, request.StateDir)
	return app.TaskScope(scope), err
}

// scheduleContinuationView 裁剪内部事实，不返回原始首启摘要或配置指纹。
func scheduleContinuationView(state, digest string, terms app.WorkflowScheduleContinuationTerms) ScheduleContinuationView {
	return ScheduleContinuationView{
		State: state, Digest: digest, FirstRunID: string(terms.FirstRunID), TaskID: terms.Registration.TaskID,
		TaskRevision: terms.TaskRevision, Steps: terms.Steps[:], ExpiresAt: &terms.ExpiresAt,
	}
}

// ReadScheduleContinuation 冷读回执，或在确无回执时返回只读预览。
func (service *Service) ReadScheduleContinuation(ctx context.Context, request ScheduleDetailRequest) (ScheduleContinuationView, error) {
	scope, err := scheduleContinuationScope(request)
	if err != nil {
		return ScheduleContinuationView{}, err
	}
	core := service.api.service
	existing, err := core.ReadWorkflowScheduleContinuationConsent(ctx, scope, request.ScheduleID)
	if err == nil {
		view := scheduleContinuationView(existing.State, existing.ProposalDigest, existing.Terms)
		if existing.State == "confirmed" {
			preview, previewErr := core.PreviewWorkflowScheduleContinuation(ctx, scope, request.ScheduleID, existing.Terms.ExpiresAt)
			view.CanRun = previewErr == nil && preview.ProposalDigest == existing.ProposalDigest
		}
		return view, nil
	}
	if !errors.Is(err, app.ErrWorkflowNotFound) {
		return ScheduleContinuationView{}, err
	}
	preview, err := core.PreviewWorkflowScheduleContinuation(ctx, scope, request.ScheduleID, time.Now().UTC().Add(studioContinuationWindow))
	if err != nil {
		return ScheduleContinuationView{}, err
	}
	return scheduleContinuationView("preview", preview.ProposalDigest, preview.Terms), nil
}

// ConfirmScheduleContinuation 记录用户看到的摘要及截止时间，不开始续跑。
func (service *Service) ConfirmScheduleContinuation(ctx context.Context, request ScheduleContinuationRequest) (ScheduleContinuationView, error) {
	scope, err := scheduleContinuationScope(request.ScheduleDetailRequest)
	if err != nil {
		return ScheduleContinuationView{}, err
	}
	receipt, err := service.api.service.ConfirmWorkflowScheduleContinuation(ctx, scope, request.ScheduleID, request.Digest, request.ExpiresAt)
	if err != nil {
		return ScheduleContinuationView{}, err
	}
	return scheduleContinuationView(receipt.State, receipt.ProposalDigest, receipt.Terms), nil
}

// RevokeScheduleContinuation 只撤销独立回执，不修改原始登记或启动授权。
func (service *Service) RevokeScheduleContinuation(ctx context.Context, request ScheduleContinuationRequest) (ScheduleContinuationView, error) {
	scope, err := scheduleContinuationScope(request.ScheduleDetailRequest)
	if err != nil {
		return ScheduleContinuationView{}, err
	}
	receipt, err := service.api.service.RevokeWorkflowScheduleContinuation(ctx, scope, request.ScheduleID, request.Digest)
	if err != nil {
		return ScheduleContinuationView{}, err
	}
	return scheduleContinuationView(receipt.State, receipt.ProposalDigest, receipt.Terms), nil
}
