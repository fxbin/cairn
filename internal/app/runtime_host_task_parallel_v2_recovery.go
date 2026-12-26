// [INPUT]: 宿主控制用例提供本机身份核验。显式 V2 Task/Goal/Host 锚点、独立状态目录和冻结配置。
// [OUTPUT]: 两轮一致的原领取、Journal 与控制回执只读观察；不判定宿主活性或推进权限。
// [POS]: 独立冷查；不装配 Provider、不取得执行租约、不修复或恢复。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"

	hostctrl "github.com/fxbin/cairn/internal/app/internal/host"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/domain"
)

var ErrTaskParallelRecoveryChangedV2 = errors.New("task parallel V2 recovery observations changed; inspect again")

// TaskParallelRecoveryQueryV2 指向单一原实例。DetachedEvidenceCopy 明确表示传入独立冷证据目录，而非执行状态。
type TaskParallelRecoveryQueryV2 struct {
	TaskID               TaskID
	TaskRevision         uint64
	WorkflowID           workflow.ID
	GoalSequenceDigest   string
	HostID               string
	DetachedEvidenceCopy bool
	ExpectedHead         *workflow.RunAnchor
}

// TaskParallelRecoveryNodeV2 区别账本观察头与实际 Journal 头。没有 Run 事实不能推断可安全派发。
type TaskParallelRecoveryNodeV2 struct {
	StepID             string                          `json:"step_id"`
	LedgerState        string                          `json:"ledger_state"`
	Observation        string                          `json:"observation"`
	RunID              domain.RunID                    `json:"run_id,omitempty"`
	ClaimEventHash     string                          `json:"claim_event_hash,omitempty"`
	CreationEventID    string                          `json:"creation_event_id,omitempty"`
	CreationAnchor     *workflow.RunAnchor             `json:"creation_anchor,omitempty"`
	LedgerObservedHead *workflow.RunAnchor             `json:"ledger_observed_head,omitempty"`
	JournalHead        *workflow.RunAnchor             `json:"journal_head,omitempty"`
	RunPhase           string                          `json:"run_phase,omitempty"`
	RunTerminal        bool                            `json:"run_terminal"`
	PendingApproval    *TaskParallelRecoveryApprovalV2 `json:"pending_approval,omitempty"`
	PendingOperation   *RuntimeOperationAnchor         `json:"pending_operation,omitempty"`
}

// TaskParallelRecoveryApprovalV2 只展示原待审批锚点的摘要，不是审批令牌。
type TaskParallelRecoveryApprovalV2 struct {
	OperationID       domain.OperationID `json:"operation_id"`
	Fingerprint       string             `json:"fingerprint"`
	ProposalEventHash string             `json:"proposal_event_hash"`
	ArgumentsSHA256   string             `json:"arguments_sha256"`
}

// TaskParallelRecoveryViewV2 是两轮独立读回的事实，非跨库事务、活性断言或权限。
type TaskParallelRecoveryViewV2 struct {
	EvidenceLocation   string                       `json:"evidence_location"`
	WorkspaceHash      string                       `json:"workspace_hash"`
	TaskID             TaskID                       `json:"task_id"`
	TaskRevision       uint64                       `json:"task_revision"`
	TaskState          string                       `json:"task_state"`
	Attached           bool                         `json:"attached"`
	WorkflowID         workflow.ID                  `json:"workflow_id"`
	Definition         WorkflowDefinitionRef        `json:"definition"`
	ConfigFingerprint  string                       `json:"config_fingerprint"`
	GoalSequenceDigest string                       `json:"goal_sequence_digest"`
	GoalTaskID         TaskID                       `json:"goal_task_id"`
	GoalRevision       uint64                       `json:"goal_revision"`
	GoalAcceptedPrefix int                          `json:"goal_accepted_prefix"`
	GoalTotal          int                          `json:"goal_total"`
	HostLaunch         *workflow.HostLaunchRecordV1 `json:"host_launch,omitempty"`
	HostID             string                       `json:"host_id,omitempty"`
	HostControl        string                       `json:"host_control"`
	HostLiveness       string                       `json:"host_liveness"`
	WorkflowHead       *workflow.RunAnchor          `json:"workflow_head,omitempty"`
	Observation        string                       `json:"observation"`
	ReadyNodes         []string                     `json:"ready_nodes"`
	Nodes              []TaskParallelRecoveryNodeV2 `json:"nodes"`
	GateDecision       string                       `json:"gate_decision,omitempty"`
	FinishState        string                       `json:"finish_state,omitempty"`
	DispatchAuthorized bool                         `json:"dispatch_authorized"`
	ReadOnly           bool                         `json:"read_only"`
}

// ReadTaskParallelRecoveryV2 冷查指定 V2 Task、真实原链及原 Host 控制。不加载配置或凭据、不取得锁；
// SQLite 只读事务可能由驱动维护副文件，不承诺文件系统完全零写。两轮一致不代表联合原子快照。
func (service Service) ReadTaskParallelRecoveryV2(ctx context.Context, scope TaskScope, handoff []byte, query TaskParallelRecoveryQueryV2) (TaskParallelRecoveryViewV2, error) {
	observation, err := service.readTaskParallelRecoveryObservationV2(ctx, scope, handoff, query)
	return observation.view, err
}

func (service Service) readTaskParallelRecoveryObservationV2(ctx context.Context, scope TaskScope, handoff []byte, query TaskParallelRecoveryQueryV2) (taskParallelRecoveryObservationV2, error) {
	if err := ctx.Err(); err != nil {
		return taskParallelRecoveryObservationV2{}, err
	}
	if query.TaskID == "" || query.TaskRevision == 0 || !workflow.IsTaskParallelWorkflowIDV2(query.WorkflowID) ||
		!validIssueDigest(query.GoalSequenceDigest) || (query.HostID != "" && !ValidRuntimeHostControlID(query.HostID)) ||
		(query.ExpectedHead != nil && (query.ExpectedHead.Sequence == 0 || !validIssueDigest("sha256:"+query.ExpectedHead.EventHash))) ||
		len(handoff) == 0 || len(handoff) > GoalHandoffMaxBytes {
		return taskParallelRecoveryObservationV2{}, ErrTaskConflict
	}
	// 仅复制请求和原工作区目录身份；状态副本必须显式指定，绝不将其当作可运行范围。
	handoff = slices.Clone(handoff)
	if query.ExpectedHead != nil {
		a := *query.ExpectedHead
		query.ExpectedHead = &a
	}
	workspace, state := scope.Workspace, scope.StateDir
	parent := filepath.Dir(workspace)
	if !filepath.IsAbs(workspace) || !filepath.IsAbs(state) || filepath.Clean(workspace) != workspace || filepath.Clean(state) != state ||
		filepath.Base(workspace) != "workspace" || filepath.Base(filepath.Dir(parent)) != "task-parallel-v2-proof" || filepath.Base(filepath.Dir(filepath.Dir(parent))) != ".vidt" ||
		query.DetachedEvidenceCopy == (state == filepath.Join(parent, "state")) {
		return taskParallelRecoveryObservationV2{}, ErrTaskConflict
	}
	for _, name := range []string{filepath.Dir(parent), parent, workspace, state} {
		real, e := filepath.EvalSymlinks(name)
		info, ie := os.Lstat(name)
		if e != nil || ie != nil || real != name || !info.IsDir() || info.Mode().Perm() != 0700 {
			return taskParallelRecoveryObservationV2{}, ErrTaskConflict
		}
	}
	control, err := ResolveRuntimeHostControlScope(workspace, state)
	if err != nil {
		return taskParallelRecoveryObservationV2{}, err
	}
	scope, hash, err := taskParallelPlanScope(scope)
	if err != nil || scope.Workspace != workspace || scope.StateDir != state {
		return taskParallelRecoveryObservationV2{}, errors.Join(ErrTaskConflict, err)
	}
	first, err := service.observeTaskParallelRecoveryV2(ctx, scope, hash, control, handoff, query)
	if err != nil {
		return taskParallelRecoveryObservationV2{}, err
	}
	second, err := service.observeTaskParallelRecoveryV2(ctx, scope, hash, control, handoff, query)
	if err != nil {
		return taskParallelRecoveryObservationV2{}, err
	}
	_, stateInfo, err := hostctrl.ResolveDirectory(state)
	sameControl := func(a, b os.FileInfo) bool {
		if a == nil || b == nil {
			return a == nil && b == nil
		}
		return os.SameFile(a, b)
	}
	matchingControl := sameControl(first.baseInfo, second.baseInfo) && sameControl(first.hostInfo, second.hostInfo)
	first.baseInfo, first.hostInfo, second.baseInfo, second.hostInfo = nil, nil, nil, nil
	if err != nil || !os.SameFile(hostctrl.StateIdentity(control), stateInfo) || !control.RuntimeHostWorkspaceUnchanged() || !matchingControl || !reflect.DeepEqual(first, second) {
		return taskParallelRecoveryObservationV2{}, ErrTaskParallelRecoveryChangedV2
	}
	if err := ctx.Err(); err != nil {
		return taskParallelRecoveryObservationV2{}, err
	}
	return second, nil
}

type taskParallelRecoveryObservationV2 struct {
	view TaskParallelRecoveryViewV2
	task TaskView
	// 同一控制目录物理身份跨两次读取。只比较 inode，不比较 atime。
	baseInfo, hostInfo os.FileInfo
}

func (service Service) observeTaskParallelRecoveryV2(ctx context.Context, scope TaskScope, hash string, control RuntimeHostControlScope, handoff []byte, q TaskParallelRecoveryQueryV2) (taskParallelRecoveryObservationV2, error) {
	var no taskParallelRecoveryObservationV2
	current, err := service.GetTask(ctx, scope, q.TaskID)
	if err != nil {
		return no, err
	}
	b := current.WorkflowBinding
	if current.ID != q.TaskID || current.Revision != q.TaskRevision || current.WorkspaceHash != hash || b == nil || b.PlanMode != workflow.TaskParallelPlanMode ||
		b.WorkflowID != string(q.WorkflowID) || b.ConfigFingerprint != scope.Config.Fingerprint() || b.PreparedGoalSequenceDigest != q.GoalSequenceDigest ||
		(b.Attached && b.GoalSequenceDigest != q.GoalSequenceDigest) || (!b.Attached && b.GoalSequenceDigest != "") {
		return no, ErrTaskConflict
	}
	scan, err := service.scanGoalParallelHandoffV2(ctx, scope, handoff)
	if err != nil || scan.preview.SequenceDigest != q.GoalSequenceDigest {
		return no, errors.Join(ErrTaskConflict, err)
	}
	pos := -1
	for i, c := range scan.candidates {
		if c.TaskID == q.TaskID {
			if pos != -1 || c.Plan.TaskRevision != b.AuthorizedRevision || c.Plan.DefinitionRevision != b.DefinitionRevision || c.Plan.Digest != b.ReviewedPlanDigest {
				return no, ErrTaskConflict
			}
			pos = i
		}
	}
	if pos < 0 || (string(current.State) == "completed" && scan.preview.AcceptedPrefix <= pos) ||
		(string(current.State) != "completed" && (scan.preview.AcceptedPrefix != pos || scan.preview.TaskID != q.TaskID)) {
		return no, ErrTaskConflict
	}
	ref := taskWorkflowDefinitionRef(*b)
	def, body, err := taskParallelDefinitionBodyV2(scope.StateDir, hash, ref)
	if err != nil {
		return no, err
	}
	if err := validateTaskWorkflowDefinition(current.Task, &def); err != nil {
		return no, err
	}
	store, err := openWorkflowStoreReadOnly(scope.StateDir, hash)
	if err != nil {
		return no, err
	}
	defer store.Close()
	read, err := store.ReadTaskParallelV2(ctx, q.WorkflowID, body)
	loc := "scoped_state_path"
	if q.DetachedEvidenceCopy {
		loc = "detached_evidence_copy"
	}
	v := TaskParallelRecoveryViewV2{EvidenceLocation: loc, WorkspaceHash: hash, TaskID: current.ID, TaskRevision: current.Revision, TaskState: string(current.State), Attached: b.Attached,
		WorkflowID: q.WorkflowID, Definition: ref, ConfigFingerprint: b.ConfigFingerprint, GoalSequenceDigest: q.GoalSequenceDigest, GoalTaskID: scan.preview.GoalTaskID, GoalRevision: scan.preview.GoalRevision,
		GoalAcceptedPrefix: scan.preview.AcceptedPrefix, GoalTotal: scan.preview.Total, HostID: q.HostID, HostControl: "not_requested", HostLiveness: "not_observed",
		ReadyNodes: []string{}, Nodes: []TaskParallelRecoveryNodeV2{}, ReadOnly: true, DispatchAuthorized: false}
	result := taskParallelRecoveryObservationV2{view: v, task: current}
	var seq uint64
	var s *workflow.TaskParallelSnapshotV2
	if errors.Is(err, sql.ErrNoRows) {
		if b.Attached || current.Workflow != nil || q.ExpectedHead != nil {
			return no, ErrStateCorrupt
		}
		result.view.Observation = "prepared_instance_not_observed"
		seq = current.Revision
	} else {
		if err != nil {
			return no, err
		}
		s = read.Snapshot
		if s == nil {
			return no, ErrStateCorrupt
		}
		c := s.Created
		if s.WorkspaceHash != hash || s.WorkflowID != q.WorkflowID || c.TaskID != string(current.ID) || c.AuthorizedRevision != b.AuthorizedRevision || c.PreparedRevision != b.AuthorizedRevision+1 ||
			c.GoalID != string(scan.preview.GoalTaskID) || c.GoalRevision != scan.preview.GoalRevision || c.GoalSequenceDigest != q.GoalSequenceDigest || c.ReviewedPlanDigest != b.ReviewedPlanDigest ||
			c.Definition != ref || c.BaseConfigFingerprint != b.ConfigFingerprint || c.AcceptanceDigest != current.Definition.AcceptanceDigest || c.AuthorizationSource != workflow.TaskWorkflowAuthorization {
			return no, ErrStateCorrupt
		}
		head := workflow.RunAnchor{Sequence: s.HeadSeq, EventHash: s.HeadHash}
		if q.ExpectedHead != nil && *q.ExpectedHead != head {
			return no, ErrTaskConflict
		}
		if q.HostID == "" || c.HostLaunch.LaunchSHA256 != taskParallelEvidenceDigestV2([]byte("cairn-host-launch-v1:"+q.HostID)) || c.HostLaunch.PreparedRevision != c.PreparedRevision {
			return no, ErrTaskConflict
		}
		seq = c.PreparedRevision
		result.view.HostLaunch = &c.HostLaunch
		result.view.WorkflowHead = &head
		if !b.Attached {
			if current.Workflow != nil || current.Revision != c.PreparedRevision || s.HeadSeq != 1 {
				return no, ErrStateCorrupt
			}
			result.view.Observation = "attachment_unconfirmed"
		} else {
			if current.Workflow == nil || current.Workflow.ParallelV2 == nil || current.Workflow.Sequence != s.HeadSeq || current.Workflow.ParallelV2.HeadHash != s.HeadHash {
				return no, ErrTaskParallelRecoveryChangedV2
			}
			result.view.ReadyNodes = slices.Clone(s.ReadyNodes)
			result.view.GateDecision = s.Nodes[5].GateDecision
			result.view.FinishState = s.FinishState
			active := false
			for _, n := range s.Nodes {
				row := TaskParallelRecoveryNodeV2{StepID: n.ID, LedgerState: n.State, Observation: "unclaimed"}
				if n.Claim != nil {
					owner, err := store.ReadTaskParallelRunOwnerV2(ctx, hash, n.Claim.RunID, body)
					if err != nil {
						return no, err
					}
					if owner.WorkflowID != q.WorkflowID || owner.WorkspaceHash != hash || owner.Head != taskParallelHeadV2(s) || !reflect.DeepEqual(owner.Created, c) || !reflect.DeepEqual(owner.Node, n) {
						return no, ErrTaskParallelRecoveryChangedV2
					}
					row, err = readTaskParallelRecoveryNodeV2(ctx, scope.StateDir, s, n)
					if err != nil {
						return no, err
					}
					if n.State == workflow.TaskParallelClaimedV2 || n.State == workflow.TaskParallelBoundV2 || n.State == workflow.TaskParallelUncertainV2 {
						active = true
					}
				} else if n.ID == "accept" && n.GateDecision != "" {
					row.Observation = "gate_decision_recorded"
				}
				result.view.Nodes = append(result.view.Nodes, row)
			}
			switch {
			case s.Finished:
				result.view.Observation = "workflow_finished"
			case active:
				result.view.Observation = "workflow_unsettled"
			case result.view.GateDecision != "":
				result.view.Observation = "gate_finish_unconfirmed"
			case s.HumanReview:
				result.view.Observation = "human_gate_pending"
			case len(s.ReadyNodes) > 0:
				result.view.Observation = "unclaimed_wave"
			default:
				result.view.Observation = "workflow_blocked"
			}
		}
	}
	if q.HostID != "" {
		base, err := control.OpenRuntimeHostControlBase(false)
		if err != nil {
			return no, err
		}
		defer base.Close()
		bi, err := base.Stat(".")
		if err != nil {
			return no, err
		}
		root, info, err := OpenRuntimeHostPrivateDirectory(base, q.HostID)
		if err != nil {
			return no, err
		}
		defer root.Close()
		ref := RuntimeHostSelectedTask{Task: q.TaskID, Revision: seq, Workflow: string(q.WorkflowID), DefinitionRevision: b.DefinitionRevision}
		obs, err := service.InspectRuntimeHostService(ctx, scope.Workspace, scope.StateDir, q.HostID, 0)
		if err != nil {
			return no, err
		}
		now, err := base.Lstat(q.HostID)
		if err != nil || !os.SameFile(info, now) || obs.SelectedTask == nil || *obs.SelectedTask != ref || obs.ScopeRecorded || obs.SupervisorExitCode != nil {
			return no, ErrTaskConflict
		}
		again, err := control.OpenRuntimeHostControlBase(false)
		if err != nil {
			return no, err
		}
		defer again.Close()
		abi, err := again.Stat(".")
		if err != nil || !os.SameFile(bi, abi) {
			return no, ErrTaskParallelRecoveryChangedV2
		}
		ri, err := again.Lstat(q.HostID)
		if err != nil || !os.SameFile(info, ri) {
			return no, ErrTaskParallelRecoveryChangedV2
		}
		result.baseInfo, result.hostInfo = bi, info
		result.view.HostControl = "selection_recorded"
		if obs.StopRequestRecorded {
			result.view.HostControl = "stop_recorded"
		}
		if obs.CloseRecorded {
			result.view.HostControl = "close_recorded"
			if obs.StopRequestRecorded {
				result.view.HostControl = "stop_and_close_recorded"
			}
		}
	}
	return result, nil
}

func readTaskParallelRecoveryNodeV2(ctx context.Context, state string, s *workflow.TaskParallelSnapshotV2, n workflow.TaskParallelNodeV2) (TaskParallelRecoveryNodeV2, error) {
	r := TaskParallelRecoveryNodeV2{StepID: n.ID, LedgerState: n.State, RunID: n.Claim.RunID, ClaimEventHash: n.ClaimEventHash, CreationEventID: n.Claim.CreationEventID, CreationAnchor: n.CreationAnchor, LedgerObservedHead: n.RunHead}
	j, err := openReadOnlyJournalContext(ctx, state, s.WorkspaceHash)
	if err != nil {
		if n.State == workflow.TaskParallelClaimedV2 && errors.Is(err, os.ErrNotExist) {
			r.Observation = "journal_unavailable"
			return r, nil
		}
		return r, err
	}
	defer j.Close()
	events, err := j.Load(ctx, n.Claim.RunID)
	if err != nil {
		return r, err
	}
	if len(events) == 0 {
		if n.State != workflow.TaskParallelClaimedV2 {
			return r, ErrStateCorrupt
		}
		r.Observation = "claimed_run_not_observed"
		return r, nil
	}
	run, err := readTaskParallelRunV2(ctx, state, s, n, events)
	if err != nil {
		return r, err
	}
	last := events[len(events)-1]
	r.JournalHead = &workflow.RunAnchor{Sequence: last.Seq, EventHash: last.EventHash}
	r.RunPhase = run.Phase()
	r.RunTerminal = run.Terminal()
	switch {
	case n.State == workflow.TaskParallelClaimedV2:
		r.Observation = "creation_unconfirmed"
	case n.State == workflow.TaskParallelBoundV2 || n.State == workflow.TaskParallelUncertainV2:
		r.Observation = "run_unsettled"
		if run.Terminal() {
			r.Observation = "settlement_unconfirmed"
		}
	default:
		r.Observation = "settled"
	}
	if run.PendingApproval != nil {
		pa := run.PendingApproval
		a := TaskParallelRecoveryApprovalV2{OperationID: pa.OperationID, Fingerprint: pa.Fingerprint}
		found := 0
		for _, ev := range events {
			if ev.OperationID == nil || *ev.OperationID != pa.OperationID {
				continue
			}
			if ev.Type != domain.EventToolCallProposed && ev.Type != domain.EventVerificationCommandProposed {
				continue
			}
			var p struct {
				Arguments json.RawMessage `json:"arguments"`
			}
			if err := json.Unmarshal(ev.Payload, &p); err != nil || len(p.Arguments) == 0 {
				return r, ErrStateCorrupt
			}
			a.ProposalEventHash = ev.EventHash
			a.ArgumentsSHA256 = taskParallelEvidenceDigestV2(p.Arguments)
			found++
		}
		if found != 1 {
			return r, fmt.Errorf("%w: pending V2 approval lacks unique proposal", ErrStateCorrupt)
		}
		r.PendingApproval = &a
	}
	if run.PendingOperation != nil {
		p := run.PendingOperation
		r.PendingOperation = &RuntimeOperationAnchor{ID: p.ID, StartedEventHash: p.StartedEventHash}
	}
	return r, nil
}
