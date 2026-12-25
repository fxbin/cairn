// [INPUT]: 同一显式工作区的目标任务修订，以及操作者明确排序的本地计划清单，可选上次预览。
// [OUTPUT]: 最多 32 个累计项、每批最多 8 个未验收项；可跨进程重核的清单指纹、已验收前缀、下一人工复核位置和可选逐项进度；未挂接绑定可指向只读定位，保留本次准入结果和最后已验收项供人工预审。
// [POS]: 直接清单的逐项进度可保留执行限额配置冲突之前的已验收前缀。仅查询现有任务和工作流证据，不建立父子关系、不创建或派发任何任务。 V2 已验收前缀仅认可原 Goal 和精确原清单，不借用异序列完成项。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"unicode/utf8"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/capabilities/task"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
)

const (
	// 长期交接容量随目标合同上限；待推进后缀仍保持原单批上限。
	goalSequenceMaxCandidates  = contract.MaxAcceptanceCriteria
	goalNextMaxBatchCandidates = 8
	goalSequenceVersion        = 1
	goalNextReview             = "review_required"
	goalNextBlocked            = "blocked"
	goalNextListAccepted       = "listed_tasks_accepted"
)

// goalNextCandidate 记录操作者选择的目标标准、任务身份与完整的已审计划锚点。
type goalNextCandidate struct {
	TaskID      TaskID               `json:"task_id"`
	CriterionID string               `json:"criterion_id"`
	Plan        TaskPlanReviewAnchor `json:"plan"`
}

// GoalNextTaskPreview 只说明清单中可复核的位置；不提供绑定或执行所需的授权。
type GoalNextTaskPreview struct {
	SequenceVersion int    `json:"sequence_version"`
	SequenceDigest  string `json:"sequence_digest"`
	AcceptedPrefix  int    `json:"accepted_prefix"`
	Total           int    `json:"total"`
	GoalTaskID      TaskID `json:"goal_task_id"`
	GoalRevision    uint64 `json:"goal_revision"`
	Status          string `json:"status"`
	TaskID          TaskID `json:"task_id,omitempty"`
	CriterionID     string `json:"criterion_id,omitempty"`
	ReviewOnly      bool   `json:"review_only"`
}

// GoalProgressItem 表示有序清单中的一项；未读取的后续任务不推断实际状态。
type GoalProgressItem struct {
	Position    int                  `json:"position"`
	TaskID      TaskID               `json:"task_id"`
	CriterionID string               `json:"criterion_id"`
	Status      string               `json:"status"`
	Blocker     *GoalProgressBlocker `json:"blocker,omitempty"`
}

// GoalProgressBlocker 仅展示首次阻塞项的已观察状态，不是授权、恢复或验收决定。
type GoalProgressBlocker struct {
	Reason     string                  `json:"reason"`
	TaskState  task.State              `json:"task_state"`
	WorkflowID string                  `json:"workflow_id,omitempty"`
	NextReview *GoalProgressNextReview `json:"next_review,omitempty"`
}

// GoalProgressNextReview 只定位当前工作流的复查入口；不是执行授权、待审批凭据或已验收证据。
type GoalProgressNextReview struct {
	Kind   string       `json:"kind"`
	StepID string       `json:"step_id,omitempty"`
	RunID  domain.RunID `json:"run_id,omitempty"`
}

// GoalProgressView 返回精确的预览检查点和各项状态；不宣告目标已验收。
type GoalProgressView struct {
	Preview GoalNextTaskPreview `json:"preview"`
	Items   []GoalProgressItem  `json:"items"`
}

// ReadGoalProgress 与下一项预览共用一次顺序核验，仅将请求预算与异步委派冲突作为已核验的阻塞事实展示。
// previous 非 nil 时按原预览格式重核；其他错误仍失败关闭。
func (service Service) ReadGoalProgress(ctx context.Context, scope TaskScope, goalID TaskID, revision uint64, raw, previous []byte) (GoalProgressView, error) {
	var prior *GoalNextTaskPreview
	if previous != nil {
		prior = &GoalNextTaskPreview{}
		if err := decodeGoalPreviewCheckpoint(previous, prior); err != nil {
			return GoalProgressView{}, err
		}
	}
	scan, err := service.scanGoalSequence(ctx, scope, goalID, revision, raw, prior)
	if err != nil && !errors.Is(err, errTaskBudgetAsyncDelegation) {
		return GoalProgressView{}, err
	}
	return projectGoalProgress(scan), nil
}

// projectGoalProgress 复用同一次核验结果构造逐项视图，不额外读取工作区。
func projectGoalProgress(scan goalSequenceScan) GoalProgressView {
	result := GoalProgressView{Preview: scan.preview, Items: make([]GoalProgressItem, 0, len(scan.candidates))}
	for index, candidate := range scan.candidates {
		item := GoalProgressItem{Position: index + 1, TaskID: candidate.TaskID, CriterionID: candidate.CriterionID, Status: "not_evaluated"}
		switch {
		case index < scan.preview.AcceptedPrefix:
			item.Status = "accepted"
		case index == scan.preview.AcceptedPrefix:
			item.Status = scan.preview.Status
			item.Blocker = scan.blocker
		}
		result.Items = append(result.Items, item)
	}
	return result
}

type goalSequenceScan struct {
	preview     GoalNextTaskPreview
	candidates  []goalNextCandidate
	blocker     *GoalProgressBlocker
	admission   *ReviewedTaskExecutionAdmission
	predecessor *TaskView
}

// PreviewGoalNextTask 按操作者提供的顺序读取同一工作区；不会跳过尚待对账、暂停或未按锚点验收的任务。
// 目标标准映射是输入声明，不是对目标达成或任务层次关系的证明。
func (service Service) PreviewGoalNextTask(ctx context.Context, scope TaskScope, goalID TaskID, revision uint64, raw []byte) (GoalNextTaskPreview, error) {
	scan, err := service.scanGoalSequence(ctx, scope, goalID, revision, raw, nil)
	return scan.preview, err
}

// ResumeGoalNextTask 读取操作者留存的完整版本化预览。历史前缀只用于发现回退，不代替本次证据。
func (service Service) ResumeGoalNextTask(ctx context.Context, scope TaskScope, goalID TaskID, revision uint64, raw, previous []byte) (GoalNextTaskPreview, error) {
	var prior GoalNextTaskPreview
	if err := decodeGoalPreviewCheckpoint(previous, &prior); err != nil {
		return GoalNextTaskPreview{}, err
	}
	scan, err := service.scanGoalSequence(ctx, scope, goalID, revision, raw, &prior)
	return scan.preview, err
}

func (service Service) scanGoalSequence(ctx context.Context, scope TaskScope, goalID TaskID, revision uint64, raw []byte, prior *GoalNextTaskPreview) (goalSequenceScan, error) {
	return service.scanGoalSequenceMode(ctx, scope, goalID, revision, raw, prior, false)
}

func (service Service) scanGoalSequenceMode(ctx context.Context, scope TaskScope, goalID TaskID, revision uint64, raw []byte, prior *GoalNextTaskPreview, parallelV2 bool) (goalSequenceScan, error) {
	if !taskPlannerTextAllowed(string(goalID)) || revision == 0 {
		return goalSequenceScan{}, ErrTaskConflict
	}
	scope, hash, err := scope.resolve()
	if err != nil {
		return goalSequenceScan{}, err
	}
	goal, err := service.GetTask(ctx, scope, goalID)
	if err != nil {
		return goalSequenceScan{}, err
	}
	if goal.Revision != revision || goal.State != task.Active || goal.Definition.IssueSource != nil {
		return goalSequenceScan{}, ErrTaskConflict
	}
	acceptance, structured, err := goal.Definition.Contract()
	if err != nil {
		return goalSequenceScan{}, err
	}
	if !structured {
		return goalSequenceScan{}, fmt.Errorf("%w: a structured local goal is required", ErrTaskConflict)
	}
	criteria := make(map[string]bool, len(acceptance.Criteria))
	for _, criterion := range acceptance.Criteria {
		criteria[criterion.ID] = true
	}
	var candidates []goalNextCandidate
	version, domain := goalSequenceVersion, "cairn.task.goal-sequence.v1"
	if parallelV2 {
		candidates, err = decodeGoalParallelSequenceV2(raw, goalID, criteria)
		version, domain = goalParallelVersionV2, "cairn.task.goal-sequence.parallel.v2"
	} else {
		candidates, err = decodeGoalNextCandidates(raw, goalID, criteria)
	}
	if err != nil {
		return goalSequenceScan{}, err
	}
	// V2 首版只接受全 V2 已保存计划；后缀只核对身份和冻结锚点，仍不能跳过前序。
	if parallelV2 {
		for _, candidate := range candidates {
			observed, err := service.observeGoalSequencePlanMode(ctx, scope, hash, GoalSequenceItem{TaskID: candidate.TaskID, CriterionID: candidate.CriterionID, TaskRevision: candidate.Plan.TaskRevision, DefinitionRevision: candidate.Plan.DefinitionRevision}, true)
			if err != nil {
				return goalSequenceScan{}, err
			}
			if observed != candidate.Plan {
				return goalSequenceScan{}, ErrTaskConflict
			}
		}
	}

	// 指纹固定清单身份而非实时状态；对象键顺序及空白不影响跨进程复核。
	digest, err := canonicaljson.Fingerprint(domain, struct {
		WorkspaceHash string              `json:"workspace_hash"`
		GoalID        TaskID              `json:"goal_id"`
		GoalRevision  uint64              `json:"goal_revision"`
		Candidates    []goalNextCandidate `json:"candidates"`
	}{hash, goalID, revision, candidates})
	if err != nil {
		return goalSequenceScan{}, err
	}
	if prior != nil {
		if prior.SequenceVersion != version || prior.GoalTaskID != goalID || prior.GoalRevision != revision || prior.SequenceDigest != digest || prior.Total != len(candidates) {
			return goalSequenceScan{}, fmt.Errorf("%w: prior preview does not match this goal sequence", ErrTaskConflict)
		}
		if prior.AcceptedPrefix < prior.Total {
			previousItem := candidates[prior.AcceptedPrefix]
			if prior.TaskID != previousItem.TaskID || prior.CriterionID != previousItem.CriterionID {
				return goalSequenceScan{}, fmt.Errorf("%w: prior preview position does not match the sequence", ErrTaskConflict)
			}
		}
	}
	result := GoalNextTaskPreview{SequenceVersion: version, SequenceDigest: digest, Total: len(candidates), GoalTaskID: goalID, GoalRevision: revision, Status: goalNextListAccepted, ReviewOnly: true}
	var blocker *GoalProgressBlocker
	var admission *ReviewedTaskExecutionAdmission
	var admissionErr error
	var predecessor *TaskView
	for _, candidate := range candidates {
		current, err := service.GetTask(ctx, scope, candidate.TaskID)
		if err != nil {
			return goalSequenceScan{}, err
		}
		if current.WorkflowBinding != nil && !goalBindingModeMatches(current.WorkflowBinding, parallelV2) {
			return goalSequenceScan{}, ErrTaskConflict
		}
		accepted, err := checkAcceptedGoalCandidateMode(current, candidate.Plan, scope.StateDir, hash, parallelV2)
		if err != nil {
			return goalSequenceScan{}, err
		}
		if accepted {
			if parallelV2 {
				// V2 完成证据只属于实际准备、挂接与验收的原清单。
				// 在明确跨批次谱系合同前，不把异目标或异顺序的已完成项晋升为本次前缀。
				binding := current.WorkflowBinding
				if binding == nil || !binding.Attached || binding.PreparedGoalSequenceDigest != digest || binding.GoalSequenceDigest != digest {
					return goalSequenceScan{}, fmt.Errorf("%w: accepted task parallel V2 child belongs to a different goal sequence", ErrTaskConflict)
				}
				_, _, read, err := taskParallelOwnedReadV2(ctx, scope.StateDir, hash, current.Task)
				if err != nil {
					return goalSequenceScan{}, err
				}
				if read.Snapshot == nil || read.Snapshot.Created.GoalID != string(goalID) || read.Snapshot.Created.GoalRevision != revision || read.Snapshot.Created.GoalSequenceDigest != digest {
					return goalSequenceScan{}, fmt.Errorf("%w: accepted task parallel V2 child belongs to a different goal", ErrTaskConflict)
				}
			}
			result.AcceptedPrefix++
			predecessor = &current
			continue
		}
		// 清单可来自外部；必须以实际验收前缀而非文件声明限制待推进批次。
		if len(candidates)-result.AcceptedPrefix > goalNextMaxBatchCandidates {
			return goalSequenceScan{}, fmt.Errorf("%w: the unaccepted suffix exceeds %d items", ErrTaskConflict, goalNextMaxBatchCandidates)
		}
		result.TaskID, result.CriterionID, result.Status = candidate.TaskID, candidate.CriterionID, goalNextBlocked
		if current.Definition.IssueSource == nil && current.State == task.Active &&
			current.WorkflowBinding == nil && current.Workflow == nil && len(current.Assignments) == 0 {
			var checked ReviewedTaskExecutionAdmission
			if parallelV2 {
				checked, err = service.checkTaskParallelGoalAdmissionV2(ctx, scope, candidate.TaskID, candidate.Plan)
			} else {
				checked, err = service.CheckSingleTaskPlanAdmission(ctx, scope, candidate.TaskID, candidate.Plan)
			}
			switch {
			case err == nil:
				admission = &checked
				result.Status = goalNextReview
			case errors.Is(err, errTaskBudgetAsyncDelegation):
				// 继续完成前缀与目标版本重核，仅进度投影消费这个有界阻塞事实。
				admissionErr = err
				blocker = &GoalProgressBlocker{Reason: "request_budget_requires_no_async_delegation", TaskState: current.State}
			default:
				return goalSequenceScan{}, err
			}
		} else {
			blocker = describeGoalProgressBlocker(current)
			switch blocker.Reason {
			case "workflow_not_attached":
				var bindingErr error
				if parallelV2 {
					bindingErr = checkUnattachedGoalParallelBindingV2(scope, hash, current, candidate.Plan, digest)
				} else {
					bindingErr = checkUnattachedGoalBinding(scope, hash, current, candidate.Plan)
				}
				if bindingErr == nil {
					blocker.NextReview = &GoalProgressNextReview{Kind: "locate_prepared_start"}
				}
			case "workflow_requires_follow_up":
				if parallelV2 {
					break
				}
				if detail := goalWorkflowNextReview(current, candidate.Plan, digest); detail != nil {
					if matched, err := checkGoalCandidatePlan(current, candidate.Plan, scope.StateDir, hash); err == nil && matched {
						blocker.NextReview = detail
					}
				}
			}
		}
		break
	}
	latest, err := service.GetTask(ctx, scope, goalID)
	if err != nil {
		return goalSequenceScan{}, err
	}
	if latest.Revision != revision {
		return goalSequenceScan{}, ErrTaskConflict
	}
	if prior != nil && result.AcceptedPrefix < prior.AcceptedPrefix {
		return goalSequenceScan{}, fmt.Errorf("%w: previously accepted prefix no longer revalidates", ErrTaskConflict)
	}
	return goalSequenceScan{preview: result, candidates: candidates, blocker: blocker, admission: admission, predecessor: predecessor}, admissionErr
}

// describeGoalProgressBlocker 用当前核验读取的任务区分本地阻塞；不重读、改写或建议启动。
func describeGoalProgressBlocker(current TaskView) *GoalProgressBlocker {
	result := &GoalProgressBlocker{TaskState: current.State}
	if current.WorkflowBinding != nil {
		result.WorkflowID = current.WorkflowBinding.WorkflowID
	} else if current.Workflow != nil {
		result.WorkflowID = current.Workflow.WorkflowID
	}
	switch {
	case current.Definition.IssueSource != nil:
		result.Reason = "external_issue_task"
	case current.State == task.Completed:
		result.Reason = "completion_not_verified_for_reviewed_plan"
	case current.State != task.Active:
		result.Reason = "task_not_active"
	case current.WorkflowBinding != nil && !current.WorkflowBinding.Attached:
		result.Reason = "workflow_not_attached"
	case current.WorkflowBinding != nil || current.Workflow != nil:
		result.Reason = "workflow_requires_follow_up"
	case len(current.Assignments) != 0:
		result.Reason = "existing_run_assignment"
	default:
		result.Reason = "unknown"
	}
	return result
}

// goalWorkflowNextReview 只消费本次已投影的同一计划绑定；不提供可重放的审批指纹或写命令。
func goalWorkflowNextReview(current TaskView, anchor TaskPlanReviewAnchor, sequenceDigest string) *GoalProgressNextReview {
	b, w := current.WorkflowBinding, current.Workflow
	if b == nil || w == nil || !b.Attached || w.WorkflowID != b.WorkflowID || b.RecurringSeriesID != "" ||
		b.AuthorizedRevision != anchor.TaskRevision || b.DefinitionRevision != anchor.DefinitionRevision || b.ReviewedPlanDigest != anchor.Digest {
		return nil
	}
	var step string
	if w.ResumeIndex >= 0 && w.ResumeIndex < len(w.Steps) {
		step = w.Steps[w.ResumeIndex].ID
	}
	switch {
	case w.Finished && w.FinishState == workflow.RunStateCompleted:
		r := w.Verification
		if r != nil && r.ReviewRunID != "" && r.Evaluation.Verdict == contract.VerdictPassed &&
			r.Evaluation.AcceptanceDigest == current.Definition.AcceptanceDigest {
			return &GoalProgressNextReview{Kind: "inspect_task_acceptance", StepID: taskReviewStepID, RunID: r.ReviewRunID}
		}
		return &GoalProgressNextReview{Kind: "inspect_workflow_result"}
	case w.Finished:
		return &GoalProgressNextReview{Kind: "inspect_workflow_result"}
	case w.OperationLiveness == OperationInFlight:
		return nil
	case w.PendingReconcile != nil:
		return &GoalProgressNextReview{Kind: "inspect_pending_reconcile", StepID: step, RunID: w.PendingReconcile.RunID}
	case w.Phase == "operation_unknown" || len(w.RequiresReconcile) != 0:
		return &GoalProgressNextReview{Kind: "inspect_pending_reconcile", StepID: step}
	case w.Paused:
		return &GoalProgressNextReview{Kind: "inspect_workflow_pause", StepID: step}
	case w.PendingApproval != nil:
		return &GoalProgressNextReview{Kind: "inspect_pending_tool_approval", StepID: step, RunID: w.PendingApproval.RunID}
	case w.Phase == "waiting_human":
		return &GoalProgressNextReview{Kind: "inspect_workflow_acceptance", StepID: step}
	case w.Phase == "retry_required":
		return &GoalProgressNextReview{Kind: "inspect_failed_step", StepID: step}
	case w.Sequence == firstDispatchSequence && w.Phase == "ready" &&
		b.GoalSequenceDigest != "" && b.GoalSequenceDigest == sequenceDigest:
		return &GoalProgressNextReview{Kind: "locate_prepared_start"}
	default:
		return nil
	}
}

// decodeGoalPreviewCheckpoint 只接受当前预览的完整字段及合法位置；不信任调用者提供的验收事实。
func decodeGoalPreviewCheckpoint(raw []byte, prior *GoalNextTaskPreview) error {
	return decodeGoalPreviewCheckpointVersion(raw, prior, goalSequenceVersion)
}

func decodeGoalPreviewCheckpointVersion(raw []byte, prior *GoalNextTaskPreview, version int) error {
	invalid := fmt.Errorf("%w: expected a complete versioned next-preview checkpoint", ErrTaskConflict)
	if len(raw) == 0 || len(raw) > TaskPlannerCandidateMaxBytes || !utf8.Valid(raw) {
		return invalid
	}
	canonical, err := canonicaljson.Marshal(json.RawMessage(raw))
	if err != nil || json.Unmarshal(canonical, prior) != nil {
		return invalid
	}
	typed, err := canonicaljson.Marshal(prior)
	if err != nil || !bytes.Equal(canonical, typed) || prior.SequenceVersion != version || !prior.ReviewOnly ||
		!validIssueDigest(prior.SequenceDigest) || prior.Total < 1 || prior.Total > goalSequenceMaxCandidates ||
		prior.AcceptedPrefix < 0 || prior.AcceptedPrefix > prior.Total {
		return invalid
	}
	if prior.AcceptedPrefix == prior.Total {
		if prior.Status != goalNextListAccepted || prior.TaskID != "" || prior.CriterionID != "" {
			return invalid
		}
	} else if (prior.Status != goalNextBlocked && prior.Status != goalNextReview) || prior.TaskID == "" || prior.CriterionID == "" {
		return invalid
	}
	return nil
}

// checkAcceptedGoalCandidate 在 GetTask 已重验验收的基础上，用实际绑定的定义制品重算计划证据。
func checkAcceptedGoalCandidate(current TaskView, anchor TaskPlanReviewAnchor, stateDir, hash string) (bool, error) {
	return checkAcceptedGoalCandidateMode(current, anchor, stateDir, hash, false)
}

func checkAcceptedGoalCandidateMode(current TaskView, anchor TaskPlanReviewAnchor, stateDir, hash string, parallelV2 bool) (bool, error) {
	if current.Definition.IssueSource != nil || current.State != task.Completed || current.Completion == nil {
		return false, nil
	}
	return checkGoalCandidatePlanMode(current, anchor, stateDir, hash, parallelV2)
}

// checkGoalCandidatePlan 以实际绑定的定义制品重核单项计划，不推断该任务已经运行或验收。
func checkGoalCandidatePlan(current TaskView, anchor TaskPlanReviewAnchor, stateDir, hash string) (bool, error) {
	return checkGoalCandidatePlanMode(current, anchor, stateDir, hash, false)
}

func checkGoalCandidatePlanMode(current TaskView, anchor TaskPlanReviewAnchor, stateDir, hash string, parallelV2 bool) (bool, error) {
	binding := current.WorkflowBinding
	if binding == nil || !goalBindingModeMatches(binding, parallelV2) ||
		binding.AuthorizedRevision != anchor.TaskRevision || binding.DefinitionRevision != anchor.DefinitionRevision ||
		binding.ReviewedPlanDigest != anchor.Digest {
		return false, nil
	}
	definition, err := readWorkflowDefinitionArtifact(stateDir, hash, taskWorkflowDefinitionRef(*binding))
	if err != nil {
		return false, err
	}
	if err := validateDeliveryPlan(current.Task, &definition); err != nil {
		return false, err
	}
	return true, nil
}

// decodeGoalNextCandidates 只接受有界顺序清单，拒绝成员别名、重复任务、自引用、未知标准和缺失审阅锚点。
func decodeGoalNextCandidates(raw []byte, goalID TaskID, criteria map[string]bool) ([]goalNextCandidate, error) {
	invalid := fmt.Errorf("%w: expected a bounded list of distinct local tasks with reviewed plan anchors and goal criteria", ErrTaskConflict)
	if len(raw) == 0 || len(raw) > TaskPlannerCandidateMaxBytes || !utf8.Valid(raw) {
		return nil, invalid
	}
	canonical, err := canonicaljson.Marshal(json.RawMessage(raw))
	if err != nil {
		return nil, invalid
	}
	var input struct {
		Candidates []goalNextCandidate `json:"candidates"`
	}
	if err := json.Unmarshal(canonical, &input); err != nil || len(input.Candidates) == 0 {
		return nil, invalid
	}
	if len(input.Candidates) > goalSequenceMaxCandidates {
		return nil, fmt.Errorf("%w: goal sequence exceeds %d total items", ErrTaskConflict, goalSequenceMaxCandidates)
	}
	typed, err := canonicaljson.Marshal(input)
	if err != nil || !bytes.Equal(typed, canonical) {
		return nil, invalid
	}
	seen := map[TaskID]bool{goalID: true}
	for _, item := range input.Candidates {
		if !taskPlannerTextAllowed(string(item.TaskID)) || seen[item.TaskID] || !criteria[item.CriterionID] ||
			item.Plan.TaskRevision == 0 || item.Plan.DefinitionRevision == 0 || !validIssueDigest(item.Plan.Digest) {
			return nil, invalid
		}
		seen[item.TaskID] = true
	}
	return input.Candidates, nil
}
