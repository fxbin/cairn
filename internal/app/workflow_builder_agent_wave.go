// [INPUT]: 本地 Builder Agent 启动身份，冻结定义与同一事件链版本的 Worker 证据。
// [OUTPUT]: 当前依赖就绪节点及已核前序阻塞，或禁止展示候选的实例状态。
// [POS]: 状态读取旁路，不读取 Provider 配置、不执行节点或批准人工门。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

// BuilderAgentWaveView 不携带启动命令，冻结序号只标识这次观察。
type BuilderAgentWaveView struct {
	WorkflowID string                     `json:"workflow_id"`
	Sequence   uint64                     `json:"sequence"`
	Phase      string                     `json:"phase"`
	Wave       *workflow.BuilderAgentWave `json:"dependency_wave,omitempty"`
}

// ReadBuilderAgentWave 复用普通状态查询的落盘证据，按同一不可变定义计算依赖，而非推断并发执行许可。
func (service Service) ReadBuilderAgentWave(ctx context.Context, scope WorkflowScope, launchID string) (BuilderAgentWaveView, error) {
	scope, _, err := scope.resolve()
	if err != nil {
		return BuilderAgentWaveView{}, err
	}
	view, err := service.ReadBuilderAgentLaunch(ctx, scope, launchID)
	if err != nil {
		return BuilderAgentWaveView{}, err
	}
	out := BuilderAgentWaveView{WorkflowID: view.WorkflowID, Sequence: view.Sequence, Phase: view.Phase}
	// 未决审批/对账、绑定不明、失败、暂停与终态都不提供下一波候选。
	switch view.Phase {
	case "ready", "waiting_human", "running":
	default:
		return out, nil
	}
	if view.Finished || view.Paused || len(view.RequiresReconcile) != 0 || view.PendingApproval != nil || view.PendingReconcile != nil {
		return out, nil
	}
	def, err := readWorkflowDefinitionArtifact(scope.StateDir, view.WorkspaceHash, *view.Definition)
	if err != nil {
		return BuilderAgentWaveView{}, err
	}
	states := make(map[string]workflow.StepState, len(view.Steps))
	for _, step := range view.Steps {
		state := workflow.StepState(step.State)
		if state == workflow.StepSucceeded && step.Kind == workflow.StepKindExecute {
			if len(step.Attempts) != 1 || step.RunID == "" || step.Attempts[0].Terminal == nil || step.Output.Ref == "" {
				return BuilderAgentWaveView{}, ErrStateCorrupt
			}
		}
		states[step.ID] = state
	}
	wave, err := workflow.BuilderAgentReadyWave(def, states)
	if err != nil {
		return BuilderAgentWaveView{}, err
	}
	out.Wave = &wave
	return out, nil
}

// BuilderAgentUpstreamLabel 区分尚未开始和有启动记录未收束，不将账本状态宣称为实时存活。
func BuilderAgentUpstreamLabel(state string) string {
	switch workflow.StepState(state) {
	case workflow.StepPending:
		return "not started"
	case workflow.StepRunning:
		return "started; terminal result not recorded"
	case workflow.StepUncertain:
		return "outcome uncertain"
	default:
		return state
	}
}
