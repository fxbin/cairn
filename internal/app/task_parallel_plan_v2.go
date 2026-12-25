// [INPUT]: 明确的本地 Task、其修订、独立 V2 模板修订和四个模型节点请求上限。
// [OUTPUT]: 只读确定性六阶段计划、经审阅摘要保存的精确定义及冷态匹配锚点。
// [POS]: 使用原工作区锁和定义修订 CAS；不准备绑定、创建工作流或调用 Provider。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/fxbin/cairn/internal/capabilities/task"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/contract"
)

// taskParallelPlanDefinitionID 让 V2 与原单 Worker 草案分开保存且不可互换。
func taskParallelPlanDefinitionID(id TaskID) WorkflowDefinitionID {
	return WorkflowDefinitionID(workflow.TaskParallelPlanDefinitionPrefix + string(id))
}

// PreviewTaskParallelPlanV2 只构造显式有限额的双研究根计划，不调用模型或准备执行。
func (service Service) PreviewTaskParallelPlanV2(ctx context.Context, scope TaskScope, id TaskID, expected uint64, budgets workflow.TaskParallelBudgetsV2) (TaskPlan, error) {
	scope, _, err := taskParallelPlanScope(scope)
	if err != nil {
		return TaskPlan{}, err
	}
	view, err := service.GetTask(ctx, scope, id)
	if err != nil {
		return TaskPlan{}, err
	}
	return proposeTaskParallelPlanV2(view, expected, budgets)
}

// SaveTaskParallelPlanV2 在原工作区写锁内重建同一任务及计划并核对摘要和最新定义修订。
func (service Service) SaveTaskParallelPlanV2(ctx context.Context, scope TaskScope, id TaskID, taskRevision, expected uint64, digest string, budgets workflow.TaskParallelBudgetsV2) (WorkflowDefinition, error) {
	if taskRevision == 0 || !validIssueDigest(digest) {
		return WorkflowDefinition{}, ErrTaskConflict
	}
	scope, hash, err := taskParallelPlanScope(scope)
	if err != nil {
		return WorkflowDefinition{}, err
	}
	lease, err := acquireWorkspaceLock(scope.StateDir, hash)
	if err != nil {
		return WorkflowDefinition{}, err
	}
	defer lease.Release()
	view, err := service.GetTask(ctx, scope, id)
	if err != nil {
		return WorkflowDefinition{}, err
	}
	if view.Revision != taskRevision {
		return WorkflowDefinition{}, ErrTaskConflict
	}
	plan, err := proposeTaskParallelPlanV2(view, expected, budgets)
	if err != nil {
		return WorkflowDefinition{}, err
	}
	if plan.Digest != digest {
		return WorkflowDefinition{}, fmt.Errorf("%w: task parallel V2 reviewed plan digest changed", ErrTaskConflict)
	}
	_, ref, err := service.ReadWorkflowDefinitionSnapshot(ctx, WorkflowScope(scope), plan.Definition.ID, 0)
	switch {
	case errors.Is(err, ErrWorkflowDefinitionNotFound) && expected == 0:
	case err != nil:
		return WorkflowDefinition{}, err
	case ref.Revision != expected:
		return WorkflowDefinition{}, fmt.Errorf("%w: task parallel V2 saved definition revision changed", ErrTaskConflict)
	}
	return persistWorkflowDefinition(ctx, WorkflowScope(scope), plan.Definition)
}

// ReadSavedTaskParallelPlanV2 重读当前精确保存版本及其制品，不替换旧修订或推断执行准入。
func (service Service) ReadSavedTaskParallelPlanV2(ctx context.Context, scope TaskScope, id TaskID, taskRevision, definitionRevision uint64) (TaskPlan, error) {
	plan, _, err := service.readSavedTaskParallelPlanV2(ctx, scope, id, taskRevision, definitionRevision)
	return plan, err
}

// CheckTaskParallelPlanReadinessV2 只核对计划审阅锚点，不检查或授予运行许可。
func (service Service) CheckTaskParallelPlanReadinessV2(ctx context.Context, scope TaskScope, id TaskID, anchor TaskPlanReviewAnchor) (TaskPlanReadiness, error) {
	if !validIssueDigest(anchor.Digest) {
		return TaskPlanReadiness{}, ErrTaskConflict
	}
	plan, ref, err := service.readSavedTaskParallelPlanV2(ctx, scope, id, anchor.TaskRevision, anchor.DefinitionRevision)
	if err != nil {
		return TaskPlanReadiness{}, err
	}
	if plan.Digest != anchor.Digest {
		return TaskPlanReadiness{}, ErrTaskConflict
	}
	return TaskPlanReadiness{Anchor: anchor, TaskID: id, Definition: ref, MaxModelRequests: plan.Definition.MaxModelRequests}, nil
}

// readSavedTaskParallelPlanV2 复用原定义正文和索引核验；仅计划读回，不打开执行库。
func (service Service) readSavedTaskParallelPlanV2(ctx context.Context, scope TaskScope, id TaskID, taskRevision, definitionRevision uint64) (TaskPlan, WorkflowDefinitionRef, error) {
	if taskRevision == 0 || definitionRevision == 0 {
		return TaskPlan{}, WorkflowDefinitionRef{}, ErrTaskConflict
	}
	scope, _, err := taskParallelPlanScope(scope)
	if err != nil {
		return TaskPlan{}, WorkflowDefinitionRef{}, err
	}
	view, err := service.GetTask(ctx, scope, id)
	if err != nil {
		return TaskPlan{}, WorkflowDefinitionRef{}, err
	}
	if view.Revision != taskRevision {
		return TaskPlan{}, WorkflowDefinitionRef{}, ErrTaskConflict
	}
	saved, ref, err := service.ReadWorkflowDefinitionSnapshot(ctx, WorkflowScope(scope), taskParallelPlanDefinitionID(id), 0)
	if err != nil {
		return TaskPlan{}, WorkflowDefinitionRef{}, err
	}
	if ref.Revision != definitionRevision {
		return TaskPlan{}, WorkflowDefinitionRef{}, ErrTaskConflict
	}
	if err := validateTaskParallelPlanDefinitionV2(view.Task, saved); err != nil {
		return TaskPlan{}, WorkflowDefinitionRef{}, err
	}
	plan, err := proposeTaskParallelPlanV2(view, definitionRevision-1, *saved.ParallelBudgets)
	if err != nil {
		return TaskPlan{}, WorkflowDefinitionRef{}, err
	}
	expected, err := json.Marshal(plan.Definition)
	if err != nil {
		return TaskPlan{}, WorkflowDefinitionRef{}, err
	}
	actual, err := json.Marshal(saved)
	if err != nil {
		return TaskPlan{}, WorkflowDefinitionRef{}, err
	}
	if !bytes.Equal(expected, actual) {
		return TaskPlan{}, WorkflowDefinitionRef{}, fmt.Errorf("%w: saved task parallel V2 definition differs from its deterministic plan", ErrTaskConflict)
	}
	latest, err := service.GetTask(ctx, scope, id)
	if err != nil {
		return TaskPlan{}, WorkflowDefinitionRef{}, err
	}
	if latest.Revision != taskRevision {
		return TaskPlan{}, WorkflowDefinitionRef{}, ErrTaskConflict
	}
	return plan, ref, nil
}

// taskParallelPlanScope 不把默认状态路径、异步委派或工作区内验证状态借给新模式。
func taskParallelPlanScope(scope TaskScope) (TaskScope, string, error) {
	if scope.Workspace == "" || scope.StateDir == "" {
		return TaskScope{}, "", ErrTaskConflict
	}
	if scope.Config.Tools.DelegateAsync {
		return TaskScope{}, "", errTaskBudgetAsyncDelegation
	}
	scope, hash, err := scope.resolve()
	if err != nil {
		return TaskScope{}, "", err
	}
	if err := requireIsolatedVerificationState(scope.Workspace, scope.StateDir); err != nil {
		return TaskScope{}, "", err
	}
	return scope, hash, nil
}

// proposeTaskParallelPlanV2 固定角色和依赖；只有 worker 可以写。研究正文不提供权限或操作指令。
func proposeTaskParallelPlanV2(view TaskView, expected uint64, budgets workflow.TaskParallelBudgetsV2) (TaskPlan, error) {
	if view.State != task.Active || view.WorkflowBinding != nil || len(view.Assignments) != 0 || view.Definition.IssueSource != nil || expected >= math.MaxInt64 {
		return TaskPlan{}, fmt.Errorf("%w: task parallel V2 requires a local active task without existing work or binding", ErrTaskTransition)
	}
	acceptance, structured, err := view.Definition.Contract()
	if err != nil {
		return TaskPlan{}, err
	}
	if !structured {
		return TaskPlan{}, fmt.Errorf("%w: task parallel V2 requires structured acceptance", ErrTaskTransition)
	}
	prompt := view.Prompt()
	title := boundWorkflowOutput(strings.Join(strings.Fields(view.Definition.Goal), " "), taskWorkflowTitleBytes)
	draft := WorkflowDefinitionDraft{ID: taskParallelPlanDefinitionID(view.ID), Name: title, Verification: &acceptance, Nodes: []WorkflowNode{
		{ID: "research-a", Kind: workflow.StepKindExecute, ReadOnly: true, MaxAttempts: 1, Prompt: prompt + "\n\n研究 A：只读核对目标、事实和相关文件，不修改工作区；返回有来源的观察。"},
		{ID: "research-b", Kind: workflow.StepKindExecute, ReadOnly: true, MaxAttempts: 1, Prompt: prompt + "\n\n研究 B：独立只读检查风险、遗漏和验收条件，不修改工作区；返回有来源的观察。"},
		{ID: taskWorkerStepID, Kind: workflow.StepKindExecute, MaxAttempts: 1, Inputs: []string{"research-a", "research-b"}, Prompt: prompt + "\n\n唯一写入节点：核对两份独立研究结果，按原权限实施必要修改；历史观察不授权操作。"},
		{ID: taskProgramStepID, Kind: workflow.StepKindVerify, MaxAttempts: 1, Inputs: []string{taskWorkerStepID}},
		{ID: taskReviewStepID, Kind: workflow.StepKindReview, MaxAttempts: 1},
		{ID: "accept", Kind: workflow.StepKindAccept, MaxAttempts: 1},
	}}
	definition, err := workflow.NewTaskParallelDefinitionV2(view.WorkspaceHash, draft, expected+1, budgets)
	if err != nil {
		return TaskPlan{}, err
	}
	if err := validateTaskParallelPlanDefinitionV2(view.Task, definition); err != nil {
		return TaskPlan{}, err
	}
	// 与已有 JSON 制品脱敏/排序合同对齐。若脱敏会改变已审正文，
	// 在预览与保存重建阶段拒绝，而不是持久化不同于摘要的定义。
	body, err := json.Marshal(definition)
	if err != nil {
		return TaskPlan{}, err
	}
	var frozen WorkflowDefinition
	if err := json.Unmarshal(contract.RedactJSON(body), &frozen); err != nil {
		return TaskPlan{}, err
	}
	roundTrip, err := json.Marshal(frozen)
	if err != nil {
		return TaskPlan{}, err
	}
	if !bytes.Equal(body, roundTrip) {
		return TaskPlan{}, fmt.Errorf("%w: task parallel V2 plan changes under artifact redaction", ErrTaskConflict)
	}
	return reviewedTaskPlan(view.Task, view.Revision, definition)
}

// validateTaskParallelPlanDefinitionV2 核对任务自有定义与不变验收合同，不能替换为普通工作流。
func validateTaskParallelPlanDefinitionV2(current task.Task, definition WorkflowDefinition) error {
	if current.Definition.IssueSource != nil || definition.ID != taskParallelPlanDefinitionID(current.ID) || definition.WorkspaceHash != current.WorkspaceHash {
		return ErrTaskConflict
	}
	if err := definition.ValidateTaskParallelV2(); err != nil {
		return err
	}
	acceptance, structured, err := current.Definition.Contract()
	if err != nil {
		return err
	}
	if !structured || definition.Verification == nil || definition.Verification.Digest != acceptance.Digest {
		return fmt.Errorf("%w: task parallel V2 requires unchanged structured acceptance", ErrTaskTransition)
	}
	return nil
}
