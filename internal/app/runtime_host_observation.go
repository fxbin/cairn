// [INPUT]: 显式工作区和 Run ID；可选原操作 ID 与启动事件哈希。
// [OUTPUT]: 分开显示 Run 持久阶段、工作流归属、操作活性与未观测的 Host。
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

// RuntimeOperationAnchor 将只读请求钉在确切已落盘的当前操作，而非猜测后续操作。
type RuntimeOperationAnchor struct {
	ID               domain.OperationID `json:"id"`
	StartedEventHash string             `json:"started_event_hash"`
}

// RuntimeOperationObservation 携带待结算操作的窄视图，不含 PID、参数或路径。
type RuntimeOperationObservation struct {
	RuntimeOperationAnchor
	Liveness OperationLivenessState `json:"liveness"`
	Basis    string                 `json:"basis"`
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
	result, err := service.inspectRun(ctx, stateDir, hash, runID, false, func(events []domain.Event, projection domain.RunProjection) error {
		if len(events) == 0 {
			return nil
		}
		if expected != nil {
			pending := projection.PendingOperation
			if expected.ID == "" || expected.StartedEventHash == "" || projection.Terminal() || pending == nil ||
				pending.ID != expected.ID || pending.StartedEventHash != expected.StartedEventHash {
				return ErrRuntimeObservationAnchor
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
	return view, nil
}
