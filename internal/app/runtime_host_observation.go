// [INPUT]: 显式工作区和 Run ID；可选原操作 ID、启动事件哈希和期望 Run 链头。
// [OUTPUT]: 分开显示 Run 持久阶段、工作流归属、操作活性及只读恢复证据。
// [POS]: 复用只读 Journal 和工作流归属核对，不运行或改变状态。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 本文件仅包装现有的运行观察，不启用独立宿主。
// Author: fxbin
package app

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/domain"
)

// ErrRuntimeObservationAnchor 表示要求的启动锚点已不是当前未结算操作。
var ErrRuntimeObservationAnchor = errors.New("operation start is not the current pending operation")

// ErrRuntimeObservationHead 表示自上次观察后，原操作对应的 Run 链头已经变化。
var ErrRuntimeObservationHead = errors.New("run journal head changed since observation")

// RuntimeOperationAnchor 将只读请求钉在确切已落盘的当前操作，而非猜测后续操作。
type RuntimeOperationAnchor struct {
	ID               domain.OperationID `json:"id"`
	StartedEventHash string             `json:"started_event_hash"`

	// ExpectedJournalHeadHash 可收紧读回原观察；命中也不授权写入或继续。
	ExpectedJournalHeadHash string `json:"-"`
}

// RuntimeOperationObservation 携带待结算操作的窄视图，不含 PID、参数或路径。
type RuntimeOperationObservation struct {
	RuntimeOperationAnchor
	Liveness OperationLivenessState `json:"liveness"`
	Basis    string                 `json:"basis"`
}

// RuntimeRecoveryDisposition 只解释 Run 快照，不判定任务完成或执行授权。
type RuntimeRecoveryDisposition string

const (
	RuntimeRecoveryRunTerminal      RuntimeRecoveryDisposition = "run_terminal"
	RuntimeRecoveryOriginalInFlight RuntimeRecoveryDisposition = "original_operation_in_flight"
	RuntimeRecoveryReconcilePending RuntimeRecoveryDisposition = "reconciliation_pending"
	RuntimeRecoveryCancellationOpen RuntimeRecoveryDisposition = "cancellation_unsettled"
	RuntimeRecoveryApprovalPending  RuntimeRecoveryDisposition = "human_approval_pending"
	RuntimeRecoveryUndetermined     RuntimeRecoveryDisposition = "undetermined"
)

// RuntimeHostRecovery 以同一 Run Journal 链头标识原观察，不是续跑或接管凭据。
type RuntimeHostRecovery struct {
	Disposition                RuntimeRecoveryDisposition `json:"disposition"`
	JournalHeadHash            string                     `json:"journal_head_hash"`
	PendingApprovalOperationID domain.OperationID         `json:"pending_approval_operation_id,omitempty"`
}

// RuntimeHostObservation 区分已有持久事实与瞬态观测；没有独立 Host 活性来源。
type RuntimeHostObservation struct {
	WorkspaceHash   string                       `json:"workspace_hash"`
	RunID           domain.RunID                 `json:"run_id"`
	RunPhase        string                       `json:"run_phase"`
	RunTerminal     bool                         `json:"run_terminal"`
	JournalSequence uint64                       `json:"journal_sequence"`
	PendingApproval bool                         `json:"pending_approval"`
	WorkflowBinding string                       `json:"workflow_binding"`
	WorkflowBasis   string                       `json:"workflow_basis"`
	HostLiveness    string                       `json:"host_liveness"`
	Operation       *RuntimeOperationObservation `json:"pending_operation,omitempty"`
	Recovery        RuntimeHostRecovery          `json:"recovery"`
}

// InspectRuntimeHost 只查一个 Run；归属的旧版索引是独立读视图，不与 Run 序号组成事务。
func (service Service) InspectRuntimeHost(ctx context.Context, scope WorkflowScope, runID domain.RunID, expected *RuntimeOperationAnchor) (RuntimeHostObservation, error) {
	_, hash, err := workspaceFor(scope.Workspace, scope.Config)
	if err != nil {
		return RuntimeHostObservation{}, err
	}
	if scope.StateDir == "" {
		scope.StateDir = DefaultStateDir()
	}
	stateDir, err := filepath.Abs(scope.StateDir)
	if err != nil {
		return RuntimeHostObservation{}, err
	}
	var marked bool
	var journalHead string
	result, err := service.inspectRun(ctx, stateDir, hash, runID, false, func(events []domain.Event, projection domain.RunProjection) error {
		if len(events) == 0 {
			return nil
		}
		if projection.WorkspaceHash != hash {
			return ErrStateCorrupt
		}
		journalHead = events[len(events)-1].EventHash
		if expected != nil {
			pending := projection.PendingOperation
			if expected.ID == "" || expected.StartedEventHash == "" || projection.Terminal() || pending == nil ||
				pending.ID != expected.ID || pending.StartedEventHash != expected.StartedEventHash {
				return ErrRuntimeObservationAnchor
			}
			if expected.ExpectedJournalHeadHash != "" && expected.ExpectedJournalHeadHash != journalHead {
				return ErrRuntimeObservationHead
			}
		}
		var markErr error
		marked, markErr = runCreationMarksWorkflow(events[0])
		return markErr
	})
	if err != nil {
		return RuntimeHostObservation{}, err
	}
	projection := result.Projection
	view := RuntimeHostObservation{
		WorkspaceHash: hash, RunID: projection.ID, RunPhase: projection.Phase(),
		RunTerminal: projection.Terminal(), JournalSequence: projection.LastSeq,
		PendingApproval: result.Summary.PendingApproval, HostLiveness: "not_observed",
	}
	switch {
	case marked:
		view.WorkflowBinding, view.WorkflowBasis = "bound", "run_creation"
	case scope.Config.Preset == config.PresetMinimal:
		view.WorkflowBinding, view.WorkflowBasis = "unknown", "historical_index_disabled"
	default:
		err = checkHistoricalWorkflowBinding(ctx, stateDir, hash, runID)
		switch {
		case errors.Is(err, ErrWorkflowRunControlled):
			view.WorkflowBinding, view.WorkflowBasis = "bound", "separate_historical_index"
		case err != nil:
			return RuntimeHostObservation{}, err
		default:
			view.WorkflowBinding, view.WorkflowBasis = "not_observed", "run_creation_and_separate_historical_index"
		}
	}
	if pending := projection.PendingOperation; pending != nil && !view.RunTerminal {
		operation := &RuntimeOperationObservation{
			RuntimeOperationAnchor: RuntimeOperationAnchor{ID: pending.ID, StartedEventHash: pending.StartedEventHash},
			Liveness:               result.Summary.OperationLiveness,
		}
		switch operation.Liveness {
		case OperationInFlight:
			operation.Basis = "matching_in_process_handle"
		case OperationOwnerLost:
			operation.Basis = "owner_absent_in_same_process_scope"
		case OperationLivenessUnknown:
			operation.Basis = "insufficient_process_evidence"
		default:
			operation.Liveness, operation.Basis = OperationLivenessUnknown, "no_process_observation"
		}
		view.Operation = operation
	}
	view.Recovery = describeRuntimeHostRecovery(view, projection, journalHead)
	return view, nil
}

// describeRuntimeHostRecovery 保留未决证据优先级。没有待结算锚点不等于没有派发或可安全重跑。
func describeRuntimeHostRecovery(view RuntimeHostObservation, projection domain.RunProjection, journalHead string) RuntimeHostRecovery {
	recovery := RuntimeHostRecovery{JournalHeadHash: journalHead}
	if !view.RunTerminal && projection.PendingApproval != nil {
		recovery.PendingApprovalOperationID = projection.PendingApproval.OperationID
	}
	switch {
	case view.RunTerminal:
		recovery.Disposition = RuntimeRecoveryRunTerminal
	case view.Operation != nil && view.Operation.Liveness == OperationInFlight:
		recovery.Disposition = RuntimeRecoveryOriginalInFlight
	case projection.Cancelling():
		recovery.Disposition = RuntimeRecoveryCancellationOpen
	case view.RunPhase == "waiting_reconcile":
		recovery.Disposition = RuntimeRecoveryReconcilePending
	case view.PendingApproval:
		recovery.Disposition = RuntimeRecoveryApprovalPending
	default:
		recovery.Disposition = RuntimeRecoveryUndetermined
	}
	return recovery
}
