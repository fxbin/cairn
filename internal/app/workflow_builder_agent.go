// [INPUT]: 精确草案修订、命名 Provider、独立确认和启动标识。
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
	"github.com/fxbin/cairn/internal/ports"
)

const (
	builderAgentDefinitionPrefix = "builder-agent-"
	builderAgentAuthorization    = "user:builder-agent-start"
)

func isBuilderAgentDefinition(id WorkflowDefinitionID) bool {
	return strings.HasPrefix(string(id), builderAgentDefinitionPrefix)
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
	graph := version.Review.Draft.Nodes
	if len(graph) != 2 || graph[0].Kind != "analyse" || len(graph[0].DependsOn) != 0 || graph[1].Kind != "human" ||
		len(graph[1].DependsOn) != 1 || graph[1].DependsOn[0] != graph[0].ID {
		return BuilderAgentReview{}, WorkflowScope{}, "", fmt.Errorf("%w: expected one root analyse node followed by one human node", workflow.ErrConflict)
	}
	review := BuilderAgentReview{Selection: selection, Workspace: scope.Workspace, DraftDigest: version.Review.Digest,
		Destination: source.Destination, Model: source.Model, DataScope: "目标、工作区指引及 Worker 在当前工作区内可见的只读文件内容可能发送到上述模型；不读取其他工作区、不执行命令、不写文件、不自动续跑到人工门之后。",
		Nodes: []WorkflowNode{
			{ID: graph[0].ID, Kind: workflow.StepKindExecute, Prompt: graph[0].Goal, ReadOnly: true, MaxAttempts: 1},
			{ID: graph[1].ID, Kind: workflow.StepKindAccept, Prompt: graph[1].Goal, Inputs: []string{graph[0].ID}, MaxAttempts: 1},
		}}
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

// StartBuilderAgent 先核对精确确认，再用唯一工作流创建事件预占启动，不重试相同标识。
func (service Service) StartBuilderAgent(ctx context.Context, scope WorkflowScope, selection BuilderAgentSelection, confirmed string, sink EventSink) (WorkflowOutcome, error) {
	review, scope, hash, err := service.prepareBuilderAgent(ctx, scope, selection)
	if err != nil {
		return WorkflowOutcome{}, err
	}
	if confirmed == "" || confirmed != review.Digest {
		return WorkflowOutcome{}, workflow.ErrConflict
	}
	runKey := sha256.Sum256([]byte(hash + ":" + selection.LaunchID))
	def, err := checkedWorkflowDraft(hash, WorkflowDefinitionDraft{
		ID:   WorkflowDefinitionID(fmt.Sprintf("%s%x", builderAgentDefinitionPrefix, runKey[:16])),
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
	view, err := appendAuthorizedWorkflowInstance(ctx, scope, hash, def, anchor, id, "")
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
	if snapshot.AuthorizationSource != builderAgentAuthorization || snapshot.TaskID != "" || len(definition.Nodes) != 2 || definition.Nodes[0].Kind != workflow.StepKindExecute ||
		!definition.Nodes[0].ReadOnly || definition.Nodes[0].MaxAttempts != 1 || definition.Nodes[1].Kind != workflow.StepKindAccept {
		return ErrStateCorrupt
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
		return owner.providerWithSendPolicy(cfg, execution.workspacePath, refuseBuilderRedirect, true)
	}
	return nil
}
