// [INPUT]: 冻结登记、经过复核的确认和领取，以及首个尝试的固定身份。
// [OUTPUT]: 单次持久保留；查询与重复写入都不会获得新许可。
// [POS]: 同一调度数据库的原子首次启动门禁，不执行 Run。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 启动保留是意图，不证明工作流或 Run 日志已成功写入。
// Author: fxbin
package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/domain"
)

const scheduleStartSchemaVersion = 4

// ScheduleStartAttempt 固定在工作流与 Run 日志中将使用的首次尝试身份。
type ScheduleStartAttempt struct {
	WorkflowID      workflow.ID
	RunID           domain.RunID
	CreationEventID string
}

// ScheduleStartReservation 只表示第一次启动意图被消费，进程死亡后不可重领。
type ScheduleStartReservation struct {
	ScheduleStartAttempt
	ReservedAt time.Time
}

// ReserveScheduleStart 对现存领取唯一保留启动意图；App 必须已在工作区锁内核对任务和首次尝试。
func (store *ScheduleRegistrationStore) ReserveScheduleStart(ctx context.Context, registration workflow.ScheduleRegistration, consent ScheduleConsent, claim ScheduleDispatchClaim, attempt ScheduleStartAttempt) (ScheduleStartReservation, error) {
	if err := validateScheduleStartAttempt(consent.Digest, claim, attempt); err != nil {
		return ScheduleStartReservation{}, err
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return ScheduleStartReservation{}, err
	}
	defer tx.Rollback()
	current, err := loadScheduleRegistration(ctx, tx, registration.WorkspaceHash, registration.ID)
	if err != nil {
		return ScheduleStartReservation{}, err
	}
	if current != registration {
		return ScheduleStartReservation{}, fmt.Errorf("%w: schedule registration changed before start", workflow.ErrConflict)
	}
	if err := migrateScheduleStart(ctx, tx); err != nil {
		return ScheduleStartReservation{}, err
	}
	prior, err := readScheduleConsent(ctx, tx, current)
	if err != nil {
		return ScheduleStartReservation{}, err
	}
	persisted, err := readScheduleDispatchClaim(ctx, tx, current, prior)
	if err != nil {
		return ScheduleStartReservation{}, err
	}
	now := time.Now().UTC()
	if prior.Digest != consent.Digest || !prior.ConfirmedAt.Equal(consent.ConfirmedAt) ||
		!prior.ExpiresAt.Equal(consent.ExpiresAt) || prior.RevokedAt != nil ||
		!persisted.ClaimedAt.Equal(claim.ClaimedAt) || !persisted.Slot.Equal(claim.Slot) ||
		now.Before(persisted.ClaimedAt) || !now.Before(prior.ExpiresAt) {
		return ScheduleStartReservation{}, fmt.Errorf("%w: scheduled start lost its exact consent window or claim", workflow.ErrConflict)
	}
	result, err := tx.ExecContext(ctx, `
		INSERT INTO schedule_start_reservations(workspace_hash,schedule_id,workflow_id,run_id,creation_event_id,reserved_at)
		VALUES(?,?,?,?,?,?) ON CONFLICT DO NOTHING`, current.WorkspaceHash, current.ID, attempt.WorkflowID,
		attempt.RunID, attempt.CreationEventID, now.Format(time.RFC3339Nano))
	if err != nil {
		return ScheduleStartReservation{}, err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return ScheduleStartReservation{}, err
	}
	if rows != 1 {
		return ScheduleStartReservation{}, fmt.Errorf("%w: scheduled start is already reserved; do not retry", workflow.ErrConflict)
	}
	if err := tx.Commit(); err != nil {
		return ScheduleStartReservation{}, err
	}
	return ScheduleStartReservation{ScheduleStartAttempt: attempt, ReservedAt: now}, nil
}

// validateScheduleStartAttempt 限制保留绑定为由当前领取派生的实例与有界日志身份。
func validateScheduleStartAttempt(digest string, claim ScheduleDispatchClaim, attempt ScheduleStartAttempt) error {
	if digest == "" || claim.ClaimedAt.IsZero() || attempt.WorkflowID != workflow.ScheduleDispatchWorkflowID(digest, claim.ClaimedAt) ||
		!workflow.DefinitionID(attempt.RunID).Valid() || !workflow.DefinitionID(attempt.CreationEventID).Valid() {
		return fmt.Errorf("%w: invalid schedule start attempt identity", workflow.ErrConflict)
	}
	return nil
}

// migrateScheduleStart 只把已存在领取的库向前迁移；失败会和保留操作一起回滚。
func migrateScheduleStart(ctx context.Context, tx *sql.Tx) error {
	var version int
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version == scheduleStartSchemaVersion {
		return nil
	}
	if version != scheduleDispatchSchemaVersion {
		return fmt.Errorf("%w: scheduled start requires a durable claim", workflow.ErrConflict)
	}
	_, err := tx.ExecContext(ctx, `
		CREATE TABLE schedule_start_reservations (
			workspace_hash TEXT NOT NULL, schedule_id TEXT NOT NULL, workflow_id TEXT NOT NULL,
			run_id TEXT NOT NULL, creation_event_id TEXT NOT NULL, reserved_at TEXT NOT NULL,
			PRIMARY KEY(workspace_hash, schedule_id),
			UNIQUE(workspace_hash, workflow_id),
			UNIQUE(workspace_hash, run_id),
			UNIQUE(workspace_hash, creation_event_id)
		);
		PRAGMA user_version = 4;`)
	return err
}

// ReadScheduleStart 冷读历史保留并验证精确领取；撤销或过期不清除旧启动意图。
func (store *ScheduleRegistrationStore) ReadScheduleStart(ctx context.Context, registration workflow.ScheduleRegistration, expected ScheduleConsent) (ScheduleStartReservation, error) {
	tx, err := store.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return ScheduleStartReservation{}, err
	}
	defer tx.Rollback()
	var version int
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return ScheduleStartReservation{}, err
	}
	switch version {
	case scheduleSchemaVersion, scheduleConsentSchemaVersion, scheduleDispatchSchemaVersion:
		return ScheduleStartReservation{}, sql.ErrNoRows
	case scheduleStartSchemaVersion:
	default:
		return ScheduleStartReservation{}, fmt.Errorf("%w: unexpected scheduled start schema", ErrPersistedContent)
	}
	current, err := loadScheduleRegistration(ctx, tx, registration.WorkspaceHash, registration.ID)
	if err != nil {
		return ScheduleStartReservation{}, err
	}
	prior, err := readScheduleConsent(ctx, tx, current)
	if err != nil {
		return ScheduleStartReservation{}, err
	}
	if current != registration || prior.Digest != expected.Digest || !prior.ConfirmedAt.Equal(expected.ConfirmedAt) ||
		!prior.ExpiresAt.Equal(expected.ExpiresAt) {
		return ScheduleStartReservation{}, fmt.Errorf("%w: scheduled start scope no longer matches", ErrPersistedContent)
	}
	var result ScheduleStartReservation
	var timestamp string
	if err := tx.QueryRowContext(ctx, `
		SELECT workflow_id,run_id,creation_event_id,reserved_at FROM schedule_start_reservations
		WHERE workspace_hash=? AND schedule_id=?`, current.WorkspaceHash, current.ID).
		Scan(&result.WorkflowID, &result.RunID, &result.CreationEventID, &timestamp); err != nil {
		return ScheduleStartReservation{}, err
	}
	claim, err := readScheduleDispatchClaim(ctx, tx, current, prior)
	if err != nil {
		return ScheduleStartReservation{}, fmt.Errorf("%w: scheduled start is missing its exact dispatch claim: %w", ErrPersistedContent, err)
	}
	result.ReservedAt, err = parseScheduleConsentTime(timestamp)
	if err != nil {
		return ScheduleStartReservation{}, err
	}
	if validateScheduleStartAttempt(prior.Digest, claim, result.ScheduleStartAttempt) != nil ||
		result.ReservedAt.Before(claim.ClaimedAt) || !result.ReservedAt.Before(prior.ExpiresAt) {
		return ScheduleStartReservation{}, fmt.Errorf("%w: invalid scheduled start anchors", ErrPersistedContent)
	}
	return result, tx.Commit()
}
