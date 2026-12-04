// [INPUT]: 经应用层核对的只读计划锚点和版本化 SQLite 文件。
// [OUTPUT]: 新建或幂等读取调度登记；冲突、错误版本和损坏时拒绝。
// [POS]: 与常规工作流库隔离，不存 Run、启用状态或执行授权。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 本文件保存不可覆盖的调度草案。
// Author: fxbin
package sqlite

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

const (
	scheduleApplicationID = 0x43534348
	scheduleSchemaVersion = 1
	schedulePayloadLimit  = 4096
)

// ScheduleRegistrationStore 只管理独立草案库，不适用工作流事件库的迁移。
type ScheduleRegistrationStore struct {
	db *sql.DB
}

// OpenScheduleRegistrationStore 可写时初始化自己的空库；只读时不会创建库或修复状态。
func OpenScheduleRegistrationStore(ctx context.Context, path string, readOnly bool) (*ScheduleRegistrationStore, error) {
	if path == "" {
		return nil, errors.New("schedule registration path is required")
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	info, err := os.Lstat(path)
	if err != nil && (readOnly || !os.IsNotExist(err)) {
		return nil, err
	}
	if err == nil && !info.Mode().IsRegular() {
		return nil, errors.New("schedule registration store must be a regular file")
	}
	if !readOnly {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return nil, err
		}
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
	store := &ScheduleRegistrationStore{db: db}
	if err := store.ensureSchema(ctx, readOnly); err != nil {
		_ = db.Close()
		return nil, err
	}
	return store, nil
}

// Close 释放已打开的调度登记数据库连接。
func (store *ScheduleRegistrationStore) Close() error { return store.db.Close() }

// ensureSchema 初始化库或只读打开已知版本，不接受其他数据库。
func (store *ScheduleRegistrationStore) ensureSchema(ctx context.Context, readOnly bool) error {
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var id, version int
	if err := tx.QueryRowContext(ctx, "PRAGMA application_id").Scan(&id); err != nil {
		return err
	}
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if id == scheduleApplicationID && (version == scheduleSchemaVersion || version == scheduleConsentSchemaVersion || version == scheduleDispatchSchemaVersion || version == scheduleStartSchemaVersion) {
		return tx.Commit()
	}
	if readOnly || id != 0 || version != 0 {
		return fmt.Errorf("%w: unsupported schedule registration schema", ErrPersistedContent)
	}
	var objects int
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_schema").Scan(&objects); err != nil {
		return err
	}
	if objects != 0 {
		return fmt.Errorf("%w: registration store is not an empty database", ErrPersistedContent)
	}
	schema := fmt.Sprintf(`
		CREATE TABLE schedule_registrations (
			workspace_hash TEXT NOT NULL,
			schedule_id TEXT NOT NULL,
			payload BLOB NOT NULL CHECK (length(payload) BETWEEN 1 AND %d),
			PRIMARY KEY (workspace_hash, schedule_id)
		);
		PRAGMA application_id = %d;
		PRAGMA user_version = %d;`, schedulePayloadLimit, scheduleApplicationID, scheduleSchemaVersion)
	if _, err := tx.ExecContext(ctx, schema); err != nil {
		return err
	}
	return tx.Commit()
}

// Register 插入新键，或精确比较旧键；任何不匹配都不会覆盖旧行。
func (store *ScheduleRegistrationStore) Register(ctx context.Context, registration workflow.ScheduleRegistration) error {
	if err := registration.Validate(); err != nil {
		return err
	}
	body, err := json.Marshal(registration)
	if err != nil {
		return err
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO schedule_registrations(workspace_hash, schedule_id, payload) VALUES(?, ?, ?)
		ON CONFLICT(workspace_hash, schedule_id) DO NOTHING`, registration.WorkspaceHash, registration.ID, body); err != nil {
		return err
	}
	prior, err := loadScheduleRegistration(ctx, tx, registration.WorkspaceHash, registration.ID)
	if err != nil {
		return err
	}
	frozen, err := json.Marshal(prior)
	if err != nil {
		return err
	}
	if !bytes.Equal(body, frozen) {
		return fmt.Errorf("%w: schedule id is already registered with different settings", workflow.ErrConflict)
	}
	return tx.Commit()
}

// Read 按当前工作区和登记 ID 返回冻结元数据，既不刷新计划也不授权。
func (store *ScheduleRegistrationStore) Read(ctx context.Context, workspaceHash, scheduleID string) (workflow.ScheduleRegistration, error) {
	return loadScheduleRegistration(ctx, store.db, workspaceHash, scheduleID)
}

// scheduleRegistrationQuery 让事务和只读连接共享同一个解析入口。
type scheduleRegistrationQuery interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// loadScheduleRegistration 读取有限大小的正文，并核对索引键、字段和规范编码。
func loadScheduleRegistration(ctx context.Context, query scheduleRegistrationQuery, workspaceHash, scheduleID string) (workflow.ScheduleRegistration, error) {
	var body []byte
	err := query.QueryRowContext(ctx, `
		SELECT CASE WHEN length(payload) <= ? THEN payload END
		FROM schedule_registrations WHERE workspace_hash = ? AND schedule_id = ?`, schedulePayloadLimit, workspaceHash, scheduleID).Scan(&body)
	if err != nil {
		return workflow.ScheduleRegistration{}, err
	}
	var registration workflow.ScheduleRegistration
	if err := json.Unmarshal(body, &registration); err != nil {
		return workflow.ScheduleRegistration{}, fmt.Errorf("%w: invalid schedule registration payload", ErrPersistedContent)
	}
	if registration.WorkspaceHash != workspaceHash || registration.ID != scheduleID || registration.Validate() != nil {
		return workflow.ScheduleRegistration{}, fmt.Errorf("%w: schedule registration identity or fields mismatch", ErrPersistedContent)
	}
	canonical, err := json.Marshal(registration)
	if err != nil || !bytes.Equal(body, canonical) {
		return workflow.ScheduleRegistration{}, fmt.Errorf("%w: noncanonical schedule registration payload", ErrPersistedContent)
	}
	return registration, nil
}
