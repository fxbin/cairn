// [INPUT]: 显式本机工作区、状态目录及原 Run/命令启动锚点。
// [OUTPUT]: 同一只读 Journal 中的原操作结算事件、已存围栏代次、原待决操作的瞬时观测。
// [POS]: 不装配配置、权限或工具；不创建围栏，不接管或重派。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
package app

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/fxbin/cairn/internal/adapters/journal/sqlite"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/domain"
	"github.com/fxbin/cairn/internal/ports"
)

// ErrRuntimeRecoveryStart 表示要求的过程启动锚点不匹配选定日志。
var ErrRuntimeRecoveryStart = errors.New("original process start not found in the selected run")

// RuntimeHostRecoveryStatus 分开呈现 Journal 记录与瞬时进程观测；零代不表示可重试或当前无执行者。
type RuntimeHostRecoveryStatus struct {
	RunID                     domain.RunID           `json:"run_id"`
	OperationID               domain.OperationID     `json:"operation_id"`
	StartedEventHash          string                 `json:"started_event_hash"`
	JournalHeadHash           string                 `json:"journal_head_hash"`
	RunPhase                  string                 `json:"run_phase"`
	RunTerminal               bool                   `json:"run_terminal"`
	SettlementType            domain.EventType       `json:"settlement_type,omitempty"`
	SettlementEventHash       string                 `json:"settlement_event_hash,omitempty"`
	AbortTerminalPending      bool                   `json:"abort_terminal_pending,omitempty"`
	OriginalUnsettled         bool                   `json:"original_unsettled"`
	OriginalOperationLiveness OperationLivenessState `json:"original_operation_liveness,omitempty"`
	FenceGeneration           uint64                 `json:"fence_generation"`
	ReconciledEventHash       string                 `json:"reconciled_event_hash,omitempty"`
}

// InspectRuntimeHostRecoveryStatus 冷读原命令；可显式按操作编号唯一定位原启动；仅针对同一快照中仍待结算的原操作复用瞬时观测。
func (service Service) InspectRuntimeHostRecoveryStatus(ctx context.Context, workspace, stateDir string, runID domain.RunID, operationID domain.OperationID, startedHash string, locateStart bool) (RuntimeHostRecoveryStatus, error) {
	return service.inspectRuntimeHostRecoveryStatus(ctx, workspace, stateDir, runID, operationID, startedHash, locateStart, nil)
}

// inspectRuntimeHostRecoveryStatus 允许在原同一只读事务内核验附加的宿主绑定，不改变既有 status 语义。
func (service Service) inspectRuntimeHostRecoveryStatus(ctx context.Context, workspace, stateDir string, runID domain.RunID, operationID domain.OperationID, startedHash string, locateStart bool, check func([]domain.Event, sqlite.RecoveryFenceObservation) error) (RuntimeHostRecoveryStatus, error) {
	if workspace == "" || stateDir == "" || runID == "" || operationID == "" || (startedHash == "") != locateStart {
		return RuntimeHostRecoveryStatus{}, ErrRuntimeRecoveryStart
	}
	_, workspaceHash, err := workspaceFor(workspace, config.Config{})
	if err != nil {
		return RuntimeHostRecoveryStatus{}, err
	}
	stateDir, err = filepath.Abs(stateDir)
	if err != nil {
		return RuntimeHostRecoveryStatus{}, err
	}
	journal, err := openReadOnlyJournalContext(ctx, stateDir, workspaceHash)
	if err != nil {
		return RuntimeHostRecoveryStatus{}, err
	}
	defer journal.Close()

	attempt := sqlite.RecoveryAttempt{WorkspaceHash: workspaceHash, RunID: runID, OperationID: operationID, StartedEventHash: startedHash}
	var observed sqlite.RecoveryFenceObservation
	var originalLiveness OperationLivenessState
	err = journal.WithRunReadSnapshot(ctx, func(snapshot *sqlite.RunReadSnapshot) error {
		var readErr error
		observed, readErr = snapshot.ObserveRecoveryFence(ctx, attempt)
		if readErr == nil && observed.OriginalUnsettled {
			anchor := ports.OperationStart{WorkspaceHash: workspaceHash, RunID: runID, OperationID: operationID, EventHash: observed.StartedEventHash}
			originalLiveness = service.liveness.stateForProcess(stateDir, anchor, observed.OriginalProcessOwner)
		}
		if readErr == nil && check != nil {
			events, e := snapshot.Load(ctx, runID)
			if e != nil {
				return e
			}
			return check(events, observed)
		}
		return readErr
	})
	if errors.Is(err, sqlite.ErrConflict) {
		return RuntimeHostRecoveryStatus{}, ErrRuntimeRecoveryStart
	}
	if err != nil {
		return RuntimeHostRecoveryStatus{}, err
	}
	return RuntimeHostRecoveryStatus{
		RunID: runID, OperationID: operationID, StartedEventHash: observed.StartedEventHash, JournalHeadHash: observed.JournalHeadHash,
		RunPhase: observed.RunPhase, RunTerminal: observed.RunTerminal, OriginalUnsettled: observed.OriginalUnsettled,
		OriginalOperationLiveness: originalLiveness,
		SettlementType:            observed.SettlementType, SettlementEventHash: observed.SettlementEventHash,
		AbortTerminalPending: observed.AbortTerminalPending,
		FenceGeneration:      observed.FenceGeneration, ReconciledEventHash: observed.ReconciledEventHash,
	}, nil
}
