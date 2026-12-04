// [INPUT]: 工作区本地已审阅草案的规范字节和精确前置修订。
// [OUTPUT]: 草案独立历史版本；不接普通 Workflow Registry。
// [POS]: 单库事务锁住比较与新版本插入，不修改已有版本。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"os"
	"path/filepath"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

const (
	// builderDraftApplicationID 区分草案版本库与其他 SQLite 状态。
	builderDraftApplicationID = 0x43425744
	// builderDraftSchemaVersion 是本库唯一受支持的版本。
	builderDraftSchemaVersion = 1
)

// BuilderDraftStore 保存仅可审阅的规范草案及摘要。
type BuilderDraftStore struct{ db *sql.DB }

// BuilderDraftRecord 是持久化身份与有界的规范内容。
type BuilderDraftRecord struct {
	Revision uint64
	Digest   string
	Body     []byte
}

// OpenBuilderDraftStore 在只读状态下不创建文件，拒绝其他库或非普通文件。
func OpenBuilderDraftStore(ctx context.Context, path string, readOnly bool) (*BuilderDraftStore, error) {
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
	if err := ensureBuilderDraftSchema(ctx, db, readOnly); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &BuilderDraftStore{db: db}, nil
}

// Close 释放草案库连接。
func (store *BuilderDraftStore) Close() error { return store.db.Close() }

// ensureBuilderDraftSchema 仅初始化白名单空库，或打开精确已识别版本。
func ensureBuilderDraftSchema(ctx context.Context, db *sql.DB, readOnly bool) error {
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
	if id == builderDraftApplicationID && version == builderDraftSchemaVersion {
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
	schema := fmt.Sprintf(`CREATE TABLE builder_draft_revisions (
  draft_id TEXT NOT NULL, revision INTEGER NOT NULL CHECK(revision > 0), digest TEXT NOT NULL,
  body BLOB NOT NULL CHECK(length(body) BETWEEN 1 AND %d), PRIMARY KEY(draft_id,revision));
  PRAGMA application_id=%d; PRAGMA user_version=%d;`, workflow.BuilderProposalLimit, builderDraftApplicationID, builderDraftSchemaVersion)
	if _, err := tx.ExecContext(ctx, schema); err != nil {
		return err
	}
	return tx.Commit()
}

// Save 在同一写事务中比较最新版本，插入后不允许改写。
func (store *BuilderDraftStore) Save(ctx context.Context, id string, expected uint64, digest string, body []byte) (uint64, error) {
	if !workflow.DefinitionID(id).Valid() || expected >= math.MaxInt64 || len(body) == 0 || len(body) > workflow.BuilderProposalLimit || digest == "" {
		return 0, workflow.ErrConflict
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var latest uint64
	if err := tx.QueryRowContext(ctx, `SELECT coalesce(max(revision),0) FROM builder_draft_revisions WHERE draft_id=?`, id).Scan(&latest); err != nil {
		return 0, err
	}
	if latest != expected {
		return 0, fmt.Errorf("%w: builder draft baseline changed", workflow.ErrConflict)
	}
	next := expected + 1
	if _, err := tx.ExecContext(ctx, `INSERT INTO builder_draft_revisions(draft_id,revision,digest,body) VALUES(?,?,?,?)`, id, next, digest, body); err != nil {
		return 0, err
	}
	return next, tx.Commit()
}

// Read 查询精确版本；revision 为零时读取最新，不创建记录。
func (store *BuilderDraftStore) Read(ctx context.Context, id string, revision uint64) (BuilderDraftRecord, error) {
	var record BuilderDraftRecord
	if !workflow.DefinitionID(id).Valid() || revision > math.MaxInt64 {
		return record, workflow.ErrConflict
	}
	row := store.db.QueryRowContext(ctx, `SELECT revision,digest,body FROM builder_draft_revisions WHERE draft_id=? AND (?=0 OR revision=?) ORDER BY revision DESC LIMIT 1`, id, revision, revision)
	if err := row.Scan(&record.Revision, &record.Digest, &record.Body); err != nil {
		return record, err
	}
	if record.Revision == 0 || record.Digest == "" || len(record.Body) == 0 || len(record.Body) > workflow.BuilderProposalLimit {
		return BuilderDraftRecord{}, ErrPersistedContent
	}
	return record, nil
}
