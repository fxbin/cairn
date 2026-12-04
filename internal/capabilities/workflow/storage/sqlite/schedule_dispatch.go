// [INPUT]: 冻结登记、已复验的确认与确切时隙。
// [OUTPUT]: 一次性持久领取及可供冷启动核验的记录。
// [POS]: 调度库内原子去重，不创建工作流实例或 Run。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 领取记录不是运行结果，也没有自动重试入口。
// Author: fxbin
package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

const scheduleDispatchSchemaVersion = 3

// ScheduleDispatchClaim 是已消费的时隙；即使执行方消失也保留原记录。
type ScheduleDispatchClaim struct {
	Slot      time.Time
	ClaimedAt time.Time
}

// ClaimScheduleDispatch 在写事务内重核登记和确认，为同一工作区任务最多领取一次。
func (store *ScheduleRegistrationStore) ClaimScheduleDispatch(ctx context.Context, registration workflow.ScheduleRegistration, expected ScheduleConsent, slot time.Time) (ScheduleDispatchClaim, error) {
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return ScheduleDispatchClaim{}, err
	}
	defer tx.Rollback()
	current, err := loadScheduleRegistration(ctx, tx, registration.WorkspaceHash, registration.ID)
	if err != nil {
		return ScheduleDispatchClaim{}, err
	}
	if current != registration || !slot.Equal(current.FirstAt) {
		return ScheduleDispatchClaim{}, fmt.Errorf("%w: schedule registration or slot changed", workflow.ErrConflict)
	}
	prior, err := readScheduleConsent(ctx, tx, current)
	if err != nil {
		return ScheduleDispatchClaim{}, err
	}
	now := time.Now().UTC()
	if prior.Digest != expected.Digest || prior.Digest == "" || !prior.ConfirmedAt.Equal(expected.ConfirmedAt) ||
		!prior.ExpiresAt.Equal(expected.ExpiresAt) || prior.RevokedAt != nil || !prior.ConfirmedAt.Before(slot) ||
		prior.ExpiresAt.After(slot.Add(current.Interval)) || now.Before(slot) || !now.Before(prior.ExpiresAt) {
		return ScheduleDispatchClaim{}, fmt.Errorf("%w: schedule confirmation changed, revoked or outside its slot window", workflow.ErrConflict)
	}
	if err := migrateScheduleDispatch(ctx, tx); err != nil {
		return ScheduleDispatchClaim{}, err
	}
	claim := ScheduleDispatchClaim{Slot: slot.UTC(), ClaimedAt: now}
	result, err := tx.ExecContext(ctx, `
		INSERT INTO schedule_dispatch_claims(workspace_hash,schedule_id,task_id,consent_digest,slot,claimed_at)
		VALUES(?,?,?,?,?,?) ON CONFLICT DO NOTHING`, current.WorkspaceHash, current.ID, current.TaskID,
		prior.Digest, claim.Slot.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano))
	if err != nil {
		return ScheduleDispatchClaim{}, err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return ScheduleDispatchClaim{}, err
	}
	if rows != 1 {
		return ScheduleDispatchClaim{}, fmt.Errorf("%w: dispatch already claimed; do not retry", workflow.ErrConflict)
	}
	if err := tx.Commit(); err != nil {
		return ScheduleDispatchClaim{}, err
	}
	return claim, nil
}

// migrateScheduleDispatch 扩展已确认的调度库，未成功领取时随事务回滚。
func migrateScheduleDispatch(ctx context.Context, tx *sql.Tx) error {
	var version int
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	switch version {
	case scheduleDispatchSchemaVersion, scheduleStartSchemaVersion:
		return nil
	case scheduleConsentSchemaVersion:
	default:
		return fmt.Errorf("%w: unexpected schedule dispatch schema", ErrPersistedContent)
	}
	_, err := tx.ExecContext(ctx, `
		CREATE TABLE schedule_dispatch_claims (
			workspace_hash TEXT NOT NULL, schedule_id TEXT NOT NULL, task_id TEXT NOT NULL,
			consent_digest TEXT NOT NULL, slot TEXT NOT NULL, claimed_at TEXT NOT NULL,
			PRIMARY KEY(workspace_hash, schedule_id),
			UNIQUE(workspace_hash, task_id)
		);
		PRAGMA user_version = 3;`)
	return err
}

// ReadScheduleDispatch 只读核验领取的所有者、确认摘要及时间；旧库不写迁移。
func (store *ScheduleRegistrationStore) ReadScheduleDispatch(ctx context.Context, registration workflow.ScheduleRegistration, expected ScheduleConsent) (ScheduleDispatchClaim, error) {
	tx, err := store.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return ScheduleDispatchClaim{}, err
	}
	defer tx.Rollback()
	var version int
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return ScheduleDispatchClaim{}, err
	}
	if version == scheduleSchemaVersion || version == scheduleConsentSchemaVersion {
		return ScheduleDispatchClaim{}, sql.ErrNoRows
	}
	if version != scheduleDispatchSchemaVersion && version != scheduleStartSchemaVersion {
		return ScheduleDispatchClaim{}, fmt.Errorf("%w: unexpected schedule dispatch schema", ErrPersistedContent)
	}
	claim, err := readScheduleDispatchClaim(ctx, tx, registration, expected)
	if err != nil {
		return ScheduleDispatchClaim{}, err
	}
	return claim, tx.Commit()
}

// readScheduleDispatchClaim 核对唯一领取的持久化时间、摘要和完整所有者。
func readScheduleDispatchClaim(ctx context.Context, query scheduleRegistrationQuery, registration workflow.ScheduleRegistration, expected ScheduleConsent) (ScheduleDispatchClaim, error) {
	var owner, digest, slot, at string
	err := query.QueryRowContext(ctx, `
		SELECT task_id,consent_digest,slot,claimed_at FROM schedule_dispatch_claims
		WHERE workspace_hash=? AND schedule_id=?`, registration.WorkspaceHash, registration.ID).
		Scan(&owner, &digest, &slot, &at)
	if err != nil {
		return ScheduleDispatchClaim{}, err
	}
	parsedSlot, err := parseScheduleConsentTime(slot)
	if err != nil {
		return ScheduleDispatchClaim{}, err
	}
	claimedAt, err := parseScheduleConsentTime(at)
	if err != nil {
		return ScheduleDispatchClaim{}, err
	}
	if owner != registration.TaskID || digest != expected.Digest || !parsedSlot.Equal(registration.FirstAt) ||
		!expected.ConfirmedAt.Before(parsedSlot) || claimedAt.Before(parsedSlot) || !claimedAt.Before(expected.ExpiresAt) {
		return ScheduleDispatchClaim{}, fmt.Errorf("%w: invalid schedule dispatch anchors", ErrPersistedContent)
	}
	return ScheduleDispatchClaim{Slot: parsedSlot, ClaimedAt: claimedAt}, nil
}
