// [INPUT]: 一次性调度登记、确认摘要及 UTC 时间。
// [OUTPUT]: 原子写入、查询及撤销确认记录。
// [POS]: 同一独立调度库的版本化确认表，不领取时隙或派发。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 确认事实只供应用层核验，不直接授予运行能力。
// Author: fxbin
package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

const scheduleConsentSchemaVersion = 2

// ScheduleConsent 对同一登记保存唯一的已确认摘要，撤销后保留原记录。
type ScheduleConsent struct {
	Digest      string
	ConfirmedAt time.Time
	ExpiresAt   time.Time
	RevokedAt   *time.Time
}

// SaveScheduleConsent 在同一事务扩展调度库并写确认；同一摘要幂等，不覆盖撤销或另一提议。
func (store *ScheduleRegistrationStore) SaveScheduleConsent(ctx context.Context, registration workflow.ScheduleRegistration, consent ScheduleConsent) (ScheduleConsent, error) {
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return ScheduleConsent{}, err
	}
	defer tx.Rollback()
	current, err := loadScheduleRegistration(ctx, tx, registration.WorkspaceHash, registration.ID)
	if err != nil {
		return ScheduleConsent{}, err
	}
	if current != registration {
		return ScheduleConsent{}, fmt.Errorf("%w: registration changed before confirmation", workflow.ErrConflict)
	}
	if err := migrateScheduleConsent(ctx, tx); err != nil {
		return ScheduleConsent{}, err
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO schedule_consents(workspace_hash,schedule_id,task_id,digest,confirmed_at,expires_at)
		VALUES(?,?,?,?,?,?) ON CONFLICT DO NOTHING`,
		registration.WorkspaceHash, registration.ID, registration.TaskID, consent.Digest,
		consent.ConfirmedAt.Format(time.RFC3339Nano), consent.ExpiresAt.Format(time.RFC3339Nano))
	if err != nil {
		return ScheduleConsent{}, err
	}
	prior, err := readScheduleConsent(ctx, tx, registration)
	if errors.Is(err, sql.ErrNoRows) {
		return ScheduleConsent{}, fmt.Errorf("%w: task already has a non-revoked schedule confirmation", workflow.ErrConflict)
	}
	if err != nil {
		return ScheduleConsent{}, err
	}
	if prior.Digest != consent.Digest || !prior.ExpiresAt.Equal(consent.ExpiresAt) || prior.RevokedAt != nil {
		return ScheduleConsent{}, fmt.Errorf("%w: schedule already confirmed with different terms or permanently revoked", workflow.ErrConflict)
	}
	return prior, tx.Commit()
}

// migrateScheduleConsent 仅在第一次成功确认的事务中创建表；只读查询不会触发它。
func migrateScheduleConsent(ctx context.Context, tx *sql.Tx) error {
	var version int
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version == scheduleConsentSchemaVersion || version == scheduleDispatchSchemaVersion || version == scheduleStartSchemaVersion {
		return nil
	}
	if version != scheduleSchemaVersion {
		return fmt.Errorf("%w: unexpected schedule consent schema", ErrPersistedContent)
	}
	_, err := tx.ExecContext(ctx, `
		CREATE TABLE schedule_consents (
			workspace_hash TEXT NOT NULL, schedule_id TEXT NOT NULL, task_id TEXT NOT NULL,
			digest TEXT NOT NULL, confirmed_at TEXT NOT NULL, expires_at TEXT NOT NULL, revoked_at TEXT,
			PRIMARY KEY(workspace_hash, schedule_id)
		);
		CREATE UNIQUE INDEX schedule_consent_by_task ON schedule_consents(workspace_hash, task_id)
			WHERE revoked_at IS NULL;
		PRAGMA user_version = 2;`)
	return err
}

// ReadScheduleConsent 只读取既有记录；早期版本的登记库视为没有确认。
func (store *ScheduleRegistrationStore) ReadScheduleConsent(ctx context.Context, registration workflow.ScheduleRegistration) (ScheduleConsent, error) {
	var version int
	if err := store.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return ScheduleConsent{}, err
	}
	if version == scheduleSchemaVersion {
		return ScheduleConsent{}, sql.ErrNoRows
	}
	return readScheduleConsent(ctx, store.db, registration)
}

// RevokeScheduleConsent 按精确摘要更新一次，重复撤销保留原时间。
func (store *ScheduleRegistrationStore) RevokeScheduleConsent(ctx context.Context, registration workflow.ScheduleRegistration, expected string, now time.Time) (ScheduleConsent, error) {
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return ScheduleConsent{}, err
	}
	defer tx.Rollback()
	prior, err := readScheduleConsent(ctx, tx, registration)
	if err != nil {
		return ScheduleConsent{}, err
	}
	if prior.Digest != expected {
		return ScheduleConsent{}, fmt.Errorf("%w: schedule confirmation digest mismatch", workflow.ErrConflict)
	}
	if prior.RevokedAt == nil {
		if now.Before(prior.ConfirmedAt) {
			now = prior.ConfirmedAt
		}
		_, err := tx.ExecContext(ctx, `
			UPDATE schedule_consents SET revoked_at=?
			WHERE workspace_hash=? AND schedule_id=? AND digest=? AND revoked_at IS NULL`,
			now.Format(time.RFC3339Nano), registration.WorkspaceHash, registration.ID, expected)
		if err != nil {
			return ScheduleConsent{}, err
		}
		prior.RevokedAt = &now
	}
	return prior, tx.Commit()
}

// readScheduleConsent 按关联任务校验记录身份和规范 UTC 编码。
func readScheduleConsent(ctx context.Context, query scheduleRegistrationQuery, registration workflow.ScheduleRegistration) (ScheduleConsent, error) {
	var result ScheduleConsent
	var owner, confirmed, expires string
	var revoked sql.NullString
	err := query.QueryRowContext(ctx, `
		SELECT task_id,digest,confirmed_at,expires_at,revoked_at FROM schedule_consents
		WHERE workspace_hash=? AND schedule_id=?`, registration.WorkspaceHash, registration.ID).
		Scan(&owner, &result.Digest, &confirmed, &expires, &revoked)
	if err != nil {
		return result, err
	}
	result.ConfirmedAt, err = parseScheduleConsentTime(confirmed)
	if err != nil {
		return result, err
	}
	result.ExpiresAt, err = parseScheduleConsentTime(expires)
	if err != nil {
		return result, err
	}
	if revoked.Valid {
		when, err := parseScheduleConsentTime(revoked.String)
		if err != nil || when.Before(result.ConfirmedAt) {
			return result, fmt.Errorf("%w: invalid schedule revocation timestamp", ErrPersistedContent)
		}
		result.RevokedAt = &when
	}
	if owner != registration.TaskID {
		return result, fmt.Errorf("%w: schedule confirmation task identity mismatch", ErrPersistedContent)
	}
	return result, nil
}

// parseScheduleConsentTime 拒绝非规范文本或非 UTC 时间。
func parseScheduleConsentTime(value string) (time.Time, error) {
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil || parsed.IsZero() || parsed.UTC().Format(time.RFC3339Nano) != value {
		return time.Time{}, fmt.Errorf("%w: invalid schedule confirmation timestamp", ErrPersistedContent)
	}
	return parsed.UTC(), nil
}
