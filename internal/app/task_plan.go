// [INPUT]: 读取任务修订、冻结验收条件与已确认进度。
// [OUTPUT]: 生成只读计划，或显式保存经审阅的工作流定义。
// [POS]: 复用工作流定义验证和存储。不创建绑定、实例或 Run。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 本文件提供离线任务计划及其审阅边界。
// Author: fxbin
package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/fxbin/cairn/internal/capabilities/task"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

// TaskPlan 是供用户审阅的标准化模板。摘要绑定工作区、任务及模板版本。
type TaskPlan struct {
	TaskID                     TaskID             `json:"task_id"`
	TaskRevision               uint64             `json:"task_revision"`
	ExpectedDefinitionRevision uint64             `json:"expected_definition_revision"`
	Acceptance                 []string           `json:"acceptance"`
	Definition                 WorkflowDefinition `json:"definition"`
	Digest                     string             `json:"digest"`
}

// PreviewTaskPlan 依据持久任务生成确定性建议。不会调用模型，不保存或启动执行。
func (service Service) PreviewTaskPlan(ctx context.Context, scope TaskScope, id TaskID, expected uint64) (TaskPlan, error) {
	view, err := service.GetTask(ctx, scope, id)
	if err != nil {
		return TaskPlan{}, err
	}
	return proposeTaskPlan(view, expected)
}

// SaveTaskPlan 校验用户审阅的任务版本和摘要后保存模板，不更新任务或派发工作流。
func (service Service) SaveTaskPlan(ctx context.Context, scope TaskScope, id TaskID, taskRevision, expected uint64, digest string) (WorkflowDefinition, error) {
	if taskRevision == 0 || digest == "" {
		return WorkflowDefinition{}, errors.New("task plan save requires a reviewed task revision and plan digest")
	}
	scope, hash, err := scope.resolve()
	if err != nil {
		return WorkflowDefinition{}, err
	}
	lock, err := acquireWorkspaceLock(scope.StateDir, hash)
	if err != nil {
		return WorkflowDefinition{}, err
	}
	defer lock.Release()
	view, err := service.GetTask(ctx, scope, id)
	if err != nil {
		return WorkflowDefinition{}, err
	}
	if view.Revision != taskRevision {
		return WorkflowDefinition{}, fmt.Errorf("%w: preview the current task plan before saving", ErrTaskConflict)
	}
	plan, err := proposeTaskPlan(view, expected)
	if err != nil {
		return WorkflowDefinition{}, err
	}
	if plan.Digest != digest {
		return WorkflowDefinition{}, fmt.Errorf("%w: plan digest does not match the reviewed plan", ErrTaskConflict)
	}
	d := plan.Definition
	return service.SaveWorkflowDefinition(ctx, WorkflowScope(scope), WorkflowDefinitionDraft{
		ID: d.ID, Name: d.Name, Nodes: d.Nodes, Verification: d.Verification,
	}, expected)
}

// proposeTaskPlan 使用现有线性工作流合同构造可审阅的模板，没有外部副作用。
func proposeTaskPlan(view TaskView, expected uint64) (TaskPlan, error) {
	if view.State != task.Active || view.WorkflowBinding != nil || len(view.Assignments) != 0 {
		return TaskPlan{}, fmt.Errorf("%w: planning requires an active task without a run or workflow binding", ErrTaskTransition)
	}
	if expected >= math.MaxInt64 {
		return TaskPlan{}, errors.New("invalid expected workflow definition revision")
	}
	acceptance, structured, err := view.Definition.Contract()
	if err != nil {
		return TaskPlan{}, err
	}
	title := boundWorkflowOutput(strings.Join(strings.Fields(view.Definition.Goal), " "), taskWorkflowTitleBytes)
	draft := WorkflowDefinitionDraft{
		ID: WorkflowDefinitionID("plan-" + string(view.ID)), Name: title,
		Nodes: []WorkflowNode{{ID: taskWorkerStepID, Kind: workflow.StepKindExecute, Prompt: view.Prompt(), MaxAttempts: 1}},
	}
	if structured {
		draft.Verification = &acceptance
		draft.Nodes = append(draft.Nodes,
			WorkflowNode{ID: taskProgramStepID, Kind: workflow.StepKindVerify, Inputs: []string{taskWorkerStepID}, MaxAttempts: 1},
			WorkflowNode{ID: taskReviewStepID, Kind: workflow.StepKindReview, MaxAttempts: 1})
	}
	// 无结构化检查的旧任务仅提出人工验收，不能声称已绑定程序验证。
	draft.Nodes = append(draft.Nodes, WorkflowNode{ID: "accept", Kind: workflow.StepKindAccept, MaxAttempts: 1})
	definition, err := workflow.NewDefinition(view.WorkspaceHash, draft, expected+1)
	if err != nil {
		return TaskPlan{}, err
	}
	plan := TaskPlan{
		TaskID: view.ID, TaskRevision: view.Revision, ExpectedDefinitionRevision: expected,
		Acceptance: slices.Clone(view.Definition.Acceptance), Definition: definition,
	}
	body, err := json.Marshal(plan)
	if err != nil {
		return TaskPlan{}, err
	}
	plan.Digest = fmt.Sprintf("sha256:%x", sha256.Sum256(body))
	return plan, nil
}
