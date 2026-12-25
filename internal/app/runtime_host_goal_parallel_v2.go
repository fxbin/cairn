// [INPUT]: 显式 V2 目标交接、精确准备坐标、冻结计划、原私有 Host 控制根。
// [OUTPUT]: 首个研究波次或显式选择的同宿主后续审查；不代替人工验收或接管。
// [POS]: 仅固定本机隔离 V2 专用入口，复用真实准备/挂接、原准入和领取门；旧线性路径不变。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"os"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

// PreviewManualHostPreparedGoalParallelV2 只读核对原已准备目标、V2 模式及四个模型阶段的准入。
// 不创建宿主控制、工作流或 Run；锁内挂接及领取仍须分别重核。
func (service Service) PreviewManualHostPreparedGoalParallelV2(ctx context.Context, scope TaskScope, id TaskID, options PreparedTaskFirstStartOptions, handoff []byte, goalSeq string) error {
	_, err := service.checkManualHostPreparedGoalParallelV2(ctx, scope, id, options, handoff, goalSeq)
	return err
}

// checkManualHostPreparedGoalParallelV2 不让普通计划、历史记忆首启配置或已有链借用 V2 入场。
func (service Service) checkManualHostPreparedGoalParallelV2(ctx context.Context, scope TaskScope, id TaskID, options PreparedTaskFirstStartOptions, handoff []byte, goalSeq string) (TaskScope, error) {
	return service.checkManualHostPreparedGoalParallelWithPilotV1(ctx, scope, id, options, handoff, goalSeq, nil)
}

func (service Service) checkManualHostPreparedGoalParallelWithPilotV1(ctx context.Context, scope TaskScope, id TaskID, options PreparedTaskFirstStartOptions, handoff []byte, goalSeq string, pilot *taskParallelModelPilotRuntimeV1) (TaskScope, error) {
	if err := ctx.Err(); err != nil {
		return TaskScope{}, err
	}
	if options.goal != nil || options.recurringClaim != nil || options.fanoutRoots != nil ||
		options.manualHost || options.hostLaunchDigest != "" || service.goalWorkerMemory != nil ||
		len(handoff) == 0 || len(handoff) > GoalHandoffMaxBytes || !validIssueDigest(goalSeq) ||
		!workflow.IsTaskParallelWorkflowIDV2(options.WorkflowID) {
		return TaskScope{}, ErrTaskConflict
	}
	scope, hash, err := taskParallelScopeWithPilotV1(scope, pilot)
	if err != nil {
		return TaskScope{}, err
	}
	if err := service.checkManualHostStartRequest(ctx, scope, id, options); err != nil {
		return TaskScope{}, err
	}
	loc, err := service.LocatePreparedGoalNextParallelV2(ctx, scope, handoff)
	if err != nil {
		return TaskScope{}, err
	}
	if loc.PlanMode != workflow.TaskParallelPlanMode || loc.AttachedBeforeDispatch ||
		loc.TaskID != id || loc.TaskRevision != options.Revision || loc.WorkflowID != string(options.WorkflowID) ||
		loc.Plan.DefinitionRevision != options.DefinitionRevision || loc.SequenceDigest != goalSeq ||
		loc.ConfigFingerprint != scope.Config.Fingerprint() {
		return TaskScope{}, ErrTaskConflict
	}
	view, err := service.GetTask(ctx, scope, id)
	if err != nil {
		return TaskScope{}, err
	}
	b := view.WorkflowBinding
	if view.ID != id || view.Revision != options.Revision || b == nil ||
		b.WorkflowID != string(options.WorkflowID) || b.DefinitionRevision != options.DefinitionRevision {
		return TaskScope{}, ErrTaskConflict
	}
	// 同一个校验器会在实际挂接写锁内再验准备关系、冻结定义、四个模型阶段准入及原实例不存在。
	if _, _, err := checkPreparedGoalTaskParallelExecutionV2(ctx, scope, hash, view, loc.Plan, goalSeq); err != nil {
		return TaskScope{}, err
	}
	return scope, nil
}

// StartManualHostPreparedGoalTaskParallelV2WithLaunchRecord 只首启固定隔离 V2 的第一个真实研究波次。
// 挂接后重新验证原控制；创建或 Task CAS 回执未知时不得续跑或补领。
func (service Service) StartManualHostPreparedGoalTaskParallelV2WithLaunchRecord(ctx context.Context, scope TaskScope, id TaskID, options PreparedTaskFirstStartOptions, handoff []byte, goalSeq, hostID string, root *os.Root) (TaskView, error) {
	scope, err := service.checkManualHostPreparedGoalParallelV2(ctx, scope, id, options, handoff, goalSeq)
	if err != nil {
		return TaskView{}, err
	}
	selection := RuntimeHostSelectedTask{Task: id, Revision: options.Revision, Workflow: string(options.WorkflowID), DefinitionRevision: options.DefinitionRevision}
	gate, err := OpenRuntimeHostParallelV2ClaimGate(ctx, scope.Workspace, scope.StateDir, hostID, workflow.TaskParallelPlanMode, selection, root)
	if err != nil {
		return TaskView{}, err
	}
	view, err := service.attachPreparedGoalTaskParallelV2(ctx, scope, id, options, handoff, goalSeq, gate, false)
	if err != nil {
		return view, err
	}
	if err := gate.check(ctx); err != nil {
		return view, err
	}
	return service.driveTaskParallelRootsV2(ctx, scope, view, gate, handoff, goalSeq, options.OnEvent)
}

// StartManualHostPreparedGoalTaskParallelV2WithQuiescenceEvidence 仅明确 opt-in 首启原两根并捕获真正静止。
// 挂接后重新验证原控制；创建或 Task CAS 回执未知时不得续跑或补领。
func (service Service) StartManualHostPreparedGoalTaskParallelV2WithQuiescenceEvidence(ctx context.Context, scope TaskScope, id TaskID, options PreparedTaskFirstStartOptions, handoff []byte, goalSeq, hostID string, root *os.Root) (TaskView, *RuntimeHostV2ClosureRecorderV1, error) {
	scope, err := service.checkManualHostPreparedGoalParallelV2(ctx, scope, id, options, handoff, goalSeq)
	if err != nil {
		return TaskView{}, nil, err
	}
	selection := RuntimeHostSelectedTask{Task: id, Revision: options.Revision, Workflow: string(options.WorkflowID), DefinitionRevision: options.DefinitionRevision}
	gate, err := OpenRuntimeHostParallelV2ClaimGate(ctx, scope.Workspace, scope.StateDir, hostID, workflow.TaskParallelPlanMode, selection, root)
	if err != nil {
		return TaskView{}, nil, err
	}
	view, err := service.attachPreparedGoalTaskParallelV2(ctx, scope, id, options, handoff, goalSeq, gate, false)
	if err != nil {
		return view, nil, err
	}
	if err := gate.check(ctx); err != nil {
		return view, nil, err
	}
	var recorder *RuntimeHostV2ClosureRecorderV1
	view, err = service.driveTaskParallelV2WithQuiescence(ctx, scope, view, gate, handoff, goalSeq, options.OnEvent, nil, &recorder)
	if err != nil {
		return view, nil, err
	}
	if recorder == nil {
		return view, nil, ErrTaskConflict
	}
	return view, recorder, nil
}

// PreviewManualHostPreparedGoalParallelV2ThroughReview 只读核对明确后续阶段所需的固定程序合同。
func (service Service) PreviewManualHostPreparedGoalParallelV2ThroughReview(ctx context.Context, scope TaskScope, id TaskID, options PreparedTaskFirstStartOptions, handoff []byte, goalSeq string) error {
	scope, err := service.checkManualHostPreparedGoalParallelV2(ctx, scope, id, options, handoff, goalSeq)
	if err != nil {
		return err
	}
	if err := checkTaskParallelTailFixtureV2(scope); err != nil {
		return err
	}
	return requireTaskParallelFixtureMarkerAbsentV2(scope)
}

// StartManualHostPreparedGoalTaskParallelV2ThroughReview 显式选择在同一个新宿主内推进至独立审查；
// 写入和固定命令仍需原待审批点的明确决定，返回后不得自动验收或下一任务。
func (service Service) StartManualHostPreparedGoalTaskParallelV2ThroughReview(ctx context.Context, scope TaskScope, id TaskID, options PreparedTaskFirstStartOptions, handoff []byte, goalSeq, hostID string, root *os.Root, approve TaskParallelToolApproverV2) (TaskView, error) {
	if approve == nil {
		return TaskView{}, ErrTaskConflict
	}
	scope, err := service.checkManualHostPreparedGoalParallelV2(ctx, scope, id, options, handoff, goalSeq)
	if err != nil {
		return TaskView{}, err
	}
	if err := checkTaskParallelTailFixtureV2(scope); err != nil {
		return TaskView{}, err
	}
	if err := requireTaskParallelFixtureMarkerAbsentV2(scope); err != nil {
		return TaskView{}, err
	}
	selection := RuntimeHostSelectedTask{Task: id, Revision: options.Revision, Workflow: string(options.WorkflowID), DefinitionRevision: options.DefinitionRevision}
	gate, err := OpenRuntimeHostParallelV2ClaimGate(ctx, scope.Workspace, scope.StateDir, hostID, workflow.TaskParallelPlanMode, selection, root)
	if err != nil {
		return TaskView{}, err
	}
	view, err := service.attachPreparedGoalTaskParallelV2(ctx, scope, id, options, handoff, goalSeq, gate, true)
	if err != nil {
		return view, err
	}
	if err := gate.check(ctx); err != nil {
		return view, err
	}
	return service.driveTaskParallelThroughReviewV2(ctx, scope, view, gate, handoff, goalSeq, options.OnEvent, approve)
}
