//go:build darwin || linux

// [INPUT]: 已核验来源坐标、精确链头及执行权之外的版本化决策交接事实。
// [OUTPUT]: 独立私库完整冷读、不可覆盖追加及冷确认回执；未知提交禁止重放。
// [POS]: 与原工作流、调度、Run 库隔离；不授予消费、执行、审批或任务完成权。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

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
	"syscall"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

const (
	workerDecisionHandoffApplicationIDV1 = 0x43484431
	workerDecisionHandoffSchemaVersionV1 = 1
	workerDecisionHandoffSourceLimitV1   = 8192
	workerDecisionHandoffFileLimitV1     = 1 << 20
	workerDecisionHandoffScopeSQLV1      = `CREATE TABLE worker_decision_handoff_scope (
		scope INTEGER PRIMARY KEY CHECK(scope=1),
		digest TEXT NOT NULL,
		body BLOB NOT NULL CHECK(length(body) BETWEEN 1 AND 8192)
	)`
	workerDecisionHandoffEventsSQLV1 = `CREATE TABLE worker_decision_handoff_events (
		seq INTEGER PRIMARY KEY CHECK(seq BETWEEN 1 AND 3),
		event_hash TEXT NOT NULL UNIQUE,
		body BLOB NOT NULL CHECK(length(body) BETWEEN 1 AND 8192)
	)`
)

// ErrWorkerDecisionHandoffCommitUnconfirmedV1 表示已有一次提交尝试，无法确认精确冷读结果，禁止重放。
var ErrWorkerDecisionHandoffCommitUnconfirmedV1 = errors.New("worker decision handoff commit or cold readback unconfirmed; do not retry")

// WorkerDecisionHandoffStoreV1 管理单个精确来源的一条独立追加链，不使用任何旧库或迁移。
type WorkerDecisionHandoffStoreV1 struct {
	db       *sql.DB
	path     string
	file     os.FileInfo
	readOnly bool
}

// WorkerDecisionHandoffReadV1 保存同一快照的全部原事件及纯领域重放，不授予消费或运行权。
type WorkerDecisionHandoffReadV1 struct {
	Events   []workflow.WorkerDecisionHandoffEventV1
	Snapshot workflow.WorkerDecisionHandoffSnapshotV1
}

// WorkerDecisionHandoffAppendReceiptV1 保留原尝试，只有独立冷读精确确认才设置 Confirmed。
type WorkerDecisionHandoffAppendReceiptV1 struct {
	Attempted    workflow.WorkerDecisionHandoffEventV1
	Confirmed    bool
	ReadbackHead workflow.WorkerDecisionHandoffHeadV1
}

// workerDecisionHandoffPathV1 要求显式规范私有父目录，不跟随数据库或父目录符号链接。
func workerDecisionHandoffPathV1(path string) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || filepath.Base(path) == "." {
		return fmt.Errorf("%w: decision handoff requires explicit canonical path", ErrPersistedContent)
	}
	dir := filepath.Dir(path)
	actual, err := filepath.EvalSymlinks(dir)
	if err != nil || actual != dir {
		return fmt.Errorf("%w: decision handoff requires canonical private directory", ErrPersistedContent)
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 || info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
		return fmt.Errorf("%w: decision handoff requires private 0700 directory", ErrPersistedContent)
	}
	owner, ok := info.Sys().(*syscall.Stat_t)
	if !ok || owner.Uid != uint32(os.Geteuid()) {
		return ErrPersistedContent
	}
	return nil
}

// workerDecisionHandoffNoSidecarsV1 不接管 WAL 或崩溃日志；未知状态不自动修复。
func workerDecisionHandoffNoSidecarsV1(path string) error {
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if _, err := os.Lstat(path + suffix); !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("%w: decision handoff has unavailable or unexpected SQLite sidecar", ErrPersistedContent)
		}
	}
	return nil
}

// workerDecisionHandoffFileV1 检查完整容量及文件身份；已知私库不可被同名文件替代。
func workerDecisionHandoffFileV1(path string, expected os.FileInfo) (os.FileInfo, error) {
	if err := workerDecisionHandoffPathV1(path); err != nil {
		return nil, err
	}
	if err := workerDecisionHandoffNoSidecarsV1(path); err != nil {
		return nil, err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 || info.Size() > workerDecisionHandoffFileLimitV1 || (expected != nil && !os.SameFile(expected, info)) {
		return nil, fmt.Errorf("%w: decision handoff private file identity or capacity mismatch", ErrPersistedContent)
	}
	owner, ok := info.Sys().(*syscall.Stat_t)
	if !ok || owner.Uid != uint32(os.Geteuid()) || owner.Nlink != 1 {
		return nil, ErrPersistedContent
	}
	return info, nil
}

// openWorkerDecisionHandoffDBV1 只打开已存在文件，禁止隐式建库、迁移或日志模式重置。
func openWorkerDecisionHandoffDBV1(path string, readOnly bool) (*sql.DB, error) {
	query := "mode=ro&_pragma=busy_timeout(5000)&_pragma=query_only(ON)&_pragma=trusted_schema(OFF)"
	if !readOnly {
		query = "mode=rw&_txlock=immediate&_pragma=busy_timeout(5000)&_pragma=synchronous(FULL)&_pragma=trusted_schema(OFF)"
	}
	db, err := sql.Open("sqlite", sqliteDSN(path, query))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	return db, nil
}

// CreateWorkerDecisionHandoffStoreV1 显式排他创建私库并冻结来源；失败后保留现场，绝不覆盖或重试创建。
func CreateWorkerDecisionHandoffStoreV1(ctx context.Context, path string, source workflow.WorkerDecisionHandoffSourceV1) (*WorkerDecisionHandoffStoreV1, error) {
	if err := source.Validate(); err != nil {
		return nil, err
	}
	digest, err := source.Digest()
	if err != nil {
		return nil, err
	}
	body, err := canonicaljson.Marshal(source)
	if err != nil || len(body) == 0 || len(body) > workerDecisionHandoffSourceLimitV1 {
		return nil, fmt.Errorf("%w: decision handoff source encoding", ErrPersistedContent)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := workerDecisionHandoffPathV1(path); err != nil {
		return nil, err
	}
	if err := workerDecisionHandoffNoSidecarsV1(path); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return nil, err
	}
	info, statErr := f.Stat()
	closeErr := f.Close()
	if err := errors.Join(statErr, closeErr); err != nil {
		return nil, err
	}
	if _, err := workerDecisionHandoffFileV1(path, info); err != nil {
		return nil, err
	}
	db, err := openWorkerDecisionHandoffDBV1(path, false)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	// 仅本次 O_EXCL 创建的空文件可初始化版本。
	var id, version, objects int
	if err := tx.QueryRowContext(ctx, "PRAGMA application_id").Scan(&id); err != nil {
		return nil, err
	}
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return nil, err
	}
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_schema").Scan(&objects); err != nil {
		return nil, err
	}
	if id != 0 || version != 0 || objects != 0 {
		return nil, ErrPersistedContent
	}
	for _, stmt := range []string{
		workerDecisionHandoffScopeSQLV1,
		workerDecisionHandoffEventsSQLV1,
		fmt.Sprintf("PRAGMA application_id=%d", workerDecisionHandoffApplicationIDV1),
		fmt.Sprintf("PRAGMA user_version=%d", workerDecisionHandoffSchemaVersionV1),
	} {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return nil, err
		}
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO worker_decision_handoff_scope(scope,digest,body) VALUES(1,?,?)", digest, body); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, errors.Join(ErrWorkerDecisionHandoffCommitUnconfirmedV1, err)
	}
	if err := db.Close(); err != nil {
		return nil, errors.Join(ErrWorkerDecisionHandoffCommitUnconfirmedV1, err)
	}
	s, err := OpenWorkerDecisionHandoffStoreV1(ctx, path, false)
	if err != nil {
		return nil, errors.Join(ErrWorkerDecisionHandoffCommitUnconfirmedV1, err)
	}
	if !os.SameFile(info, s.file) {
		_ = s.Close()
		return nil, ErrWorkerDecisionHandoffCommitUnconfirmedV1
	}
	got, err := s.ReadWorkerDecisionHandoffV1(ctx, source)
	if err != nil || len(got.Events) != 0 || got.Snapshot.Head != (workflow.WorkerDecisionHandoffHeadV1{Sequence: 0, Hash: workflow.GenesisHash}) {
		_ = s.Close()
		return nil, errors.Join(ErrWorkerDecisionHandoffCommitUnconfirmedV1, err)
	}
	return s, nil
}

// OpenWorkerDecisionHandoffStoreV1 只打开已冻结专属库，完整验证原来源和有界事件前缀。
func OpenWorkerDecisionHandoffStoreV1(ctx context.Context, path string, readOnly bool) (*WorkerDecisionHandoffStoreV1, error) {
	info, err := workerDecisionHandoffFileV1(path, nil)
	if err != nil {
		return nil, err
	}
	if info.Size() == 0 {
		return nil, ErrPersistedContent
	}
	db, err := openWorkerDecisionHandoffDBV1(path, readOnly)
	if err != nil {
		return nil, err
	}
	s := &WorkerDecisionHandoffStoreV1{db: db, path: path, file: info, readOnly: readOnly}
	if _, err := s.readColdWorkerDecisionHandoffV1(ctx, nil); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

// Close 释放连接；不能触发重派、审批或清理未知记录。
func (s *WorkerDecisionHandoffStoreV1) Close() error { return s.db.Close() }

// checkWorkerDecisionHandoffSchemaV1 确认精确原版本、回滚日志模式与模式对象；额外索引、触发器、视图均拒绝。
func checkWorkerDecisionHandoffSchemaV1(ctx context.Context, tx *sql.Tx) error {
	var id, version int
	var journalMode string
	if err := tx.QueryRowContext(ctx, "PRAGMA application_id").Scan(&id); err != nil {
		return err
	}
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if err := tx.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&journalMode); err != nil {
		return err
	}
	if id != workerDecisionHandoffApplicationIDV1 || version != workerDecisionHandoffSchemaVersionV1 || journalMode != "delete" {
		return ErrPersistedContent
	}
	rows, err := tx.QueryContext(ctx, "SELECT type,name,tbl_name,sql FROM sqlite_schema ORDER BY type,name LIMIT 4")
	if err != nil {
		return err
	}
	defer rows.Close()
	type object struct {
		kind, name, table string
		sql               sql.NullString
	}
	want := []object{
		{"index", "sqlite_autoindex_worker_decision_handoff_events_1", "worker_decision_handoff_events", sql.NullString{}},
		{"table", "worker_decision_handoff_events", "worker_decision_handoff_events", sql.NullString{String: workerDecisionHandoffEventsSQLV1, Valid: true}},
		{"table", "worker_decision_handoff_scope", "worker_decision_handoff_scope", sql.NullString{String: workerDecisionHandoffScopeSQLV1, Valid: true}},
	}
	n := 0
	for rows.Next() {
		var o object
		if n == len(want) || rows.Scan(&o.kind, &o.name, &o.table, &o.sql) != nil || o != want[n] {
			return ErrPersistedContent
		}
		n++
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if n != len(want) {
		return ErrPersistedContent
	}
	return rows.Close()
}

// loadWorkerDecisionHandoffV1 在同一事务严格读完整来源与至多三个事件，不以筛选坏行冒充空库。
func loadWorkerDecisionHandoffV1(ctx context.Context, tx *sql.Tx, expected *workflow.WorkerDecisionHandoffSourceV1) (WorkerDecisionHandoffReadV1, error) {
	if err := checkWorkerDecisionHandoffSchemaV1(ctx, tx); err != nil {
		return WorkerDecisionHandoffReadV1{}, err
	}
	var integrity string
	if err := tx.QueryRowContext(ctx, "PRAGMA integrity_check(1)").Scan(&integrity); err != nil {
		return WorkerDecisionHandoffReadV1{}, err
	}
	if integrity != "ok" {
		return WorkerDecisionHandoffReadV1{}, ErrPersistedContent
	}
	rows, err := tx.QueryContext(ctx, `SELECT CASE WHEN typeof(scope)='integer' THEN scope END,
		CASE WHEN typeof(digest)='text' AND length(CAST(digest AS BLOB))=71 THEN digest END,
		CASE WHEN typeof(body)='blob' AND length(body) BETWEEN 1 AND ? THEN body END
		FROM worker_decision_handoff_scope ORDER BY scope LIMIT 2`, workerDecisionHandoffSourceLimitV1)
	if err != nil {
		return WorkerDecisionHandoffReadV1{}, err
	}
	defer rows.Close()
	var scope int
	var digest string
	var raw []byte
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return WorkerDecisionHandoffReadV1{}, err
		}
		return WorkerDecisionHandoffReadV1{}, ErrPersistedContent
	}
	if err := rows.Scan(&scope, &digest, &raw); err != nil || scope != 1 || len(raw) == 0 {
		return WorkerDecisionHandoffReadV1{}, ErrPersistedContent
	}
	if rows.Next() {
		return WorkerDecisionHandoffReadV1{}, ErrPersistedContent
	}
	if err := rows.Err(); err != nil {
		return WorkerDecisionHandoffReadV1{}, err
	}
	if err := rows.Close(); err != nil {
		return WorkerDecisionHandoffReadV1{}, err
	}
	var source workflow.WorkerDecisionHandoffSourceV1
	if err := json.Unmarshal(raw, &source); err != nil || source.Validate() != nil {
		return WorkerDecisionHandoffReadV1{}, ErrPersistedContent
	}
	body, err := canonicaljson.Marshal(source)
	if err != nil || !bytes.Equal(body, raw) {
		return WorkerDecisionHandoffReadV1{}, ErrPersistedContent
	}
	computed, err := source.Digest()
	if err != nil || computed != digest {
		return WorkerDecisionHandoffReadV1{}, ErrPersistedContent
	}
	if expected != nil && source != *expected {
		return WorkerDecisionHandoffReadV1{}, workflow.ErrConflict
	}
	events, err := tx.QueryContext(ctx, `SELECT CASE WHEN typeof(seq)='integer' AND seq BETWEEN 1 AND ? THEN seq END,
		CASE WHEN typeof(event_hash)='text' AND length(CAST(event_hash AS BLOB))=64 THEN event_hash END,
		CASE WHEN typeof(body)='blob' AND length(body) BETWEEN 1 AND ? THEN body END
		FROM worker_decision_handoff_events ORDER BY seq LIMIT ?`, workflow.WorkerDecisionHandoffMaxEventsV1, workflow.WorkerDecisionHandoffMaxEventBytesV1, workflow.WorkerDecisionHandoffMaxEventsV1+1)
	if err != nil {
		return WorkerDecisionHandoffReadV1{}, err
	}
	defer events.Close()
	res := WorkerDecisionHandoffReadV1{Events: make([]workflow.WorkerDecisionHandoffEventV1, 0, workflow.WorkerDecisionHandoffMaxEventsV1)}
	for events.Next() {
		if err := ctx.Err(); err != nil {
			return WorkerDecisionHandoffReadV1{}, err
		}
		var seq uint64
		var hash string
		var raw []byte
		if len(res.Events) == workflow.WorkerDecisionHandoffMaxEventsV1 || events.Scan(&seq, &hash, &raw) != nil || len(raw) == 0 {
			return WorkerDecisionHandoffReadV1{}, ErrPersistedContent
		}
		e, err := workflow.DecodeWorkerDecisionHandoffEventV1(raw)
		if err != nil || e.Sequence != seq || e.EventHash != hash {
			return WorkerDecisionHandoffReadV1{}, ErrPersistedContent
		}
		check, err := workflow.EncodeWorkerDecisionHandoffEventV1(e)
		if err != nil || !bytes.Equal(check, raw) {
			return WorkerDecisionHandoffReadV1{}, ErrPersistedContent
		}
		res.Events = append(res.Events, e)
	}
	if err := events.Err(); err != nil {
		return WorkerDecisionHandoffReadV1{}, err
	}
	if err := events.Close(); err != nil {
		return WorkerDecisionHandoffReadV1{}, err
	}
	pr, err := workflow.ProjectWorkerDecisionHandoffV1(source, res.Events)
	if err != nil {
		return WorkerDecisionHandoffReadV1{}, ErrPersistedContent
	}
	res.Snapshot = pr
	if err := ctx.Err(); err != nil {
		return WorkerDecisionHandoffReadV1{}, err
	}
	return res, nil
}

// readColdWorkerDecisionHandoffV1 使用独立只读连接及完整事务，原文件身份和日志状态必须始终一致。
func (s *WorkerDecisionHandoffStoreV1) readColdWorkerDecisionHandoffV1(ctx context.Context, expected *workflow.WorkerDecisionHandoffSourceV1) (WorkerDecisionHandoffReadV1, error) {
	if s == nil || s.db == nil {
		return WorkerDecisionHandoffReadV1{}, ErrPersistedContent
	}
	if _, err := workerDecisionHandoffFileV1(s.path, s.file); err != nil {
		return WorkerDecisionHandoffReadV1{}, err
	}
	db, err := openWorkerDecisionHandoffDBV1(s.path, true)
	if err != nil {
		return WorkerDecisionHandoffReadV1{}, err
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return WorkerDecisionHandoffReadV1{}, err
	}
	defer tx.Rollback()
	out, err := loadWorkerDecisionHandoffV1(ctx, tx, expected)
	if err != nil {
		return WorkerDecisionHandoffReadV1{}, err
	}
	if err := tx.Commit(); err != nil {
		return WorkerDecisionHandoffReadV1{}, err
	}
	if err := db.Close(); err != nil {
		return WorkerDecisionHandoffReadV1{}, err
	}
	if _, err := workerDecisionHandoffFileV1(s.path, s.file); err != nil {
		return WorkerDecisionHandoffReadV1{}, err
	}
	if err := ctx.Err(); err != nil {
		return WorkerDecisionHandoffReadV1{}, err
	}
	return out, nil
}

// ReadWorkerDecisionHandoffV1 冷读严格匹配调用方当前期望来源，拒绝其他来源或尝试坐标。
func (s *WorkerDecisionHandoffStoreV1) ReadWorkerDecisionHandoffV1(ctx context.Context, source workflow.WorkerDecisionHandoffSourceV1) (WorkerDecisionHandoffReadV1, error) {
	if err := source.Validate(); err != nil {
		return WorkerDecisionHandoffReadV1{}, err
	}
	return s.readColdWorkerDecisionHandoffV1(ctx, &source)
}

// AppendWorkerDecisionHandoffV1 以精确链头和完整候选重放只追加一次，确认仅表示持久事实。
func (s *WorkerDecisionHandoffStoreV1) AppendWorkerDecisionHandoffV1(ctx context.Context, expected workflow.WorkerDecisionHandoffHeadV1, draft workflow.WorkerDecisionHandoffDraftV1) (WorkerDecisionHandoffAppendReceiptV1, error) {
	return s.appendWorkerDecisionHandoffV1(ctx, expected, draft, nil)
}

// appendWorkerDecisionHandoffV1 在唯一写事务完成追加；afterCommit 仅供同包测试模拟已提交而 ACK 丢失。
func (s *WorkerDecisionHandoffStoreV1) appendWorkerDecisionHandoffV1(ctx context.Context, expected workflow.WorkerDecisionHandoffHeadV1, draft workflow.WorkerDecisionHandoffDraftV1, afterCommit func() error) (WorkerDecisionHandoffAppendReceiptV1, error) {
	if s == nil || s.db == nil || s.readOnly {
		return WorkerDecisionHandoffAppendReceiptV1{}, workflow.ErrConflict
	}
	if err := draft.Source.Validate(); err != nil {
		return WorkerDecisionHandoffAppendReceiptV1{}, err
	}
	if _, err := workerDecisionHandoffFileV1(s.path, s.file); err != nil {
		return WorkerDecisionHandoffAppendReceiptV1{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return WorkerDecisionHandoffAppendReceiptV1{}, err
	}
	defer tx.Rollback()
	current, err := loadWorkerDecisionHandoffV1(ctx, tx, &draft.Source)
	if err != nil {
		return WorkerDecisionHandoffAppendReceiptV1{}, err
	}
	if current.Snapshot.Head != expected || len(current.Events) >= workflow.WorkerDecisionHandoffMaxEventsV1 {
		return WorkerDecisionHandoffAppendReceiptV1{}, workflow.ErrConflict
	}
	e, err := workflow.NewWorkerDecisionHandoffEventV1(expected, draft)
	if err != nil {
		return WorkerDecisionHandoffAppendReceiptV1{}, err
	}
	candidate := append(current.Events, e)
	if _, err := workflow.ProjectWorkerDecisionHandoffV1(draft.Source, candidate); err != nil {
		return WorkerDecisionHandoffAppendReceiptV1{}, err
	}
	raw, err := workflow.EncodeWorkerDecisionHandoffEventV1(e)
	if err != nil || len(raw) == 0 || len(raw) > workflow.WorkerDecisionHandoffMaxEventBytesV1 {
		return WorkerDecisionHandoffAppendReceiptV1{}, ErrPersistedContent
	}
	if err := ctx.Err(); err != nil {
		return WorkerDecisionHandoffAppendReceiptV1{}, err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO worker_decision_handoff_events(seq,event_hash,body) VALUES(?,?,?)", e.Sequence, e.EventHash, raw); err != nil {
		return WorkerDecisionHandoffAppendReceiptV1{}, err
	}
	out := WorkerDecisionHandoffAppendReceiptV1{Attempted: e}
	if err := tx.Commit(); err != nil {
		return out, errors.Join(ErrWorkerDecisionHandoffCommitUnconfirmedV1, err)
	}
	if afterCommit != nil {
		if err := afterCommit(); err != nil {
			return out, errors.Join(ErrWorkerDecisionHandoffCommitUnconfirmedV1, err)
		}
	}
	read, err := s.ReadWorkerDecisionHandoffV1(ctx, draft.Source)
	want := workflow.WorkerDecisionHandoffHeadV1{Sequence: e.Sequence, Hash: e.EventHash}
	if err != nil || read.Snapshot.Head != want || uint64(len(read.Events)) != e.Sequence {
		return out, errors.Join(ErrWorkerDecisionHandoffCommitUnconfirmedV1, err)
	}
	last, err := workflow.EncodeWorkerDecisionHandoffEventV1(read.Events[len(read.Events)-1])
	if err != nil || !bytes.Equal(last, raw) {
		return out, ErrWorkerDecisionHandoffCommitUnconfirmedV1
	}
	out.Confirmed = true
	out.ReadbackHead = want
	return out, nil
}
