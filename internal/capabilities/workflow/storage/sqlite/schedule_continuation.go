// [INPUT]: 独立续推确认范围的规范字节、摘要以及实例身份。
// [OUTPUT]: 保存、冷读或撤销独立回执；支持同一快照读取少量精确键，不覆盖历史确认。
// [POS]: 独立库，不迁移一次性首启库，不参与执行。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package sqlite

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

const scheduleContinuationApplicationID = 0x43534354
const scheduleContinuationSchemaVersion = 1
const scheduleContinuationPayloadLimit = 8192

// ScheduleContinuationStore 保存独立续推回执，不共享首启授权表。
type ScheduleContinuationStore struct{ db *sql.DB }

// ScheduleContinuationRecord 保存原始规范范围和不会被重写的确认时间。
type ScheduleContinuationRecord struct {
	Body        []byte
	Digest      string
	ConfirmedAt time.Time
	RevokedAt   *time.Time
}

// OpenScheduleContinuationStore 只读时不创建文件，且拒绝未知 schema 和文件类型。
func OpenScheduleContinuationStore(ctx context.Context, path string, readOnly bool) (*ScheduleContinuationStore, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	info, err := os.Lstat(path)
	if err != nil && (readOnly || !os.IsNotExist(err)) {
		return nil, err
	}
	if err == nil && !info.Mode().IsRegular() {
		return nil, ErrPersistedContent
	}
	query := "mode=ro&_pragma=busy_timeout(5000)"
	if !readOnly {
		query = "mode=rwc&_txlock=immediate&_pragma=busy_timeout(5000)&_pragma=synchronous(FULL)"
	}
	db, err := sql.Open("sqlite", sqliteDSN(path, query))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := ensureScheduleContinuationSchema(ctx, db, readOnly); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &ScheduleContinuationStore{db: db}, nil
}

// Close 释放回执数据库连接。
func (s *ScheduleContinuationStore) Close() error { return s.db.Close() }

// ensureScheduleContinuationSchema 仅接受已识别的库或初始化空文件。
func ensureScheduleContinuationSchema(ctx context.Context, db *sql.DB, readOnly bool) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var id, version, count int
	if err := tx.QueryRowContext(ctx, "PRAGMA application_id").Scan(&id); err != nil {
		return err
	}
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if id == scheduleContinuationApplicationID && version == scheduleContinuationSchemaVersion {
		return tx.Commit()
	}
	if readOnly || id != 0 || version != 0 {
		return ErrPersistedContent
	}
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_schema").Scan(&count); err != nil {
		return err
	}
	if count != 0 {
		return ErrPersistedContent
	}
	schema := fmt.Sprintf(`CREATE TABLE schedule_continuations (
		workflow_id TEXT PRIMARY KEY NOT NULL, digest TEXT NOT NULL,
		body BLOB NOT NULL CHECK(length(body) BETWEEN 1 AND %d),
		confirmed_at TEXT NOT NULL, revoked_at TEXT);
		PRAGMA application_id=%d;
		PRAGMA user_version=%d;`, scheduleContinuationPayloadLimit, scheduleContinuationApplicationID, scheduleContinuationSchemaVersion)
	if _, err := tx.ExecContext(ctx, schema); err != nil {
		return err
	}
	return tx.Commit()
}

// Read 读取精确实例的单条历史回执。范围摘要由 App 重新核对。
func (s *ScheduleContinuationStore) Read(ctx context.Context, id string) (ScheduleContinuationRecord, error) {
	var r ScheduleContinuationRecord
	var confirmed string
	var revoked sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT body,digest,confirmed_at,revoked_at FROM schedule_continuations WHERE workflow_id=?`, id).Scan(&r.Body, &r.Digest, &confirmed, &revoked)
	if err != nil {
		return r, err
	}
	return decodeScheduleContinuationRecord(r, confirmed, revoked)
}

// ReadBatch 从同一 SQLite 查询快照读取至多四条精确回执，不扫描或创建记录。
func (s *ScheduleContinuationStore) ReadBatch(ctx context.Context, ids ...string) (map[string]ScheduleContinuationRecord, error) {
	if len(ids) == 0 || len(ids) > 4 {
		return nil, workflow.ErrConflict
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	marks := strings.TrimSuffix(strings.Repeat("?,", len(args)), ",")
	rows, err := s.db.QueryContext(ctx, "SELECT workflow_id,body,digest,confirmed_at,revoked_at FROM schedule_continuations WHERE workflow_id IN ("+marks+")", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	found := make(map[string]ScheduleContinuationRecord, len(ids))
	for rows.Next() {
		var r ScheduleContinuationRecord
		var id, confirmed string
		var revoked sql.NullString
		if err := rows.Scan(&id, &r.Body, &r.Digest, &confirmed, &revoked); err != nil {
			return nil, err
		}
		r, err := decodeScheduleContinuationRecord(r, confirmed, revoked)
		if err != nil {
			return nil, err
		}
		found[id] = r
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return found, nil
}

func decodeScheduleContinuationRecord(r ScheduleContinuationRecord, confirmed string, revoked sql.NullString) (ScheduleContinuationRecord, error) {
	var err error
	if len(r.Body) == 0 || len(r.Body) > scheduleContinuationPayloadLimit {
		return r, ErrPersistedContent
	}
	r.ConfirmedAt, err = parseScheduleConsentTime(confirmed)
	if err != nil {
		return r, ErrPersistedContent
	}
	if revoked.Valid {
		t, err := parseScheduleConsentTime(revoked.String)
		if err != nil || t.Before(r.ConfirmedAt) {
			return r, ErrPersistedContent
		}
		r.RevokedAt = &t
	}
	return r, nil
}

// Save 仅能插入新回执或返回相同的未撤销回执。
func (s *ScheduleContinuationStore) Save(ctx context.Context, id string, r ScheduleContinuationRecord) (ScheduleContinuationRecord, error) {
	if len(r.Body) == 0 || len(r.Body) > scheduleContinuationPayloadLimit || r.ConfirmedAt.IsZero() || r.Digest == "" {
		return ScheduleContinuationRecord{}, errors.New("invalid schedule continuation receipt")
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO schedule_continuations(workflow_id,digest,body,confirmed_at) VALUES(?,?,?,?) ON CONFLICT DO NOTHING`, id, r.Digest, r.Body, r.ConfirmedAt.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return ScheduleContinuationRecord{}, err
	}
	prior, err := s.Read(ctx, id)
	if err != nil {
		return prior, err
	}
	if prior.Digest != r.Digest || !bytes.Equal(prior.Body, r.Body) || prior.RevokedAt != nil {
		return ScheduleContinuationRecord{}, errors.New("schedule continuation receipt cannot be replaced")
	}
	return prior, nil
}

// InsertOnce 记录唯一领取，绝不在已存在时把原记录返回为新的可用领取。
func (s *ScheduleContinuationStore) InsertOnce(ctx context.Context, id string, r ScheduleContinuationRecord) error {
	if id == "" || len(r.Body) == 0 || len(r.Body) > scheduleContinuationPayloadLimit || r.ConfirmedAt.IsZero() || r.Digest == "" {
		return errors.New("invalid schedule claim receipt")
	}
	result, err := s.db.ExecContext(ctx, `INSERT INTO schedule_continuations(workflow_id,digest,body,confirmed_at) VALUES(?,?,?,?) ON CONFLICT DO NOTHING`, id, r.Digest, r.Body, r.ConfirmedAt.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rows != 1 {
		return fmt.Errorf("%w: schedule slot was already claimed", workflow.ErrConflict)
	}
	return nil
}

// Revoke 只撤销当前摘要，不改变确认时间或允许重新授权。
func (s *ScheduleContinuationStore) Revoke(ctx context.Context, id, digest string, at time.Time) (ScheduleContinuationRecord, error) {
	current, err := s.Read(ctx, id)
	if err != nil {
		return current, err
	}
	if current.Digest != digest || at.Before(current.ConfirmedAt) {
		return ScheduleContinuationRecord{}, errors.New("schedule continuation revocation does not match")
	}
	_, err = s.db.ExecContext(ctx, `UPDATE schedule_continuations SET revoked_at=? WHERE workflow_id=? AND digest=? AND revoked_at IS NULL`, at.UTC().Format(time.RFC3339Nano), id, digest)
	if err != nil {
		return ScheduleContinuationRecord{}, err
	}
	return s.Read(ctx, id)
}
