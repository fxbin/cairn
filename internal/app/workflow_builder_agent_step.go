// [INPUT]: 手动 Agent 实例、已持久化的上游回执及显式确认。
// [OUTPUT]: 只读续跑审阅，或最多一个全新 Worker 的执行结果。
// [POS]: 不经过续跑循环，不接续已派发尝试或周期实例。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

// BuilderAgentStepReview 绑定下一未派发只读 Worker 的目标、输入与当前实例位置，不展示产物正文。
type BuilderAgentStepReview struct {
	WorkflowID   workflow.ID           `json:"workflow_id"`
	Sequence     uint64                `json:"sequence"`
	Workspace    string                `json:"workspace"`
	StepID       string                `json:"step_id"`
	Goal         string                `json:"goal"`
	Destination  string                `json:"destination"`
	Model        string                `json:"model"`
	DataScope    string                `json:"data_scope"`
	Dependencies []workflow.Dependency `json:"dependencies,omitempty"`
	Digest       string                `json:"digest"`
}

// PreviewBuilderAgentStep 只读核验当前配置、冻结实例及前序回执，不装配模型。
func (service Service) PreviewBuilderAgentStep(ctx context.Context, scope WorkflowScope, id workflow.ID) (BuilderAgentStepReview, error) {
	scope, hash, err := scope.resolve()
	if err != nil {
		return BuilderAgentStepReview{}, err
	}
	if err := validateHookConfiguration(scope.Config); err != nil {
		return BuilderAgentStepReview{}, err
	}
	store, err := openWorkflowStoreReadOnly(scope.StateDir, hash)
	if err != nil {
		return BuilderAgentStepReview{}, err
	}
	defer store.Close()
	execution := workflowExecution{service: service, store: store, configuration: scope.Config,
		workspacePath: scope.Workspace, workspaceHash: hash, stateDir: scope.StateDir}
	snapshot, err := execution.reload(ctx, id)
	if err != nil {
		return BuilderAgentStepReview{}, err
	}
	if snapshot.AuthorizationSource != builderAgentManualAuthorization {
		return BuilderAgentStepReview{}, workflow.ErrConflict
	}
	if err := execution.prepareVersionedWorkflow(ctx, snapshot); err != nil {
		return BuilderAgentStepReview{}, err
	}
	return execution.builderAgentStepReview(snapshot, scope.Config.Provider.BaseURL, scope.Config.Provider.Model)
}

// RunBuilderAgentStep 在同一实例锁内重新审阅并仅派发一个新步骤，不为后续步骤预授权。
func (service Service) RunBuilderAgentStep(ctx context.Context, scope WorkflowScope, id workflow.ID, confirmed string) (WorkflowOutcome, error) {
	if confirmed == "" {
		return WorkflowOutcome{}, workflow.ErrConflict
	}
	execution, snapshot, release, err := service.openWorkflowMutation(ctx, scope, id, nil)
	if err != nil {
		return WorkflowOutcome{}, err
	}
	defer release()
	review, err := execution.builderAgentStepReview(snapshot, scope.Config.Provider.BaseURL, scope.Config.Provider.Model)
	if err != nil {
		return WorkflowOutcome{}, err
	}
	if review.Digest != confirmed {
		return WorkflowOutcome{}, workflow.ErrConflict
	}
	node := execution.definition.Nodes[snapshot.ResumeIndex]
	configuration, err := workflowConfiguredNode(execution.configuration, execution.definition, node)
	if err != nil {
		return WorkflowOutcome{}, err
	}
	if err := ctx.Err(); err != nil {
		return WorkflowOutcome{}, err
	}
	err = execution.startVersionedStepRun(ctx, snapshot, node, configuration, nil)
	return execution.versionedWorkflowOutcome(ctx, id, "single Agent step only; no downstream step dispatched", err)
}

// builderAgentStepReview 须在 prepareVersionedWorkflow 已核验冻结定义及历史之后调用。
func (execution workflowExecution) builderAgentStepReview(snapshot *workflow.Snapshot, destination, model string) (BuilderAgentStepReview, error) {
	index := snapshot.ResumeIndex
	if snapshot.AuthorizationSource != builderAgentManualAuthorization || snapshot.Paused || snapshot.Finished ||
		snapshot.LastSeq == 0 || index <= 0 || index >= len(snapshot.Steps) || len(snapshot.RequiresReconcile) != 0 ||
		execution.definition == nil || !isBuilderAgentDefinition(execution.definition.ID) ||
		index >= len(execution.definition.Nodes) || destination == "" || model == "" {
		return BuilderAgentStepReview{}, workflow.ErrConflict
	}
	node := execution.definition.Nodes[index]
	if node.Kind != workflow.StepKindExecute || snapshot.Steps[index].State != workflow.StepPending ||
		len(snapshot.Attempts[node.ID]) != 0 || snapshot.StepRuns[node.ID] != "" {
		return BuilderAgentStepReview{}, workflow.ErrConflict
	}
	for _, step := range snapshot.Steps[:index] {
		prior := snapshot.Attempts[step.ID]
		if step.State != workflow.StepSucceeded || len(prior) != 1 || prior[0].Number != 1 ||
			prior[0].State != workflow.StepSucceeded || prior[0].RunID == "" || prior[0].Terminal == nil ||
			prior[0].Output.Ref == "" {
			return BuilderAgentStepReview{}, workflow.ErrConflict
		}
	}

	dependencies, err := snapshot.Dependencies(index)
	if err != nil {
		return BuilderAgentStepReview{}, err
	}
	outputs, err := execution.readWorkflowDependencies(dependencies)
	if err != nil {
		return BuilderAgentStepReview{}, err
	}
	for i, dep := range dependencies {
		if outputs[i].RunID != snapshot.Attempts[dep.StepID][0].RunID || strings.TrimSpace(outputs[i].Response) == "" {
			return BuilderAgentStepReview{}, fmt.Errorf("%w: unusable declared Agent step output %q", ErrStateCorrupt, dep.StepID)
		}
	}
	review := BuilderAgentStepReview{
		WorkflowID: snapshot.WorkflowID, Sequence: snapshot.LastSeq, Workspace: execution.workspacePath,
		StepID: node.ID, Goal: node.Prompt, Destination: destination, Model: model, Dependencies: dependencies,
		DataScope: "仅此节点的目标、声明前序产物的有界摘录及当前工作区可见的只读文件可能发送到所列模型；不执行命令、不写文件、不自动派发下游。",
	}
	body, err := json.Marshal(struct {
		Domain, WorkspaceHash, StateDir, Config, Plan string
		Definition                                    *WorkflowDefinitionRef
		Review                                        BuilderAgentStepReview
	}{"builder-agent-step-v1", execution.workspaceHash, execution.stateDir, snapshot.ConfigFingerprint,
		snapshot.PlanSHA256, snapshot.Definition, review})
	if err != nil {
		return BuilderAgentStepReview{}, err
	}
	review.Digest = fmt.Sprintf("sha256:%x", sha256.Sum256(body))
	return review, nil
}
