// [INPUT]: 原独立 schema7 真实待人审证据、显式已关闭宿主选择、准确人类接受并完成选择。
// [OUTPUT]: 专属真实 Task3→4 单次验收 CAS 及独立原证据/已验收 Task4 冷读，不改 Goal 或工作流。
// [POS]: 不调用模型、命令、宿主执行/恢复或通用验收；工具批准不作为人工接受。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/capabilities/task"
	tasksqlite "github.com/fxbin/cairn/internal/capabilities/task/sqlite"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
	"github.com/fxbin/cairn/internal/runtime/artifact"
)

// WorkerDecisionThroughReviewBoundedAcceptanceRunV3 仅显示实际已验证 Run 锚点和次数，不携带模型消息、工具参数或凭据。
type WorkerDecisionThroughReviewBoundedAcceptanceRunV3 struct {
	StepID           string             `json:"step_id"`
	RunID            domain.RunID       `json:"run_id"`
	CreationAnchor   workflow.RunAnchor `json:"creation_anchor"`
	RunHead          workflow.RunAnchor `json:"run_head"`
	ModelRequests    uint64             `json:"model_requests"`
	PhysicalRequests uint64             `json:"physical_requests"`
	OutputRef        contract.Ref       `json:"output_ref"`
}

// WorkerDecisionThroughReviewBoundedAcceptanceReviewV3 固定原待人工接受坐标及真实独立报告；不授予任何权限。
type WorkerDecisionThroughReviewBoundedAcceptanceReviewV3 struct {
	Version                  int                                                 `json:"version"`
	TaskID                   TaskID                                              `json:"task_id"`
	TaskRevision             uint64                                              `json:"task_revision"`
	GoalID                   TaskID                                              `json:"goal_id"`
	GoalRevision             uint64                                              `json:"goal_revision"`
	WorkflowID               workflow.ID                                         `json:"workflow_id"`
	WorkflowHeadSequence     uint64                                              `json:"workflow_head_sequence"`
	WorkflowHeadHash         string                                              `json:"workflow_head_hash"`
	ExecutionDigest          string                                              `json:"execution_digest"`
	GoalSequenceDigest       string                                              `json:"goal_sequence_digest"`
	StateScopeHash           string                                              `json:"state_scope_hash"`
	WorkspaceHash            string                                              `json:"workspace_hash"`
	LaunchReviewDigest       string                                              `json:"launch_review_digest"`
	ProviderReviewDigest     string                                              `json:"provider_review_digest"`
	PriorTaskDigest          string                                              `json:"prior_task_digest"`
	GoalDigest               string                                              `json:"goal_digest"`
	PriorTaskUpdatedAt       time.Time                                           `json:"prior_task_updated_at"`
	HostID                   string                                              `json:"host_id"`
	HostLaunch               workflow.HostLaunchRecordV1                         `json:"host_launch"`
	HostClosed               bool                                                `json:"host_closed"`
	ReportRef                contract.Ref                                        `json:"report_ref"`
	Evidence                 task.Evidence                                       `json:"evidence"`
	Report                   WorkflowVerificationReport                          `json:"report"`
	VerificationDigest       string                                              `json:"verification_digest"`
	ResearchProvenanceDigest string                                              `json:"research_provenance_digest"`
	WorkspaceObservation     string                                              `json:"workspace_observation"`
	ExecutionEvidenceDigest  string                                              `json:"execution_evidence_digest"`
	ReviewerTerminalAt       time.Time                                           `json:"reviewer_terminal_at"`
	Runs                     []WorkerDecisionThroughReviewBoundedAcceptanceRunV3 `json:"runs"`
	Remaining                []string                                            `json:"remaining"`
	MarkerSHA256             string                                              `json:"marker_sha256"`
	MarkerBytes              int64                                               `json:"marker_bytes"`
	RunCount                 uint64                                              `json:"run_count"`
	ActualModelRequests      uint64                                              `json:"actual_model_requests"`
	VisibleStatus            string                                              `json:"visible_status"`
	GrantPin                 workflow.BoundedWorkflowOperationGrantPinV2         `json:"grant_pin"`
	GrantEventHashes         [2]string                                           `json:"grant_event_hashes"`
	ReviewDigest             string                                              `json:"review_digest"`
}

// WorkerDecisionThroughReviewBoundedAcceptanceDecisionV3 仅表示明确人类选择同时接受此报告并完成此任务。
type WorkerDecisionThroughReviewBoundedAcceptanceDecisionV3 struct {
	Review            WorkerDecisionThroughReviewBoundedAcceptanceReviewV3 `json:"review"`
	AcceptAndComplete bool                                                 `json:"accept_and_complete"`
	Reason            string                                               `json:"reason"`
	AcceptedAt        time.Time                                            `json:"accepted_at"`
}

// WorkerDecisionThroughReviewBoundedAcceptanceResultV3 仅在真实 Task4 和原证据冷读都成功时构造。
// Review 仍是被接受的历史审阅；外层字段才表示当前 Task 终态。
type WorkerDecisionThroughReviewBoundedAcceptanceResultV3 struct {
	Version          int                                                  `json:"version"`
	Review           WorkerDecisionThroughReviewBoundedAcceptanceReviewV3 `json:"review"`
	Acceptance       task.WorkerDecisionThroughReviewAcceptanceV1         `json:"acceptance"`
	TaskID           TaskID                                               `json:"task_id"`
	TaskRevision     uint64                                               `json:"task_revision"`
	TaskState        task.State                                           `json:"task_state"`
	TaskDigest       string                                               `json:"task_digest"`
	GoalID           TaskID                                               `json:"goal_id"`
	GoalRevision     uint64                                               `json:"goal_revision"`
	AcceptedPrefix   int                                                  `json:"accepted_prefix"`
	Total            int                                                  `json:"total"`
	HumanAccepted    bool                                                 `json:"human_accepted"`
	TaskCompleted    bool                                                 `json:"task_completed"`
	GoalAdvanced     bool                                                 `json:"goal_advanced"`
	WorkflowFinished bool                                                 `json:"workflow_finished"`
	CommitRecovered  bool                                                 `json:"commit_recovered,omitempty"`
}

// decisionThroughReviewBoundedAcceptanceDigestV3 固定只读完整审阅而不包含自身摘要。
func decisionThroughReviewBoundedAcceptanceDigestV3(v WorkerDecisionThroughReviewBoundedAcceptanceReviewV3) (string, error) {
	v.ReviewDigest = ""
	return canonicaljson.Fingerprint("cairn-app-worker-decision-through-review-bounded-acceptance-v3", v)
}

// decisionThroughReviewBoundedAcceptanceDecisionDigestV3 拒绝模糊决定、原证据替换和不合法的人审理由/时间。
func decisionThroughReviewBoundedAcceptanceDecisionDigestV3(v WorkerDecisionThroughReviewBoundedAcceptanceDecisionV3) (string, error) {
	r := v.Review
	d, e := decisionThroughReviewBoundedAcceptanceDigestV3(r)
	if e != nil || !validIssueDigest(r.ReviewDigest) || d != r.ReviewDigest || r.Version != 3 || r.TaskRevision != 3 || r.GoalRevision != 1 || r.WorkflowHeadSequence != 29 ||
		r.VisibleStatus != "waiting_human" || !r.HostClosed || !v.AcceptAndComplete || v.Reason == "" || len(v.Reason) > 1024 || strings.TrimSpace(v.Reason) != v.Reason ||
		!utf8.ValidString(v.Reason) || strings.ContainsFunc(v.Reason, unicode.IsControl) || string(contract.Redact([]byte(v.Reason))) != v.Reason ||
		v.AcceptedAt.IsZero() || v.AcceptedAt.Location() != time.UTC || r.PriorTaskUpdatedAt.IsZero() || r.ReviewerTerminalAt.IsZero() ||
		!v.AcceptedAt.After(r.PriorTaskUpdatedAt) || v.AcceptedAt.Before(r.ReviewerTerminalAt) {
		return "", ErrTaskConflict
	}
	return canonicaljson.Fingerprint("cairn-app-worker-decision-through-review-bounded-acceptance-decision-v3", v)
}

// decisionThroughReviewBoundedAcceptanceReceiptV3 只把已核实际审阅及明确选择转为专属 Task 行凭据。
func decisionThroughReviewBoundedAcceptanceReceiptV3(v WorkerDecisionThroughReviewBoundedAcceptanceDecisionV3) (task.WorkerDecisionThroughReviewAcceptanceV1, error) {
	d, e := decisionThroughReviewBoundedAcceptanceDecisionDigestV3(v)
	if e != nil {
		return task.WorkerDecisionThroughReviewAcceptanceV1{}, e
	}
	r := v.Review
	return task.WorkerDecisionThroughReviewAcceptanceV1{Version: 2, TaskID: r.TaskID, TaskRevision: r.TaskRevision, PriorTaskDigest: r.PriorTaskDigest, PriorTaskUpdatedAt: r.PriorTaskUpdatedAt,
		GoalID: r.GoalID, GoalRevision: r.GoalRevision, GoalDigest: r.GoalDigest, GoalSequenceDigest: r.GoalSequenceDigest, WorkspaceHash: r.WorkspaceHash, StateScopeHash: r.StateScopeHash,
		WorkflowID: string(r.WorkflowID), WorkflowHeadSequence: r.WorkflowHeadSequence, WorkflowHeadHash: r.WorkflowHeadHash, LaunchReviewDigest: r.LaunchReviewDigest, ExecutionDigest: r.ExecutionDigest,
		WorkspaceObservation: r.WorkspaceObservation, VerificationDigest: r.VerificationDigest, ResearchProvenanceDigest: r.ResearchProvenanceDigest, ReviewDigest: r.ReviewDigest, DecisionDigest: d,
		Accepted: true, Reason: v.Reason, AcceptedAt: v.AcceptedAt, Evidence: r.Evidence}, nil
}

// decisionThroughReviewBoundedAcceptanceHostV3 只读原宿主确切关闭标志、冻结选择及原无待决 Run。
// 关闭标志不证明 PID 活性；提交者另持原 instance/workspace 排他锁，不创建宿主。
func (service Service) decisionThroughReviewBoundedAcceptanceHostV3(ctx context.Context, a workerDecisionDeliveryBoundedTaskArtifactsV3, ev WorkerDecisionThroughReviewBoundedEvidenceV3, hostID string) (workflow.HostLaunchRecordV1, error) {
	var zero workflow.HostLaunchRecordV1
	if !ValidRuntimeHostControlID(hostID) {
		return zero, ErrTaskConflict
	}
	store, e := openWorkflowStoreReadOnly(a.Scope.StateDir, a.WorkspaceHash)
	if e != nil {
		return zero, e
	}
	r, e := store.ReadTaskParallelDecisionDeliveryV3(ctx, a.Review.WorkflowID, a.DefinitionJSON)
	if x := store.Close(); e != nil || x != nil {
		return zero, errors.Join(e, x)
	}
	s := r.Snapshot
	if s == nil || s.HeadSeq != 29 || s.HeadHash != ev.HeadHash || s.WorkflowID != ev.WorkflowID || s.Created.ExecutionDigest != ev.ExecutionDigest || s.Created.IdentityV3(s.WorkspaceHash) != a.Review.Identity || s.Created.GrantPin != ev.GrantPin ||
		s.Created.HostLaunch.LaunchSHA256 != taskParallelEvidenceDigestV2([]byte("cairn-host-launch-v1:"+hostID)) || s.Created.HostLaunch.PreparedRevision != 2 {
		return zero, ErrTaskUnverified
	}
	status, e := service.InspectRuntimeHostService(ctx, a.Scope.Workspace, a.Scope.StateDir, hostID, 0)
	want := RuntimeHostSelectedTask{Task: a.Task.ID, Revision: s.Created.HostLaunch.PreparedRevision, Workflow: string(s.WorkflowID), DefinitionRevision: a.DefinitionRef.Revision}
	if e != nil || status.HostID != hostID || !status.CloseRecorded || status.StopRequestRecorded || status.ScopeRecorded || status.SlotStopSupported || len(status.Slots) != 0 ||
		status.SupervisorExitCode != nil || status.SelectedTask == nil || *status.SelectedTask != want {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	j, e := openReadOnlyJournalContext(ctx, a.Scope.StateDir, a.WorkspaceHash)
	if e != nil {
		return zero, e
	}
	active, e := j.NonTerminalRuns(ctx, a.WorkspaceHash)
	if x := j.Close(); e != nil || x != nil || len(active) != 0 {
		return zero, errors.Join(ErrTaskUnverified, e, x)
	}
	return s.Created.HostLaunch, nil
}

// decisionThroughReviewBoundedAcceptanceGrantV3 只确认原两槽消费，拒绝额外授权事件或不匹配的证据。
func decisionThroughReviewBoundedAcceptanceGrantV3(ctx context.Context, a workerDecisionDeliveryBoundedTaskArtifactsV3, ev WorkerDecisionThroughReviewBoundedEvidenceV3) ([2]string, error) {
	var z [2]string
	_, events, e := readBoundedWorkflowGrantEvidenceV2(ctx, a.Scope.StateDir, a.WorkspaceHash, ev.WorkflowID, ev.GrantPin)
	if e != nil || len(events) != 2 {
		return z, errors.Join(ErrTaskUnverified, e)
	}
	want := [2]string{ev.WriterApproval.GrantEventHash, ev.ProgramApproval.GrantEventHash}
	for i, event := range events {
		if event.Consumption == nil || event.Sequence != uint64(i+1) || event.EventHash != want[i] {
			return z, ErrTaskUnverified
		}
	}
	return want, nil
}

// decisionThroughReviewBoundedAcceptanceProofV3 将真实原运行证据与当前实际任务生命周期分开；仅已接受读者使用原冻结语义对照。
func (service Service) decisionThroughReviewBoundedAcceptanceProofV3(ctx context.Context, scope TaskScope, handoff []byte, launch WorkerDecisionThroughReviewBoundedLaunchReviewV3, hostID string, a workerDecisionDeliveryBoundedTaskArtifactsV3, accepted bool) (WorkerDecisionThroughReviewBoundedAcceptanceReviewV3, error) {
	var zero WorkerDecisionThroughReviewBoundedAcceptanceReviewV3
	ev, e := service.readDecisionThroughReviewBoundedHistoryV3(ctx, scope, handoff, launch, a)
	if e != nil {
		return zero, e
	}
	if ev.Sequence != 29 || ev.Phase != "waiting_human" || ev.HumanAccepted || ev.TaskCompleted || ev.GoalAdvanced || ev.ActualModelRequests != 6 || len(ev.Runs) != 5 ||
		ev.WorkflowID != a.Review.WorkflowID || ev.TaskID != a.Task.ID || ev.TaskRevision != 3 || ev.GoalID != a.Goal.ID || ev.GoalRevision != 1 ||
		ev.VerificationDigest != ev.ReportRef.SHA256 || ev.ReportRef.MediaType != "application/json" || ev.ReportRef.TruncatedPreview != "" {
		return zero, ErrTaskUnverified
	}
	grantHashes, e := decisionThroughReviewBoundedAcceptanceGrantV3(ctx, a, ev)
	if e != nil {
		return zero, e
	}
	host, e := service.decisionThroughReviewBoundedAcceptanceHostV3(ctx, a, ev, hostID)
	if e != nil {
		return zero, e
	}
	prior := a.Task
	if accepted {
		prior, e = task.WorkerDecisionThroughReviewBoundedPriorTaskV3(a.Task)
		if e != nil {
			return zero, e
		}
	}
	priorDigest, e := task.WorkerDecisionDeliveryTaskDigestV3(prior)
	goalDigest, e2 := task.WorkerDecisionDeliveryTaskDigestV3(a.Goal)
	if e != nil || e2 != nil || prior.Revision != 3 || prior.Progress.Summary != "" || !slices.Equal(prior.Progress.Remaining, prior.Definition.Acceptance) || len(prior.Progress.Remaining) != 1 ||
		a.Goal.State != task.Active || a.Goal.Completion != nil || a.Goal.Revision != 1 {
		return zero, errors.Join(ErrTaskConflict, e, e2)
	}
	ab := artifact.Store{Root: manifestArtifactRoot(a.Scope.StateDir, a.WorkspaceHash)}
	raw, e := decisionThroughReviewBoundedReadArtifactV3(&ab, ev.ReportRef, 64<<10)
	var report DecisionThroughReviewBoundedReportV3
	if e != nil || contract.DecodeToolArguments(raw, &report) != nil || report.Version != 3 || report.GrantPin != ev.GrantPin || report.ExecutionDigest != ev.ExecutionDigest || report.Delivery != ev.Delivery ||
		report.Report.Evaluation.Verdict != contract.VerdictPassed || report.Report.Evaluation.AcceptanceDigest != prior.Definition.AcceptanceDigest ||
		len(remainingAfterWorkflowAcceptance(prior.Definition, prior.Progress.Remaining, report.Report.Evaluation)) != 0 {
		return zero, ErrTaskUnverified
	}
	canonical, e := canonicaljson.Marshal(report)
	if e != nil || !bytes.Equal(raw, canonical) || !bytes.Equal(raw, contract.RedactJSON(raw)) {
		return zero, ErrStateCorrupt
	}
	var runs []WorkerDecisionThroughReviewBoundedAcceptanceRunV3
	seen := map[domain.RunID]bool{}
	roles := []string{"research-a", "research-b", "worker", "program", "review"}
	var physical uint64
	for index, r := range ev.Runs {
		want := decisionThroughReviewRoleAllowanceV2(roles[index])
		n := uint64(len(r.PhysicalRequests))
		if r.StepID != roles[index] || r.RunID == "" || seen[r.RunID] || r.ModelRequests != want || n != want || uint64(len(r.Dispatches)) != want || uint64(len(r.PhysicalReceiptRefs)) != want {
			return zero, ErrTaskUnverified
		}
		seen[r.RunID] = true
		physical += n
		runs = append(runs, WorkerDecisionThroughReviewBoundedAcceptanceRunV3{StepID: r.StepID, RunID: r.RunID, CreationAnchor: r.CreationAnchor, RunHead: r.RunHead, ModelRequests: r.ModelRequests, PhysicalRequests: n, OutputRef: r.Output})
	}
	if physical != 6 || report.Report.WorkerRunID != runs[2].RunID || report.Report.ProgramRunID != runs[3].RunID || report.Report.ReviewRunID != runs[4].RunID {
		return zero, ErrTaskUnverified
	}
	// 实际 Reviewer 终态而不是审阅时钟。
	rr := runs[4]
	events, e := decisionDeliveryReadJournalV1(ctx, a.Scope.StateDir, a.WorkspaceHash, rr.RunID)
	if e != nil || len(events) == 0 {
		return zero, errors.Join(ErrTaskUnverified, e)
	}
	run, e := domain.Replay(events)
	last := events[len(events)-1]
	if e != nil || run.ID != rr.RunID || run.State != domain.RunCompleted || !run.Terminal() || last.Type != domain.EventRunCompleted || decisionDeliveryAnchorV1(last) != rr.RunHead || last.OccurredAt.IsZero() {
		return zero, ErrTaskUnverified
	}
	proofDigest, e := canonicaljson.Fingerprint("cairn-app-worker-decision-through-review-bounded-execution-proof-v3", ev)
	if e != nil {
		return zero, e
	}
	ref := ev.ReportRef
	evidence := task.Evidence{RunID: rr.RunID, Sequence: rr.RunHead.Sequence, EventHash: rr.RunHead.EventHash, AcceptanceDigest: prior.Definition.AcceptanceDigest, EvidenceRef: &ref, WorkflowID: string(ev.WorkflowID)}
	markerSHA, markerBytes := workflow.TaskParallelDecisionDeliveryExpectedMarkerV2()
	out := WorkerDecisionThroughReviewBoundedAcceptanceReviewV3{Version: 3, TaskID: prior.ID, TaskRevision: prior.Revision, GoalID: a.Goal.ID, GoalRevision: a.Goal.Revision, WorkflowID: ev.WorkflowID,
		WorkflowHeadSequence: ev.Sequence, WorkflowHeadHash: ev.HeadHash, ExecutionDigest: ev.ExecutionDigest, GoalSequenceDigest: a.Review.Identity.GoalSequenceDigest, StateScopeHash: a.Review.Identity.StateScopeHash,
		WorkspaceHash: a.WorkspaceHash, LaunchReviewDigest: launch.Digest, ProviderReviewDigest: launch.Provider.Digest, PriorTaskDigest: priorDigest, GoalDigest: goalDigest, PriorTaskUpdatedAt: prior.UpdatedAt,
		HostID: hostID, HostLaunch: host, HostClosed: true, ReportRef: ref, Evidence: evidence, Report: report.Report, VerificationDigest: ev.VerificationDigest, ResearchProvenanceDigest: ev.ResearchProvenanceDigest,
		WorkspaceObservation: ev.WorkspaceObservation, ExecutionEvidenceDigest: proofDigest, ReviewerTerminalAt: last.OccurredAt.UTC(), Runs: runs, Remaining: slices.Clone(prior.Progress.Remaining),
		GrantPin: ev.GrantPin, GrantEventHashes: grantHashes, MarkerSHA256: markerSHA, MarkerBytes: markerBytes, RunCount: uint64(len(runs)), ActualModelRequests: physical, VisibleStatus: "waiting_human"}
	// 提交/只读返回前再次确认原宿主、同目标及实际当前两行；不拿历史 Task 当当前记录。
	againGrant, e := decisionThroughReviewBoundedAcceptanceGrantV3(ctx, a, ev)
	if e != nil || againGrant != grantHashes {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	againHost, e := service.decisionThroughReviewBoundedAcceptanceHostV3(ctx, a, ev, hostID)
	if e != nil || againHost != host || requireDecisionThroughReviewBoundedCurrentMarkerV3(a.Scope, ev.WorkspaceObservation) != nil {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	var again workerDecisionDeliveryBoundedTaskArtifactsV3
	if accepted {
		again, e = deriveWorkerDecisionDeliveryBoundedTaskV3(ctx, scope, a.Task.ID, handoff, launch.Provider, 3, true)
	} else {
		again, e = readWorkerDecisionDeliveryBoundedTaskV3(ctx, scope, a.Task.ID, handoff, launch.Provider, true, true)
	}
	if e != nil || !reflect.DeepEqual(again.Task, a.Task) || !reflect.DeepEqual(again.Goal, a.Goal) || again.Review != a.Review {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	out.ReviewDigest, e = decisionThroughReviewBoundedAcceptanceDigestV3(out)
	if e != nil {
		return zero, e
	}
	return out, nil
}

// ReviewWorkerDecisionThroughReviewBoundedAcceptanceV3 仅在当前真实待人审 Task3 和原已关闭宿主上生成确切审阅，无写入。
func (service Service) ReviewWorkerDecisionThroughReviewBoundedAcceptanceV3(ctx context.Context, scope TaskScope, handoff []byte, launch WorkerDecisionThroughReviewBoundedLaunchReviewV3, hostID string) (WorkerDecisionThroughReviewBoundedAcceptanceReviewV3, error) {
	a, e := readWorkerDecisionDeliveryBoundedTaskV3(ctx, scope, TaskID(launch.Prepared.Identity.TaskID), handoff, launch.Provider, true, true)
	if e != nil {
		return WorkerDecisionThroughReviewBoundedAcceptanceReviewV3{}, e
	}
	return service.decisionThroughReviewBoundedAcceptanceProofV3(ctx, scope, handoff, launch, hostID, a, false)
}

// ReadWorkerDecisionThroughReviewBoundedAcceptedV3 只核实际 Task4 原内联决定、原29事件和未变目标/Goal。
// 不把已完成任务伪装为当前旧挂接，不提供恢复、执行、记忆捕获或目标推进权限。
func (service Service) ReadWorkerDecisionThroughReviewBoundedAcceptedV3(ctx context.Context, scope TaskScope, handoff []byte, launch WorkerDecisionThroughReviewBoundedLaunchReviewV3, hostID string) (WorkerDecisionThroughReviewBoundedAcceptanceResultV3, error) {
	var zero WorkerDecisionThroughReviewBoundedAcceptanceResultV3
	a, e := deriveWorkerDecisionDeliveryBoundedTaskV3(ctx, scope, TaskID(launch.Prepared.Identity.TaskID), handoff, launch.Provider, 3, true)
	if e != nil {
		return zero, e
	}
	r, e := service.decisionThroughReviewBoundedAcceptanceProofV3(ctx, scope, handoff, launch, hostID, a, true)
	if e != nil {
		return zero, e
	}
	if a.Task.WorkerDecisionThroughReviewAcceptance == nil || a.Task.Completion == nil {
		return zero, ErrTaskUnverified
	}
	actual := *a.Task.WorkerDecisionThroughReviewAcceptance
	want, e := decisionThroughReviewBoundedAcceptanceReceiptV3(WorkerDecisionThroughReviewBoundedAcceptanceDecisionV3{Review: r, AcceptAndComplete: true, Reason: actual.Reason, AcceptedAt: actual.AcceptedAt})
	if e != nil || !reflect.DeepEqual(want, actual) || !a.Task.Completion.Equal(r.Evidence) || a.Task.State != task.Completed || a.Task.Revision != 4 ||
		a.Task.Progress.Remaining != nil || a.Goal.Revision != r.GoalRevision {
		return zero, errors.Join(ErrTaskUnverified, e)
	}
	digest, e := task.WorkerDecisionDeliveryTaskDigestV3(a.Task)
	if e != nil {
		return zero, e
	}
	return WorkerDecisionThroughReviewBoundedAcceptanceResultV3{Version: 3, Review: r, Acceptance: actual, TaskID: a.Task.ID, TaskRevision: a.Task.Revision, TaskState: a.Task.State, TaskDigest: digest,
		GoalID: a.Goal.ID, GoalRevision: a.Goal.Revision, AcceptedPrefix: 1, Total: 1, HumanAccepted: true, TaskCompleted: true}, nil
}

// AcceptAndCompleteWorkerDecisionThroughReviewBoundedV3 在原排他范围内重核人类明确选择，一次专属 Task CAS 原子接受并完成。
// 不追加原工作流事件，不修改 Goal、文件、任务进度的其他部分或重复任何实际操作。
func (service Service) AcceptAndCompleteWorkerDecisionThroughReviewBoundedV3(ctx context.Context, scope TaskScope, handoff []byte, launch WorkerDecisionThroughReviewBoundedLaunchReviewV3, choice WorkerDecisionThroughReviewBoundedAcceptanceDecisionV3) (WorkerDecisionThroughReviewBoundedAcceptanceResultV3, error) {
	var zero WorkerDecisionThroughReviewBoundedAcceptanceResultV3
	receipt, e := decisionThroughReviewBoundedAcceptanceReceiptV3(choice)
	if e != nil || choice.AcceptedAt.After(time.Now().UTC()) || choice.Review.WorkflowID != launch.Prepared.WorkflowID || choice.Review.TaskID != TaskID(launch.Prepared.Identity.TaskID) || choice.Review.LaunchReviewDigest != launch.Digest {
		return zero, ErrTaskConflict
	}
	a, e := readWorkerDecisionDeliveryBoundedTaskV3(ctx, scope, choice.Review.TaskID, handoff, launch.Provider, true, true)
	if e != nil {
		return zero, e
	}
	instance, e := lockWorkflowInstance(a.Scope.StateDir, a.WorkspaceHash, a.Review.WorkflowID)
	if e != nil {
		return zero, e
	}
	defer instance.Release()
	lease, e := acquireWorkspaceLock(a.Scope.StateDir, a.WorkspaceHash)
	if e != nil {
		return zero, e
	}
	defer lease.Release()
	a, e = readWorkerDecisionDeliveryBoundedTaskV3(ctx, scope, choice.Review.TaskID, handoff, launch.Provider, true, true)
	if e != nil {
		return zero, e
	}
	r, e := service.decisionThroughReviewBoundedAcceptanceProofV3(ctx, scope, handoff, launch, choice.Review.HostID, a, false)
	if e != nil || !reflect.DeepEqual(r, choice.Review) {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	// 完整已核报告只消除被冻结的确切原剩余事项，绝不先调用普通进度写入。
	if len(remainingAfterWorkflowAcceptance(a.Task.Definition, a.Task.Progress.Remaining, r.Report.Evaluation)) != 0 {
		return zero, ErrTaskUnverified
	}
	current := a.Task
	if e = current.CompleteWorkerDecisionThroughReviewBoundedV3(receipt, r.Evidence); e != nil {
		return zero, e
	}
	expected := current
	expected.Revision++
	expectedDigest, e := task.WorkerDecisionDeliveryTaskDigestV3(expected)
	if e != nil {
		return zero, e
	}
	// 所有只读证据、时间、原/新结构与预期值先于唯一提交验证。
	store, e := tasksqlite.Open(ctx, a.Scope.databasePath(a.WorkspaceHash), false)
	if e != nil {
		return zero, e
	}
	commitErr := store.CommitWorkerDecisionThroughReviewBoundedCompletionV3(ctx, current, r.PriorTaskDigest, r.GoalDigest)
	closeErr := store.Close()
	// 读回仍使用真实 Task4 专属入口。错误不触发另一次 CAS；仅确切已提交原选择才可报告成功。
	observed, e := service.ReadWorkerDecisionThroughReviewBoundedAcceptedV3(ctx, scope, handoff, launch, r.HostID)
	if e != nil || observed.TaskDigest != expectedDigest || !reflect.DeepEqual(observed.Acceptance, receipt) || !reflect.DeepEqual(observed.Review, r) {
		return zero, fmt.Errorf("decision through-review acceptance CAS not confirmed; inspect original task, do not retry: %w", errors.Join(ErrTaskUnverified, commitErr, closeErr, e))
	}
	observed.CommitRecovered = commitErr != nil || closeErr != nil
	return observed, nil
}
