// [INPUT]: 单一前台调用、两个独立确认摘要及可重载的工作区。
// [OUTPUT]: 唯一新领取的首步及限定两步续跑，最终保留人工门。
// [POS]: 不注册服务、不恢复旧领取、不写事后授权，撤销在实际绑定前复核。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"fmt"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

// scheduleTailDispatchGuard 可在已有工作区锁内复核，因此不能尝试获取该锁。
type scheduleTailDispatchGuard func(context.Context, TaskScope) error

// AwaitWorkflowScheduleWithTail 仅允许本次前台调用的新首步在既有批准边界内续跑。
func (service Service) AwaitWorkflowScheduleWithTail(ctx context.Context, loadScope func() (TaskScope, error), id, firstDigest, tailDigest string, sink EventSink) (WorkflowOutcome, error) {
	if loadScope == nil || firstDigest == "" || tailDigest == "" || firstDigest == tailDigest {
		return WorkflowOutcome{}, fmt.Errorf("%w: foreground tail requires separate confirmations", workflow.ErrConflict)
	}
	guard := func(ctx context.Context, scope TaskScope) error {
		_, err := service.liveScheduleTailOptIn(ctx, scope, id, firstDigest, tailDigest)
		return err
	}
	var dispatchedScope TaskScope
	load := func() (TaskScope, error) {
		scope, err := loadScope()
		if err == nil {
			dispatchedScope = scope
		}
		return scope, err
	}
	first, err := service.awaitWorkflowSchedule(ctx, load, id, firstDigest, guard, sink)
	if err != nil {
		return first, err
	}
	if len(first.View.Steps) == 0 || first.View.Steps[0].State != string(workflow.StepSucceeded) {
		return first, nil
	}
	scope := dispatchedScope
	tail, err := service.liveScheduleTailOptIn(ctx, scope, id, firstDigest, tailDigest)
	if err != nil {
		return first, err
	}
	preview, err := service.PreviewWorkflowScheduleContinuation(ctx, scope, id, tail.Terms.ExpiresAt)
	if err != nil {
		return first, err
	}
	terms := preview.Terms
	attempts := first.View.Steps[0].Attempts
	if terms.OriginalDigest != firstDigest || terms.Registration != tail.Terms.Original.Registration ||
		string(terms.WorkflowID) != first.View.WorkflowID || terms.WorkflowSequence != first.View.Sequence ||
		len(attempts) != 1 || attempts[0].RunID != terms.FirstRunID || attempts[0].CreationEventID != terms.FirstCreationEvent {
		return first, fmt.Errorf("%w: tail is not bound to this foreground dispatch", workflow.ErrConflict)
	}
	guardAttempt := func(ctx context.Context, scope TaskScope) error {
		if err := guard(ctx, scope); err != nil {
			return err
		}
		current, err := service.GetTask(ctx, scope, TaskID(terms.Registration.TaskID))
		if err != nil {
			return err
		}
		if current.Revision != terms.TaskRevision {
			return fmt.Errorf("%w: task changed before tail start", workflow.ErrConflict)
		}
		return nil
	}
	return service.runScheduledTail(ctx, scope, id, terms, preview.ProposalDigest, guardAttempt, sink)
}

// liveScheduleTailOptIn 接受仍有效的独立回执，且不能被另一个原确认或配置替代。
func (service Service) liveScheduleTailOptIn(ctx context.Context, scope TaskScope, id, firstDigest, tailDigest string) (WorkflowScheduleTailOptInView, error) {
	receipt, err := service.ReadWorkflowScheduleTailOptIn(ctx, scope, id)
	if err != nil {
		return WorkflowScheduleTailOptInView{}, err
	}
	if receipt.State != "confirmed" || receipt.ProposalDigest != tailDigest || receipt.Terms.OriginalDigest != firstDigest {
		return WorkflowScheduleTailOptInView{}, fmt.Errorf("%w: exact live pre-start tail receipt is required", workflow.ErrConflict)
	}
	if scope.Config.Fingerprint() != receipt.Terms.Original.Registration.ConfigFingerprint {
		return WorkflowScheduleTailOptInView{}, ErrConfigDrift
	}
	return receipt, nil
}
