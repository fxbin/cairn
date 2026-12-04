// [INPUT]: 已持久确认的独立摘要，及其同一调度实例的未尝试后续节点。
// [OUTPUT]: 只尝试程序检查及独立复核，遇到阻塞或人工门就停止。
// [POS]: 显式前台续跑及固定两步共享内核，不提供自动复跑。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"fmt"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

// DispatchWorkflowScheduleContinuation 仅在两个冻结后续节点都未尝试时接受新调用。
func (service Service) DispatchWorkflowScheduleContinuation(ctx context.Context, scope TaskScope, id, expected string, sink EventSink) (WorkflowOutcome, error) {
	consent, err := service.liveScheduleContinuation(ctx, scope, id, expected)
	if err != nil {
		return WorkflowOutcome{}, err
	}
	guard := func(ctx context.Context, scope TaskScope) error {
		_, err := service.liveScheduleContinuation(ctx, scope, id, expected)
		return err
	}
	return service.runScheduledTail(ctx, scope, id, consent.Terms, expected, guard, sink)
}

// runScheduledTail 接受调用方已核验的唯一首步事实，并在锁内重验两个未开始节点。
func (service Service) runScheduledTail(ctx context.Context, scope TaskScope, id string, terms WorkflowScheduleContinuationTerms, headDigest string, guard scheduleTailDispatchGuard, sink EventSink) (WorkflowOutcome, error) {
	wid := terms.WorkflowID
	execution, snapshot, release, err := service.openWorkflowMutation(ctx, WorkflowScope(scope), wid, sink)
	if err != nil {
		return WorkflowOutcome{}, err
	}
	defer release()
	preview, err := service.PreviewWorkflowScheduleContinuation(ctx, scope, id, terms.ExpiresAt)
	if err != nil {
		return WorkflowOutcome{}, err
	}
	if preview.ProposalDigest != headDigest || snapshot.LastSeq != terms.WorkflowSequence {
		return WorkflowOutcome{}, fmt.Errorf("%w: scheduled continuation no longer starts at the reviewed head", workflow.ErrConflict)
	}
	for offset, step := range terms.Steps {
		index := offset + 1
		if snapshot.ResumeIndex != index || snapshot.Paused || snapshot.Finished || len(snapshot.Steps) != 4 ||
			snapshot.Steps[index].ID != step.ID || snapshot.Kinds[step.ID] != step.Kind ||
			snapshot.Steps[index].State != workflow.StepPending || len(snapshot.Attempts[step.ID]) != 0 {
			return execution.versionedWorkflowOutcome(ctx, wid, "scheduled continuation stopped before another attempt", nil)
		}
		node := execution.definition.Nodes[index]
		cfg, err := workflowConfiguredNode(execution.configuration, execution.definition, node)
		if err != nil {
			return execution.versionedWorkflowOutcome(ctx, wid, "", err)
		}
		// 绑定发生在实际 Run 的工作区锁内；撤销与尝试写盘之间不会穿过同一把锁。
		reserve := func(_ workflow.StepStartedPayload) error {
			if err := guard(ctx, scope); err != nil {
				return err
			}
			if err := execution.requireActiveTaskWorkflow(ctx, snapshot); err != nil {
				return err
			}
			return nil
		}
		if err := execution.startVersionedStepRun(ctx, snapshot, node, cfg, reserve); err != nil {
			return execution.versionedWorkflowOutcome(ctx, wid, "", err)
		}
		snapshot, err = execution.reload(ctx, wid)
		if err != nil {
			return execution.versionedWorkflowOutcome(ctx, wid, "", err)
		}
		if snapshot.Steps[index].State != workflow.StepSucceeded {
			return execution.versionedWorkflowOutcome(ctx, wid, "scheduled continuation stopped at current step", nil)
		}
	}
	return execution.versionedWorkflowOutcome(ctx, wid, "waiting for explicit human decision", nil)
}

// liveScheduleContinuation 验证当前独立回执，不能由首步摘要或撤销记录替代。
func (service Service) liveScheduleContinuation(ctx context.Context, scope TaskScope, id, expected string) (WorkflowScheduleContinuationConsentView, error) {
	if expected == "" {
		return WorkflowScheduleContinuationConsentView{}, workflow.ErrConflict
	}
	consent, err := service.ReadWorkflowScheduleContinuationConsent(ctx, scope, id)
	if err != nil {
		return WorkflowScheduleContinuationConsentView{}, err
	}
	if consent.State != "confirmed" || consent.ProposalDigest != expected {
		return WorkflowScheduleContinuationConsentView{}, fmt.Errorf("%w: matching live continuation receipt is required", workflow.ErrConflict)
	}
	current, err := service.GetTask(ctx, scope, TaskID(consent.Terms.Registration.TaskID))
	if err != nil {
		return WorkflowScheduleContinuationConsentView{}, err
	}
	if current.Revision != consent.Terms.TaskRevision {
		return WorkflowScheduleContinuationConsentView{}, fmt.Errorf("%w: continuation task revision changed", workflow.ErrConflict)
	}
	return consent, nil
}
