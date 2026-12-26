//go:build darwin

// [INPUT]: 精确原宿主与命令坐标。
// [OUTPUT]: 原实体租约、任务、工作流和已校验 Journal 的只读联合窗口。
// [POS]: 不调用模型或恢复，不登记新所有者，不授予执行权。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	tasksqlite "github.com/fxbin/cairn/internal/capabilities/task/sqlite"
	"os"

	"github.com/fxbin/cairn/internal/adapters/journal/sqlite"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/domain"
	"github.com/fxbin/cairn/internal/runtime/processowner"
)

// residentRecoveryAttempt 冷读原规范启动意图；其派生坐标必须在观察锁内再次核对。
func residentRecoveryAttempt(scope RuntimeHostControlScope, hostID string) (ResidentHostLaunchAttempt, string, error) {
	base, _, err := openResidentBase(scope, false)
	if err != nil {
		return ResidentHostLaunchAttempt{}, "", ErrResidentHostOwnerUnknown
	}
	defer base.Close()
	host, info, err := OpenRuntimeHostPrivateDirectory(base, hostID)
	if err != nil {
		return ResidentHostLaunchAttempt{}, "", ErrResidentHostOwnerUnknown
	}
	defer host.Close()
	raw, err := residentOwnerBytes(host, residentLaunchReceipt)
	var attempt ResidentHostLaunchAttempt
	if !residentPrivateDir(info) || err != nil || json.Unmarshal(raw, &attempt) != nil || attempt.HostID != hostID ||
		attempt.ScopeDigest != residentDigest([]byte("cairn-resident-scope-v1\x00"+scope.Workspace+"\x00"+scope.StateDir)) {
		return ResidentHostLaunchAttempt{}, "", ErrResidentHostOwnerUnknown
	}
	digest, err := ReadResidentHostLaunchAttempt(host, attempt)
	if err != nil || digest != residentDigest(raw) {
		return ResidentHostLaunchAttempt{}, "", ErrResidentHostOwnerUnknown
	}
	after, err := base.Lstat(hostID)
	if err != nil || !os.SameFile(info, after) {
		return ResidentHostLaunchAttempt{}, "", ErrResidentHostOwnerUnknown
	}
	return attempt, digest, nil
}

// residentRecoveryTaskBinding 固定本次联合观察的任务版本、工作流链头和首个 Worker 创建锚点。
type residentRecoveryTaskBinding struct {
	revision      uint64
	state         string
	sequence      uint64
	head          string
	workspaceHash string
	sessionID     string
	attempt       workflow.Attempt
}

// readResidentRecoveryTaskBinding 从原任务与工作流重放获取准确的首个 Worker；不把声明或缺失运行当作已派发。
func (service Service) readResidentRecoveryTaskBinding(ctx context.Context, scope RuntimeHostControlScope, attempt ResidentHostLaunchAttempt, runID domain.RunID) (residentRecoveryTaskBinding, error) {
	selected := attempt.Selection
	workspaceHash := residentDigest([]byte(scope.Workspace))
	store, err := tasksqlite.Open(ctx, (TaskScope{StateDir: scope.StateDir}).databasePath(workspaceHash), true)
	if err != nil {
		return residentRecoveryTaskBinding{}, ErrResidentRecoveryBinding
	}
	current, _, err := store.Read(ctx, selected.Task)
	closeErr := store.Close()
	if err != nil || closeErr != nil || current.WorkspaceHash != workspaceHash || current.WorkflowBinding == nil || !current.WorkflowBinding.Attached || current.WorkflowBinding.WorkflowID != selected.Workflow ||
		current.WorkflowBinding.DefinitionRevision != selected.DefinitionRevision || current.WorkflowBinding.ConfigFingerprint != attempt.ConfigFingerprint ||
		current.WorkflowBinding.AuthorizedRevision == 0 || current.WorkflowBinding.AuthorizedRevision+1 != selected.Revision || current.Revision <= selected.Revision {
		return residentRecoveryTaskBinding{}, ErrResidentRecoveryBinding
	}
	snapshot, history, err := loadTaskWorkflowHistory(ctx, scope.StateDir, workspaceHash, current)
	if err != nil || len(history) == 0 || validateTaskWorkflowSnapshot(current, snapshot) != nil ||
		snapshot.HostLaunch == nil || snapshot.HostLaunch.PreparedRevision != selected.Revision ||
		snapshot.HostLaunch.LaunchSHA256 != residentDigest([]byte("cairn-host-launch-v1:"+attempt.HostID)) ||
		len(snapshot.Steps) == 0 || snapshot.Kinds[snapshot.Steps[0].ID] != workflow.StepKindExecute {
		return residentRecoveryTaskBinding{}, ErrResidentRecoveryBinding
	}
	attempts := snapshot.Attempts[snapshot.Steps[0].ID]
	if len(attempts) == 0 || attempts[0].Number != 1 || attempts[0].RunID != runID {
		return residentRecoveryTaskBinding{}, ErrResidentRecoveryBinding
	}
	return residentRecoveryTaskBinding{revision: current.Revision, state: string(current.State), sequence: snapshot.LastSeq,
		head: history[len(history)-1].EventHash, workspaceHash: workspaceHash, sessionID: snapshot.SessionID, attempt: attempts[0]}, nil
}

// residentRecoveryJournalCheck 核对同一 Journal 快照的 Worker 创建、原命令启动及原宿主的进程范围（包括已结算命令）。
func residentRecoveryJournalCheck(binding residentRecoveryTaskBinding, owner processowner.BirthIdentity, operation domain.OperationID) func([]domain.Event, sqlite.RecoveryFenceObservation) error {
	return func(events []domain.Event, observed sqlite.RecoveryFenceObservation) error {
		run, err := domain.Replay(events)
		if err != nil || validateWorkflowAttemptRun(binding.workspaceHash, binding.sessionID, binding.attempt, run, events) != nil {
			return ErrResidentRecoveryBinding
		}
		for _, event := range events {
			if event.EventHash != observed.StartedEventHash {
				continue
			}
			var started struct {
				Tool  string `json:"tool_name"`
				Class string `json:"side_effect_class"`
				PID   int    `json:"owner_pid"`
				Scope string `json:"owner_scope"`
			}
			if event.Type != domain.EventOperationStarted || event.OperationID == nil || *event.OperationID != operation ||
				json.Unmarshal(event.Payload, &started) != nil || started.Tool != "exec_command" || started.Class != "process" || started.PID != owner.PID || started.Scope != owner.Scope {
				return ErrResidentRecoveryBinding
			}
			return nil
		}
		return ErrResidentRecoveryBinding
	}
}

// InspectResidentRuntimeRecovery 在原宿主确定缺席并取得实体观察租约后双读绑定；不声称跨存储原子性或后续不变。
func (service Service) InspectResidentRuntimeRecovery(ctx context.Context, options ResidentRecoveryInspectOptions) (view ResidentRecoveryInspectView, err error) {
	if options.Workspace == "" || options.StateDir == "" || !ValidRuntimeHostControlID(options.HostID) || options.RunID == "" || options.OperationID == "" || (options.StartedHash == "") != options.LocateStart {
		return view, ErrRuntimeRecoveryStart
	}
	scope, err := ResolveRuntimeHostControlScope(options.Workspace, options.StateDir)
	if err != nil {
		return view, ErrResidentHostOwnerUnknown
	}
	attempt, digest, err := residentRecoveryAttempt(scope, options.HostID)
	if err != nil {
		return view, err
	}
	pre, err := InspectResidentHostOwner(scope, options.HostID, attempt.Selection, digest)
	if err != nil {
		return view, ErrResidentHostOwnerUnknown
	}
	if pre.OwnerState != processowner.BirthAbsent || pre.LeaseState != ResidentLeaseFree || !pre.RecoveryOnlyEligible {
		return view, fmt.Errorf("%w: owner %s, lease %s", ErrResidentHostRecoveryBlocked, pre.OwnerState, pre.LeaseState)
	}
	observer, err := AcquireResidentHostRecovery(scope, options.HostID, attempt.Selection, digest)
	if err != nil {
		return view, ErrResidentHostRecoveryBlocked
	}
	defer func() {
		if e := observer.Close(); e != nil && err == nil {
			view = ResidentRecoveryInspectView{}
			err = ErrResidentHostRecoveryBlocked
		}
	}()
	if observer.Observation().Receipt != pre.Receipt || observer.inspectDispatch(attempt, digest) != nil {
		return view, ErrResidentRecoveryBinding
	}
	dbIdentity, err := captureResidentRecoveryDBIdentity(scope)
	if err != nil {
		return view, ErrResidentRecoveryBinding
	}
	dbUnchanged := func() bool {
		next, e := captureResidentRecoveryDBIdentity(scope)
		return e == nil && sameResidentRecoveryDBIdentity(dbIdentity, next)
	}
	first, err := service.readResidentRecoveryTaskBinding(ctx, scope, attempt, options.RunID)
	if err != nil || !dbUnchanged() {
		return view, ErrResidentRecoveryBinding
	}
	read := func(binding residentRecoveryTaskBinding) (RuntimeHostRecoveryStatus, error) {
		return service.inspectRuntimeHostRecoveryStatus(ctx, scope.Workspace, scope.StateDir, options.RunID, options.OperationID, options.StartedHash, options.LocateStart,
			residentRecoveryJournalCheck(binding, pre.Receipt.Owner, options.OperationID))
	}
	status, err := read(first)
	if err != nil {
		if errors.Is(err, ErrRuntimeRecoveryStart) {
			return view, ErrRuntimeRecoveryStart
		}
		return view, ErrResidentRecoveryBinding
	}
	if !dbUnchanged() {
		return view, ErrResidentRecoveryBinding
	}
	second, err := service.readResidentRecoveryTaskBinding(ctx, scope, attempt, options.RunID)
	if err != nil || !sameResidentRecoveryTaskBinding(first, second) || !dbUnchanged() {
		return view, ErrResidentRecoveryBinding
	}
	again, err := read(second)
	if err != nil || status != again || !dbUnchanged() || observer.inspectDispatch(attempt, digest) != nil {
		return view, ErrResidentRecoveryBinding
	}
	if status.OriginalUnsettled && status.OriginalOperationLiveness != OperationOwnerLost {
		return view, ErrResidentHostRecoveryBlocked
	}
	return ResidentRecoveryInspectView{HostID: options.HostID, Selection: attempt.Selection, AttemptDigest: digest, OwnerState: pre.OwnerState, LeaseBeforeAcquire: pre.LeaseState,
		TaskRevision: first.revision, TaskState: first.state, WorkflowSequence: first.sequence, WorkflowHeadHash: first.head, Journal: status, DispatchAuthorized: false, CurrentVerification: "not_examined"}, nil
}

// sameResidentRecoveryTaskBinding 依赖两轮日志链头与任务版本；尝试本身由相同工作流链重放。
func sameResidentRecoveryTaskBinding(a, b residentRecoveryTaskBinding) bool {
	return a.revision == b.revision && a.state == b.state && a.sequence == b.sequence && a.head == b.head && a.workspaceHash == b.workspaceHash && a.sessionID == b.sessionID &&
		a.attempt.RunID == b.attempt.RunID && a.attempt.CreationEventID == b.attempt.CreationEventID && a.attempt.ConfigFingerprint == b.attempt.ConfigFingerprint
}
