// [INPUT]: 模型发送回执目录、精确草案修订、命名 Provider、独立确认和启动标识。
// [OUTPUT]: 受限 Worker 的版本化工作流以及可冷读的人审门。
// [POS]: 复用现有 Workflow 与 Run；不注册为通用定义或周期任务。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/domain"
	"github.com/fxbin/cairn/internal/ports"
)

const (
	builderAgentDefinitionPrefix    = "builder-agent-"
	builderAgentLegacyAuthorization = "user:builder-agent-start"
	builderAgentManualAuthorization = "user:builder-agent-manual-start"
	builderAgentSeriesAuthorization = "user:builder-agent-series-slot"
)

func isBuilderAgentDefinition(id WorkflowDefinitionID) bool {
	return strings.HasPrefix(string(id), builderAgentDefinitionPrefix)
}

// isBuilderAgentAuthorization 兼容历史读取，但旧标记不能证明是单次还是周期启动。
func isBuilderAgentAuthorization(source string) bool {
	switch source {
	case builderAgentLegacyAuthorization, builderAgentManualAuthorization, builderAgentSeriesAuthorization:
		return true
	default:
		return false
	}
}

// BuilderAgentSelection 绑定单次显式启动意图；同一工作区不得重复使用 LaunchID。
type BuilderAgentSelection struct {
	DraftID  string `json:"draft_id"`
	Revision uint64 `json:"revision"`
	Preset   string `json:"preset"`
	LaunchID string `json:"launch_id"`
}

// BuilderAgentReview 展示会交给 Worker 的目标及工作区资料发送范围。
type BuilderAgentReview struct {
	Selection   BuilderAgentSelection `json:"selection"`
	Workspace   string                `json:"workspace"`
	DraftDigest string                `json:"draft_digest"`
	Destination string                `json:"destination"`
	Model       string                `json:"model"`
	Nodes       []WorkflowNode        `json:"nodes"`
	DataScope   string                `json:"data_scope"`
	Digest      string                `json:"digest"`
}

// PreviewBuilderAgent 只读审阅工作区、目标、可读取范围和模型目的地。
func (service Service) PreviewBuilderAgent(ctx context.Context, scope WorkflowScope, selection BuilderAgentSelection) (BuilderAgentReview, error) {
	review, _, _, err := service.prepareBuilderAgent(ctx, scope, selection)
	return review, err
}

func (service Service) prepareBuilderAgent(ctx context.Context, scope WorkflowScope, selection BuilderAgentSelection) (BuilderAgentReview, WorkflowScope, string, error) {
	if err := ctx.Err(); err != nil {
		return BuilderAgentReview{}, WorkflowScope{}, "", err
	}
	if selection.Revision == 0 || !workflow.DefinitionID(selection.LaunchID).Valid() {
		return BuilderAgentReview{}, WorkflowScope{}, "", workflow.ErrConflict
	}
	scope, hash, err := scope.resolve()
	if err != nil {
		return BuilderAgentReview{}, WorkflowScope{}, "", err
	}
	if err := requireStateOutsideWorkspace(scope.Workspace, scope.StateDir, "builder Agent state must be outside the workspace"); err != nil {
		return BuilderAgentReview{}, WorkflowScope{}, "", err
	}
	if err := validateHookConfiguration(scope.Config); err != nil {
		return BuilderAgentReview{}, WorkflowScope{}, "", err
	}
	if _, err := builderAgentConfig(scope.Config); err != nil {
		return BuilderAgentReview{}, WorkflowScope{}, "", err
	}
	source, err := service.InspectWorkflowBuilderNamedSource(scope, selection.Preset)
	if err != nil {
		return BuilderAgentReview{}, WorkflowScope{}, "", err
	}
	version, err := service.ReadWorkflowBuilderVersion(ctx, scope, selection.DraftID, selection.Revision)
	if err != nil {
		return BuilderAgentReview{}, WorkflowScope{}, "", err
	}
	nodes, err := builderAgentNodes(version.Review.Draft.Nodes)
	if err != nil {
		return BuilderAgentReview{}, WorkflowScope{}, "", err
	}
	review := BuilderAgentReview{Selection: selection, Workspace: scope.Workspace, DraftDigest: version.Review.Digest,
		Destination: source.Destination, Model: source.Model, DataScope: "目标、工作区指引及 Worker 在当前工作区内可见的只读文件内容可能发送到上述模型。各节点只传递声明的前序产出；不执行命令、不写文件、不越过人工门。",
		Nodes: nodes}

	body, err := json.Marshal(struct {
		Domain, WorkspaceHash, StateDir, Config string
		Review                                  BuilderAgentReview
	}{"builder-agent-start-v1", hash, scope.StateDir, scope.Config.Fingerprint(), review})
	if err != nil {
		return BuilderAgentReview{}, WorkflowScope{}, "", err
	}
	review.Digest = fmt.Sprintf("sha256:%x", sha256.Sum256(body))
	return review, scope, hash, nil
}

// builderAgentNodes 将受支持的有向图按已审阅的拓扑顺序冻结，不猜测不支持节点的执行方式。
func builderAgentNodes(graph []workflow.BuilderNode) ([]WorkflowNode, error) {
	nodes := make([]WorkflowNode, 0, len(graph))
	for i, node := range graph {
		compiled := WorkflowNode{ID: node.ID, Prompt: node.Goal, Inputs: slices.Clone(node.DependsOn), MaxAttempts: 1}
		switch {
		case i == len(graph)-1 && node.Kind == "human":
			compiled.Kind = workflow.StepKindAccept
		case i < len(graph)-1 && (node.Kind == "analyse" || node.Kind == "summarize"):
			compiled.Kind = workflow.StepKindExecute
			compiled.ReadOnly = true
		default:
			return nil, fmt.Errorf("%w: Agent graph supports analyse/summarize and one terminal human gate", workflow.ErrConflict)
		}
		nodes = append(nodes, compiled)
	}
	if len(nodes) < 2 {
		return nil, workflow.ErrConflict
	}
	return nodes, nil
}

// builderAgentAttemptSession 不借同一工作流中偶然更早执行的节点前情。
// 历史单 Worker 仍保留旧会话身份，已有工作流可原样读取。
func builderAgentAttemptSession(snapshot *workflow.Snapshot, stepID, kind string) string {
	if snapshot.Definition == nil || !isBuilderAgentDefinition(snapshot.Definition.ID) || len(snapshot.Specs) <= 2 {
		return workflowAttemptSession(snapshot.SessionID, kind)
	}
	key := sha256.Sum256([]byte("cairn-builder-agent-node-session-v1\x00" + snapshot.SessionID + "\x00" + stepID))
	return fmt.Sprintf("session_agent_%x", key[:16])
}

// StartBuilderAgent 先核对精确确认，再用唯一工作流创建事件预占启动，不重试相同标识。
func (service Service) StartBuilderAgent(ctx context.Context, scope WorkflowScope, selection BuilderAgentSelection, confirmed string, sink EventSink) (WorkflowOutcome, error) {
	return service.startBuilderAgent(ctx, scope, selection, confirmed, sink, builderAgentManualAuthorization)
}

// startBuilderAgent 将实际启动入口的来源与冻结实例一并写入，不从 LaunchID 推断。
func (service Service) startBuilderAgent(ctx context.Context, scope WorkflowScope, selection BuilderAgentSelection, confirmed string, sink EventSink, authorization string) (WorkflowOutcome, error) {
	review, scope, hash, err := service.prepareBuilderAgent(ctx, scope, selection)
	if err != nil {
		return WorkflowOutcome{}, err
	}
	if confirmed == "" || confirmed != review.Digest {
		return WorkflowOutcome{}, workflow.ErrConflict
	}
	def, err := checkedWorkflowDraft(hash, WorkflowDefinitionDraft{
		ID:   builderAgentDefinitionID(hash, selection.LaunchID),
		Name: "Builder Agent", Nodes: review.Nodes,
	})
	if err != nil {
		return WorkflowOutcome{}, err
	}
	encoded, err := json.Marshal(def)
	if err != nil {
		return WorkflowOutcome{}, err
	}
	store, err := openArtifactStore(scope.StateDir, hash, scope.Config.Output)
	if err != nil {
		return WorkflowOutcome{}, err
	}
	ref, err := store.Put(encoded, "application/json")
	if err != nil {
		return WorkflowOutcome{}, err
	}
	ref.TruncatedPreview = ""
	anchor := WorkflowDefinitionRef{ID: def.ID, Revision: def.Revision, Artifact: ref}
	id := builderAgentWorkflowID(hash, selection.LaunchID)
	view, err := appendAuthorizedWorkflowInstance(ctx, scope, hash, def, anchor, id, "", authorization, nil)
	if err != nil {
		return WorkflowOutcome{}, fmt.Errorf("create builder Agent workflow %s: %w", id, err)
	}
	outcome, err := service.WorkflowResume(ctx, WorkflowResumeOptions{
		WorkflowID: id, Workspace: scope.Workspace, StateDir: scope.StateDir, Config: scope.Config, OnEvent: sink, builderAgentInitial: true,
	})
	if outcome.View.WorkflowID == "" {
		outcome.View = view
	}
	return outcome, err
}

// ReadBuilderAgentLaunch 通过原启动标识定位已持久化的工作流，不恢复执行或读取当前模型配置。
func (service Service) ReadBuilderAgentLaunch(ctx context.Context, input WorkflowScope, launchID string) (WorkflowStatusView, error) {
	if err := ctx.Err(); err != nil {
		return WorkflowStatusView{}, err
	}
	if !workflow.DefinitionID(launchID).Valid() {
		return WorkflowStatusView{}, workflow.ErrConflict
	}
	scope, hash, err := input.resolve()
	if err != nil {
		return WorkflowStatusView{}, err
	}
	if err := requireStateOutsideWorkspace(scope.Workspace, scope.StateDir, "builder Agent state must be outside the workspace"); err != nil {
		return WorkflowStatusView{}, err
	}
	id := builderAgentWorkflowID(hash, launchID)
	view, err := service.WorkflowStatus(ctx, scope.Workspace, scope.StateDir, scope.Config, id)
	if err != nil {
		return WorkflowStatusView{}, err
	}
	if !matchesBuilderAgentLaunch(view, hash, launchID) {
		return WorkflowStatusView{}, ErrStateCorrupt
	}
	return view, nil
}

// matchesBuilderAgentLaunch 要求作用域、自然启动身份与冻结授权来源一致。
func matchesBuilderAgentLaunch(view WorkflowStatusView, hash, launchID string) bool {
	return view.WorkflowID == string(builderAgentWorkflowID(hash, launchID)) && view.WorkspaceHash == hash &&
		view.TaskID == "" && isBuilderAgentAuthorization(view.Authorization) && view.Definition != nil &&
		view.Definition.ID == builderAgentDefinitionID(hash, launchID)
}

// CancelPendingBuilderAgentLaunch 按已观察的链头终结未派发 Worker 的步骤，不装配当前配置或恢复 Run。
func (service Service) CancelPendingBuilderAgentLaunch(ctx context.Context, input WorkflowScope, launchID string, sequence uint64, reason string) (WorkflowOutcome, error) {
	if err := ctx.Err(); err != nil {
		return WorkflowOutcome{}, err
	}
	if sequence == 0 || !workflow.DefinitionID(launchID).Valid() {
		return WorkflowOutcome{}, workflow.ErrConflict
	}
	reason, err := validWorkflowReason(reason)
	if err != nil {
		return WorkflowOutcome{}, err
	}
	scope, hash, err := (WorkflowScope{Workspace: input.Workspace, StateDir: input.StateDir}).resolve()
	if err != nil {
		return WorkflowOutcome{}, err
	}
	if err := requireStateOutsideWorkspace(scope.Workspace, scope.StateDir, "builder Agent state must be outside the workspace"); err != nil {
		return WorkflowOutcome{}, err
	}
	id := builderAgentWorkflowID(hash, launchID)
	store, err := openWorkflowStoreExisting(scope.StateDir, hash)
	if err != nil {
		return WorkflowOutcome{}, err
	}
	defer store.Close()
	lease, err := lockWorkflowInstance(scope.StateDir, hash, id)
	if err != nil {
		return WorkflowOutcome{}, err
	}
	defer lease.Release()
	execution := workflowExecution{service: service, store: store, stateDir: scope.StateDir, workspaceHash: hash}
	snapshot, err := execution.reload(ctx, id)
	if err != nil {
		return WorkflowOutcome{}, err
	}
	if !matchesBuilderAgentLaunch(workflowViewFromSnapshot(snapshot), hash, launchID) {
		return WorkflowOutcome{}, ErrStateCorrupt
	}
	index := snapshot.ResumeIndex
	if snapshot.LastSeq != sequence || snapshot.Finished || index < 0 {
		return WorkflowOutcome{}, workflow.ErrConflict
	}
	step := snapshot.Steps[index]
	if step.State != workflow.StepPending || snapshot.Specs[index].Kind != workflow.StepKindExecute || len(snapshot.Attempts[step.ID]) != 0 {
		return WorkflowOutcome{}, workflow.ErrConflict
	}
	definition, err := verificationBoundDefinition(scope.StateDir, hash, snapshot)
	if err != nil {
		return WorkflowOutcome{}, err
	}
	execution.definition = &definition
	if _, err := execution.workflowStatusView(ctx, snapshot); err != nil {
		return WorkflowOutcome{}, err
	}
	_, err = execution.appendDraftAt(ctx, id, sequence, workflow.EventRunFinished, workflow.RunFinishedPayload{
		State: workflow.RunStateCancelled, ResumeIndex: index, Reason: reason,
	})
	return execution.versionedWorkflowOutcome(ctx, id, "pending Agent dispatch cancelled; no new Run started", err)
}

// builderAgentDefinitionID 复用既有启动标识对应的冻结定义身份。
func builderAgentDefinitionID(hash, launchID string) WorkflowDefinitionID {
	key := sha256.Sum256([]byte(hash + ":" + launchID))
	return WorkflowDefinitionID(fmt.Sprintf("%s%x", builderAgentDefinitionPrefix, key[:16]))
}

// SettleBuilderAgent 收拢已终态且仍待回填的 Worker 回执，不推进依赖节点或人工门。
func (service Service) SettleBuilderAgent(ctx context.Context, scope WorkflowScope, id workflow.ID, sequence uint64, runID domain.RunID) (WorkflowOutcome, error) {
	if sequence == 0 || runID == "" {
		return WorkflowOutcome{}, workflow.ErrConflict
	}
	execution, snapshot, release, err := service.openWorkflowMutation(ctx, scope, id, nil)
	if err != nil {
		return WorkflowOutcome{}, err
	}
	defer release()
	if snapshot.LastSeq != sequence || !isBuilderAgentAuthorization(snapshot.AuthorizationSource) ||
		!isBuilderAgentDefinition(execution.definition.ID) || snapshot.ResumeIndex < 0 {
		return WorkflowOutcome{}, workflow.ErrConflict
	}
	index := snapshot.ResumeIndex
	step, node := snapshot.Steps[index], execution.definition.Nodes[index]
	if node.Kind != workflow.StepKindExecute || (step.State != workflow.StepRunning && step.State != workflow.StepUncertain) {
		return WorkflowOutcome{}, workflow.ErrConflict
	}
	attempts := snapshot.Attempts[node.ID]
	if len(attempts) != 1 || attempts[0].RunID != runID {
		return WorkflowOutcome{}, workflow.ErrConflict
	}
	attempt := attempts[0]
	run, events, err := execution.loadVersionedStepRun(ctx, builderAgentAttemptSession(snapshot, node.ID, node.Kind), attempt)
	if err != nil {
		return WorkflowOutcome{}, err
	}
	if !run.Terminal() {
		return WorkflowOutcome{}, fmt.Errorf("%w: Agent run %s has no terminal receipt", ErrActiveRun, runID)
	}
	err = execution.settleVersionedAttempt(ctx, id, node, attempt, run, events, nil)
	return execution.versionedWorkflowOutcome(ctx, id, "terminal receipt only; no downstream step dispatched", err)
}

// builderAgentWorkflowID 让时隙领取可以预先绑定到同一工作流事实链。
func builderAgentWorkflowID(workspaceHash, launchID string) workflow.ID {
	key := sha256.Sum256([]byte(workspaceHash + ":" + launchID))
	return workflow.ID(fmt.Sprintf("wf_builder_%x", key[:16]))
}

// builderAgentConfig 复用只读文件面，关闭与这次目标无关的能力。
func builderAgentConfig(base config.Config) (config.Config, error) {
	if base.Provider.Protocol != config.ProtocolOpenAIChatCompletions {
		return config.Config{}, workflow.ErrConflict
	}
	base.Telemetry = config.TelemetryConfig{}
	base.Context.TaskHandoff, base.Context.DecisionCheckpoint = nil, nil
	base.Workspace.Ignore = append(slices.Clone(base.Workspace.Ignore), ".git", ".agent", ".cairn", ".env", ".env.*", "**/*credential*")
	return verifierConfig(base)
}

// bindBuilderAgentWorker 在恢复和启动共用的版本化入口再次锁定能力和出口。
func (execution *workflowExecution) bindBuilderAgentWorker(snapshot *workflow.Snapshot, definition WorkflowDefinition) error {
	if !isBuilderAgentAuthorization(snapshot.AuthorizationSource) || snapshot.TaskID != "" || definition.Verification != nil || len(definition.Nodes) < 2 || len(definition.Nodes) > 8 {
		return ErrStateCorrupt
	}
	for i, node := range definition.Nodes {
		if node.MaxAttempts != 1 || len(node.Argv) != 0 || node.Model != "" || node.RetryFrom != "" {
			return ErrStateCorrupt
		}
		if i == len(definition.Nodes)-1 {
			if node.Kind != workflow.StepKindAccept || node.ReadOnly || len(node.Inputs) == 0 {
				return ErrStateCorrupt
			}
		} else if node.Kind != workflow.StepKindExecute || !node.ReadOnly {
			return ErrStateCorrupt
		}
	}
	if err := requireStateOutsideWorkspace(execution.workspacePath, execution.stateDir, "builder Agent state must be outside the workspace"); err != nil {
		return err
	}
	base := execution.configuration
	scope := WorkflowScope{Workspace: execution.workspacePath, StateDir: execution.stateDir, Config: base}
	if _, err := execution.service.InspectWorkflowBuilderNamedSource(scope, base.Provider.Use); err != nil {
		return err
	}
	restricted, err := builderAgentConfig(base)
	if err != nil {
		return err
	}
	owner := execution.service
	execution.configuration = restricted
	execution.service.NewProvider = func(cfg config.Config) (ports.Provider, error) {
		if cfg.Provider.BaseURL != base.Provider.BaseURL || cfg.Provider.Model != base.Provider.Model ||
			cfg.Provider.Protocol != base.Provider.Protocol || cfg.Tools != (config.ToolsConfig{VerificationFilesOnly: true}) {
			return nil, workflow.ErrConflict
		}
		return owner.withModelState(execution.stateDir).providerWithSendPolicy(cfg, execution.workspacePath, refuseBuilderRedirect, true)
	}
	return nil
}
