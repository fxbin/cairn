// [INPUT]: 通过既有审阅确认的完整工作区、确切一次性时隙与未回退到领取前的本机时钟。
// [OUTPUT]: 单次受控首步，或保留已消费的领取与待对账结果。
// [POS]: App 专用派发入口，复用现有 Task、Workflow、锁及 Run Journal。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 本入口没有 CLI、定时器或后台持续调度接线。
// Author: fxbin
package app

import (
	"context"
	"fmt"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/task"
	tasksqlite "github.com/fxbin/cairn/internal/capabilities/task/sqlite"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/cairn/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/cairn/internal/domain"
)

// DispatchWorkflowSchedule 消费一次新领取并尝试首个 Worker；不自动续推后续步骤或重派历史领取。
func (service Service) DispatchWorkflowSchedule(ctx context.Context, scope TaskScope, id string, slot time.Time, sink EventSink) (WorkflowOutcome, error) {
	return service.dispatchWorkflowSchedule(ctx, scope, id, slot, nil, sink)
}

// dispatchWorkflowSchedule 可附加收紧检查，原首启边界保持不变。
func (service Service) dispatchWorkflowSchedule(ctx context.Context, scope TaskScope, id string, slot time.Time, guard scheduleTailDispatchGuard, sink EventSink) (WorkflowOutcome, error) {
	scope, hash, err := scope.resolve()
	if err != nil {
		return WorkflowOutcome{}, err
	}
	claim, err := service.claimWorkflowScheduleDispatch(ctx, scope, id, slot, guard)
	if err != nil {
		return WorkflowOutcome{}, err
	}
	workflowID, err := service.prepareScheduledTaskDispatch(ctx, scope, hash, claim)
	if err != nil {
		return WorkflowOutcome{}, err
	}
	execution, snapshot, release, err := service.openWorkflowMutation(ctx, WorkflowScope(scope), workflowID, sink)
	if err != nil {
		return WorkflowOutcome{}, err
	}
	defer release()
	// 新派发只允许创建自己实例的唯一首步；通用继续入口仍不掌握此入口。
	if snapshot.TaskID != string(claim.TaskID) || snapshot.LastSeq != 1 || snapshot.Paused ||
		snapshot.ResumeIndex != 0 || len(snapshot.Steps) == 0 || len(snapshot.Attempts[snapshot.Steps[0].ID]) != 0 {
		return WorkflowOutcome{}, fmt.Errorf("%w: scheduled workflow is no longer at its initial step", workflow.ErrConflict)
	}
	node := execution.definition.Nodes[0]
	if node.ID != taskWorkerStepID || node.Kind != workflow.StepKindExecute {
		return WorkflowOutcome{}, fmt.Errorf("%w: expected scheduled initial worker", ErrStateCorrupt)
	}
	cfg, err := workflowConfiguredNode(execution.configuration, execution.definition, node)
	if err != nil {
		return WorkflowOutcome{}, err
	}
	reserve := func(attempt workflow.StepStartedPayload) error {
		if guard != nil {
			if err := guard(ctx, scope); err != nil {
				return err
			}
		}
		return service.reserveScheduledRunStart(ctx, scope, hash, claim, workflowsqlite.ScheduleStartAttempt{
			WorkflowID: workflowID, RunID: domain.RunID(attempt.RunID), CreationEventID: attempt.CreationEventID,
		})
	}
	err = execution.startVersionedStepRun(ctx, snapshot, node, cfg, reserve)
	return execution.versionedWorkflowOutcome(ctx, workflowID, "", err)
}

// prepareScheduledTaskDispatch 在同一工作区锁内复核新领取、计划和配置，创建专用实例绑定，不启动模型。
func (service Service) prepareScheduledTaskDispatch(ctx context.Context, scope TaskScope, hash string, claim WorkflowScheduleDispatchView) (workflow.ID, error) {
	lease, err := acquireWorkspaceLock(scope.StateDir, hash)
	if err != nil {
		return "", err
	}
	defer lease.Release()
	consent, err := service.checkLiveDispatchClaim(ctx, scope, claim)
	if err != nil {
		return "", err
	}
	checked, err := service.CheckWorkflowScheduleRegistration(ctx, scope, claim.ScheduleID)
	if err != nil {
		return "", err
	}
	if checked.ScheduleRegistration != consent.Terms.Registration {
		return "", fmt.Errorf("%w: scheduled task anchors changed before binding", workflow.ErrConflict)
	}
	store, err := tasksqlite.Open(ctx, scope.databasePath(hash), false)
	if err != nil {
		return "", err
	}
	defer store.Close()
	view, err := readTaskView(ctx, store, scope.StateDir, hash, claim.TaskID)
	if err != nil {
		return "", err
	}
	registration := checked.ScheduleRegistration
	if view.Revision != registration.TaskRevision || len(view.Assignments) != 0 || view.WorkflowBinding != nil {
		return "", ErrTaskConflict
	}
	id := workflow.ScheduleDispatchWorkflowID(claim.ProposalDigest, claim.ClaimedAt)
	binding := task.WorkflowBinding{
		WorkflowID: string(id), DefinitionID: string(registration.Definition.ID), DefinitionRevision: registration.Definition.Revision,
		DefinitionArtifact: registration.Definition.Artifact, ConfigFingerprint: registration.ConfigFingerprint,
		AuthorizedRevision: registration.TaskRevision, ReviewedPlanDigest: registration.PlanDigest,
	}
	if err := view.PrepareWorkflow(binding); err != nil {
		return "", err
	}
	if err := commitTaskWorkflowBinding(ctx, store, &view.Task); err != nil {
		return "", err
	}
	if err := ensureTaskWorkflowInstance(ctx, scope, view.Task); err != nil {
		return "", err
	}
	if err := view.AttachWorkflow(); err != nil {
		return "", err
	}
	if err := commitTaskWorkflowBinding(ctx, store, &view.Task); err != nil {
		return "", err
	}
	return id, nil
}

// checkLiveDispatchClaim 复核精确领取与活授权，仅供持锁专用派发路径使用。
func (service Service) checkLiveDispatchClaim(ctx context.Context, scope TaskScope, claim WorkflowScheduleDispatchView) (WorkflowScheduleConsentView, error) {
	consent, err := service.ReadWorkflowScheduleAuthorization(ctx, scope, claim.ScheduleID)
	if err != nil {
		return WorkflowScheduleConsentView{}, err
	}
	if scope.Config.Fingerprint() != consent.Terms.Registration.ConfigFingerprint {
		return WorkflowScheduleConsentView{}, ErrConfigDrift
	}
	if consent.State != "confirmed" || !claim.Slot.Equal(consent.Terms.Slot) {
		return WorkflowScheduleConsentView{}, fmt.Errorf("%w: scheduled dispatch consent is no longer live", workflow.ErrConflict)
	}
	current, err := service.ReadWorkflowScheduleDispatch(ctx, scope, claim.ScheduleID)
	if err != nil {
		return WorkflowScheduleConsentView{}, err
	}
	if current != claim {
		return WorkflowScheduleConsentView{}, fmt.Errorf("%w: scheduled dispatch claim changed", workflow.ErrConflict)
	}
	if time.Now().Before(current.ClaimedAt) {
		return WorkflowScheduleConsentView{}, fmt.Errorf("%w: system clock is before the persisted schedule claim", workflow.ErrConflict)
	}
	return consent, nil
}

// reserveScheduledRunStart 由已持实际 Run 工作区锁的绑定回调唯一调用，落账后才有资格写首步日志。
func (service Service) reserveScheduledRunStart(ctx context.Context, scope TaskScope, hash string, claim WorkflowScheduleDispatchView, attempt workflowsqlite.ScheduleStartAttempt) error {
	consent, err := service.checkLiveDispatchClaim(ctx, scope, claim)
	if err != nil {
		return err
	}
	store, err := workflowsqlite.OpenScheduleRegistrationStore(ctx, scheduleRegistrationDBPath(scope.StateDir, hash), false)
	if err != nil {
		return err
	}
	defer store.Close()
	_, err = store.ReserveScheduleStart(ctx, consent.Terms.Registration, dispatchConsentRecord(consent), workflowsqlite.ScheduleDispatchClaim{
		Slot: claim.Slot, ClaimedAt: claim.ClaimedAt,
	}, attempt)
	return err
}
