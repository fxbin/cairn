/*
 * [INPUT]: 依赖父能力事件、定义迁移和 SQLite 驱动。
 * [OUTPUT]: 提供连接、只读打开、CAS 追加与完整性检查。
 * [POS]: 能力存储叶子；已观察取消先于解码，损坏仍拒绝。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 */
// Package sqlite 持久化 Cairn 工作流执行链的追加式事件存储。
// Author: fxbin
package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	modernsqlite "modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/domain"
)

// ErrPersistedContent 表示行可读取，但持久化的事件字段无法解码。
var ErrPersistedContent = errors.New("invalid persisted workflow content")

// Store 将工作流事件持久化在单连接 SQLite 数据库中；每条工作流一条
// 独立哈希链，序号从 1 连续递增，追加采用链头序号比较实现乐观并发。
type Store struct {
	db       *sql.DB
	path     string
	readOnly bool
}

// Open 创建或打开可写工作流存储，并在首次打开时执行受校验的迁移。
func Open(path string) (*Store, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("workflow store path is required")
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("create workflow store directory: %w", err)
	}
	dsn := sqliteDSN(path, "mode=rwc&_txlock=immediate&_pragma=busy_timeout(5000)")
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open SQLite workflow store: %w", err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	store := &Store{db: db, path: path}
	if err := store.migrate(context.Background()); err != nil {
		_ = db.Close()
		return nil, err
	}
	return store, nil
}

// OpenReadOnly 打开既有工作流存储但不创建目录、不迁移也不修复 SQLite 状态。
func OpenReadOnly(path string) (*Store, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("workflow store path is required")
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("stat read-only SQLite workflow store: %w", err)
	}
	if info.IsDir() {
		return nil, errors.New("read-only SQLite workflow store path is a directory")
	}
	dsn := sqliteDSN(path, "mode=ro&_pragma=busy_timeout(5000)")
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open read-only SQLite workflow store: %w", err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping read-only SQLite workflow store: %w", err)
	}
	return &Store{db: db, path: path, readOnly: true}, nil
}

// Close 关闭 SQLite 连接并释放相关资源。
func (store *Store) Close() error { return store.db.Close() }

// migrate 配置 SQLite 耐久性选项，并在同一写事务中核对各次迁移。
func (store *Store) migrate(ctx context.Context) error {
	if err := setWorkflowWAL(ctx, store.db); err != nil {
		return fmt.Errorf("configure SQLite workflow WAL: %w", err)
	}
	if _, err := store.db.ExecContext(ctx, "PRAGMA synchronous = FULL"); err != nil {
		return fmt.Errorf("configure SQLite workflow durability: %w", err)
	}
	transaction, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("start workflow store migration: %w", err)
	}
	defer transaction.Rollback()
	var currentVersion int
	if err := transaction.QueryRowContext(ctx, "PRAGMA user_version").Scan(&currentVersion); err != nil {
		return fmt.Errorf("read SQLite user_version: %w", err)
	}
	if currentVersion < 0 || currentVersion > definitionSchemaVersion {
		return fmt.Errorf("unsupported workflow store schema version %d", currentVersion)
	}
	if err := migrateWorkflowEvents(ctx, transaction, currentVersion); err != nil {
		return err
	}
	if err := migrateDefinitions(ctx, transaction, currentVersion); err != nil {
		return err
	}
	if err := transaction.Commit(); err != nil {
		return fmt.Errorf("commit workflow store migration: %w", err)
	}
	return nil
}

// migrateWorkflowEvents 只为全新数据库创建初始事件表。已登记库缺表时停止打开。
func migrateWorkflowEvents(ctx context.Context, transaction *sql.Tx, version int) error {
	const migrationName = "001_workflow_events_v1"
	const migrationHash = "cairn-schema-v1-workflow-events"
	if version == 0 {
		if _, err := transaction.ExecContext(ctx, `
		CREATE TABLE schema_migrations (
			version INTEGER PRIMARY KEY,
			name TEXT NOT NULL,
			sha256 TEXT NOT NULL,
			applied_at TEXT NOT NULL
		);
		CREATE TABLE workflow_events (
			workflow_id TEXT NOT NULL,
			workspace_hash TEXT NOT NULL,
			seq INTEGER NOT NULL,
			event_id TEXT NOT NULL UNIQUE,
			schema_version INTEGER NOT NULL,
			occurred_at TEXT NOT NULL,
			event_type TEXT NOT NULL,
			payload_json BLOB NOT NULL,
			prev_hash TEXT NOT NULL,
			event_hash TEXT NOT NULL,
			PRIMARY KEY (workflow_id, seq)
		);
		CREATE INDEX workflow_events_by_workspace ON workflow_events(workspace_hash, workflow_id, seq);`); err != nil {
			return fmt.Errorf("create workflow event schema: %w", err)
		}
		if _, err := transaction.ExecContext(ctx, "INSERT INTO schema_migrations(version, name, sha256, applied_at) VALUES(1, ?, ?, ?)",
			migrationName, migrationHash, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			return fmt.Errorf("record workflow event migration: %w", err)
		}
		return nil
	}
	var recordedHash string
	err := transaction.QueryRowContext(ctx, "SELECT sha256 FROM schema_migrations WHERE version = 1").Scan(&recordedHash)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return fmt.Errorf("%w: workflow event migration is missing", ErrPersistedContent)
	case err != nil:
		return fmt.Errorf("read workflow event migration: %w", err)
	case recordedHash != migrationHash:
		return fmt.Errorf("%w: workflow event migration checksum mismatch", ErrPersistedContent)
	}
	rows, err := transaction.QueryContext(ctx, loadWorkflowEventsSQL+" LIMIT 0", "")
	if err != nil {
		return fmt.Errorf("validate workflow event schema: %w", err)
	}
	return rows.Close()
}

const (
	workflowWALSetupWait = time.Second
	workflowWALSetupPoll = 10 * time.Millisecond
)

// setWorkflowWAL 在并发首次打开时等待模式切换。SQLite 的忙等待不覆盖该切换。
func setWorkflowWAL(ctx context.Context, db *sql.DB) error {
	setup, cancel := context.WithTimeout(ctx, workflowWALSetupWait)
	defer cancel()
	for {
		var mode string
		err := db.QueryRowContext(setup, "PRAGMA journal_mode = WAL").Scan(&mode)
		if err == nil {
			if mode != "wal" {
				return errors.New("SQLite did not enable workflow WAL")
			}
			return nil
		}
		var sqliteError *modernsqlite.Error
		if !errors.As(err, &sqliteError) || (sqliteError.Code()&0xff != sqlite3.SQLITE_BUSY && sqliteError.Code()&0xff != sqlite3.SQLITE_LOCKED) {
			return err
		}
		timer := time.NewTimer(workflowWALSetupPoll)
		select {
		case <-setup.Done():
			timer.Stop()
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		case <-timer.C:
		}
	}
}

// Append 在单个事务中校验链头并追加带哈希的工作流事件。
func (store *Store) Append(ctx context.Context, expectedSeq uint64, draft workflow.EventDraft) (workflow.Event, error) {
	if strings.HasPrefix(string(draft.WorkflowID), workflow.TaskParallelWorkflowIDPrefixV2) {
		return workflow.Event{}, fmt.Errorf("%w: Task parallel v2 requires its dedicated append", workflow.ErrConflict)
	}
	transaction, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return workflow.Event{}, fmt.Errorf("start workflow store append: %w", err)
	}
	defer transaction.Rollback()
	var sequence uint64
	previousHash := workflow.GenesisHash
	var latestSeq int64
	var latestHash string
	err = transaction.QueryRowContext(ctx, "SELECT seq, event_hash FROM workflow_events WHERE workflow_id = ? ORDER BY seq DESC LIMIT 1", draft.WorkflowID).Scan(&latestSeq, &latestHash)
	switch {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return workflow.Event{}, fmt.Errorf("read workflow store head: %w", err)
	default:
		sequence = uint64(latestSeq)
		previousHash = latestHash
	}
	if sequence != 0 {
		// 外来标识或损坏链可能仅在后续行混入保留事件；普通追加不能延续。
		args := append([]any{draft.WorkflowID}, taskParallelReservedEventArgsV2()...)
		var reserved int
		err := transaction.QueryRowContext(ctx, "SELECT 1 FROM workflow_events WHERE workflow_id = ? AND "+taskParallelReservedEventPredicateV2+" LIMIT 1", args...).Scan(&reserved)
		if err == nil {
			return workflow.Event{}, fmt.Errorf("%w: Task parallel chain requires its dedicated append", workflow.ErrConflict)
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return workflow.Event{}, err
		}
	}
	if sequence != expectedSeq {
		return workflow.Event{}, fmt.Errorf("%w: workflow %s expected %d, current %d", workflow.ErrConflict, draft.WorkflowID, expectedSeq, sequence)
	}
	event, err := workflow.NewEvent(draft, sequence+1, previousHash)
	if err != nil {
		return workflow.Event{}, err
	}
	if err := rejectTaskParallelReservationCollisionV2(ctx, transaction, event); err != nil {
		return workflow.Event{}, err
	}
	_, err = transaction.ExecContext(ctx, `INSERT INTO workflow_events(
		workflow_id, workspace_hash, seq, event_id, schema_version, occurred_at, event_type,
		payload_json, prev_hash, event_hash
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		event.WorkflowID, event.WorkspaceHash, event.Seq, event.EventID, event.SchemaVersion,
		event.OccurredAt.UTC().Format(time.RFC3339Nano), event.Type,
		[]byte(event.Payload), event.PrevHash, event.EventHash)
	if err != nil {
		return workflow.Event{}, fmt.Errorf("insert workflow event: %w", err)
	}
	if err := transaction.Commit(); err != nil {
		return workflow.Event{}, fmt.Errorf("commit workflow event: %w", err)
	}
	return event, nil
}

// Load 按序号升序读取指定工作流的全部持久化事件。
func (store *Store) Load(ctx context.Context, id workflow.ID) ([]workflow.Event, error) {
	rows, err := store.db.QueryContext(ctx, loadWorkflowEventsSQL, id)
	if err != nil {
		return nil, fmt.Errorf("load workflow events: %w", err)
	}
	defer rows.Close()
	var events []workflow.Event
	for rows.Next() {
		event, err := scanWorkflowEvent(rows)
		if err != nil {
			return nil, err
		}
		events = append(events, event)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate workflow events: %w", err)
	}
	return events, nil
}

// ListInstances 只读列出当前工作区持久化实例的创建身份。
func (store *Store) ListInstances(ctx context.Context, workspaceHash string) ([]workflow.ID, error) {
	rows, err := store.db.QueryContext(ctx, `
		SELECT workflow_id FROM workflow_events
		WHERE workspace_hash = ? AND seq = 1
		ORDER BY occurred_at DESC, workflow_id ASC`, workspaceHash)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := make([]workflow.ID, 0)
	for rows.Next() {
		var id workflow.ID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// InstancesWithRun 查询包含指定 Run 的候选实例。应用层继续重放核验绑定。
func (store *Store) InstancesWithRun(ctx context.Context, workspaceHash string, runID domain.RunID) ([]workflow.ID, error) {
	rows, err := store.db.QueryContext(ctx, `
		SELECT DISTINCT workflow_id FROM workflow_events
		WHERE workspace_hash = ? AND event_type = ? AND json_extract(CAST(payload_json AS TEXT), '$.run_id') = ?`,
		workspaceHash, workflow.EventStepStarted, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []workflow.ID
	for rows.Next() {
		var id workflow.ID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// loadWorkflowEventsSQL 保持工作流行解码的固定字段顺序。
const loadWorkflowEventsSQL = `SELECT schema_version, event_id, workflow_id, workspace_hash, seq, occurred_at, event_type,
		payload_json, prev_hash, event_hash
		FROM workflow_events WHERE workflow_id = ? ORDER BY seq ASC`

// workflowEventRow 限定读取当前行所需的观察错误与扫描端口。
type workflowEventRow interface {
	Err() error
	Scan(dest ...any) error
}

// scanWorkflowEvent 解码当前行；仅字段转换与时间解码失败代表内容损坏。
func scanWorkflowEvent(rows workflowEventRow) (workflow.Event, error) {
	if err := rows.Err(); errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return workflow.Event{}, fmt.Errorf("scan workflow event: %w", err)
	}
	var event workflow.Event
	var occurredAt string
	var payload []byte
	if err := rows.Scan(&event.SchemaVersion, &event.EventID, &event.WorkflowID, &event.WorkspaceHash, &event.Seq, &occurredAt, &event.Type, &payload, &event.PrevHash, &event.EventHash); err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return workflow.Event{}, fmt.Errorf("scan workflow event: %w", err)
		}
		return workflow.Event{}, fmt.Errorf("%w: scan workflow event: %v", ErrPersistedContent, err)
	}
	var err error
	event.OccurredAt, err = time.Parse(time.RFC3339Nano, occurredAt)
	if err != nil {
		return workflow.Event{}, fmt.Errorf("%w: parse workflow event time: %v", ErrPersistedContent, err)
	}
	// schema4 新世代仅接受真正写入的规范 UTC 时间字面值；旧编码语义不变。
	if event.SchemaVersion == workflow.TaskParallelBatchSecondEventSchemaV2 && occurredAt != event.OccurredAt.UTC().Format(time.RFC3339Nano) {
		return workflow.Event{}, fmt.Errorf("%w: noncanonical task parallel batch second event time", ErrPersistedContent)
	}
	// schema5 同样只接受规范 UTC 字面值，旧 schema1–4 行为不变。
	if event.SchemaVersion == workflow.TaskParallelDecisionDeliveryEventSchemaV1 && occurredAt != event.OccurredAt.UTC().Format(time.RFC3339Nano) {
		return workflow.Event{}, fmt.Errorf("%w: noncanonical task parallel decision delivery event time", ErrPersistedContent)
	}
	// schema6 同样只接受规范 UTC 字面值，不修改旧行。
	if event.SchemaVersion == workflow.TaskParallelDecisionDeliveryEventSchemaV3 && occurredAt != event.OccurredAt.UTC().Format(time.RFC3339Nano) {
		return workflow.Event{}, fmt.Errorf("%w: noncanonical bounded decision through review event time", ErrPersistedContent)
	}
	if event.SchemaVersion == workflow.TaskParallelDecisionDeliveryEventSchemaV2 && occurredAt != event.OccurredAt.UTC().Format(time.RFC3339Nano) {
		return workflow.Event{}, fmt.Errorf("%w: noncanonical task parallel decision through review event time", ErrPersistedContent)
	}
	event.Payload = append(event.Payload[:0], payload...)
	return event, nil
}

// WorkflowIDs 返回工作区内全部工作流标识，按创建顺序（首事件序号）排列。
func (store *Store) WorkflowIDs(ctx context.Context, workspaceHash string) ([]workflow.ID, error) {
	rows, err := store.db.QueryContext(ctx, `SELECT workflow_id, MIN(seq) AS first_seq FROM workflow_events WHERE workspace_hash = ? GROUP BY workflow_id ORDER BY first_seq`, workspaceHash)
	if err != nil {
		return nil, fmt.Errorf("list workspace workflows: %w", err)
	}
	defer rows.Close()
	var ids []workflow.ID
	for rows.Next() {
		var id workflow.ID
		var firstSeq uint64
		if err := rows.Scan(&id, &firstSeq); err != nil {
			return nil, fmt.Errorf("scan workspace workflow: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate workspace workflows: %w", err)
	}
	return ids, nil
}

// Check 执行 SQLite 快速完整性检查并校验全部工作流事件链。
func (store *Store) Check(ctx context.Context) error {
	var result string
	if err := store.db.QueryRowContext(ctx, "PRAGMA quick_check").Scan(&result); err != nil {
		return fmt.Errorf("SQLite quick_check: %w", err)
	}
	if result != "ok" {
		return fmt.Errorf("SQLite quick_check: %s", result)
	}
	rows, err := store.db.QueryContext(ctx, "SELECT DISTINCT workflow_id FROM workflow_events")
	if err != nil {
		return fmt.Errorf("list workflow store chains: %w", err)
	}
	var ids []workflow.ID
	for rows.Next() {
		var id workflow.ID
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, id := range ids {
		events, err := store.Load(ctx, id)
		if err != nil {
			return err
		}
		if err := workflow.VerifyChain(events); err != nil {
			return fmt.Errorf("check workflow %s: %w", id, err)
		}
	}
	return nil
}

// IsStateCorruptError 判断错误是否表明工作流存储内容或 schema 已不可读取；
// 权限、资源与锁竞争等环境错误不归入状态损坏。
func IsStateCorruptError(err error) bool {
	if errors.Is(err, ErrPersistedContent) {
		return true
	}
	var sqliteErr *modernsqlite.Error
	if !errors.As(err, &sqliteErr) {
		return false
	}
	switch sqliteErr.Code() & 0xff {
	case sqlite3.SQLITE_ERROR, sqlite3.SQLITE_CORRUPT, sqlite3.SQLITE_SCHEMA, sqlite3.SQLITE_NOTADB:
		return true
	default:
		return false
	}
}
