// [INPUT]: 两份明确固定配置、原批审阅交接、仅第一项已准备 Task 和真实新 Host 控制。
// [OUTPUT]: 仅 A 的 schema3 首次真实挂接和独立审查；不继续 B、不恢复、不替代人工门。
// [POS]: 专属 batch-v1 App 入口，与旧单任务 V2 和正常关闭观察隔离。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"slices"

	"github.com/fxbin/cairn/internal/capabilities/task"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/runtime/artifact"
)

// PreviewManualHostPreparedGoalParallelBatchFirstV1 核对已经保存的 A 原准备，含 B 原配置仅供身份复核。
// 返回 Host 选择声明，不创建 Task、Workflow、Run 或 Host，不签发执行权限。
func (service Service) PreviewManualHostPreparedGoalParallelBatchFirstV1(ctx context.Context, input GoalParallelBatchScopeV1, id TaskID, options PreparedTaskFirstStartOptions, handoff []byte, batchDigest, batchPlanSHA256, targetPinDigest string) (RuntimeHostParallelBatchSelectionV1, error) {
	return service.checkManualHostPreparedGoalParallelBatchFirstV1(ctx, input, id, options, handoff, batchDigest, batchPlanSHA256, targetPinDigest)
}

func (service Service) checkManualHostPreparedGoalParallelBatchFirstV1(ctx context.Context, input GoalParallelBatchScopeV1, id TaskID, options PreparedTaskFirstStartOptions, handoff []byte, batchDigest, batchPlanSHA256, targetPinDigest string) (RuntimeHostParallelBatchSelectionV1, error) {
	var empty RuntimeHostParallelBatchSelectionV1
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	if !taskPlannerTextAllowed(string(id)) || options.Revision == 0 || options.DefinitionRevision == 0 || !workflow.IsTaskParallelBatchWorkflowIDV1(options.WorkflowID) ||
		options.goal != nil || options.recurringClaim != nil || options.fanoutRoots != nil || options.manualHost || options.hostLaunchDigest != "" || service.goalWorkerMemory != nil ||
		len(handoff) == 0 || len(handoff) > GoalHandoffMaxBytes || !runtimeHostParallelBatchDigestV1(batchDigest) || !runtimeHostParallelBatchDigestV1(batchPlanSHA256) || !runtimeHostParallelBatchDigestV1(targetPinDigest) {
		return empty, ErrTaskConflict
	}
	loc, err := service.LocatePreparedGoalParallelBatchFirstV1(ctx, input, handoff)
	if err != nil {
		return empty, err
	}
	if loc.PlanMode != task.GoalParallelBatchBindingModeV1 || loc.Ordinal != 1 || loc.AcceptedPrefix != 0 || loc.Total != 2 ||
		loc.TaskID != id || loc.TaskRevision != options.Revision || loc.WorkflowID != options.WorkflowID || loc.DefinitionRevision != options.DefinitionRevision ||
		loc.BatchDigest != batchDigest || loc.BatchPlanRef.SHA256 != batchPlanSHA256 || loc.TargetPinDigest != targetPinDigest || loc.Attached || loc.InstanceObserved || loc.ExecutionAvailable || !loc.ReviewOnly {
		return empty, ErrTaskConflict
	}
	scope, hash, err := taskParallelExecutionScopeV2(TaskScope{Workspace: input.Workspace, StateDir: input.StateDir, Config: input.Configs[0]})
	if err != nil {
		return empty, err
	}
	current, err := service.GetTask(ctx, scope, id)
	if err != nil {
		return empty, err
	}
	b := current.WorkflowBinding
	if current.Revision != options.Revision || current.State != task.Active || current.Completion != nil || current.Workflow != nil || b == nil || b.Attached || b.GoalParallelBatch == nil ||
		b.PlanMode != task.GoalParallelBatchBindingModeV1 || b.WorkflowID != string(options.WorkflowID) || b.DefinitionRevision != options.DefinitionRevision ||
		b.GoalParallelBatch.BatchPlanRef != loc.BatchPlanRef || b.GoalParallelBatch.BatchPlanDomainDigest != batchDigest || b.GoalParallelBatch.TargetPinDigest != targetPinDigest ||
		b.GoalParallelBatch.Ordinal != 1 || b.GoalSequenceDigest != "" || b.ConfigFingerprint != loc.ConfigFingerprint {
		return empty, ErrTaskConflict
	}
	p, err := readGoalParallelBatchPreparedPlanV1(scope.StateDir, hash, current.Task)
	if err != nil {
		return empty, err
	}
	if _, _, err := goalParallelBatchPreparedScopesV1(input, p); err != nil {
		return empty, err
	}
	def, definitionRaw, err := taskParallelDefinitionBodyV2(scope.StateDir, hash, taskWorkflowDefinitionRef(*b))
	if err != nil {
		return empty, err
	}
	if err := validateTaskWorkflowDefinition(current.Task, &def); err != nil {
		return empty, err
	}
	batchRaw, err := (&artifact.Store{Root: manifestArtifactRoot(scope.StateDir, hash)}).OpenBounded(loc.BatchPlanRef, TaskPlannerCandidateMaxBytes)
	if err != nil {
		return empty, err
	}
	if err := workflow.ValidateTaskParallelBatchPlanArtifactV1(loc.BatchPlanRef, batchDigest, batchRaw); err != nil {
		return empty, err
	}
	store, err := openWorkflowStoreReadOnly(scope.StateDir, hash)
	if err != nil {
		return empty, err
	}
	defer store.Close()
	// 不将损坏、混用旧 codec 或任何未知创建回执解释成不存在。
	if _, err := store.ReadTaskParallelBatchV1(ctx, options.WorkflowID, definitionRaw, batchRaw); !errors.Is(err, sql.ErrNoRows) {
		return empty, errors.Join(ErrTaskConflict, err)
	}
	// 只有 A 的实际模型节点检查现有 required-admission；B 不装配或发送请求。
	configs, _, err := taskParallelConfigsV2(scope.Config, def)
	if err != nil {
		return empty, err
	}
	for _, k := range []string{"research-a", "research-b", "worker", "review"} {
		cfg, ok := configs[k]
		if !ok || cfg.Provider.Admission != config.ProviderAdmissionRequired {
			return empty, ErrTaskTransition
		}
		if err := enforceAdmissionGate(scope.StateDir, hash, cfg); err != nil {
			return empty, err
		}
	}
	selected := RuntimeHostParallelBatchSelectionV1{Version: 1, PlanMode: task.GoalParallelBatchBindingModeV1, Ordinal: 1, AcceptedPrefix: 0, Total: 2,
		Task: RuntimeHostSelectedTask{Task: id, Revision: options.Revision, Workflow: string(options.WorkflowID), DefinitionRevision: options.DefinitionRevision}, GoalTaskID: p.GoalTaskID, GoalRevision: p.GoalRevision,
		BatchDigest: batchDigest, BatchPlanRef: loc.BatchPlanRef, TargetPinDigest: targetPinDigest, ConfigFingerprints: [2]string{input.Configs[0].Fingerprint(), input.Configs[1].Fingerprint()}, PredecessorSourceRef: nil}
	if !validRuntimeHostParallelBatchSelectionV1(selected) {
		return empty, ErrTaskConflict
	}
	return selected, ctx.Err()
}

// StartManualHostPreparedGoalParallelBatchFirstThroughReviewV1 是明确 A-only 首次调用。
// 实际挂接与运行分别由专属批绑定和 schema3 执行器核验，不调用旧 V2 首启或恢复。
func (service Service) StartManualHostPreparedGoalParallelBatchFirstThroughReviewV1(ctx context.Context, input GoalParallelBatchScopeV1, id TaskID, options PreparedTaskFirstStartOptions, handoff []byte, batchDigest, batchPlanSHA256, targetPinDigest, hostID string, root *os.Root, approve TaskParallelToolApproverV2) (TaskView, error) {
	if approve == nil {
		return TaskView{}, ErrTaskConflict
	}
	handoff = slices.Clone(handoff)
	selected, err := service.checkManualHostPreparedGoalParallelBatchFirstV1(ctx, input, id, options, handoff, batchDigest, batchPlanSHA256, targetPinDigest)
	if err != nil {
		return TaskView{}, err
	}
	gate, err := OpenRuntimeHostParallelBatchV1ClaimGate(ctx, input.Workspace, input.StateDir, hostID, selected, root)
	if err != nil {
		return TaskView{}, err
	}
	view, err := service.attachPreparedGoalParallelBatchFirstV1(ctx, input, id, options, handoff, batchDigest, gate)
	if err != nil {
		return view, err
	}
	if err := gate.check(ctx); err != nil {
		return view, err
	}
	return service.driveTaskParallelBatchFirstThroughReviewV1(ctx, input, view, gate, handoff, batchDigest, options.OnEvent, approve)
}
