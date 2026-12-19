// [INPUT]: 同一 Run Journal 的确切进程操作、链头及原人工对账事件。
// [OUTPUT]: 隔离评审的操作代次；不是启动、重派、对账或接管授权。
// [POS]: 使用原 runs.db 的独立表和现有写事务，不接入普通事件追加和运行入口。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
package sqlite

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/fxbin/cairn/internal/domain"
)

// RecoveryAttempt 是一条已落盘的原进程操作的确切身份，不从 PID 或空观察推断。
type RecoveryAttempt struct {
	WorkspaceHash    string
	RunID            domain.RunID
	OperationID      domain.OperationID
	StartedEventHash string
}

// RecoveryFence 是隔离评审记录。Actor 是记录标识而不是经过认证的进程或持有者。
type RecoveryFence struct {
	Attempt             RecoveryAttempt
	Actor               string
	Generation          uint64
	ReconciledEventHash string
}

// RecordRecoveryFence 仅在显式调用且匹配原未结算命令时登记第一代。
// 普通打开、读取和追加均不建表；无执行代码以此记录为权限。
func (journal *Journal) RecordRecoveryFence(ctx context.Context, attempt RecoveryAttempt, headHash, actor string) (RecoveryFence, error) {
	if !validFenceActor(actor) {
		return RecoveryFence{}, ErrConflict
	}
	tx, err := journal.db.BeginTx(ctx, nil)
	if err != nil {
		return RecoveryFence{}, err
	}
	defer tx.Rollback()
	_, projection, err := inspectFenceRun(ctx, tx, attempt, headHash)
	if err != nil {
		return RecoveryFence{}, err
	}
	pending := projection.PendingOperation
	if projection.State != domain.RunRunning || pending == nil || pending.SideEffectClass != "process" ||
		pending.ToolName != "exec_command" || pending.ID != attempt.OperationID || pending.StartedEventHash != attempt.StartedEventHash {
		return RecoveryFence{}, ErrConflict
	}
	if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS host_recovery_fences (
		workspace_hash TEXT NOT NULL, run_id TEXT NOT NULL, operation_id TEXT NOT NULL,
		started_hash TEXT NOT NULL, actor TEXT NOT NULL, generation INTEGER NOT NULL,
		reconciled_hash TEXT NOT NULL,
		PRIMARY KEY (run_id, operation_id),
		CHECK ((generation = 1 AND reconciled_hash = '') OR
		       (generation = 2 AND length(reconciled_hash) = 64))
	)`); err != nil {
		return RecoveryFence{}, err
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO host_recovery_fences
		(workspace_hash, run_id, operation_id, started_hash, actor, generation, reconciled_hash)
		VALUES (?,?,?,?,?,1,'') ON CONFLICT (run_id, operation_id) DO NOTHING`,
		attempt.WorkspaceHash, attempt.RunID, attempt.OperationID, attempt.StartedEventHash, actor)
	if err := commitFenceChange(tx, result, err); err != nil {
		return RecoveryFence{}, err
	}
	return RecoveryFence{Attempt: attempt, Actor: actor, Generation: 1}, nil
}

// AdvanceReviewedRecoveryFence 仅为已结束原 Run 的一次人工复核写入第二代。
// 它不接收待执行任务、不追加领域事件，也不允许复用旧的对账事件再增代。
func (journal *Journal) AdvanceReviewedRecoveryFence(ctx context.Context, prior RecoveryFence, headHash, reconciledHash, nextActor string) (RecoveryFence, error) {
	if prior.Generation != 1 || prior.ReconciledEventHash != "" || !validFenceActor(prior.Actor) ||
		!validFenceActor(nextActor) || nextActor == prior.Actor || !validFenceHash(reconciledHash) {
		return RecoveryFence{}, ErrConflict
	}
	tx, err := journal.db.BeginTx(ctx, nil)
	if err != nil {
		return RecoveryFence{}, err
	}
	defer tx.Rollback()
	attempt := prior.Attempt
	events, projection, err := inspectFenceRun(ctx, tx, attempt, headHash)
	if err != nil {
		return RecoveryFence{}, err
	}
	if !projection.Terminal() || !matchesManualFenceEvidence(events, attempt, reconciledHash) {
		return RecoveryFence{}, ErrConflict
	}
	result, err := tx.ExecContext(ctx, `UPDATE host_recovery_fences
		SET generation = 2, actor = ?, reconciled_hash = ?
		WHERE workspace_hash = ? AND run_id = ? AND operation_id = ? AND started_hash = ?
		  AND actor = ? AND generation = 1 AND reconciled_hash = ''`,
		nextActor, reconciledHash, attempt.WorkspaceHash, attempt.RunID, attempt.OperationID,
		attempt.StartedEventHash, prior.Actor)
	if err := commitFenceChange(tx, result, err); err != nil {
		return RecoveryFence{}, err
	}
	return RecoveryFence{Attempt: attempt, Actor: nextActor, Generation: 2, ReconciledEventHash: reconciledHash}, nil
}

// ReadRecoveryFence 冷读原登记；不存在时不初始化，也不能把缺记录视为可执行。
func (journal *Journal) ReadRecoveryFence(ctx context.Context, attempt RecoveryAttempt) (RecoveryFence, error) {
	fence := RecoveryFence{Attempt: attempt}
	err := journal.db.QueryRowContext(ctx, `SELECT actor, generation, reconciled_hash FROM host_recovery_fences
		WHERE workspace_hash = ? AND run_id = ? AND operation_id = ? AND started_hash = ?`,
		attempt.WorkspaceHash, attempt.RunID, attempt.OperationID, attempt.StartedEventHash).
		Scan(&fence.Actor, &fence.Generation, &fence.ReconciledEventHash)
	if err != nil {
		return RecoveryFence{}, err
	}
	if !validFenceActor(fence.Actor) || !((fence.Generation == 1 && fence.ReconciledEventHash == "") ||
		(fence.Generation == 2 && validFenceHash(fence.ReconciledEventHash))) {
		return RecoveryFence{}, ErrPersistedContent
	}
	return fence, nil
}

func inspectFenceRun(ctx context.Context, tx *sql.Tx, attempt RecoveryAttempt, headHash string) ([]domain.Event, domain.RunProjection, error) {
	if attempt.WorkspaceHash == "" || attempt.RunID == "" || attempt.OperationID == "" ||
		!validFenceHash(attempt.StartedEventHash) || !validFenceHash(headHash) {
		return nil, domain.RunProjection{}, ErrConflict
	}
	events, err := queryEventsFrom(ctx, tx, loadRunEventsSQL, attempt.RunID)
	if err != nil {
		return nil, domain.RunProjection{}, err
	}
	if len(events) == 0 || events[len(events)-1].EventHash != headHash {
		return nil, domain.RunProjection{}, ErrConflict
	}
	projection, err := domain.Replay(events)
	if err != nil {
		return nil, domain.RunProjection{}, fmt.Errorf("%w: invalid recovery fence run: %v", ErrPersistedContent, err)
	}
	if projection.WorkspaceHash != attempt.WorkspaceHash {
		return nil, domain.RunProjection{}, ErrConflict
	}
	return events, projection, nil
}

// matchesManualFenceEvidence 只核对已记录的人类判定，不声称曾独立验证外部效果。
func matchesManualFenceEvidence(events []domain.Event, attempt RecoveryAttempt, reconciledHash string) bool {
	started := false
	for _, event := range events {
		if event.OperationID == nil || *event.OperationID != attempt.OperationID {
			continue
		}
		if event.Type == domain.EventOperationStarted && event.EventHash == attempt.StartedEventHash {
			started = true
		}
		if !started || event.Type != domain.EventOperationReconciled || event.EventHash != reconciledHash {
			continue
		}
		var record struct {
			Actor    string `json:"actor"`
			Verdict  string `json:"verdict"`
			Note     string `json:"note"`
			Evidence string `json:"evidence"`
		}
		return json.Unmarshal(event.Payload, &record) == nil && record.Actor == "human" &&
			(record.Verdict == "applied_success" || record.Verdict == "applied_failure") &&
			strings.TrimSpace(record.Note) != "" && strings.TrimSpace(record.Evidence) != ""
	}
	return false
}

func commitFenceChange(tx *sql.Tx, result sql.Result, err error) error {
	if err != nil {
		return err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rows != 1 {
		return ErrConflict
	}
	return tx.Commit()
}

func validFenceActor(actor string) bool {
	if actor == "" || len(actor) > 128 {
		return false
	}
	for _, ch := range actor {
		if !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || ch == '-' || ch == '_') {
			return false
		}
	}
	return true
}

func validFenceHash(hash string) bool {
	if len(hash) != 64 || hash == domain.GenesisHash || hash != strings.ToLower(hash) {
		return false
	}
	_, err := hex.DecodeString(hash)
	return err == nil
}
