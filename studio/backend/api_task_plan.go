// [INPUT]: Studio 当前工作区和用户观察到的任务 ID / 修订与可选精确预算选择。
// [OUTPUT]: App 确定性预览、精确十进制预算回执及显式保存后的草案修订。
// [POS]: 不经过 Run 控制器。只有显式保存入口写草案，不启动执行。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package desktop

import (
	"context"
	"strconv"

	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

// TaskPlanPreviewRequest 固定本次审阅所依据的任务修订。
type TaskPlanPreviewRequest struct {
	TaskGetRequest
	TaskRevision uint64 `json:"task_revision"`
}

// TaskPlanBudgetSelectionRequest 用十进制字符串保留精确 uint64，不经客户端浮点数。
type TaskPlanBudgetSelectionRequest struct {
	Mode                       string `json:"mode"`
	ExpectedDefinitionRevision uint64 `json:"expected_definition_revision"`
	PriorLimit                 string `json:"prior_limit"`
	ProposedLimit              string `json:"proposed_limit"`
}

// TaskPlanRevisionPreviewRequest 不将预算选择混入其他只读或准备接口的共享基础请求。
type TaskPlanRevisionPreviewRequest struct {
	TaskPlanPreviewRequest
	BudgetSelection *TaskPlanBudgetSelectionRequest `json:"budget_selection,omitempty"`
}

// TaskPlanBudgetReviewView 明确旧限额、拟议限额及是否允许在本界面变更。
type TaskPlanBudgetReviewView struct {
	Editable      bool                   `json:"editable"`
	Mode          app.TaskPlanBudgetMode `json:"mode"`
	PriorLimit    string                 `json:"prior_limit"`
	ProposedLimit string                 `json:"proposed_limit"`
}

// TaskPlanRevisionReviewView 保留原计划字段与摘要，额外传输不参与摘要的精确预算信息。
type TaskPlanRevisionReviewView struct {
	app.TaskPlan
	BudgetReview TaskPlanBudgetReviewView `json:"budget_review"`
}

// parseTaskPlanBudgetSelection 仅接受确切十进制值，语义由 App 在本次基线上核对。
func parseTaskPlanBudgetSelection(request *TaskPlanBudgetSelectionRequest) (*app.TaskPlanBudgetSelection, error) {
	if request == nil {
		return nil, nil
	}
	prior, err := strconv.ParseUint(request.PriorLimit, 10, 64)
	proposed, proposedErr := strconv.ParseUint(request.ProposedLimit, 10, 64)
	if err != nil || proposedErr != nil || strconv.FormatUint(prior, 10) != request.PriorLimit ||
		strconv.FormatUint(proposed, 10) != request.ProposedLimit {
		return nil, errInvalid("exact decimal request limits are required")
	}
	return &app.TaskPlanBudgetSelection{Mode: app.TaskPlanBudgetMode(request.Mode),
		ExpectedDefinitionRevision: request.ExpectedDefinitionRevision, PriorMaxModelRequests: prior, ProposedMaxModelRequests: proposed}, nil
}

// PreviewTaskPlan 生成确定性任务计划，不根据界面请求写状态。
func (api *API) PreviewTaskPlan(ctx context.Context, request TaskPlanRevisionPreviewRequest) (TaskPlanRevisionReviewView, error) {
	if !workflow.DefinitionID(request.TaskID).Valid() || request.TaskRevision == 0 {
		return TaskPlanRevisionReviewView{}, errInvalid("valid task_id and task_revision are required")
	}
	selection, err := parseTaskPlanBudgetSelection(request.BudgetSelection)
	if err != nil {
		return TaskPlanRevisionReviewView{}, err
	}
	scope, _, err := desktopWorkflowScope(request.Workspace, request.StateDir)
	if err != nil {
		return TaskPlanRevisionReviewView{}, err
	}
	result, err := api.service.PreviewTaskPlanRevisionReview(ctx, app.TaskScope(scope), app.TaskID(request.TaskID), request.TaskRevision, selection)
	if err != nil {
		return TaskPlanRevisionReviewView{}, err
	}
	return TaskPlanRevisionReviewView{TaskPlan: result.Plan, BudgetReview: TaskPlanBudgetReviewView{
		Editable: result.Budget.Editable, Mode: result.Budget.Mode,
		PriorLimit: strconv.FormatUint(result.Budget.PriorMaxModelRequests, 10), ProposedLimit: strconv.FormatUint(result.Budget.ProposedMaxModelRequests, 10),
	}}, nil
}

// PreviewTaskPlan 将只读计划预览接入原生和 HTTP 桥。
func (service *Service) PreviewTaskPlan(ctx context.Context, request TaskPlanRevisionPreviewRequest) (TaskPlanRevisionReviewView, error) {
	return service.api.PreviewTaskPlan(ctx, request)
}

// ReviewedTaskPlanSaveRequest 固定用户审阅的任务版本、模板基线和计划摘要。
type ReviewedTaskPlanSaveRequest struct {
	TaskPlanPreviewRequest
	ExpectedDefinitionRevision uint64                          `json:"expected_definition_revision"`
	Digest                     string                          `json:"digest"`
	BudgetSelection            *TaskPlanBudgetSelectionRequest `json:"budget_selection,omitempty"`
}

// ReviewedTaskPlanSaveReceipt 只返回成功保存的 Task 标识和新草案修订。
type ReviewedTaskPlanSaveReceipt struct {
	TaskID             app.TaskID `json:"task_id"`
	DefinitionRevision uint64     `json:"definition_revision"`
}

// SaveReviewedTaskPlan 只委托 App 在锁下校验并保存准确的草案，不绑定或启动。
func (api *API) SaveReviewedTaskPlan(ctx context.Context, request ReviewedTaskPlanSaveRequest) (ReviewedTaskPlanSaveReceipt, error) {
	if !workflow.DefinitionID(request.TaskID).Valid() || request.TaskRevision == 0 || request.Digest == "" {
		return ReviewedTaskPlanSaveReceipt{}, errInvalid("valid task_id, task_revision and plan digest are required")
	}
	scope, _, err := desktopWorkflowScope(request.Workspace, request.StateDir)
	if err != nil {
		return ReviewedTaskPlanSaveReceipt{}, err
	}
	id := app.TaskID(request.TaskID)
	selection, err := parseTaskPlanBudgetSelection(request.BudgetSelection)
	if err != nil {
		return ReviewedTaskPlanSaveReceipt{}, err
	}
	definition, err := api.service.SaveTaskPlanReview(ctx, app.TaskScope(scope), id, request.TaskRevision, request.ExpectedDefinitionRevision, request.Digest, selection)
	if err != nil {
		return ReviewedTaskPlanSaveReceipt{}, err
	}
	return ReviewedTaskPlanSaveReceipt{TaskID: id, DefinitionRevision: definition.Revision}, nil
}

// SaveReviewedTaskPlan 将显式保存操作接到 Studio 原生和 HTTP 桥。
func (service *Service) SaveReviewedTaskPlan(ctx context.Context, request ReviewedTaskPlanSaveRequest) (ReviewedTaskPlanSaveReceipt, error) {
	return service.api.SaveReviewedTaskPlan(ctx, request)
}

// SavedTaskPlanReviewRequest 明确选择已观察的任务版本和已保存的模板版本。
type SavedTaskPlanReviewRequest struct {
	TaskPlanPreviewRequest
	DefinitionRevision uint64 `json:"definition_revision"`
}

// SavedTaskPlanReviewView 保持原回执字段并传输冻结限额的精确十进制值。
type SavedTaskPlanReviewView struct {
	app.SavedTaskPlanReview
	FrozenLimit string `json:"frozen_limit"`
}

// ReadSavedTaskPlanReview 只检查已保存计划和执行前置条件，不启动运行。
func (api *API) ReadSavedTaskPlanReview(ctx context.Context, request SavedTaskPlanReviewRequest) (SavedTaskPlanReviewView, error) {
	if !workflow.DefinitionID(request.TaskID).Valid() || request.TaskRevision == 0 || request.DefinitionRevision == 0 {
		return SavedTaskPlanReviewView{}, errInvalid("valid task_id, task_revision and definition_revision are required")
	}
	scope, _, err := desktopWorkflowScope(request.Workspace, request.StateDir)
	if err != nil {
		return SavedTaskPlanReviewView{}, err
	}
	result, err := api.service.ReadSavedTaskPlanReview(ctx, app.TaskScope(scope), app.TaskID(request.TaskID), request.TaskRevision, request.DefinitionRevision)
	if err != nil {
		return SavedTaskPlanReviewView{}, err
	}
	return SavedTaskPlanReviewView{SavedTaskPlanReview: result, FrozenLimit: strconv.FormatUint(result.Plan.Definition.MaxModelRequests, 10)}, nil
}

// ReadSavedTaskPlanReview 连接原生和 HTTP 的只读入口。
func (service *Service) ReadSavedTaskPlanReview(ctx context.Context, request SavedTaskPlanReviewRequest) (SavedTaskPlanReviewView, error) {
	return service.api.ReadSavedTaskPlanReview(ctx, request)
}

// ReviewedTaskPlanPrepareRequest 固定已复核的计划摘要、修订和运行配置。
type ReviewedTaskPlanPrepareRequest struct {
	SavedTaskPlanReviewRequest
	Digest            string `json:"digest"`
	ConfigFingerprint string `json:"config_fingerprint"`
}

// ReviewedTaskPlanPrepareReceipt 只说明持久绑定已记录，不代表实例或 Run 已启动。
type ReviewedTaskPlanPrepareReceipt struct {
	TaskID             app.TaskID `json:"task_id"`
	DefinitionRevision uint64     `json:"definition_revision"`
	WorkflowID         string     `json:"workflow_id"`
}

// PrepareReviewedTaskPlan 仅提交明确核对过的绑定意图，不调用执行控制器。
func (api *API) PrepareReviewedTaskPlan(ctx context.Context, request ReviewedTaskPlanPrepareRequest) (ReviewedTaskPlanPrepareReceipt, error) {
	if !workflow.DefinitionID(request.TaskID).Valid() || request.TaskRevision == 0 || request.DefinitionRevision == 0 || request.Digest == "" || request.ConfigFingerprint == "" {
		return ReviewedTaskPlanPrepareReceipt{}, errInvalid("valid task_id, revisions, plan digest and configuration fingerprint are required")
	}
	scope, _, err := desktopWorkflowScope(request.Workspace, request.StateDir)
	if err != nil {
		return ReviewedTaskPlanPrepareReceipt{}, err
	}
	id := app.TaskID(request.TaskID)
	anchor := app.TaskPlanReviewAnchor{TaskRevision: request.TaskRevision, DefinitionRevision: request.DefinitionRevision, Digest: request.Digest}
	view, err := api.service.PrepareReviewedTaskWorkflow(ctx, app.TaskScope(scope), id, anchor, request.ConfigFingerprint)
	if err != nil {
		return ReviewedTaskPlanPrepareReceipt{}, err
	}
	binding := view.WorkflowBinding
	if binding == nil || binding.Attached || view.Workflow != nil || len(view.Assignments) != 0 {
		return ReviewedTaskPlanPrepareReceipt{}, app.ErrTaskConflict
	}
	return ReviewedTaskPlanPrepareReceipt{TaskID: id, DefinitionRevision: binding.DefinitionRevision, WorkflowID: binding.WorkflowID}, nil
}

// PrepareReviewedTaskPlan 在原生和 HTTP 桥中暴露显式准备入口。
func (service *Service) PrepareReviewedTaskPlan(ctx context.Context, request ReviewedTaskPlanPrepareRequest) (ReviewedTaskPlanPrepareReceipt, error) {
	return service.api.PrepareReviewedTaskPlan(ctx, request)
}
