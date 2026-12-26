// [INPUT]: 已复核保存定义、所属任务、可选 Issue 来源和冻结验收合同。
// [OUTPUT]: 确认初始执行入口可接收的四阶段计划形状。
// [POS]: 只验证，区分单次任务限额和独立调度授权，不启动 Provider 或扩大步骤权限。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 显式任务计划的执行准入形状。
// Author: fxbin
package app

import (
	"context"
	"fmt"

	"github.com/fxbin/cairn/internal/capabilities/task"
	tasksqlite "github.com/fxbin/cairn/internal/capabilities/task/sqlite"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

// errTaskBudgetAsyncDelegation 只标识已核验限额与本次异步委派配置冲突。
var errTaskBudgetAsyncDelegation = fmt.Errorf("%w: task model request limit does not support asynchronous delegation", ErrTaskTransition)

// validateReviewedTaskExecutionDefinition 拒绝缺少结构化验收、人工终审或包含隐式重试的模板。
// 不接受通用定义或其它任务的快照；调用者还须核对明确审阅锚点。
func validateReviewedTaskExecutionDefinition(current task.Task, definition WorkflowDefinition) error {
	if definition.ProjectedBaseline != nil {
		return fmt.Errorf("%w: projected task plan execution is not enabled", ErrTaskTransition)
	}
	if definition.ID != taskPlanDefinitionID(current.ID) || definition.WorkspaceHash != current.WorkspaceHash {
		return fmt.Errorf("%w: reviewed workflow must belong to the selected task and workspace", ErrTaskConflict)
	}
	if err := definition.Validate(); err != nil {
		return err
	}
	if err := validateTaskPlanIssueSource(current, definition); err != nil {
		return err
	}
	acceptance, structured, err := current.Definition.Contract()
	if err != nil {
		return err
	}
	if !structured || definition.Verification == nil || definition.Verification.Digest != acceptance.Digest {
		return fmt.Errorf("%w: reviewed execution requires the task's unchanged structured acceptance", ErrTaskTransition)
	}
	ids := [...]string{taskWorkerStepID, taskProgramStepID, taskReviewStepID, "accept"}
	kinds := [...]string{workflow.StepKindExecute, workflow.StepKindVerify, workflow.StepKindReview, workflow.StepKindAccept}
	if len(definition.Nodes) != len(ids) {
		return fmt.Errorf("%w: reviewed execution requires worker, program validation, independent review and human acceptance", ErrTaskTransition)
	}
	for index, node := range definition.Nodes {
		if node.ID != ids[index] || node.Kind != kinds[index] || node.MaxAttempts != 1 || node.RetryFrom != "" {
			return fmt.Errorf("%w: reviewed execution may not replace the agreed stages or add automatic retries", ErrTaskTransition)
		}
	}
	return nil
}

// ReviewedTaskExecutionAdmission 是一次只读运行条件检查，而不是执行授权。
type ReviewedTaskExecutionAdmission struct {
	TaskPlanReadiness
	ConfigFingerprint string `json:"config_fingerprint"`
}

// CheckReviewedTaskExecution 保留通用审阅与调度边界，不把一次性任务限额作为调度配方。
func (service Service) CheckReviewedTaskExecution(ctx context.Context, scope TaskScope, id TaskID, anchor TaskPlanReviewAnchor) (ReviewedTaskExecutionAdmission, error) {
	admission, err := service.CheckSingleTaskPlanAdmission(ctx, scope, id, anchor)
	if err == nil && admission.MaxModelRequests != 0 {
		return ReviewedTaskExecutionAdmission{}, fmt.Errorf("%w: a request-limited task plan requires single-task execution", ErrTaskTransition)
	}
	return admission, err
}

// CheckSingleTaskPlanAdmission 只读核查一次性前台计划，不授予启动权限或重试。
func (service Service) CheckSingleTaskPlanAdmission(ctx context.Context, scope TaskScope, id TaskID, anchor TaskPlanReviewAnchor) (ReviewedTaskExecutionAdmission, error) {
	scope, hash, err := scope.resolve()
	if err != nil {
		return ReviewedTaskExecutionAdmission{}, err
	}
	ready, err := service.CheckTaskPlanReadiness(ctx, scope, id, anchor)
	if err != nil {
		return ReviewedTaskExecutionAdmission{}, err
	}
	view, err := service.GetTask(ctx, scope, id)
	if err != nil {
		return ReviewedTaskExecutionAdmission{}, err
	}
	if view.Revision != anchor.TaskRevision || view.WorkflowBinding != nil || len(view.Assignments) != 0 {
		return ReviewedTaskExecutionAdmission{}, fmt.Errorf("%w: task changed during reviewed execution admission", ErrTaskConflict)
	}
	exact, err := readWorkflowDefinitionArtifact(scope.StateDir, hash, ready.Definition)
	if err != nil {
		return ReviewedTaskExecutionAdmission{}, err
	}
	if err := validateReviewedTaskExecutionDefinition(view.Task, exact); err != nil {
		return ReviewedTaskExecutionAdmission{}, err
	}
	if exact.MaxModelRequests != 0 && scope.Config.Tools.DelegateAsync {
		return ReviewedTaskExecutionAdmission{}, errTaskBudgetAsyncDelegation
	}
	if err := validateHookConfiguration(scope.Config); err != nil {
		return ReviewedTaskExecutionAdmission{}, err
	}
	if err := requireIsolatedVerificationState(scope.Workspace, scope.StateDir); err != nil {
		return ReviewedTaskExecutionAdmission{}, err
	}
	if err := validateWorkflowRuntime(exact, scope.Config); err != nil {
		return ReviewedTaskExecutionAdmission{}, err
	}
	return ReviewedTaskExecutionAdmission{TaskPlanReadiness: ready, ConfigFingerprint: scope.Config.Fingerprint()}, nil
}

// PrepareReviewedTaskWorkflow 持久化用户明确确认的绑定意图，不创建实例或启动模型。
func (service Service) PrepareReviewedTaskWorkflow(ctx context.Context, scope TaskScope, id TaskID, anchor TaskPlanReviewAnchor, configFingerprint string) (TaskView, error) {
	if err := rejectResidentMiniMaxReservedMutationV1(scope.StateDir); err != nil {
		return TaskView{}, err
	}
	scope, hash, err := scope.resolve()
	if err != nil {
		return TaskView{}, err
	}
	if configFingerprint == "" || configFingerprint != scope.Config.Fingerprint() {
		return TaskView{}, ErrConfigDrift
	}
	lease, err := acquireWorkspaceLock(scope.StateDir, hash)
	if err != nil {
		return TaskView{}, err
	}
	defer lease.Release()
	return service.prepareReviewedTaskWorkflowLocked(ctx, scope, hash, id, anchor, configFingerprint)
}

// prepareReviewedTaskWorkflowLocked 在调用方持有同一工作区锁并确认配置后复用既有准备绑定。
// 它不创建实例或执行计划；普通任务与目标下一项共用同一准入、版本和落库路径。
func (service Service) prepareReviewedTaskWorkflowLocked(ctx context.Context, scope TaskScope, hash string, id TaskID, anchor TaskPlanReviewAnchor, configFingerprint string) (TaskView, error) {
	if err := rejectResidentMiniMaxReservedMutationV1(scope.StateDir); err != nil {
		return TaskView{}, err
	}
	store, err := tasksqlite.Open(ctx, scope.databasePath(hash), false)
	if err != nil {
		return TaskView{}, err
	}
	defer store.Close()
	view, err := readTaskView(ctx, store, scope.StateDir, hash, id)
	if err != nil {
		return TaskView{}, err
	}
	if prior := view.WorkflowBinding; prior != nil {
		if prior.RecurringSeriesID != "" || prior.DefinitionID != string(taskPlanDefinitionID(id)) || prior.AuthorizedRevision != anchor.TaskRevision ||
			prior.DefinitionRevision != anchor.DefinitionRevision || prior.ReviewedPlanDigest != anchor.Digest ||
			prior.ConfigFingerprint != configFingerprint {
			return view, ErrTaskConflict
		}
		return view, nil
	}
	admission, err := service.CheckSingleTaskPlanAdmission(ctx, scope, id, anchor)
	if err != nil {
		return view, err
	}
	ref := admission.Definition
	binding := task.WorkflowBinding{
		WorkflowID: string(workflow.NewID()), DefinitionID: string(ref.ID), DefinitionRevision: ref.Revision, DefinitionArtifact: ref.Artifact,
		ConfigFingerprint: admission.ConfigFingerprint, AuthorizedRevision: anchor.TaskRevision, ReviewedPlanDigest: anchor.Digest,
		MaxModelRequests: admission.MaxModelRequests,
	}
	if binding.MaxModelRequests != 0 {
		binding.WorkflowID = limitedReviewedWorkflowID(binding)
	}
	if err := view.PrepareWorkflow(binding); err != nil {
		return view, err
	}
	if err := commitTaskWorkflowBinding(ctx, store, &view.Task); err != nil {
		return view, err
	}
	return readTaskView(ctx, store, scope.StateDir, hash, id)
}

// createReviewedTaskWorkflowInstance 私有续接通道只认已持久化的精确审阅绑定。
func createReviewedTaskWorkflowInstance(ctx context.Context, scope TaskScope, current task.Task, definition WorkflowDefinition, ref WorkflowDefinitionRef, launch *workflow.HostLaunchRecordV1) (WorkflowStatusView, error) {
	binding := current.WorkflowBinding
	if binding == nil || binding.Attached || binding.ReviewedPlanDigest == "" || current.State != task.Active ||
		binding.ConfigFingerprint != scope.Config.Fingerprint() || ref != taskWorkflowDefinitionRef(*binding) {
		return WorkflowStatusView{}, ErrTaskConflict
	}
	if err := validateTaskWorkflowBinding(current); err != nil {
		return WorkflowStatusView{}, err
	}
	if err := validateReviewedTaskExecutionDefinition(current, definition); err != nil {
		return WorkflowStatusView{}, err
	}
	return appendAuthorizedWorkflowInstance(ctx, WorkflowScope(scope), current.WorkspaceHash, definition, ref, workflow.ID(binding.WorkflowID), string(current.ID), "", launch)
}
