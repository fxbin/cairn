// [INPUT]: 原 B 已准备 Task、两份冻结配置原字节、原交接、明确源/材料及 B 专属首启锚点。
// [OUTPUT]: 只读真实准备审阅与新 Host 独占首启控制；通过专属 driver 推进至人门。
// [POS]: 仅明确 B 专属首启；不调用 A/旧 V2/恢复入口，不替代人工门或 Task 完成。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"errors"
	"os"
	"reflect"
	"slices"

	"github.com/fxbin/cairn/internal/capabilities/task"
	"github.com/fxbin/cairn/internal/config"
)

// boundedRuntimeHostBatchSecondOriginalInputsV2 拒绝在复制或解析前的空白或超限原输入。
func boundedRuntimeHostBatchSecondOriginalInputsV2(handoff, configAJSON, configBJSON []byte) bool {
	return len(handoff) > 0 && len(handoff) <= GoalHandoffMaxBytes &&
		len(configAJSON) > 0 && int64(len(configAJSON)) <= config.RuntimeHostFixtureConfigMaxBytes &&
		len(configBJSON) > 0 && int64(len(configBJSON)) <= config.RuntimeHostFixtureConfigMaxBytes
}

// runtimeHostBatchSecondOriginalConfigScopeV2 仅严格解析显式内存原配置。
// 输入的 typed 配置必须与原字节完整相同；返回独立解析的两个配置，旧 A 只供原身份/历史核验。
func runtimeHostBatchSecondOriginalConfigScopeV2(input GoalParallelBatchScopeV1, configAJSON, configBJSON []byte) (GoalParallelBatchScopeV1, error) {
	var empty GoalParallelBatchScopeV1
	for i, raw := range [][]byte{configAJSON, configBJSON} {
		cfg, err := config.LoadRuntimeHostParallelBatchFixtureJSONV1(raw, i+1)
		if err != nil || !reflect.DeepEqual(cfg, input.Configs[i]) {
			return empty, ErrTaskConflict
		}
		input.Configs[i] = cfg
	}
	return input, nil
}

func (service Service) checkManualHostBatchSecondOptionsV2(id TaskID, options PreparedTaskFirstStartOptions, handoff []byte, pins RuntimeHostParallelBatchSecondV2AdmissionPins) error {
	if id != pins.TaskID || options.Revision != pins.PreparedRevision || options.WorkflowID != pins.WorkflowID ||
		options.DefinitionRevision != pins.DefinitionRevision || options.goal != nil || options.recurringClaim != nil ||
		options.fanoutRoots != nil || options.manualHost || options.hostLaunchDigest != "" ||
		service.goalWorkerMemory != nil || service.NewProvider != nil || service.isolatedRehearsal ||
		len(handoff) == 0 || len(handoff) > GoalHandoffMaxBytes {
		return ErrTaskConflict
	}
	return CheckRuntimeHostParallelBatchSecondV2Pins(pins)
}

// PreviewManualHostPreparedGoalParallelBatchSecondV2 只读核真实 prepared-only B、原历史 A、原配置和原四制品。
// 仅检查 B 已存在 required admission 证据，从不探测/装配 Provider 或创建控制/任务/实例/Run。
func (service Service) PreviewManualHostPreparedGoalParallelBatchSecondV2(ctx context.Context, input GoalParallelBatchScopeV1, id TaskID,
	options PreparedTaskFirstStartOptions, handoff []byte, pins RuntimeHostParallelBatchSecondV2AdmissionPins,
	configAJSON, configBJSON []byte) (RuntimeHostParallelBatchSecondSelectionV2, error) {
	var empty RuntimeHostParallelBatchSecondSelectionV2
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	if !boundedRuntimeHostBatchSecondOriginalInputsV2(handoff, configAJSON, configBJSON) {
		return empty, ErrTaskConflict
	}
	configAJSON, configBJSON, handoff = slices.Clone(configAJSON), slices.Clone(configBJSON), slices.Clone(handoff)
	if err := service.checkManualHostBatchSecondOptionsV2(id, options, handoff, pins); err != nil {
		return empty, err
	}
	input, err := runtimeHostBatchSecondOriginalConfigScopeV2(input, configAJSON, configBJSON)
	if err != nil {
		return empty, err
	}
	return service.previewManualHostPreparedGoalParallelBatchSecondV2(ctx, input, id, options, handoff, pins, configAJSON, configBJSON)
}

func (service Service) previewManualHostPreparedGoalParallelBatchSecondV2(ctx context.Context, input GoalParallelBatchScopeV1, id TaskID,
	options PreparedTaskFirstStartOptions, handoff []byte, pins RuntimeHostParallelBatchSecondV2AdmissionPins,
	configAJSON, configBJSON []byte) (RuntimeHostParallelBatchSecondSelectionV2, error) {
	var empty RuntimeHostParallelBatchSecondSelectionV2
	if err := service.checkManualHostBatchSecondOptionsV2(id, options, handoff, pins); err != nil {
		return empty, err
	}
	h, err := readGoalParallelBatchAnchorHandoffV1(handoff)
	if err != nil || h.Review.Digest != pins.BatchPlanDomainDigest || len(h.Review.Plan.Items) != 2 ||
		h.Review.Plan.Items[1].TaskID != id {
		return empty, ErrTaskConflict
	}
	plan := h.Review.Plan
	scopes, hash, err := goalParallelBatchExecutionScopesV1(input, plan)
	if err != nil {
		return empty, err
	}
	scopeB := scopes[1]
	loc, err := service.LocatePreparedGoalParallelBatchSecondV2(ctx, input, handoff)
	if err != nil {
		return empty, err
	}
	expected, err := goalParallelBatchSecondPreparedPinsV2(loc)
	if err != nil || expected != pins {
		return empty, ErrTaskConflict
	}
	current, err := service.GetTask(ctx, scopeB, id)
	if err != nil {
		return empty, err
	}
	b := current.WorkflowBinding
	if current.ID != id || current.Revision != pins.PreparedRevision || current.State != task.Active || current.Completion != nil ||
		current.Workflow != nil || len(current.Assignments) != 0 || b == nil || b.Attached ||
		b.PlanMode != task.GoalParallelBatchSecondBindingModeV2 || b.ValidateGoalParallelBatchSecondV2() != nil ||
		!validTaskParallelBatchSecondIdentityV2(current.Task) {
		return empty, ErrTaskConflict
	}
	frozen, err := readGoalParallelBatchSecondPreparedArtifactsV2(ctx, scopeB.StateDir, hash, current.Task)
	if err != nil {
		return empty, err
	}
	if !reflect.DeepEqual(frozen.plan, plan) || frozen.receipt.BatchPlanDomainDigest != pins.BatchPlanDomainDigest {
		return empty, ErrTaskConflict
	}
	if err := service.checkGoalParallelBatchSecondInitialObservationV2(ctx, scopes, frozen); err != nil {
		return empty, err
	}
	selected, err := ReviewRuntimeHostParallelBatchSecondSelectionV2(pins, RuntimeHostParallelBatchSecondV2OriginalBytes{
		ConfigA: configAJSON, ConfigB: configBJSON, Definition: frozen.definitionRaw, BatchPlan: frozen.planRaw,
		SourceReceipt: frozen.receiptRaw, Material: frozen.materialRaw})
	if err != nil {
		return empty, err
	}
	identity, err := goalParallelBatchSecondIdentityPinsV2(current.Task, *b)
	if err != nil || selected.identity() != identity || selected.admissionPins() != pins ||
		selected.SecondSource != loc.SecondSource || selected.BatchPlanRef != loc.BatchPlanRef ||
		selected.ConfigFingerprints != loc.ConfigFingerprints || selected.Task.Task != loc.TaskID ||
		selected.Task.Workflow != string(loc.WorkflowID) || selected.Task.DefinitionRevision != loc.DefinitionRevision ||
		selected.TargetPinDigest != loc.TargetPinDigest || selected.GoalTaskID != plan.GoalTaskID {
		return empty, ErrTaskConflict
	}
	// 只消费 B 的既有准入证据；不请求模型、不探测 A/B，也不借用 A 的准入结论。
	configs, _, err := taskParallelConfigsV2(scopeB.Config, frozen.definition)
	if err != nil {
		return empty, err
	}
	for _, step := range []string{"research-a", "research-b", "worker", "review"} {
		cfg, ok := configs[step]
		if !ok || cfg.Provider.Admission != config.ProviderAdmissionRequired {
			return empty, ErrTaskTransition
		}
		if err := enforceAdmissionGate(scopeB.StateDir, hash, cfg); err != nil {
			return empty, err
		}
	}
	// 读取准入期间原真实准备若漂移则停止。此观测不是租约；实际 attach 在原排他锁内再次验证。
	last, err := service.LocatePreparedGoalParallelBatchSecondV2(ctx, input, handoff)
	if err != nil || last != loc {
		return empty, errors.Join(ErrTaskConflict, err)
	}
	return selected, ctx.Err()
}

// StartManualHostPreparedGoalParallelBatchSecondThroughReviewV2 只供明确 B 的新单任务 Host。
// 不自动恢复或补挂接。原排他锁内一次实际 attach，再交由独立真实 through-review driver。
func (service Service) StartManualHostPreparedGoalParallelBatchSecondThroughReviewV2(ctx context.Context, input GoalParallelBatchScopeV1, id TaskID,
	options PreparedTaskFirstStartOptions, handoff []byte, pins RuntimeHostParallelBatchSecondV2AdmissionPins,
	configAJSON, configBJSON []byte, hostID string, root *os.Root, approve TaskParallelBatchSecondToolApproverV2) (TaskView, error) {
	if err := ctx.Err(); err != nil {
		return TaskView{}, err
	}
	if approve == nil || root == nil || !boundedRuntimeHostBatchSecondOriginalInputsV2(handoff, configAJSON, configBJSON) {
		return TaskView{}, ErrTaskConflict
	}
	configAJSON, configBJSON, handoff = slices.Clone(configAJSON), slices.Clone(configBJSON), slices.Clone(handoff)
	if err := service.checkManualHostBatchSecondOptionsV2(id, options, handoff, pins); err != nil {
		return TaskView{}, err
	}
	input, err := runtimeHostBatchSecondOriginalConfigScopeV2(input, configAJSON, configBJSON)
	if err != nil {
		return TaskView{}, err
	}
	selected, err := service.previewManualHostPreparedGoalParallelBatchSecondV2(ctx, input, id, options, handoff, pins, configAJSON, configBJSON)
	if err != nil {
		return TaskView{}, err
	}
	gate, err := OpenRuntimeHostParallelBatchSecondV2ClaimGate(ctx, input, hostID, selected, root)
	if err != nil {
		return TaskView{}, err
	}
	view, err := service.attachPreparedGoalParallelBatchSecondV2(ctx, input, id, options, handoff, pins, gate)
	if err != nil {
		return view, err
	}
	// 唯一实际附着后必须核回 head1 原 Host/任务身份才可交给专属 driver；不在这里补建或领取。
	if view.ID != id || view.Revision != pins.PreparedRevision+1 || view.State != task.Active || view.Completion != nil ||
		view.WorkflowBinding == nil || !view.WorkflowBinding.Attached || view.WorkflowBinding.PlanMode != selected.PlanMode ||
		view.WorkflowBinding.WorkflowID != selected.Task.Workflow || view.WorkflowBinding.GoalSequenceDigest != selected.BatchDigest ||
		view.Workflow == nil || view.Workflow.Sequence != 1 || view.Workflow.Finished || view.Workflow.HostLaunch == nil ||
		*view.Workflow.HostLaunch != gate.LaunchRecord() || view.Workflow.ParallelBatchSecondV2 == nil ||
		!slices.Equal(view.Workflow.ParallelBatchSecondV2.ReadyNodes, []string{"research-a", "research-b"}) ||
		len(view.Workflow.ParallelBatchSecondV2.ActiveNodes) != 0 {
		return view, ErrTaskTransition
	}
	if err := gate.check(ctx); err != nil {
		return view, err
	}
	return service.driveTaskParallelBatchSecondThroughReviewV2(ctx, input, view, gate, handoff, pins.BatchPlanDomainDigest, options.OnEvent, approve)
}
