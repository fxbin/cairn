// [INPUT]: 用户明确发出的首次开始请求、当前任务修订和准备绑定身份；可显式限定目标交接。
// [OUTPUT]: 目标首启可接回已挂接但未派发的原实例；只有创建记录时给出只读核对命令，不补跑。
// [POS]: App 在原工作区锁内复核绑定及可选目标前缀；限额周期只认内部领取；独立手动 Host 只允许已准备的有限单任务首次派发。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

// PreparedTaskFirstStartOptions 锚定用户看到的任务版本和已准备的计划。
type PreparedTaskFirstStartOptions struct {
	Revision           uint64
	WorkflowID         workflow.ID
	DefinitionRevision uint64
	OnEvent            EventSink
	recurringClaim     *RecurringSlotClaim
	goal               *firstStartGoalBinding
	hostLaunchDigest   string
	manualHost         bool
	fanoutRoots        *goalFanoutRoots
	continuationGuard  *goalContinuationGuardV1
}

// firstStartGoalBinding 只在调用者显式选择目标首启时携带清单，不授予通用启动或重试权限。
type firstStartGoalBinding struct {
	handoff        []byte
	sequenceDigest string
}

// StartGoalNextTaskWorkflow 明确首启已准备的当前子任务；沿用单次首启的修订、实例、配置和执行门槛。
func (service Service) StartGoalNextTaskWorkflow(ctx context.Context, scope TaskScope, id TaskID, options PreparedTaskFirstStartOptions, handoff []byte, sequenceDigest string) (TaskView, error) {
	if scope.Workspace == "" || scope.StateDir == "" || len(handoff) == 0 || len(handoff) > GoalHandoffMaxBytes || !validIssueDigest(sequenceDigest) {
		return TaskView{}, fmt.Errorf("%w: explicit workspace, state directory and reviewed goal sequence required", ErrTaskConflict)
	}
	options.goal = &firstStartGoalBinding{handoff: handoff, sequenceDigest: sequenceDigest}
	return service.StartPreparedTaskWorkflow(ctx, scope, id, options)
}

// StartPreparedTaskWorkflow 不创建计划或绑定；显式目标首启只可接回尚未派发的原实例。
func (service Service) StartPreparedTaskWorkflow(ctx context.Context, scope TaskScope, id TaskID, options PreparedTaskFirstStartOptions) (TaskView, error) {
	if options.Revision == 0 || options.WorkflowID == "" || options.DefinitionRevision == 0 {
		return TaskView{}, fmt.Errorf("%w: first start requires the observed task and prepared workflow revisions", ErrTaskConflict)
	}
	scope, hash, err := scope.resolve()
	if err != nil {
		return TaskView{}, err
	}
	view, attached, err := service.attachTaskWorkflow(ctx, scope, hash, id, nil, &options)
	if err != nil {
		return view, err
	}
	if !attached {
		return view, ErrTaskConflict
	}
	if options.continuationGuard != nil {
		return service.driveTaskWorkflowReviewed(ctx, scope, view, options.OnEvent, firstDispatchSequence, nil, options.continuationGuard)
	}
	if options.fanoutRoots != nil {
		return service.driveTaskWorkflowReviewed(ctx, scope, view, nil, firstDispatchSequence, options.fanoutRoots, nil)
	}
	if options.goal != nil || options.manualHost {
		return service.driveTaskWorkflowAtSequence(ctx, scope, view, options.OnEvent, firstDispatchSequence)
	}
	return service.driveTaskWorkflow(ctx, scope, view, options.OnEvent)
}

// checkPreparedTaskFirstStart 检查已准备身份；先前创建过实例时要求单独对账而不自动补跑。
func checkPreparedTaskFirstStart(ctx context.Context, scope TaskScope, hash string, view TaskView, options PreparedTaskFirstStartOptions) error {
	binding := view.WorkflowBinding
	if view.Revision != options.Revision || binding == nil || binding.Attached ||
		workflow.ID(binding.WorkflowID) != options.WorkflowID || binding.DefinitionRevision != options.DefinitionRevision ||
		binding.ReviewedPlanDigest == "" || len(view.Assignments) != 0 {
		return ErrTaskConflict
	}
	if options.manualHost {
		if err := checkManualHostPreparedBinding(scope, hash, view); err != nil {
			return err
		}
	}
	if workflow.IsScheduleDispatchWorkflowID(options.WorkflowID) {
		return ErrScheduleInitialStartRequired
	}
	_, err := readTaskWorkflowSnapshot(ctx, scope.StateDir, hash, view.Task)
	if errors.Is(err, ErrWorkflowNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if options.goal != nil {
		// 此时仅有与任务绑定匹配的创建事件，不能把本次提供的目标摘要当作当时的授权。
		return fmt.Errorf("%w: workflow created but task not attached; original goal authorization is not recorded; "+
			"inspect with cairn workflow status %s using the same --workspace, --state-dir and config; do not resume from this status", ErrTaskConflict, binding.WorkflowID)
	}
	return fmt.Errorf("%w: prepared workflow instance already exists; inspect it before continuing", ErrTaskConflict)
}

// 创建事件是唯一允许首派发的链头；任何后续事件都必须走原有继续或对账路径。
const firstDispatchSequence = 1

// checkAttachedGoalFirstDispatch 只接回挂接后立即中断的实例，不做自动补跑。
func (service Service) checkAttachedGoalFirstDispatch(ctx context.Context, scope TaskScope, hash string, view TaskView, options PreparedTaskFirstStartOptions) error {
	b := view.WorkflowBinding
	wf := view.Workflow
	if !validIssueDigest(b.GoalSequenceDigest) || b.GoalSequenceDigest != options.goal.sequenceDigest ||
		view.Revision <= options.Revision || view.Revision-options.Revision != 1 ||
		options.Revision <= b.AuthorizedRevision || options.Revision-b.AuthorizedRevision != 1 ||
		workflow.ID(b.WorkflowID) != options.WorkflowID || b.DefinitionRevision != options.DefinitionRevision ||
		workflow.IsScheduleDispatchWorkflowID(options.WorkflowID) || len(view.Assignments) != 0 ||
		wf == nil || wf.Sequence != firstDispatchSequence || wf.Phase != "ready" || wf.ResumeIndex != 0 ||
		wf.Finished || wf.Paused || wf.PendingApproval != nil || wf.PendingReconcile != nil || len(wf.RequiresReconcile) != 0 {
		return ErrTaskConflict
	}
	for _, step := range wf.Steps {
		if step.RunID != "" || len(step.Attempts) != 0 {
			return ErrTaskConflict
		}
	}
	if b.ConfigFingerprint != scope.Config.Fingerprint() {
		return ErrConfigDrift
	}
	return service.checkActiveGoalWorkflow(ctx, scope, hash, view, options.goal.handoff, options.goal.sequenceDigest)
}
