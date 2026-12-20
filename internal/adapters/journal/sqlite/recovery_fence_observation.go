// [INPUT]: 只读事务中原 Run、原进程操作和启动事件的确切锚点。
// [OUTPUT]: 已验证原日志中的 Run 阶段、原操作结算事件及可选围栏代次，不返回正文或操作者标记；原操作仍待结算时供 App 内部读取原进程范围。
// [POS]: 同一 SQLite 读快照；不初始化围栏、不修改权限。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/fxbin/cairn/internal/domain"
)

// RecoveryFenceObservation 是一个具体进程操作的本地 Journal 证据，不是运行或恢复许可。
type RecoveryFenceObservation struct {
	StartedEventHash     string
	SettlementType       domain.EventType
	SettlementEventHash  string
	AbortTerminalPending bool
	JournalHeadHash      string
	RunPhase             string
	RunTerminal          bool
	OriginalUnsettled    bool
	OriginalProcessOwner domain.OperationProcessOwner `json:"-"`
	FenceGeneration      uint64
	ReconciledEventHash  string
}

// ObserveRecoveryFence 在同一快照校验或唯一定位原进程启动，再按完整锚点检查围栏记录；不写入。
func (snapshot *RunReadSnapshot) ObserveRecoveryFence(ctx context.Context, attempt RecoveryAttempt) (RecoveryFenceObservation, error) {
	if attempt.WorkspaceHash == "" || attempt.RunID == "" || attempt.OperationID == "" || (attempt.StartedEventHash != "" && !validFenceHash(attempt.StartedEventHash)) {
		return RecoveryFenceObservation{}, ErrConflict
	}
	events, err := snapshot.Load(ctx, attempt.RunID)
	if err != nil {
		return RecoveryFenceObservation{}, err
	}
	if len(events) == 0 {
		return RecoveryFenceObservation{}, ErrConflict
	}
	projection, err := domain.Replay(events)
	if err != nil {
		return RecoveryFenceObservation{}, fmt.Errorf("%w: %v", ErrPersistedContent, err)
	}
	if projection.WorkspaceHash != attempt.WorkspaceHash {
		return RecoveryFenceObservation{}, ErrConflict
	}
	startIndex, ok := recoveryProcessStart(events, attempt)
	if !ok {
		return RecoveryFenceObservation{}, ErrConflict
	}
	resolvedStart := events[startIndex].EventHash
	attempt.StartedEventHash = resolvedStart
	pending := projection.PendingOperation
	view := RecoveryFenceObservation{
		StartedEventHash: resolvedStart, JournalHeadHash: events[len(events)-1].EventHash, RunPhase: projection.Phase(), RunTerminal: projection.Terminal(),
		OriginalUnsettled: pending != nil && pending.ID == attempt.OperationID && pending.StartedEventHash == attempt.StartedEventHash,
	}
	if view.OriginalUnsettled {
		view.OriginalProcessOwner = pending.Owner
	} else {
		for index := startIndex + 1; index < len(events); index++ {
			e := events[index]
			if e.OperationID == nil || *e.OperationID != attempt.OperationID {
				continue
			}
			switch e.Type {
			case domain.EventOperationSucceeded, domain.EventOperationFailed, domain.EventOperationCancelled, domain.EventOperationReconciled:
				view.SettlementType, view.SettlementEventHash = e.Type, e.EventHash
				if e.Type == domain.EventOperationReconciled && !view.RunTerminal && view.RunPhase == "running" && pending == nil &&
					len(projection.StartedOperations()) == 0 {
					aborted, err := recoveryAbortTerminalCut(events[startIndex], e, events[index+1:])
					if err != nil {
						return RecoveryFenceObservation{}, err
					}
					view.AbortTerminalPending = aborted
				}
			}
			if view.SettlementEventHash != "" {
				break
			}
		}
	}
	var objectType string
	const tableQuery = "SELECT type FROM sqlite_schema WHERE name = 'host_recovery_fences'"
	if err := snapshot.tx.QueryRowContext(ctx, tableQuery).Scan(&objectType); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return view, nil
		}
		return RecoveryFenceObservation{}, err
	}
	if objectType != "table" {
		return RecoveryFenceObservation{}, ErrPersistedContent
	}

	// 按主键找到行后须再验证原绑定；一行绑错不能伪装成没有记录。
	var workspace, start, actor string
	err = snapshot.tx.QueryRowContext(ctx, `SELECT workspace_hash, started_hash, actor, generation, reconciled_hash
		FROM host_recovery_fences WHERE run_id = ? AND operation_id = ?`, attempt.RunID, attempt.OperationID).
		Scan(&workspace, &start, &actor, &view.FenceGeneration, &view.ReconciledEventHash)
	if errors.Is(err, sql.ErrNoRows) {
		return view, nil
	}
	if err != nil {
		return RecoveryFenceObservation{}, err
	}
	if workspace != attempt.WorkspaceHash || start != attempt.StartedEventHash || !validFenceActor(actor) {
		return RecoveryFenceObservation{}, ErrPersistedContent
	}
	switch view.FenceGeneration {
	case 1:
		if view.ReconciledEventHash != "" {
			return RecoveryFenceObservation{}, ErrPersistedContent
		}
	case 2:
		if !view.RunTerminal || !validFenceHash(view.ReconciledEventHash) || !matchesManualFenceEvidence(events, attempt, view.ReconciledEventHash) {
			return RecoveryFenceObservation{}, ErrPersistedContent
		}
	default:
		return RecoveryFenceObservation{}, ErrPersistedContent
	}
	return view, nil
}

// recoveryAbortTerminalCut 只认同一原轮次的放弃回执及可选失败关闭，不推断后续状态或原命令效果。
func recoveryAbortTerminalCut(start, receipt domain.Event, suffix []domain.Event) (bool, error) {
	if start.TurnID == nil || *start.TurnID == "" || receipt.TurnID == nil || *receipt.TurnID != *start.TurnID || len(suffix) > 1 {
		return false, nil
	}
	var settlement struct {
		Verdict string `json:"verdict"`
	}
	if err := json.Unmarshal(receipt.Payload, &settlement); err != nil {
		return false, fmt.Errorf("%w: decode original settlement", ErrPersistedContent)
	}
	if settlement.Verdict != "abort_run" {
		return false, nil
	}
	if len(suffix) == 0 {
		return true, nil
	}
	close := suffix[0]
	if close.Type != domain.EventTurnClosed || close.TurnID == nil || *close.TurnID != *start.TurnID ||
		(close.OperationID != nil && (start.OperationID == nil || *close.OperationID != *start.OperationID)) {
		return false, nil
	}
	var terminal domain.TurnClosedPayload
	if err := json.Unmarshal(close.Payload, &terminal); err != nil {
		return false, fmt.Errorf("%w: decode original turn close", ErrPersistedContent)
	}
	return terminal.Outcome == "failed", nil
}

// recoveryProcessStart 校验指定启动摘要，未指定时要求原操作只有一个启动事件，且必须是进程命令。
func recoveryProcessStart(events []domain.Event, attempt RecoveryAttempt) (int, bool) {
	start := -1
	for i, event := range events {
		if event.Type != domain.EventOperationStarted || event.OperationID == nil || *event.OperationID != attempt.OperationID {
			continue
		}
		if attempt.StartedEventHash != "" && event.EventHash != attempt.StartedEventHash {
			continue
		}
		var payload struct {
			Tool  string `json:"tool_name"`
			Class string `json:"side_effect_class"`
		}
		if start >= 0 || json.Unmarshal(event.Payload, &payload) != nil || payload.Tool != "exec_command" || payload.Class != "process" {
			return -1, false
		}
		start = i
	}
	return start, start >= 0
}
