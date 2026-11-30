// [INPUT]: 工作区 Task SQLite、绑定的工作流链和已关联的 Run Journal。
// [OUTPUT]: 分页时间线携带持久锚点与来源缺口。
// [POS]: 只读应用门面。仅通过校验的运行可跳转。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 本文件把持久任务相关的事实投影成可追溯的时间线。
// Author: fxbin
package app

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/task"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
	"github.com/fxbin/cairn/internal/ports"
)

// taskTimelinePageSize 限制每次跨桌面桥接传输的事件条数。
const taskTimelinePageSize = 50

// ErrTaskTimelineCursor 表示上一页的锚点已无法在当前任务中核验。
var ErrTaskTimelineCursor = errors.New("task timeline cursor is no longer available")

// TaskTimelineEntry 保存事件类型与原链锚点。仅返回经过选择的元数据。
type TaskTimelineEntry struct {
	ID          string       `json:"id"`
	Source      string       `json:"source"`
	Kind        string       `json:"kind"`
	At          time.Time    `json:"at"`
	Sequence    uint64       `json:"sequence"`
	EventHash   string       `json:"event_hash,omitempty"`
	WorkflowID  string       `json:"workflow_id,omitempty"`
	RunID       domain.RunID `json:"run_id,omitempty"`
	SessionID   string       `json:"session_id,omitempty"`
	OperationID string       `json:"operation_id,omitempty"`
	Step        string       `json:"step,omitempty"`
	Attempt     int          `json:"attempt,omitempty"`
	State       string       `json:"state,omitempty"`
	Artifact    string       `json:"artifact_sha256,omitempty"`
}

// TaskTimelineGap 标记未能核验或尚未出现的来源。
type TaskTimelineGap struct {
	Source string                     `json:"source"`
	Reason contract.TaskContextReason `json:"reason"`
}

// TaskTimelinePage 以最新记录开头。NextCursor 指向本页最后一条持久记录。
type TaskTimelinePage struct {
	Entries    []TaskTimelineEntry `json:"entries"`
	Gaps       []TaskTimelineGap   `json:"gaps"`
	NextCursor string              `json:"next_cursor,omitempty"`
}

// TaskTimeline 查询指定任务的持久历史，不扫描无关 Run，也不持久化投影。
func (Service) TaskTimeline(ctx context.Context, scope TaskScope, id TaskID, cursor string) (TaskTimelinePage, error) {
	current, assignments, scope, hash, err := readTaskContextRecord(ctx, scope, id)
	if err != nil {
		return TaskTimelinePage{}, err
	}
	prefix := "task:" + string(id) + ":"
	page := TaskTimelinePage{
		Entries: []TaskTimelineEntry{{ID: prefix + "created", Source: "task", Kind: "task_created", At: current.CreatedAt, Sequence: 1}},
		Gaps:    []TaskTimelineGap{},
	}
	refs := make([]taskContextRunRef, 0, len(assignments))
	for index := range assignments {
		assignment := &assignments[index]
		page.Entries = append(page.Entries, TaskTimelineEntry{
			ID: prefix + "assignment:" + assignment.ID, Source: "task", Kind: "task_assigned",
			At: assignment.CreatedAt, Sequence: assignment.Revision, SessionID: assignment.SessionID,
		})
		refs = append(refs, taskContextRunRef{runID: assignment.RunID, assignment: assignment})
	}

	var completed bool
	if current.WorkflowBinding != nil {
		workflowRefs, verified := page.addTimelineWorkflow(ctx, scope.StateDir, hash, current)
		refs = append(refs, workflowRefs...)
		completed = verified
	}
	manualCompletion := page.addTimelineRuns(ctx, scope.StateDir, hash, current, refs)
	if current.WorkflowBinding == nil {
		completed = manualCompletion
	}
	if err := ctx.Err(); err != nil {
		return TaskTimelinePage{}, err
	}
	if current.State == task.Completed {
		if completed && current.Completion != nil && len(current.Progress.Remaining) == 0 {
			entry := TaskTimelineEntry{
				ID: prefix + "accepted", Source: "task", Kind: "task_accepted", At: current.UpdatedAt,
				Sequence: current.Revision, RunID: current.Completion.RunID,
			}
			if ref := current.Completion.EvidenceRef; ref != nil {
				entry.Artifact = timelineDigest(ref.SHA256)
			}
			page.Entries = append(page.Entries, entry)
		} else {
			page.addTimelineGap(string(id), contract.TaskReasonCompletionAnchorMismatch)
		}
	}
	return page.timelineSlice(cursor, prefix)
}

// addTimelineGap 保留失效来源的安全标识，不携带底层错误原文。
func (page *TaskTimelinePage) addTimelineGap(source string, reason contract.TaskContextReason) {
	page.Gaps = append(page.Gaps, TaskTimelineGap{Source: source, Reason: reason})
}

// addTimelineWorkflow 先核对实例与冻结定义，再提取事件、尝试引用及显式验收。
func (page *TaskTimelinePage) addTimelineWorkflow(ctx context.Context, stateDir, hash string, current task.Task) ([]taskContextRunRef, bool) {
	binding := current.WorkflowBinding
	if !binding.Attached {
		page.addTimelineGap(binding.WorkflowID, contract.TaskReasonBindingNotAttached)
		return nil, false
	}
	snapshot, events, err := loadTaskWorkflowHistory(ctx, stateDir, hash, current)
	if err != nil {
		page.addTimelineGap(binding.WorkflowID, taskContextLoadFailure(err))
		return nil, false
	}
	if validateTaskWorkflowSnapshot(current, snapshot) != nil {
		page.addTimelineGap(binding.WorkflowID, contract.TaskReasonBindingMismatch)
		return nil, false
	}
	definition, err := verificationBoundDefinition(stateDir, hash, snapshot)
	if err != nil || validateTaskWorkflowDefinition(current, &definition) != nil {
		page.addTimelineGap(binding.WorkflowID, contract.TaskReasonDefinitionMismatch)
		return nil, false
	}
	for _, event := range events {
		page.Entries = append(page.Entries, timelineWorkflowEntry(event, binding.DefinitionArtifact.SHA256))
	}
	_, refs, _ := taskContextWorkflow(current, snapshot)
	if current.State != task.Completed {
		return refs, false
	}
	execution := workflowExecution{stateDir: stateDir, workspaceHash: hash, definition: &definition}
	view, err := execution.workflowStatusViewForTask(ctx, snapshot, &current)
	return refs, err == nil && view.TaskState == string(task.Completed)
}

// addTimelineRuns 验证每条引用。独立 Run 的损坏不会遮蔽其他来源的历史。
func (page *TaskTimelinePage) addTimelineRuns(ctx context.Context, stateDir, hash string, current task.Task, refs []taskContextRunRef) bool {
	if len(refs) == 0 {
		return false
	}
	journal, err := openReadOnlyJournalContext(ctx, stateDir, hash)
	if err != nil {
		page.addTimelineGap("run_journal", contract.TaskReasonJournalUnavailable)
		return false
	}
	defer journal.Close()
	var completed bool
	for index, ref := range refs {
		run, events, failure := timelineReadRun(ctx, journal, hash, ref)
		if failure != "" {
			page.addTimelineGap(string(ref.runID), failure)
			continue
		}
		for _, event := range events {
			if entry, ok := timelineRunEntry(run.SessionID, event); ok {
				if ref.attempt != nil {
					entry.WorkflowID = current.WorkflowBinding.WorkflowID
				}
				page.Entries = append(page.Entries, entry)
			}
		}
		if index == len(refs)-1 && ref.assignment != nil && current.State == task.Completed {
			completed = taskContextAssignmentCompletion(current, *ref.assignment, run, events, stateDir, hash) != nil
		}
	}
	return completed
}

// timelineReadRun 复用尝试锚点、分配身份与 Journal 哈希链校验。
func timelineReadRun(ctx context.Context, journal ports.Journal, hash string, ref taskContextRunRef) (domain.RunProjection, []domain.Event, contract.TaskContextReason) {
	if ref.attempt != nil {
		run, events, err := readWorkflowAttempt(ctx, journal, hash, workflowAttemptSession(ref.session, ref.kind), *ref.attempt)
		if err != nil {
			if errors.Is(err, ErrWorkflowAttemptUnconfirmed) {
				return domain.RunProjection{}, nil, contract.TaskReasonRunMissing
			}
			return domain.RunProjection{}, nil, contract.TaskReasonJournalChainInvalid
		}
		return run, events, ""
	}
	events, err := journal.Load(ctx, ref.runID)
	if err != nil {
		return domain.RunProjection{}, nil, contract.TaskReasonJournalChainInvalid
	}
	if len(events) == 0 {
		return domain.RunProjection{}, nil, contract.TaskReasonRunMissing
	}
	run, err := domain.Replay(events)
	if err != nil {
		return domain.RunProjection{}, nil, contract.TaskReasonJournalChainInvalid
	}
	if taskContextAssignmentMismatch(run, events, ref.assignment, hash) {
		return domain.RunProjection{}, nil, contract.TaskReasonBindingMismatch
	}
	return run, events, ""
}

// timelineSlice 对同一时间的事件按来源、实例和链序号排序。游标绑定任务和持久事件 ID。
func (page TaskTimelinePage) timelineSlice(cursor, prefix string) (TaskTimelinePage, error) {
	slices.SortFunc(page.Entries, func(left, right TaskTimelineEntry) int {
		if order := right.At.Compare(left.At); order != 0 {
			return order
		}
		if order := strings.Compare(left.Source, right.Source); order != 0 {
			return order
		}
		if left.Sequence != right.Sequence {
			if left.Sequence > right.Sequence {
				return -1
			}
			return 1
		}
		return strings.Compare(left.ID, right.ID)
	})
	if cursor != "" {
		index := slices.IndexFunc(page.Entries, func(entry TaskTimelineEntry) bool { return prefix+entry.ID == cursor })
		if index < 0 {
			return TaskTimelinePage{}, ErrTaskTimelineCursor
		}
		page.Entries = page.Entries[index+1:]
	}
	if len(page.Entries) > taskTimelinePageSize {
		page.Entries = page.Entries[:taskTimelinePageSize]
		page.NextCursor = prefix + page.Entries[taskTimelinePageSize-1].ID
	}
	return page, nil
}

// timelineWorkflowEntry 摘取冻结定义、步骤尝试与人工决定的元数据。
func timelineWorkflowEntry(event workflow.Event, definitionSHA string) TaskTimelineEntry {
	entry := TaskTimelineEntry{
		ID: "workflow:" + string(event.WorkflowID) + ":" + event.EventHash, Source: "workflow", Kind: string(event.Type),
		At: event.OccurredAt, Sequence: event.Seq, EventHash: event.EventHash, WorkflowID: string(event.WorkflowID),
	}
	// 工作流已回放并检查负载。这里只投影固定字段。
	switch event.Type {
	case workflow.EventRunCreated:
		entry.Artifact = timelineDigest(definitionSHA)
	case workflow.EventStepStarted:
		var data workflow.StepStartedPayload
		_ = json.Unmarshal(event.Payload, &data)
		entry.Step, entry.Attempt = data.StepID, data.Attempt
	case workflow.EventStepFinished:
		var data workflow.StepFinishedPayload
		_ = json.Unmarshal(event.Payload, &data)
		entry.Step, entry.Attempt, entry.State = data.StepID, data.Attempt, string(data.State)
		entry.Artifact = timelineDigest(data.Output.SHA)
	case workflow.EventGateDecided:
		var data workflow.GateDecidedPayload
		_ = json.Unmarshal(event.Payload, &data)
		entry.Step, entry.Attempt, entry.State = data.StepID, data.Attempt, data.Decision
	case workflow.EventRetryAuthorized:
		var data workflow.RetryPayload
		_ = json.Unmarshal(event.Payload, &data)
		entry.Step, entry.Attempt = data.FailedStepID, data.FailedAttempt
	case workflow.EventRunFinished:
		var data workflow.RunFinishedPayload
		_ = json.Unmarshal(event.Payload, &data)
		entry.State = data.State
	}
	return entry
}

// timelineRunEntry 把 Run 历程限制为生命周期、工具、安全决定及验证事件。
func timelineRunEntry(session string, event domain.Event) (TaskTimelineEntry, bool) {
	entry := TaskTimelineEntry{
		ID: "run:" + string(event.RunID) + ":" + event.EventHash, Source: "run", Kind: string(event.Type),
		At: event.OccurredAt, Sequence: event.Seq, EventHash: event.EventHash, RunID: event.RunID, SessionID: session,
	}
	switch event.Type {
	case domain.EventRunCreated, domain.EventRunStarted, domain.EventRunResumed, domain.EventRunCancelRequested,
		domain.EventRunCompleted, domain.EventRunFailed, domain.EventRunCancelled,
		domain.EventToolCallProposed, domain.EventVerificationCommandProposed, domain.EventPolicyDecided,
		domain.EventApprovalRequested, domain.EventApprovalGranted, domain.EventApprovalDenied,
		domain.EventOperationStarted, domain.EventOperationSucceeded, domain.EventOperationFailed,
		domain.EventOperationCancelled, domain.EventOperationReconciled, domain.EventToolResultAppended,
		domain.EventVerificationStarted, domain.EventVerificationFinished, domain.EventSubagentDelegated, domain.EventSubagentCompleted:
	default:
		return TaskTimelineEntry{}, false
	}
	if event.OperationID != nil {
		entry.OperationID = string(*event.OperationID)
	}
	switch event.Type {
	case domain.EventVerificationFinished:
		var data domain.VerificationFinishedPayload
		_ = json.Unmarshal(event.Payload, &data)
		entry.State = "failed"
		if data.OK {
			entry.State = "passed"
		}
		var ref contract.Ref
		if json.Unmarshal(data.EvidenceRef, &ref) == nil {
			entry.Artifact = timelineDigest(ref.SHA256)
		}
	case domain.EventOperationSucceeded, domain.EventOperationFailed, domain.EventOperationCancelled, domain.EventToolResultAppended:
		var data struct {
			ResultRef contract.Ref `json:"result_ref"`
		}
		if json.Unmarshal(event.Payload, &data) == nil {
			entry.Artifact = timelineDigest(data.ResultRef.SHA256)
		}
	}
	return entry, true
}

// timelineDigest 只接受内容寻址摘要，旧制品协议中的路径或摘要文本不跨界面传输。
func timelineDigest(value string) string {
	digest := strings.TrimPrefix(value, "sha256:")
	if len(digest) != 64 {
		return ""
	}
	if _, err := hex.DecodeString(digest); err != nil {
		return ""
	}
	return value
}
