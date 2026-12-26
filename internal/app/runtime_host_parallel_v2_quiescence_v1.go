// [INPUT]: 宿主控制用例提供本机身份核验。新明确 roots-only V2 隔离首启的原真实 Task/Goal/Run 和私有控制根。
// [OUTPUT]: 成功研究波次静止与正常回调关闭的两份只读证据；不签发下一波权限。
// [POS]: 不改变 V2 账本或预算，不恢复、不派发后续节点；证据绝非 Host generation 权限。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"

	hostctrl "github.com/fxbin/cairn/internal/app/internal/host"
	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/capabilities/task"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/domain"
	"github.com/fxbin/cairn/internal/runtime/lock"
)

const runtimeHostV2QuiescenceFile = "quiesced-evidence-v1.json"
const runtimeHostV2NormalCloseFile = "normal-close-evidence-v1.json"
const runtimeHostV2ClosureMaxBytes = 16 * 1024

// RuntimeHostV2QuiescenceEvidenceV1 是当前静止的、可复核的原根证据，不是 generation 事件。
type RuntimeHostV2QuiescenceEvidenceV1 struct {
	Version              int                                 `json:"version"`
	Kind                 string                              `json:"kind"`
	GenerationEnabled    bool                                `json:"generation_enabled"`
	DispatchAuthorized   bool                                `json:"dispatch_authorized"`
	TaskID               TaskID                              `json:"task_id"`
	TaskRevision         uint64                              `json:"task_revision"`
	WorkflowID           workflow.ID                         `json:"workflow_id"`
	GoalID               TaskID                              `json:"goal_id"`
	GoalRevision         uint64                              `json:"goal_revision"`
	GoalSequenceDigest   string                              `json:"goal_sequence_digest"`
	WorkspaceHash        string                              `json:"workspace_hash"`
	Definition           WorkflowDefinitionRef               `json:"definition"`
	ConfigFingerprint    string                              `json:"config_fingerprint"`
	HostID               string                              `json:"host_id"`
	HostLaunch           workflow.HostLaunchRecordV1         `json:"host_launch"`
	Head                 workflow.RunAnchor                  `json:"head"`
	WorkspaceObservation string                              `json:"workspace_observation"`
	NextUnclaimedStep    string                              `json:"next_unclaimed_step"`
	Roots                []workflow.TaskParallelDependencyV2 `json:"roots"`
	ClaimEventHash       string                              `json:"claim_event_hash"`
}

// RuntimeHostV2NormalCloseEvidenceV1 仅是在同一显式 CLI 正常回调之后写出的证据；不声明进程活性。
type RuntimeHostV2NormalCloseEvidenceV1 struct {
	Version            int                `json:"version"`
	Kind               string             `json:"kind"`
	GenerationEnabled  bool               `json:"generation_enabled"`
	DispatchAuthorized bool               `json:"dispatch_authorized"`
	TaskID             TaskID             `json:"task_id"`
	WorkflowID         workflow.ID        `json:"workflow_id"`
	HostID             string             `json:"host_id"`
	Head               workflow.RunAnchor `json:"head"`
	QuiescenceSHA256   string             `json:"quiescence_sha256"`
	CallbackExitCode   int                `json:"callback_exit_code"`
	WatcherJoined      bool               `json:"watcher_joined"`
	CloseRecorded      bool               `json:"close_recorded"`
	StopRecorded       bool               `json:"stop_recorded"`
}

type RuntimeHostV2ClosureEvidenceV1 struct {
	Quiescence   RuntimeHostV2QuiescenceEvidenceV1  `json:"quiescence"`
	NormalClose  RuntimeHostV2NormalCloseEvidenceV1 `json:"normal_close"`
	ReadOnly     bool                               `json:"read_only"`
	HostLiveness string                             `json:"host_liveness"`
}

// RuntimeHostV2ClosureRecorderV1 仅由当次真正首启成功路径取得；不能从已有 closed marker 构造。
type RuntimeHostV2ClosureRecorderV1 struct {
	scope           TaskScope
	handoff         []byte
	goalSeq         string
	gate            *RuntimeHostParallelV2ClaimGate
	facts           RuntimeHostV2QuiescenceEvidenceV1
	quiescenceBytes []byte
	quiescenceInfo  os.FileInfo
}

// captureRuntimeHostV2Quiescence 在原协调器持真实两租约、全部根已结算且 ctx 未取消时调用。
func (service Service) captureRuntimeHostV2Quiescence(ctx context.Context, scope TaskScope, current TaskView, gate *RuntimeHostParallelV2ClaimGate, handoff []byte, goalSeq string, instance, lease *lock.Lock) (*RuntimeHostV2ClosureRecorderV1, error) {
	if instance == nil || lease == nil || gate == nil || ctx.Err() != nil {
		return nil, ErrTaskConflict
	}
	release, err := AcquireHostControlDispatchGate(ctx, gate.root, true)
	if err != nil {
		return nil, err
	}
	defer release()
	if err := gate.check(ctx); err != nil {
		return nil, err
	}
	facts, err := service.readRuntimeHostV2QuiescenceFacts(ctx, scope, current.ID, current.Revision, workflow.ID(gate.selection.Workflow), handoff, goalSeq, gate.hostID)
	if err != nil {
		return nil, err
	}
	if facts.HostLaunch != gate.LaunchRecord() || facts.TaskRevision != gate.selection.Revision+1 || facts.Definition.Revision != gate.selection.DefinitionRevision {
		return nil, ErrTaskConflict
	}
	if err := gate.check(ctx); err != nil {
		return nil, err
	}
	raw, info, err := writeRuntimeHostV2ClosureReceipt(gate.root, runtimeHostV2QuiescenceFile, facts)
	if err != nil {
		return nil, err
	}
	if err := gate.check(ctx); err != nil {
		return nil, err
	}
	return &RuntimeHostV2ClosureRecorderV1{scope: scope, handoff: slices.Clone(handoff), goalSeq: goalSeq, gate: gate, facts: facts, quiescenceBytes: raw, quiescenceInfo: info}, nil
}

// readRuntimeHostV2QuiescenceFacts 只复核原工作流两根的真实成功与尚未领取的唯一后续。
func (service Service) readRuntimeHostV2QuiescenceFacts(ctx context.Context, scope TaskScope, id TaskID, revision uint64, wid workflow.ID, handoff []byte, goalSeq, hostID string) (RuntimeHostV2QuiescenceEvidenceV1, error) {
	var empty RuntimeHostV2QuiescenceEvidenceV1
	if !ValidRuntimeHostControlID(hostID) || !workflow.IsTaskParallelWorkflowIDV2(wid) || !validIssueDigest(goalSeq) {
		return empty, ErrTaskConflict
	}
	scope, hash, err := taskParallelExecutionScopeV2(scope)
	if err != nil {
		return empty, err
	}
	v, err := service.GetTask(ctx, scope, id)
	if err != nil {
		return empty, err
	}
	b := v.WorkflowBinding
	if v.Revision != revision || v.State != task.Active || b == nil || !b.Attached || b.PlanMode != workflow.TaskParallelPlanMode || b.WorkflowID != string(wid) || b.ConfigFingerprint != scope.Config.Fingerprint() ||
		b.GoalSequenceDigest != goalSeq || b.PreparedGoalSequenceDigest != goalSeq || v.Workflow == nil || v.Workflow.ParallelV2 == nil {
		return empty, ErrTaskConflict
	}
	_, body, read, err := taskParallelOwnedReadV2(ctx, scope.StateDir, hash, v.Task)
	if err != nil {
		return empty, err
	}
	s := read.Snapshot
	// 当前首段只接受原两研究根无重试成功的精确六事件链，绝不把其他分支读作静止。
	if s.HeadSeq != 6 || s.Finished || s.Created.HostLaunch.LaunchSHA256 != taskParallelEvidenceDigestV2([]byte("cairn-host-launch-v1:"+hostID)) ||
		s.Created.HostLaunch.PreparedRevision+1 != revision || s.Created.GoalSequenceDigest != goalSeq || s.HeadHash != v.Workflow.ParallelV2.HeadHash || v.Workflow.Sequence != s.HeadSeq ||
		!slices.Equal(s.ReadyNodes, []string{"worker"}) || len(s.Nodes) != 6 || !validIssueDigest(s.RootObservation) {
		return empty, ErrTaskConflict
	}
	scan, err := service.scanGoalParallelHandoffV2(ctx, scope, handoff)
	if err != nil || scan.preview.TaskID != id || scan.preview.Status != goalNextBlocked || scan.preview.SequenceDigest != goalSeq || string(scan.preview.GoalTaskID) != s.Created.GoalID || scan.preview.GoalRevision != s.Created.GoalRevision {
		return empty, errors.Join(ErrTaskConflict, err)
	}
	store, err := openWorkflowStoreReadOnly(scope.StateDir, hash)
	if err != nil {
		return empty, err
	}
	defer store.Close()
	for i, n := range s.Nodes {
		if i >= 2 {
			if n.State != workflow.TaskParallelPendingV2 || n.Claim != nil || n.CreationAnchor != nil || n.RunHead != nil || n.Output != nil {
				return empty, ErrTaskConflict
			}
			continue
		}
		if n.State != workflow.TaskParallelSucceededV2 || n.Claim == nil || n.CreationAnchor == nil || n.RunHead == nil || n.Output == nil || n.Claim.Attempt != 1 || n.WorkspaceObservation != s.RootObservation || n.ClaimObservation != s.RootObservation {
			return empty, ErrTaskConflict
		}
		owner, err := store.ReadTaskParallelRunOwnerV2(ctx, hash, n.Claim.RunID, body)
		if err != nil || owner.WorkflowID != s.WorkflowID || owner.WorkspaceHash != hash || owner.Head != taskParallelHeadV2(s) || !reflect.DeepEqual(owner.Node, n) || !reflect.DeepEqual(owner.Created, s.Created) {
			return empty, errors.Join(ErrStateCorrupt, err)
		}
		run, events, err := loadTaskParallelRunV2(ctx, scope.StateDir, s, n)
		if err != nil || run.State != domain.RunCompleted || !run.Terminal() || run.PendingApproval != nil || run.PendingOperation != nil || run.LastMutationSeq != 0 || len(events) == 0 {
			return empty, errors.Join(ErrTaskConflict, err)
		}
		last := events[len(events)-1]
		if last.Type != domain.EventRunCompleted || last.Seq != n.RunHead.Sequence || last.EventHash != n.RunHead.EventHash {
			return empty, ErrStateCorrupt
		}
		if _, err := verifyTaskParallelRootOutputV2(scope.StateDir, hash, run, events, *n.Output); err != nil {
			return empty, err
		}
		obs, err := workflowObservedRunVersion(run, events)
		if err != nil || obs != s.RootObservation {
			return empty, errors.Join(ErrStateCorrupt, err)
		}
	}
	if s.Nodes[0].ClaimEventHash == "" || s.Nodes[0].ClaimEventHash != s.Nodes[1].ClaimEventHash {
		return empty, ErrStateCorrupt
	}
	j, err := openReadOnlyJournalContext(ctx, scope.StateDir, hash)
	if err != nil {
		return empty, err
	}
	active, e := j.NonTerminalRuns(ctx, hash)
	ce := j.Close()
	if e != nil || ce != nil || len(active) != 0 {
		return empty, errors.Join(ErrActiveRun, e, ce)
	}
	ws, _, err := workspaceFor(scope.Workspace, scope.Config)
	if err != nil {
		return empty, err
	}
	observation, err := ws.ObservationView(scope.Config.Verification.VolatilePaths).Observation()
	if err != nil || observation != s.RootObservation {
		return empty, errors.Join(ErrVerifierTarget, err)
	}
	deps, err := s.Dependencies("worker")
	if err != nil || len(deps) != 2 {
		return empty, errors.Join(ErrStateCorrupt, err)
	}
	return RuntimeHostV2QuiescenceEvidenceV1{Version: 1, Kind: "task_parallel_v2_quiescence_evidence", GenerationEnabled: false, DispatchAuthorized: false,
		TaskID: id, TaskRevision: revision, WorkflowID: wid, GoalID: scan.preview.GoalTaskID, GoalRevision: scan.preview.GoalRevision, GoalSequenceDigest: goalSeq, WorkspaceHash: hash,
		Definition: s.Created.Definition, ConfigFingerprint: b.ConfigFingerprint, HostID: hostID, HostLaunch: s.Created.HostLaunch, Head: workflow.RunAnchor{Sequence: s.HeadSeq, EventHash: s.HeadHash},
		WorkspaceObservation: observation, NextUnclaimedStep: "worker", Roots: deps, ClaimEventHash: s.Nodes[0].ClaimEventHash}, ctx.Err()
}

// writeRuntimeHostV2ClosureReceipt 一次独占创建、同步和原字节读回。任何失败不覆盖、删改或修理原回执。
func writeRuntimeHostV2ClosureReceipt(root *os.Root, name string, value any) ([]byte, os.FileInfo, error) {
	raw, err := canonicaljson.Marshal(value)
	if err != nil || len(raw) == 0 || len(raw) > runtimeHostV2ClosureMaxBytes {
		return nil, nil, errors.Join(ErrTaskConflict, err)
	}
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return nil, nil, err
	}
	n, werr := f.Write(raw)
	syncErr := f.Sync()
	info, statErr := f.Stat()
	closeErr := f.Close()
	if n != len(raw) || werr != nil || syncErr != nil || statErr != nil || closeErr != nil {
		return nil, nil, errors.Join(ErrTaskConflict, werr, syncErr, statErr, closeErr)
	}
	dir, err := root.Open(".")
	if err != nil {
		return nil, nil, err
	}
	ds := dir.Sync()
	dc := dir.Close()
	if ds != nil || dc != nil {
		return nil, nil, errors.Join(ds, dc)
	}
	actual, err := hostctrl.ReadReceipt(root, name, runtimeHostV2ClosureMaxBytes)
	live, st := root.Lstat(name)
	if err != nil || st != nil || !validRuntimeHostV2EvidenceFile(info) || !validRuntimeHostV2EvidenceFile(live) || !os.SameFile(info, live) || !bytes.Equal(raw, actual) {
		return nil, nil, errors.Join(ErrTaskConflict, err, st)
	}
	return raw, live, nil
}

func closureReceiptV2[T any](root *os.Root, name string) (T, []byte, error) {
	var v T
	info, err := root.Lstat(name)
	if err != nil || !validRuntimeHostV2EvidenceFile(info) {
		return v, nil, errors.Join(ErrTaskConflict, err)
	}
	raw, err := hostctrl.ReadReceipt(root, name, runtimeHostV2ClosureMaxBytes)
	after, st := root.Lstat(name)
	if st != nil || !validRuntimeHostV2EvidenceFile(after) || !os.SameFile(info, after) {
		return v, nil, errors.Join(ErrTaskConflict, st)
	}
	if err != nil || len(raw) == 0 {
		return v, nil, errors.Join(ErrTaskConflict, err)
	}
	if err = json.Unmarshal(raw, &v); err != nil {
		return v, nil, err
	}
	canonical, err := canonicaljson.Marshal(v)
	if err != nil || !bytes.Equal(raw, canonical) {
		return v, nil, errors.Join(ErrTaskConflict, err)
	}
	return v, raw, nil
}

func expectedV2NormalClose(facts RuntimeHostV2QuiescenceEvidenceV1, raw []byte) RuntimeHostV2NormalCloseEvidenceV1 {
	return RuntimeHostV2NormalCloseEvidenceV1{Version: 1, Kind: "task_parallel_v2_normal_close_evidence", GenerationEnabled: false, DispatchAuthorized: false, TaskID: facts.TaskID, WorkflowID: facts.WorkflowID, HostID: facts.HostID, Head: facts.Head,
		QuiescenceSHA256: taskParallelEvidenceDigestV2(raw), CallbackExitCode: 0, WatcherJoined: true, CloseRecorded: true, StopRecorded: false}
}

// FinalizeAfterNormalClose 仅供显式新 CLI 成功回调、取消观察器已join且closed marker已成功记录后调用。
// 无调用者自报退出码；该证据仍不授权重派或恢复。重新取得原已存在租约并再次读取全部事实。
func (record *RuntimeHostV2ClosureRecorderV1) FinalizeAfterNormalClose(ctx context.Context, service Service) error {
	if record == nil || record.gate == nil || ctx.Err() != nil {
		return ErrTaskConflict
	}
	gate := record.gate
	facts := record.facts
	id := facts.WorkflowID
	hash := facts.WorkspaceHash
	digest := sha256.Sum256([]byte(id))
	ip := filepath.Join(filepath.Dir(workflowDBPath(record.scope.StateDir, hash)), "workflow-locks", fmt.Sprintf("%x.lock", digest))
	instance, err := acquireRuntimeHostV2EvidenceExistingLock(ip)
	if err != nil {
		return err
	}
	defer instance.Release()
	lease, err := acquireRuntimeHostV2EvidenceExistingLock(workspaceLockPath(record.scope.StateDir, hash))
	if err != nil {
		return err
	}
	defer lease.Release()
	release, err := AcquireHostControlDispatchGate(ctx, gate.root, true)
	if err != nil {
		return err
	}
	defer release()
	if err := checkRuntimeHostV2ClosedIdentity(gate); err != nil {
		return err
	}
	q, raw, err := closureReceiptV2[RuntimeHostV2QuiescenceEvidenceV1](gate.root, runtimeHostV2QuiescenceFile)
	live, st := gate.root.Lstat(runtimeHostV2QuiescenceFile)
	if err != nil || st != nil || !os.SameFile(record.quiescenceInfo, live) || !bytes.Equal(record.quiescenceBytes, raw) || !reflect.DeepEqual(q, facts) {
		return errors.Join(ErrTaskConflict, err, st)
	}
	observed, err := service.readRuntimeHostV2QuiescenceFacts(ctx, record.scope, facts.TaskID, facts.TaskRevision, facts.WorkflowID, record.handoff, record.goalSeq, facts.HostID)
	if err != nil || !reflect.DeepEqual(facts, observed) {
		return errors.Join(ErrTaskConflict, err)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err := checkRuntimeHostV2ClosedIdentity(gate); err != nil {
		return err
	}
	_, _, err = writeRuntimeHostV2ClosureReceipt(gate.root, runtimeHostV2NormalCloseFile, expectedV2NormalClose(q, raw))
	return err
}

func checkRuntimeHostV2ClosedIdentity(gate *RuntimeHostParallelV2ClaimGate) error {
	if gate == nil || gate.root == nil || !gate.scope.RuntimeHostWorkspaceUnchanged() || !gate.sameControlFiles() {
		return ErrRuntimeHostParallelV2Control
	}
	base, err := gate.scope.OpenRuntimeHostControlBase(false)
	if err != nil {
		return err
	}
	defer base.Close()
	bi, err := base.Stat(".")
	if err != nil || !os.SameFile(bi, gate.baseInfo) {
		return ErrRuntimeHostParallelV2Control
	}
	ri, err := base.Lstat(gate.hostID)
	if err != nil || !ri.IsDir() || ri.Mode().Perm() != 0700 || !os.SameFile(ri, gate.rootInfo) {
		return ErrRuntimeHostParallelV2Control
	}
	own, err := gate.root.Stat(".")
	if err != nil || !os.SameFile(own, ri) {
		return ErrRuntimeHostParallelV2Control
	}
	obs, err := hostctrl.ReadObservation(gate.root, gate.hostID)
	if err != nil || obs.SelectedTask == nil || *obs.SelectedTask != gate.selection || obs.ScopeRecorded || !obs.CloseRecorded || obs.StopRequestRecorded || !gate.sameControlFiles() {
		return errors.Join(ErrRuntimeHostParallelV2Control, err)
	}
	return nil
}

// ReadRuntimeHostV2ClosureEvidenceV1 只从实际原显式夹具的当前状态双读；不存在或漂移均不返回有效证据。
// SQLite RO 仍可能维护副文件；不取得运行租约，不报告活性，更不授权后续派发。
func (service Service) ReadRuntimeHostV2ClosureEvidenceV1(ctx context.Context, scope TaskScope, id TaskID, revision uint64, wid workflow.ID, handoff []byte, goalSeq, hostID string) (RuntimeHostV2ClosureEvidenceV1, error) {
	var empty RuntimeHostV2ClosureEvidenceV1
	if ctx.Err() != nil || !ValidRuntimeHostControlID(hostID) {
		return empty, ErrTaskConflict
	}
	scope, _, err := taskParallelExecutionScopeV2(scope)
	if err != nil {
		return empty, err
	}
	ctl, err := ResolveRuntimeHostControlScope(scope.Workspace, scope.StateDir)
	if err != nil {
		return empty, err
	}
	base, err := ctl.OpenRuntimeHostControlBase(false)
	if err != nil {
		return empty, err
	}
	defer base.Close()
	root, info, err := OpenRuntimeHostPrivateDirectory(base, hostID)
	if err != nil {
		return empty, err
	}
	defer root.Close()
	first := RuntimeHostV2ClosureEvidenceV1{}
	for i := 0; i < 2; i++ {
		obs, err := service.InspectRuntimeHostService(ctx, scope.Workspace, scope.StateDir, hostID, 0)
		if err != nil || obs.SelectedTask == nil || obs.SelectedTask.Task != id || obs.SelectedTask.Workflow != string(wid) || !obs.CloseRecorded || obs.StopRequestRecorded || obs.ScopeRecorded {
			return empty, errors.Join(ErrTaskConflict, err)
		}
		q, raw, err := closureReceiptV2[RuntimeHostV2QuiescenceEvidenceV1](root, runtimeHostV2QuiescenceFile)
		if err != nil {
			return empty, err
		}
		closeReceipt, _, err := closureReceiptV2[RuntimeHostV2NormalCloseEvidenceV1](root, runtimeHostV2NormalCloseFile)
		if err != nil || closeReceipt != expectedV2NormalClose(q, raw) {
			return empty, errors.Join(ErrTaskConflict, err)
		}
		facts, err := service.readRuntimeHostV2QuiescenceFacts(ctx, scope, id, revision, wid, handoff, goalSeq, hostID)
		if err != nil || !reflect.DeepEqual(facts, q) || obs.SelectedTask.Revision != q.HostLaunch.PreparedRevision || obs.SelectedTask.DefinitionRevision != q.Definition.Revision {
			return empty, errors.Join(ErrTaskConflict, err)
		}
		next := RuntimeHostV2ClosureEvidenceV1{Quiescence: q, NormalClose: closeReceipt, ReadOnly: true, HostLiveness: "not_observed"}
		if i == 0 {
			first = next
		} else if !reflect.DeepEqual(first, next) {
			return empty, ErrTaskParallelRecoveryChangedV2
		}
	}
	reopened, err := ctl.OpenRuntimeHostControlBase(false)
	if err != nil {
		return empty, err
	}
	defer reopened.Close()
	now, err := reopened.Lstat(hostID)
	if err != nil || !os.SameFile(info, now) || !ctl.RuntimeHostWorkspaceUnchanged() || ctx.Err() != nil {
		return empty, ErrTaskParallelRecoveryChangedV2
	}
	return first, nil
}
