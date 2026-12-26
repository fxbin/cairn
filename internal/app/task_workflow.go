// [INPUT]: 依赖任务版本存储、冻结验收和版本化工作流。
// [OUTPUT]: 提供自主任务启动、冷恢复、验收与绑定工作流历史。
// [POS]: 限额或绑定 Issue 的单次计划核对已审摘要，限额周期核对原领取。目标首派发可绑定精确工作流链头；手动目标宿主只接受未挂接实例；创建时可附前台来源；工作流和 Run Journal 分别保存推进与运行事实。新批第一项专属冷投影独立 schema3 原链，不使用旧线性或单任务 V2。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 本文件连接持久任务与自主验证工作流。
// Author: fxbin
package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/task"
	tasksqlite "github.com/fxbin/cairn/internal/capabilities/task/sqlite"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
)

const (
	// MaxTaskWorkflowReworkAttempts 限制一次用户授权可追加的 Worker 尝试次数。
	MaxTaskWorkflowReworkAttempts = 3
	taskWorkflowDefinitionPrefix  = "wfl_task_"
	taskWorkflowTitleBytes        = 160
	taskWorkerStepID              = "worker"
	taskProgramStepID             = "program"
	taskReviewStepID              = "review"
)

// TaskWorkflowOptions 绑定任务版本、返工额度及可选逻辑请求上限。默认不返工、不限制跨 Run 请求次数。
type TaskWorkflowOptions struct {
	Revision         uint64
	ReworkAttempts   int
	MaxModelRequests uint64
	OnEvent          EventSink
}

// StartTaskWorkflow 在同一任务上持久绑定唯一实例，再使用原工作流入口推进。
func (service Service) StartTaskWorkflow(ctx context.Context, scope TaskScope, id TaskID, options TaskWorkflowOptions) (TaskView, error) {
	if options.Revision == 0 || options.ReworkAttempts < 0 || options.ReworkAttempts > MaxTaskWorkflowReworkAttempts {
		return TaskView{}, fmt.Errorf("task workflow requires a revision and a rework limit from 0 to %d", MaxTaskWorkflowReworkAttempts)
	}
	scope, hash, err := scope.resolve()
	if err != nil {
		return TaskView{}, err
	}
	view, attached, err := service.attachTaskWorkflow(ctx, scope, hash, id, &options, nil)
	if err != nil || !attached {
		return view, err
	}
	return service.driveTaskWorkflow(ctx, scope, view, options.OnEvent)
}

// ContinueTaskWorkflow 重放已授权实例。准备阶段只允许补建尚未绑定的同一身份。
func (service Service) ContinueTaskWorkflow(ctx context.Context, scope TaskScope, id TaskID, onEvent EventSink) (TaskView, error) {
	scope, hash, err := scope.resolve()
	if err != nil {
		return TaskView{}, err
	}
	view, _, err := service.attachTaskWorkflow(ctx, scope, hash, id, nil, nil)
	if err != nil {
		return view, err
	}
	return service.driveTaskWorkflow(ctx, scope, view, onEvent)
}

// attachTaskWorkflow 用工作区锁串行化单独分配、准备与确认。退出锁后才启动 Run。
func (service Service) attachTaskWorkflow(ctx context.Context, scope TaskScope, hash string, id TaskID, options *TaskWorkflowOptions, prepared *PreparedTaskFirstStartOptions) (TaskView, bool, error) {
	lease, err := acquireWorkspaceLock(scope.StateDir, hash)
	if err != nil {
		return TaskView{}, false, err
	}
	defer lease.Release()
	if prepared != nil && prepared.continuationGuard != nil {
		if prepared.goal == nil || prepared.fanoutRoots != nil || prepared.manualHost {
			return TaskView{}, false, ErrTaskConflict
		}
		guard := prepared.continuationGuard
		if err := guard.verifySelection(id, prepared.goal.handoff, prepared.goal.sequenceDigest); err != nil {
			return TaskView{}, false, err
		}
		if prepared.Revision != guard.review.Admission.Anchor.TaskRevision+1 || prepared.DefinitionRevision != guard.review.Admission.Anchor.DefinitionRevision || prepared.hostLaunchDigest != "" {
			return TaskView{}, false, ErrTaskConflict
		}
		if err := prepared.continuationGuard.verify(ctx, service, scope); err != nil {
			return TaskView{}, false, err
		}
	}
	store, err := tasksqlite.Open(ctx, scope.databasePath(hash), false)
	if err != nil {
		return TaskView{}, false, err
	}
	defer store.Close()
	view, err := readTaskView(ctx, store, scope.StateDir, hash, id)
	if err != nil {
		return TaskView{}, false, err
	}
	if residentMiniMaxScopeRequiredV1(scope.StateDir) || service.residentMiniMaxPermit != nil {
		if view.WorkflowBinding == nil || service.requireResidentMiniMaxMutation(scope.StateDir, hash, view.WorkflowBinding.WorkflowID) != nil {
			return view, false, ErrWorkflowRunControlled
		}
	}
	if binding := view.WorkflowBinding; binding != nil && binding.PlanMode != "" {
		return view, false, fmt.Errorf("%w: task parallel V2 requires its dedicated first start and continuation", ErrTaskTransition)
	}
	if binding := view.WorkflowBinding; binding != nil && !binding.Attached && strings.HasPrefix(binding.WorkflowID, limitedRecurringPrefix) {
		if prepared == nil || prepared.recurringClaim == nil || prepared.recurringClaim.TaskID != id || prepared.recurringClaim.PlanDigest != binding.ReviewedPlanDigest {
			return view, false, ErrScheduleInitialStartRequired
		}
		if err := verifyLimitedRecurringBinding(ctx, scope.StateDir, view.Task, &scope); err != nil {
			return view, false, err
		}
	}
	if prepared != nil {
		if prepared.fanoutRoots != nil {
			if prepared.goal == nil || !prepared.manualHost || view.WorkflowBinding == nil || view.WorkflowBinding.Attached {
				return view, false, ErrTaskConflict
			}
			if err := prepared.fanoutRoots.verified(scope.Workspace, scope.StateDir); err != nil {
				return view, false, err
			}
		}
		if goal := prepared.goal; goal != nil {
			if binding := view.WorkflowBinding; binding != nil && binding.Attached {
				if prepared.continuationGuard != nil {
					return view, false, ErrTaskConflict
				}
				if service.goalWorkerMemory != nil {
					return view, false, fmt.Errorf("%w: historical reference requires a fresh goal attachment", ErrTaskConflict)
				}
				if prepared.manualHost && prepared.hostLaunchDigest != "" {
					return view, false, fmt.Errorf("%w: manual goal host requires an unattached prepared instance", ErrTaskConflict)
				}
				err := service.checkAttachedGoalFirstDispatch(ctx, scope, hash, view, *prepared)
				return view, err == nil, err
			}
			scan, err := service.scanGoalHandoff(ctx, scope, goal.handoff)
			if err != nil {
				return view, false, err
			}
			if scan.preview.SequenceDigest != goal.sequenceDigest {
				return view, false, fmt.Errorf("%w: reviewed goal sequence differs from the requested first start", ErrTaskConflict)
			}
			if _, err := preparedGoalTaskLocation(scope, hash, scan, view); err != nil {
				return view, false, err
			}
		}
		if err := checkPreparedTaskFirstStart(ctx, scope, hash, view, *prepared); err != nil {
			return view, false, err
		}
		if service.goalWorkerMemory != nil {
			if _, err := service.recheckGoalWorkerMemory(ctx, scope, view.ID, prepared.WorkflowID, false); err != nil {
				return view, false, err
			}
		}
	}
	if view.WorkflowBinding != nil {
		if options != nil && (view.WorkflowBinding.ReviewedPlanDigest != "" || view.WorkflowBinding.AuthorizedRevision != options.Revision ||
			view.WorkflowBinding.ReworkAttempts != options.ReworkAttempts ||
			view.WorkflowBinding.MaxModelRequests != options.MaxModelRequests) {
			return view, false, ErrTaskConflict
		}
		if view.WorkflowBinding.ConfigFingerprint != scope.Config.Fingerprint() {
			return view, false, ErrConfigDrift
		}
		if view.WorkflowBinding.Attached && options != nil {
			return view, false, nil
		}
	}
	if view.State != task.Active {
		return view, false, ErrTaskTransition
	}
	if view.WorkflowBinding == nil {
		if options == nil {
			return view, false, ErrTaskTransition
		}
		if err := view.canAssign(options.Revision); err != nil {
			return view, false, err
		}
		if len(view.Assignments) != 0 {
			return view, false, fmt.Errorf("%w: autonomous workflow requires a task without manual assignments", ErrTaskTransition)
		}
		if err := validateHookConfiguration(scope.Config); err != nil {
			return view, false, err
		}
		binding, err := freezeTaskWorkflowWithLimit(scope, view.Task, options.ReworkAttempts, options.MaxModelRequests)
		if err != nil {
			return view, false, err
		}
		if err := view.PrepareWorkflow(binding); err != nil {
			return view, false, err
		}
		if err := commitTaskWorkflowBinding(ctx, store, &view.Task); err != nil {
			return view, false, err
		}
	}
	if view.WorkflowBinding.Attached {
		return view, false, nil
	}
	if workflow.IsScheduleDispatchWorkflowID(workflow.ID(view.WorkflowBinding.WorkflowID)) {
		return view, false, ErrScheduleInitialStartRequired
	}
	var launch *workflow.HostLaunchRecordV1
	if prepared != nil && prepared.hostLaunchDigest != "" {
		launch = &workflow.HostLaunchRecordV1{LaunchSHA256: prepared.hostLaunchDigest, PreparedRevision: view.Revision}
	}
	if prepared != nil {
		if err := prepared.continuationGuard.verify(ctx, service, scope); err != nil {
			return view, false, err
		}
	}
	if err := ensureTaskWorkflowInstanceWithLaunch(ctx, scope, view.Task, launch); err != nil {
		return view, false, err
	}
	if err := view.AttachWorkflow(); err != nil {
		return view, false, err
	}
	// 目标首启和挂接同一次提交，崩溃恢复不能借用另一份交接。
	if prepared != nil && prepared.goal != nil {
		view.WorkflowBinding.GoalSequenceDigest = prepared.goal.sequenceDigest
	}
	if err := commitTaskWorkflowBinding(ctx, store, &view.Task); err != nil {
		return view, false, err
	}
	view, err = readTaskView(ctx, store, scope.StateDir, hash, id)
	return view, true, err
}

// commitTaskWorkflowBinding 按既有任务 CAS 提交绑定，成功后推进返回版本。
func commitTaskWorkflowBinding(ctx context.Context, store *tasksqlite.Store, current *task.Task) error {
	current.UpdatedAt = time.Now().UTC()
	if err := store.Commit(ctx, *current, nil); err != nil {
		return err
	}
	current.Revision++
	return nil
}

// freezeTaskWorkflow 冻结用户任务、只有三个阶段的验证定义与明确授权的返工额度。
func freezeTaskWorkflow(scope TaskScope, current task.Task, rework int) (task.WorkflowBinding, error) {
	return freezeTaskWorkflowWithLimit(scope, current, rework, 0)
}

// freezeTaskWorkflowWithLimit 同时冻结 Worker 与独立审查共享的逻辑请求上限。零值沿用原行为。
func freezeTaskWorkflowWithLimit(scope TaskScope, current task.Task, rework int, maxRequests uint64) (task.WorkflowBinding, error) {
	if maxRequests != 0 && scope.Config.Tools.DelegateAsync {
		return task.WorkflowBinding{}, errors.New("task model request limit does not support asynchronous delegation")
	}
	acceptance, found, err := current.Definition.Contract()
	if err != nil {
		return task.WorkflowBinding{}, err
	}
	if !found {
		return task.WorkflowBinding{}, errors.New("task workflow requires a structured acceptance contract")
	}
	if err := requireIsolatedVerificationState(scope.Workspace, scope.StateDir); err != nil {
		return task.WorkflowBinding{}, err
	}
	prompt := current.Prompt() + "\n\n用 apply_patch 修改文件。构建和测试由程序验证节点执行。独立审查将逐一读取已定位的文件版本。"
	nodes := []WorkflowNode{
		{ID: taskWorkerStepID, Kind: workflow.StepKindExecute, Prompt: prompt, MaxAttempts: 1 + rework},
		{ID: taskProgramStepID, Kind: workflow.StepKindVerify, MaxAttempts: 1 + rework},
		{ID: taskReviewStepID, Kind: workflow.StepKindReview, MaxAttempts: 1 + rework},
	}
	if rework > 0 {
		nodes[1].RetryFrom = taskWorkerStepID
	}
	title := boundWorkflowOutput(strings.Join(strings.Fields(current.Definition.Goal), " "), taskWorkflowTitleBytes)
	definition, err := checkedWorkflowDraft(current.WorkspaceHash, WorkflowDefinitionDraft{
		ID: taskWorkflowDefinitionID(current.ID), Name: title, Nodes: nodes, Verification: &acceptance,
	})
	if err != nil {
		return task.WorkflowBinding{}, err
	}
	definition.MaxModelRequests = maxRequests
	return freezeTaskWorkflowDefinition(scope, current, definition, rework)
}

// freezeTaskWorkflowDefinition 保存已验证的任务私有定义，不写入通用模板目录。
func freezeTaskWorkflowDefinition(scope TaskScope, current task.Task, definition WorkflowDefinition, rework int) (task.WorkflowBinding, error) {
	if err := validateWorkflowRuntime(definition, scope.Config); err != nil {
		return task.WorkflowBinding{}, err
	}
	content, err := json.Marshal(definition)
	if err != nil {
		return task.WorkflowBinding{}, err
	}
	artifacts, err := openArtifactStore(scope.StateDir, current.WorkspaceHash, scope.Config.Output)
	if err != nil {
		return task.WorkflowBinding{}, err
	}
	ref, err := artifacts.Put(content, "application/json")
	if err != nil {
		return task.WorkflowBinding{}, err
	}
	ref.TruncatedPreview = ""
	binding := task.WorkflowBinding{
		WorkflowID: string(workflow.NewID()), DefinitionID: string(definition.ID), DefinitionRevision: definition.Revision,
		DefinitionArtifact: ref, ConfigFingerprint: scope.Config.Fingerprint(), AuthorizedRevision: current.Revision,
		ReworkAttempts: rework, MaxModelRequests: definition.MaxModelRequests,
	}
	if _, err := readWorkflowDefinitionArtifact(scope.StateDir, current.WorkspaceHash, taskWorkflowDefinitionRef(binding)); err != nil {
		return task.WorkflowBinding{}, err
	}
	return binding, nil
}

// ensureTaskWorkflowInstance 只允许准备阶段创建预分配的实例。重试核对同一创建锚点。
func ensureTaskWorkflowInstance(ctx context.Context, scope TaskScope, current task.Task) error {
	return ensureTaskWorkflowInstanceWithLaunch(ctx, scope, current, nil)
}

// ensureTaskWorkflowInstanceWithLaunch 只在首次创建处记录此次显式来源，绝不对已存在的实例补写或据此续跑。
func ensureTaskWorkflowInstanceWithLaunch(ctx context.Context, scope TaskScope, current task.Task, launch *workflow.HostLaunchRecordV1) error {
	binding := current.WorkflowBinding
	if binding == nil || binding.Attached || current.State != task.Active {
		return ErrTaskTransition
	}
	if launch != nil && (current.Revision != launch.PreparedRevision || binding.MaxModelRequests == 0 ||
		binding.RecurringSeriesID != "" || binding.ReviewedPlanDigest == "" || binding.WorkflowID != limitedReviewedWorkflowID(*binding)) {
		return ErrTaskConflict
	}
	_, err := readTaskWorkflowSnapshot(ctx, scope.StateDir, current.WorkspaceHash, current)
	if launch != nil && err == nil {
		return ErrTaskConflict
	}
	if !errors.Is(err, ErrWorkflowNotFound) {
		return err
	}
	ref := taskWorkflowDefinitionRef(*binding)
	definition, err := readWorkflowDefinitionArtifact(scope.StateDir, current.WorkspaceHash, ref)
	if err != nil {
		return err
	}
	if err := validateTaskWorkflowDefinition(current, &definition); err != nil {
		return err
	}
	if err := validateHookConfiguration(scope.Config); err != nil {
		return err
	}
	if err := requireIsolatedVerificationState(scope.Workspace, scope.StateDir); err != nil {
		return err
	}
	if err := validateWorkflowRuntime(definition, scope.Config); err != nil {
		return err
	}
	if binding.ReviewedPlanDigest != "" {
		_, err = createReviewedTaskWorkflowInstance(ctx, scope, current, definition, ref, launch)
	} else {
		_, err = createWorkflowInstanceAt(ctx, WorkflowScope(scope), current.WorkspaceHash, definition, ref, workflow.ID(binding.WorkflowID), string(current.ID))
	}
	return err
}

// readTaskWorkflowSnapshot 核对同一工作区的任务、实例、定义和配置锚点。
func readTaskWorkflowSnapshot(ctx context.Context, stateDir, hash string, current task.Task) (*workflow.Snapshot, error) {
	snapshot, err := loadTaskWorkflowSnapshot(ctx, stateDir, hash, current)
	if err != nil {
		return nil, err
	}
	if err := validateTaskWorkflowSnapshot(current, snapshot); err != nil {
		return nil, err
	}
	return snapshot, nil
}

// loadTaskWorkflowSnapshot 以只读方式打开工作流库并重放任务绑定的实例链。绑定形状不
// 合法、库或实例缺失与链损坏各自失败关闭；实例与任务绑定是否一致留给调用方核对。
func loadTaskWorkflowSnapshot(ctx context.Context, stateDir, hash string, current task.Task) (*workflow.Snapshot, error) {
	snapshot, _, err := loadTaskWorkflowHistory(ctx, stateDir, hash, current)
	return snapshot, err
}

// loadTaskWorkflowHistory 只读加载绑定的工作流投影及同一批事件。
func loadTaskWorkflowHistory(ctx context.Context, stateDir, hash string, current task.Task) (*workflow.Snapshot, []workflow.Event, error) {
	if err := validateTaskWorkflowBinding(current); err != nil {
		return nil, nil, err
	}
	store, err := openWorkflowStoreReadOnly(stateDir, hash)
	if err != nil {
		return nil, nil, err
	}
	defer store.Close()
	execution := workflowExecution{stateDir: stateDir, workspaceHash: hash, store: store}
	return execution.reloadHistory(ctx, workflow.ID(current.WorkflowBinding.WorkflowID))
}

// isDecisionThroughReviewGenericExcludedBindingV2 拒绝新专属任务进入旧通用投影、迁移和验收。
func isDecisionThroughReviewGenericExcludedBindingV2(binding *task.WorkflowBinding) bool {
	return binding != nil && (binding.PlanMode == workflow.TaskParallelDecisionDeliveryModeV2 ||
		binding.DecisionThroughReview != nil || workflow.IsTaskParallelDecisionDeliveryWorkflowIDV2(workflow.ID(binding.WorkflowID)) ||
		binding.HasWorkerDecisionDeliveryBoundedV3())
}

// validateTaskWorkflowBinding 核对已保存的绑定形状与版本推进。
func validateTaskWorkflowBinding(current task.Task) error {
	if current.WorkflowBinding.HasWorkerDecisionDeliveryV1() || isDecisionThroughReviewGenericExcludedBindingV2(current.WorkflowBinding) {
		return ErrTaskTransition
	}
	binding := current.WorkflowBinding
	if binding == nil || !WorkflowDefinitionID(binding.WorkflowID).Valid() ||
		!validTaskWorkflowDefinitionIdentityForTask(current) ||
		binding.AuthorizedRevision == 0 || binding.AuthorizedRevision >= current.Revision ||
		binding.Attached && current.Revision-binding.AuthorizedRevision < 2 ||
		binding.ReworkAttempts < 0 || binding.ReworkAttempts > MaxTaskWorkflowReworkAttempts ||
		binding.ConfigFingerprint == "" || current.Definition.AcceptanceDigest == "" {
		return fmt.Errorf("%w: invalid task workflow binding", ErrStateCorrupt)
	}
	if binding.PlanMode == workflow.TaskParallelPlanMode {
		if current.Definition.IssueSource != nil || !validIssueDigest(binding.PreparedGoalSequenceDigest) ||
			(binding.Attached && binding.GoalSequenceDigest != binding.PreparedGoalSequenceDigest) ||
			(!binding.Attached && binding.GoalSequenceDigest != "") {
			return fmt.Errorf("%w: invalid V2 prepared goal binding", ErrStateCorrupt)
		}
	}
	if d := binding.GoalSequenceDigest; d != "" &&
		(!validIssueDigest(d) || !binding.Attached || binding.ReviewedPlanDigest == "" || binding.RecurringSeriesID != "" ||
			current.Definition.IssueSource != nil || workflow.IsScheduleDispatchWorkflowID(workflow.ID(binding.WorkflowID))) {
		return fmt.Errorf("%w: invalid original goal attachment", ErrStateCorrupt)
	}
	if err := taskWorkflowDefinitionRef(*binding).Validate(); err != nil {
		return fmt.Errorf("%w: invalid task workflow definition reference: %v", ErrStateCorrupt, err)
	}
	return nil
}

// limitedReviewedPrefix 保留一次性限额计划身份，不能与自动任务或周期领取互换。
const limitedReviewedPrefix = "wf_reviewed_limit_"

// limitedReviewedWorkflowID 绑定原审阅摘要、冻结制品、执行配置和限额，不添加第二套预算状态。
func limitedReviewedWorkflowID(binding task.WorkflowBinding) string {
	material := fmt.Sprintf("cairn-reviewed-limit-v1\x00%s\x00%s\x00%s\x00%d", binding.ReviewedPlanDigest,
		binding.DefinitionArtifact.SHA256, binding.ConfigFingerprint, binding.MaxModelRequests)
	return fmt.Sprintf("%s%x", limitedReviewedPrefix, sha256.Sum256([]byte(material)))
}

// validTaskWorkflowDefinitionIdentityForTask 在完整任务坐标下核第二项专属身份；旧模式复用原校验。
func validTaskWorkflowDefinitionIdentityForTask(current task.Task) bool {
	b := current.WorkflowBinding
	if b == nil {
		return false
	}
	if b.HasGoalParallelBatchSecondV2() || workflow.IsTaskParallelBatchSecondWorkflowIDV2(workflow.ID(b.WorkflowID)) {
		return validTaskParallelBatchSecondIdentityV2(current)
	}
	return validTaskWorkflowDefinitionIdentity(current.ID, *b)
}

// validTaskWorkflowDefinitionIdentity 区分任务私有自动定义和显式审阅定义。
func validTaskWorkflowDefinitionIdentity(id TaskID, binding task.WorkflowBinding) bool {
	if isDecisionThroughReviewGenericExcludedBindingV2(&binding) {
		return false
	}
	definitionID := WorkflowDefinitionID(binding.DefinitionID)
	if binding.HasGoalParallelBatchSecondV2() || workflow.IsTaskParallelBatchSecondWorkflowIDV2(workflow.ID(binding.WorkflowID)) {
		return false
	}
	if binding.HasGoalParallelBatchV1() || workflow.IsTaskParallelBatchWorkflowIDV1(workflow.ID(binding.WorkflowID)) {
		if binding.ValidateGoalParallelBatchV1() != nil || !binding.HasGoalParallelBatchV1() || binding.GoalParallelBatch == nil {
			return false
		}
		batch := binding.GoalParallelBatch
		identity, err := workflow.TaskParallelBatchWorkflowIDV1(string(id), batch.BatchPlanDomainDigest, batch.BatchPlanRef.SHA256, batch.Ordinal, binding.ReviewedPlanDigest, binding.DefinitionArtifact.SHA256, binding.ConfigFingerprint, batch.TargetPinDigest, binding.MaxModelRequests)
		return err == nil && binding.WorkflowID == string(identity) && definitionID == taskParallelPlanDefinitionID(id)
	}
	if binding.PlanMode != "" || binding.PreparedGoalSequenceDigest != "" || workflow.IsTaskParallelPlanDefinition(definitionID) || workflow.IsTaskParallelWorkflowIDV2(workflow.ID(binding.WorkflowID)) {
		identity, err := workflow.TaskParallelWorkflowIDV2(binding.ReviewedPlanDigest, binding.DefinitionArtifact.SHA256, binding.ConfigFingerprint, binding.MaxModelRequests)
		return err == nil && binding.PlanMode == workflow.TaskParallelPlanMode && binding.WorkflowID == string(identity) &&
			definitionID == taskParallelPlanDefinitionID(id) && binding.RecurringSeriesID == "" && binding.RecurringSlotIndex == 0 && binding.ReworkAttempts == 0 && validIssueDigest(binding.PreparedGoalSequenceDigest)
	}
	limited := strings.HasPrefix(binding.WorkflowID, limitedRecurringPrefix)
	if limited || binding.RecurringSeriesID != "" || binding.RecurringSlotIndex != 0 {
		if binding.WorkflowID != limitedRecurringWorkflowID(binding.ReviewedPlanDigest) || !WorkflowDefinitionID(binding.RecurringSeriesID).Valid() || binding.RecurringSlotIndex < 1 || binding.ReviewedPlanDigest == "" || binding.MaxModelRequests == 0 || binding.AuthorizedRevision != 1 || binding.DefinitionRevision != 1 {
			return false
		}
	}
	single := strings.HasPrefix(binding.WorkflowID, limitedReviewedPrefix)
	if single && (binding.ReviewedPlanDigest == "" || binding.MaxModelRequests == 0 || binding.WorkflowID != limitedReviewedWorkflowID(binding)) {
		return false
	}
	if binding.ReviewedPlanDigest == "" {
		return definitionID == taskWorkflowDefinitionID(id)
	}
	encoded, ok := strings.CutPrefix(binding.ReviewedPlanDigest, "sha256:")
	decoded, err := hex.DecodeString(encoded)
	return ok && err == nil && len(decoded) == sha256.Size && binding.ReworkAttempts == 0 && (binding.MaxModelRequests == 0 || limited || single) &&
		definitionID == taskPlanDefinitionID(id)
}

// validateTaskWorkflowSnapshot 拒绝跨任务、跨实例、跨定义的绑定及未确认推进。
func validateTaskWorkflowSnapshot(current task.Task, snapshot *workflow.Snapshot) error {
	binding := current.WorkflowBinding
	expected := taskWorkflowDefinitionRef(*binding)
	if snapshot.TaskID != string(current.ID) || snapshot.WorkspaceHash != current.WorkspaceHash ||
		string(snapshot.WorkflowID) != binding.WorkflowID || snapshot.AuthorizationSource != workflow.TaskWorkflowAuthorization ||
		snapshot.Definition == nil || *snapshot.Definition != expected || snapshot.ConfigFingerprint != binding.ConfigFingerprint ||
		!binding.Attached && snapshot.LastSeq != 1 {
		return fmt.Errorf("%w: task workflow creation does not match task binding", ErrStateCorrupt)
	}
	return nil
}

// validateTaskWorkflowDefinition 将工作流的验收合同和有界返工与任务授权比较。
func validateTaskWorkflowDefinition(current task.Task, definition *WorkflowDefinition) error {
	if current.WorkflowBinding == nil || definition == nil || definition.MaxModelRequests != current.WorkflowBinding.MaxModelRequests {
		return fmt.Errorf("%w: task workflow model request limit mismatch", ErrStateCorrupt)
	}
	if b := current.WorkflowBinding; b.PlanMode == workflow.TaskParallelPlanMode || b.PlanMode == task.GoalParallelBatchBindingModeV1 || b.PlanMode == task.GoalParallelBatchSecondBindingModeV2 {
		if err := validateTaskParallelPlanDefinitionV2(current, *definition); err != nil {
			return fmt.Errorf("%w: task parallel V2 definition mismatch: %v", ErrStateCorrupt, err)
		}
		plan, err := reviewedTaskPlan(current, b.AuthorizedRevision, *definition)
		if err != nil || plan.Digest != b.ReviewedPlanDigest {
			return fmt.Errorf("%w: task parallel V2 review digest mismatch", ErrStateCorrupt)
		}
		return nil
	}
	if current.WorkflowBinding.ReviewedPlanDigest != "" {
		if err := validateReviewedTaskExecutionDefinition(current, *definition); err != nil {
			return fmt.Errorf("%w: reviewed plan definition mismatch: %v", ErrStateCorrupt, err)
		}
		if binding := current.WorkflowBinding; current.Definition.IssueSource != nil || strings.HasPrefix(binding.WorkflowID, limitedReviewedPrefix) {
			plan, err := reviewedTaskPlan(current, binding.AuthorizedRevision, *definition)
			if err != nil || plan.Digest != binding.ReviewedPlanDigest {
				return fmt.Errorf("%w: task review digest mismatch", ErrStateCorrupt)
			}
		}
		return nil
	}
	if definition.IssueSourceDigest != "" {
		return fmt.Errorf("%w: unreviewed task workflow has reviewed issue source", ErrStateCorrupt)
	}
	acceptance, found, err := current.Definition.Contract()
	if err != nil {
		return fmt.Errorf("%w: task workflow acceptance contract: %v", ErrStateCorrupt, err)
	}
	if !found || definition.Verification == nil || definition.Verification.Digest != acceptance.Digest ||
		len(definition.Nodes) != 3 {
		return fmt.Errorf("%w: task workflow acceptance contract mismatch", ErrStateCorrupt)
	}
	binding := current.WorkflowBinding
	for _, node := range definition.Nodes {
		if node.MaxAttempts != 1+binding.ReworkAttempts {
			return fmt.Errorf("%w: task workflow rework limit mismatch", ErrStateCorrupt)
		}
	}
	expectedRetry := ""
	if binding.ReworkAttempts > 0 {
		expectedRetry = taskWorkerStepID
	}
	worker, program, review := definition.Nodes[0], definition.Nodes[1], definition.Nodes[2]
	if worker.ID != taskWorkerStepID || program.ID != taskProgramStepID || review.ID != taskReviewStepID ||
		worker.RetryFrom != "" || program.RetryFrom != expectedRetry || review.RetryFrom != "" {
		return fmt.Errorf("%w: task workflow rework target mismatch", ErrStateCorrupt)
	}
	return nil
}

// taskWorkflowDefinitionID 将私有工作流定义固定到唯一任务。
func taskWorkflowDefinitionID(id TaskID) WorkflowDefinitionID {
	return WorkflowDefinitionID(taskWorkflowDefinitionPrefix + string(id))
}

// taskWorkflowDefinitionRef 将任务保存的制品锚点转为工作流定义引用。
func taskWorkflowDefinitionRef(binding task.WorkflowBinding) WorkflowDefinitionRef {
	return WorkflowDefinitionRef{
		ID: WorkflowDefinitionID(binding.DefinitionID), Revision: binding.DefinitionRevision, Artifact: binding.DefinitionArtifact,
	}
}

// projectTaskWorkflow 只读重放现有工作流。确认后找不到实例一律视为状态损坏。
func projectTaskWorkflow(ctx context.Context, stateDir, hash string, current task.Task) (*WorkflowStatusView, error) {
	if current.WorkflowBinding.HasWorkerDecisionDeliveryV1() || isDecisionThroughReviewGenericExcludedBindingV2(current.WorkflowBinding) {
		return nil, ErrTaskTransition
	}
	if current.WorkflowBinding == nil {
		return nil, nil
	}
	if err := verifyLimitedRecurringBinding(ctx, stateDir, current, nil); err != nil {
		return nil, err
	}
	if current.WorkflowBinding.HasGoalParallelBatchSecondV2() || workflow.IsTaskParallelBatchSecondWorkflowIDV2(workflow.ID(current.WorkflowBinding.WorkflowID)) {
		if current.WorkflowBinding.Attached {
			// 活动与完成只进入第二项实际投影；完成证据另由 projectTaskView 重核。
			if current.ValidateSchema() != nil || (current.Revision != 3 && current.Revision != 4) {
				return nil, ErrTaskUnverified
			}
			return projectTaskParallelBatchSecondWorkflowV2(ctx, stateDir, hash, current)
		}
		if _, err := readGoalParallelBatchSecondPreparedArtifactsV2(ctx, stateDir, hash, current); err != nil {
			return nil, err
		}
		return nil, nil
	}
	if current.WorkflowBinding.HasGoalParallelBatchV1() || workflow.IsTaskParallelBatchWorkflowIDV1(workflow.ID(current.WorkflowBinding.WorkflowID)) {
		if err := validateTaskWorkflowBinding(current); err != nil {
			return nil, err
		}
		if _, err := readGoalParallelBatchPreparedPlanV1(stateDir, hash, current); err != nil {
			return nil, err
		}
		definition, err := readWorkflowDefinitionArtifact(stateDir, hash, taskWorkflowDefinitionRef(*current.WorkflowBinding))
		if err != nil {
			return nil, err
		}
		if err := validateTaskWorkflowDefinition(current, &definition); err != nil {
			return nil, err
		}
		if current.WorkflowBinding.Attached {
			return projectTaskParallelBatchWorkflowV1(ctx, stateDir, hash, current)
		}
		return nil, nil
	}
	if !current.WorkflowBinding.Attached {
		// 准备投影不跨两个库读取。其他进程可以在本次读取后确认并推进实例。
		if err := validateTaskWorkflowBinding(current); err != nil {
			return nil, err
		}
		if binding := current.WorkflowBinding; binding.PlanMode == workflow.TaskParallelPlanMode || strings.HasPrefix(binding.WorkflowID, limitedReviewedPrefix) ||
			binding.ReviewedPlanDigest != "" && current.Definition.IssueSource != nil {
			definition, err := readWorkflowDefinitionArtifact(stateDir, hash, taskWorkflowDefinitionRef(*binding))
			if err != nil {
				return nil, err
			}
			return nil, validateTaskWorkflowDefinition(current, &definition)
		}
		return nil, nil
	}
	if current.WorkflowBinding.PlanMode == workflow.TaskParallelPlanMode {
		if err := validateTaskWorkflowBinding(current); err != nil {
			return nil, err
		}
		return projectTaskParallelWorkflowV2(ctx, stateDir, hash, current)
	}
	snapshot, err := readTaskWorkflowSnapshot(ctx, stateDir, hash, current)
	if errors.Is(err, ErrWorkflowNotFound) {
		return nil, fmt.Errorf("%w: attached task workflow is missing", ErrStateCorrupt)
	}
	if err != nil {
		return nil, err
	}
	definition, err := verificationBoundDefinition(stateDir, hash, snapshot)
	if err != nil {
		return nil, err
	}
	if err := validateTaskWorkflowDefinition(current, &definition); err != nil {
		return nil, err
	}
	execution := workflowExecution{stateDir: stateDir, workspaceHash: hash, definition: &definition}
	view, err := execution.workflowStatusViewForTask(ctx, snapshot, &current)
	return &view, err
}

// driveTaskWorkflow 复用工作流的授权链、审批、对账与步骤推进。
func (service Service) driveTaskWorkflow(ctx context.Context, scope TaskScope, view TaskView, onEvent EventSink) (TaskView, error) {
	return service.driveTaskWorkflowAtSequence(ctx, scope, view, onEvent, 0)
}

// driveTaskWorkflowAtSequence 在执行器锁内复核指定链头；零保留普通继续行为。
func (service Service) driveTaskWorkflowAtSequence(ctx context.Context, scope TaskScope, view TaskView, onEvent EventSink, sequence uint64) (TaskView, error) {
	return service.driveTaskWorkflowReviewed(ctx, scope, view, onEvent, sequence, nil, nil)
}

// driveTaskWorkflowReviewed 复用普通流程结果读取；扇出只停在首个 Worker，无权推进后续步骤。
func (service Service) driveTaskWorkflowReviewed(ctx context.Context, scope TaskScope, view TaskView, onEvent EventSink, sequence uint64, roots *goalFanoutRoots, guard *goalContinuationGuardV1) (TaskView, error) {
	if isDecisionThroughReviewGenericExcludedBindingV2(view.WorkflowBinding) || view.Workflow == nil || view.WorkflowBinding == nil || !view.WorkflowBinding.Attached {
		return view, ErrTaskTransition
	}
	if view.Workflow.Finished {
		return view, nil
	}
	_, runErr := service.WorkflowResume(ctx, WorkflowResumeOptions{
		WorkflowID: workflow.ID(view.WorkflowBinding.WorkflowID), Workspace: scope.Workspace, StateDir: scope.StateDir,
		Config: scope.Config, OnEvent: onEvent, Sequence: sequence, fanoutRoots: roots, continuationGuard: guard,
	})
	queryCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), taskResultQueryTimeout)
	defer cancel()
	latest, queryErr := service.GetTask(queryCtx, scope, view.ID)
	if queryErr != nil {
		return view, errors.Join(runErr, queryErr)
	}
	if errors.Is(runErr, ErrWorkflowFinished) && latest.Workflow != nil && latest.Workflow.Finished {
		runErr = nil
	}
	return latest, runErr
}

// taskWorkflowOwner 只读取 Task 库并核对双向身份。工作流报告不推断任务状态。
func (execution workflowExecution) taskWorkflowOwner(ctx context.Context, snapshot *workflow.Snapshot, definition *WorkflowDefinition) (Task, error) {
	store, err := tasksqlite.Open(ctx, (TaskScope{StateDir: execution.stateDir}).databasePath(execution.workspaceHash), true)
	if err != nil {
		return Task{}, fmt.Errorf("%w: read owning task: %w", ErrStateCorrupt, err)
	}
	defer store.Close()
	current, _, err := store.Read(ctx, TaskID(snapshot.TaskID))
	if err != nil {
		return Task{}, fmt.Errorf("%w: read owning task: %w", ErrStateCorrupt, err)
	}
	if err := validateTaskWorkflowBinding(current); err != nil {
		return Task{}, err
	}
	if err := validateTaskWorkflowSnapshot(current, snapshot); err != nil {
		return Task{}, err
	}
	if err := verifyLimitedRecurringBinding(ctx, execution.stateDir, current, nil); err != nil {
		return Task{}, err
	}
	if err := validateTaskWorkflowDefinition(current, definition); err != nil {
		return Task{}, err
	}
	return current, nil
}

// requireActiveTaskWorkflow 在推进前交叉核对已有 Task 归属与用户授权。
func (execution workflowExecution) requireActiveTaskWorkflow(ctx context.Context, snapshot *workflow.Snapshot) error {
	if snapshot.TaskID == "" {
		return nil
	}
	current, err := execution.taskWorkflowOwner(ctx, snapshot, execution.definition)
	if err != nil {
		return err
	}
	if current.State != task.Active || !current.WorkflowBinding.Attached {
		return ErrTaskTransition
	}
	return nil
}

// workflowTaskState 返回任务所有者的状态。已验收结论还需匹配读取到的终态。
func (execution workflowExecution) workflowTaskState(ctx context.Context, snapshot *workflow.Snapshot, definition *WorkflowDefinition, view WorkflowStatusView, known *Task) (string, error) {
	if snapshot.TaskID == "" {
		return "", nil
	}
	if known == nil {
		current, err := execution.taskWorkflowOwner(ctx, snapshot, definition)
		if err != nil {
			return "", err
		}
		known = &current
	}
	if known.State == task.Completed {
		if !snapshot.Finished {
			// 此次读取的工作流快照早于其他进程写入的任务验收。
			return "", nil
		}
		evidence, err := taskWorkflowCompletion(TaskView{Task: *known, Workflow: &view}, execution.stateDir)
		if err != nil || known.Completion == nil || len(known.Progress.Remaining) != 0 || !known.Completion.Equal(*evidence) {
			return "", fmt.Errorf("%w: workflow task completion evidence mismatch", ErrStateCorrupt)
		}
	}
	return string(known.State), nil
}

// taskWorkflowCompletion 固定通过报告的审查终态和输出制品。
func taskWorkflowCompletion(view TaskView, stateDir string) (*task.Evidence, error) {
	if isDecisionThroughReviewGenericExcludedBindingV2(view.WorkflowBinding) || view.WorkflowBinding == nil || !view.WorkflowBinding.Attached || view.Workflow == nil ||
		!view.Workflow.Finished || view.Workflow.FinishState != workflow.RunStateCompleted {
		return nil, ErrTaskUnverified
	}
	report := view.Workflow.Verification
	if report == nil || report.Evaluation.Verdict != contract.VerdictPassed ||
		report.Evaluation.AcceptanceDigest != view.Definition.AcceptanceDigest {
		return nil, ErrTaskUnverified
	}
	for _, step := range view.Workflow.Steps {
		if step.ID != taskReviewStepID || step.RunID != report.ReviewRunID || step.State != string(workflow.StepSucceeded) || len(step.Attempts) == 0 {
			continue
		}
		attempt := step.Attempts[len(step.Attempts)-1]
		if attempt.RunID != report.ReviewRunID || attempt.Terminal == nil || attempt.Terminal.Sequence == 0 ||
			attempt.Terminal.EventHash == "" || attempt.Output.Ref == "" || attempt.Output.Ref != attempt.Output.SHA {
			return nil, ErrTaskUnverified
		}
		ref := contract.Ref{SHA256: attempt.Output.Ref, MediaType: "application/json"}
		content, err := readArtifactContent(manifestArtifactRoot(stateDir, view.WorkspaceHash), ref)
		if err != nil {
			return nil, fmt.Errorf("%w: read task workflow completion artifact: %w", ErrStateCorrupt, err)
		}
		ref.Bytes = int64(len(content))
		return &task.Evidence{
			WorkflowID: view.WorkflowBinding.WorkflowID, RunID: attempt.RunID, Sequence: attempt.Terminal.Sequence,
			EventHash: attempt.Terminal.EventHash, AcceptanceDigest: report.Evaluation.AcceptanceDigest, EvidenceRef: &ref,
		}, nil
	}
	return nil, ErrTaskUnverified
}

// completeTaskFromWorkflow 由显式验收提交。锁内重新观察当前版本并清除已通过标准。
func completeTaskFromWorkflow(scope TaskScope, view *TaskView, runID domain.RunID) error {
	evidence, err := taskWorkflowCompletion(*view, scope.StateDir)
	if err != nil {
		return err
	}
	if runID != evidence.RunID {
		return ErrTaskUnverified
	}
	if scope.Config.Fingerprint() != view.WorkflowBinding.ConfigFingerprint {
		return ErrConfigDrift
	}
	if err := requireCurrentWorkflowVerification(scope.Workspace, scope.Config, view.Workflow.Verification); err != nil {
		return err
	}
	view.Progress.Remaining = remainingAfterWorkflowAcceptance(view.Definition, view.Progress.Remaining, view.Workflow.Verification.Evaluation)
	return view.Transition(task.Completed, evidence)
}

// remainingAfterWorkflowAcceptance 保留用户新增的待办和未被报告证实的标准。
func remainingAfterWorkflowAcceptance(definition task.Definition, remaining []string, evaluation contract.AcceptanceEvaluation) []string {
	verdicts := make(map[string]contract.EvaluationVerdict, len(evaluation.Criteria))
	for _, criterion := range evaluation.Criteria {
		verdicts[criterion.CriterionID] = criterion.Verdict
	}
	passed := make(map[string]bool, len(definition.Criteria))
	for _, criterion := range definition.Criteria {
		prior, found := passed[criterion.Statement]
		passed[criterion.Statement] = (!found || prior) && verdicts[criterion.ID] == contract.VerdictPassed
	}
	return slices.DeleteFunc(slices.Clone(remaining), func(item string) bool { return passed[item] })
}
