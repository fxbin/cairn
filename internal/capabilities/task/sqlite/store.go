// [INPUT]: 依赖 Task 合同与 SQLite 驱动。
// [OUTPUT]: 提供只读快照、无边车冷查、按 Run 定位任务、拒绝创建来源降级的版本更新与原子的分配写入。
// [POS]: 存储任务自身事实与跨库锚点；新批原绑定仅专属挂接及验收 CAS 可推进，第二项准备/挂接/完成专属 CAS 外拒绝改写。Run 事实由应用层读取。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Package sqlite 持久化工作区任务和分配。
// Author: fxbin
package sqlite

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"time"

	_ "modernc.org/sqlite"

	"github.com/fxbin/cairn/internal/capabilities/task"
)

const schemaVersion = 1

// Store 拥有任务数据库连接。
type Store struct {
	db *sql.DB
}

// ReadColdTask 仅供冷查，拒绝日志和可见的文件变化。禁用 SQLite 边车，
// 不将预读时的回滚格式当作打开数据库时仍然处于同一模式的保证。
func ReadColdTask(ctx context.Context, path string, id task.ID) (task.Task, []task.Assignment, error) {
	var zero task.Task
	before, err := coldTaskFile(path)
	if err != nil {
		return zero, nil, err
	}
	db, err := sql.Open("sqlite", sqliteDSN(path, "mode=ro&immutable=1"))
	if err != nil {
		return zero, nil, err
	}
	db.SetMaxOpenConns(1)
	store := Store{db: db}
	if err := store.initialize(ctx, true); err != nil {
		return zero, nil, errors.Join(err, store.Close())
	}
	current, assignments, err := store.Read(ctx, id)
	if err = errors.Join(err, store.Close()); err != nil {
		return zero, nil, err
	}
	after, err := coldTaskFile(path)
	if err != nil || !os.SameFile(before, after) || before.Size() != after.Size() || before.Mode() != after.Mode() || !before.ModTime().Equal(after.ModTime()) {
		return zero, nil, errors.New("task database changed")
	}
	return current, assignments, nil
}

// coldTaskFile 只接受标准回滚模式的私有任务库，不接入 WAL 库。
func coldTaskFile(path string) (os.FileInfo, error) {
	info, err := os.Lstat(path)
	if err != nil || !filepath.IsAbs(path) || !info.Mode().IsRegular() || (runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0) {
		return nil, errors.New("private task database required")
	}

	// SQLite 文件头第 18、19 字节是写、读格式；1 为回滚日志，2 为 WAL。
	const rollbackFormat = 1
	var header [20]byte
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	_, err = f.ReadAt(header[:], 0)
	if err = errors.Join(err, f.Close()); err != nil || header[18] != rollbackFormat || header[19] != rollbackFormat {
		return nil, errors.New("rollback-mode task database required")
	}
	for _, suffix := range []string{"-journal", "-wal", "-shm"} {
		if _, err := os.Lstat(path + suffix); !os.IsNotExist(err) {
			return nil, errors.New("cold task database required")
		}
	}

	return info, nil
}

// Open 使用固定工作区路径打开任务库。只读调用不创建文件或迁移。
func Open(ctx context.Context, path string, readOnly bool) (*Store, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	mode := "ro"
	if !readOnly {
		mode = "rw"
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return nil, err
		}
		file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		switch {
		case err == nil:
			if err := file.Close(); err != nil {
				return nil, err
			}
		case !errors.Is(err, os.ErrExist):
			return nil, err
		}
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || (runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0) {
		return nil, errors.New("task database requires a private regular file")
	}
	query := url.Values{"mode": {mode}, "_pragma": {"busy_timeout(5000)", "foreign_keys(ON)"}}
	dsn := sqliteDSN(path, query.Encode())
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	store := &Store{db: db}
	if err := store.initialize(ctx, readOnly); err != nil {
		_ = db.Close()
		return nil, err
	}
	return store, nil
}

// Close 释放任务数据库连接。
func (store *Store) Close() error { return store.db.Close() }

// initialize 只在空白库的首次写入时建立 schema。未知版本拒绝读写。
func (store *Store) initialize(ctx context.Context, readOnly bool) error {
	var version int
	if err := store.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version == schemaVersion {
		return nil
	}
	if readOnly || version != 0 {
		return fmt.Errorf("unsupported task database schema: %d", version)
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `
		CREATE TABLE tasks (
			id TEXT PRIMARY KEY,
			revision INTEGER NOT NULL CHECK (revision > 0),
			body BLOB NOT NULL
		);
		CREATE TABLE assignments (
			task_id TEXT NOT NULL REFERENCES tasks(id),
			id TEXT NOT NULL,
			run_id TEXT NOT NULL UNIQUE,
			task_revision INTEGER NOT NULL CHECK (task_revision > 0),
			body BLOB NOT NULL,
			PRIMARY KEY (task_id, id),
			UNIQUE (task_id, task_revision)
		);
		PRAGMA user_version = 1;
	`); err != nil {
		return err
	}
	return tx.Commit()
}

// guardIssueSource 仅阻止旧写入方降级带来源的任务或丢失其来源。
// 历史写入方只按版本更新，不一定先读；与首条带来源的记录在同一事务中建立保护。
// JSON 以文本字节存入 BLOB，显式转成文本，避免被 SQLite 当作 JSONB。
const guardIssueSource = `
 CREATE TRIGGER IF NOT EXISTS tasks_guard_issue_source_v2
 BEFORE UPDATE OF body ON tasks
 WHEN json_extract(CAST(OLD.body AS TEXT), '$.schema_version') = 2 AND (
  json_extract(CAST(NEW.body AS TEXT), '$.schema_version') IS NOT 2 OR
  json_extract(CAST(NEW.body AS TEXT), '$.definition.issue_source') IS NOT
  json_extract(CAST(OLD.body AS TEXT), '$.definition.issue_source')
 )
 BEGIN
  SELECT RAISE(ABORT, 'task issue source is immutable');
 END;`

// Create 插入初始任务版本，禁止覆盖已有任务。
func (store *Store) Create(ctx context.Context, current task.Task) error {
	if current.SchemaVersion == task.WorkerDecisionDeliveryBoundedSchemaVersionV3 || current.WorkflowBinding.HasWorkerDecisionDeliveryBoundedV3() || current.SchemaVersion == task.WorkerDecisionDeliveryAcceptedSchemaVersionV3 || current.WorkerDecisionThroughReviewAcceptance != nil || current.WorkflowBinding.HasGoalParallelBatchSecondV2() || current.WorkflowBinding.HasWorkerDecisionDeliveryV1() || current.SchemaVersion == task.WorkerDecisionDeliverySchemaVersionV1 || current.WorkflowBinding.HasWorkerDecisionDeliveryV2() || current.SchemaVersion == task.WorkerDecisionDeliverySchemaVersionV2 {
		return task.ErrConflict
	}
	current.Definition.IssueSource = current.Definition.IssueSource.Clone()
	if err := current.ValidateSchema(); err != nil {
		return err
	}
	if current.Definition.IssueSource != nil {
		// 有限额周期任务允许以已绑定的修订首次写入，但不能携带独立任务的来源。
		if current.Revision != 1 || current.WorkflowBinding != nil || current.Completion != nil || current.State != task.Active {
			return task.ErrConflict
		}
	}
	body, err := json.Marshal(current)
	if err != nil {
		return err
	}
	const insert = "INSERT INTO tasks (id, revision, body) VALUES (?, ?, ?)"
	if current.Definition.IssueSource == nil {
		_, err = store.db.ExecContext(ctx, insert, current.ID, current.Revision, body)
		return err
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, guardIssueSource); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, insert, current.ID, current.Revision, body); err != nil {
		return err
	}
	return tx.Commit()
}

// decodeTask 冷读和推进修订前共用同一组身份与来源检查。
func decodeTask(body []byte, id task.ID, revision uint64) (task.Task, error) {
	var current task.Task
	if err := json.Unmarshal(body, &current); err != nil {
		return task.Task{}, err
	}
	if current.ID != id || current.Revision != revision {
		return task.Task{}, errors.New("invalid task identity or revision in storage")
	}
	if err := current.ValidateSchema(); err != nil {
		return task.Task{}, err
	}
	if current.SchemaVersion == task.WorkerDecisionDeliveryAcceptedSchemaVersionV3 || current.SchemaVersion == task.WorkerDecisionDeliveryBoundedSchemaVersionV3 || current.SchemaVersion == task.WorkerDecisionDeliveryBoundedAcceptedSchemaVersionV3 {
		canonical, err := json.Marshal(current)
		if err != nil || !bytes.Equal(canonical, body) {
			return task.Task{}, task.ErrConflict
		}
	}
	return current, nil
}

// Read 在同一个只读事务中取任务和按版本排序的不可变分配。
func (store *Store) Read(ctx context.Context, id task.ID) (task.Task, []task.Assignment, error) {
	var current task.Task
	tx, err := store.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return current, nil, err
	}
	defer tx.Rollback()
	var body []byte
	var revision uint64
	if err := tx.QueryRowContext(ctx, "SELECT revision, body FROM tasks WHERE id = ?", id).Scan(&revision, &body); err != nil {
		return current, nil, err
	}
	current, err = decodeTask(body, id, revision)
	if err != nil {
		return task.Task{}, nil, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT id, task_revision, run_id, body FROM assignments WHERE task_id = ? ORDER BY task_revision", id)
	if err != nil {
		return current, nil, err
	}
	defer rows.Close()
	var assignments []task.Assignment
	for rows.Next() {
		var (
			assignment task.Assignment
			id, runID  string
			revision   uint64
		)
		if err := rows.Scan(&id, &revision, &runID, &body); err != nil {
			return current, nil, err
		}
		if err := json.Unmarshal(body, &assignment); err != nil {
			return current, nil, err
		}
		if assignment.ID != id || string(assignment.RunID) != runID || assignment.Revision != revision || revision >= current.Revision {
			return current, nil, errors.New("invalid task assignment identity or revision in storage")
		}
		assignments = append(assignments, assignment)
	}
	if current.SchemaVersion == task.WorkerDecisionDeliveryAcceptedSchemaVersionV3 || current.SchemaVersion == task.WorkerDecisionDeliveryBoundedSchemaVersionV3 || current.SchemaVersion == task.WorkerDecisionDeliveryBoundedAcceptedSchemaVersionV3 {
		if rowErr := errors.Join(rows.Err(), rows.Close()); rowErr != nil {
			return task.Task{}, nil, rowErr
		}
		if len(assignments) != 0 {
			return task.Task{}, nil, task.ErrConflict
		}
		if current.SchemaVersion == task.WorkerDecisionDeliveryBoundedSchemaVersionV3 {
			if err := verifyWorkerDecisionDeliveryBoundedGoalV3(ctx, tx, current); err != nil {
				return task.Task{}, nil, err
			}
		} else if err := verifyWorkerDecisionThroughReviewGoalV1(ctx, tx, current); err != nil {
			return task.Task{}, nil, err
		}
	}
	return current, assignments, rows.Err()
}

// TaskIDForRun 从不可变分配索引定位任务。普通 Run 没有分配时返回 found=false。
func (store *Store) TaskIDForRun(ctx context.Context, runID string) (task.ID, bool, error) {
	var id task.ID
	err := store.db.QueryRowContext(ctx, "SELECT task_id FROM assignments WHERE run_id = ?", runID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return id, err == nil, err
}

// ListIDs 以稳定倒序读取不可变主键，游标取严格小于前页的条目。
func (store *Store) ListIDs(ctx context.Context, before task.ID, limit int) ([]task.ID, error) {
	query := "SELECT id FROM tasks"
	var args []any
	if before != "" {
		query += " WHERE id < ?"
		args = append(args, before)
	}
	query += " ORDER BY id DESC LIMIT ?"
	rows, err := store.db.QueryContext(ctx, query, append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := make([]task.ID, 0, limit)
	for rows.Next() {
		var id task.ID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// Commit 按旧版本条件推进任务。分配与版本在单个事务内提交。
func (store *Store) Commit(ctx context.Context, current task.Task, assignment *task.Assignment) error {
	return store.commit(ctx, current, assignment, task.GoalParallelBatchCASOrdinaryV1)
}

// CommitGoalParallelBatchSecondPreparationV2 仅以原未绑定修订保存应用层独立核验的第二项准备；不创建实例或执行。
func (store *Store) CommitGoalParallelBatchSecondPreparationV2(ctx context.Context, current task.Task) error {
	return store.commit(ctx, current, nil, task.GoalParallelBatchCASPrepareSecondV2)
}

// CommitGoalParallelBatchSecondAttachmentV2 只保存应用层已核验的专属第二项挂接 CAS。
func (store *Store) CommitGoalParallelBatchSecondAttachmentV2(ctx context.Context, current task.Task) error {
	return store.commit(ctx, current, nil, task.GoalParallelBatchCASAttachSecondV2)
}

// CommitGoalParallelBatchSecondCompletionV2 只保存应用层已核验的专属第二项完成 CAS，不改变来源和绑定。
func (store *Store) CommitGoalParallelBatchSecondCompletionV2(ctx context.Context, current task.Task) error {
	return store.commit(ctx, current, nil, task.GoalParallelBatchCASCompleteSecondV2)
}

// CommitGoalParallelBatchAttachmentV1 仅保存应用层已核验的专属第一项挂接 CAS。
func (store *Store) CommitGoalParallelBatchAttachmentV1(ctx context.Context, current task.Task) error {
	return store.commit(ctx, current, nil, task.GoalParallelBatchCASAttachV1)
}

// CommitGoalParallelBatchCompletionV1 仅保存应用层已核验的专属第一项完成 CAS，不改变绑定。
func (store *Store) CommitGoalParallelBatchCompletionV1(ctx context.Context, current task.Task) error {
	return store.commit(ctx, current, nil, task.GoalParallelBatchCASCompleteV1)
}

// CommitWorkerDecisionDeliveryPreparationV1 仅专属明确准备 CAS 转换旧普通任务至新信封。
func (store *Store) CommitWorkerDecisionDeliveryPreparationV1(ctx context.Context, current task.Task) error {
	return store.commit(ctx, current, nil, task.WorkerDecisionDeliveryCASPrepareV1)
}

// CommitWorkerDecisionDeliveryAttachmentV1 仅专属真实创建核验后的原任务挂接 CAS。
func (store *Store) CommitWorkerDecisionDeliveryAttachmentV1(ctx context.Context, current task.Task) error {
	return store.commit(ctx, current, nil, task.WorkerDecisionDeliveryCASAttachV1)
}

// CommitWorkerDecisionDeliveryPreparationV2 仅显式独立新任务准备 CAS，不创建工作流或运行。
func (store *Store) CommitWorkerDecisionDeliveryPreparationV2(ctx context.Context, current task.Task) error {
	return store.commit(ctx, current, nil, task.WorkerDecisionDeliveryCASPrepareV2)
}

// CommitWorkerDecisionDeliveryAttachmentV2 仅实际创建已核验后的专属挂接 CAS。
func (store *Store) CommitWorkerDecisionDeliveryAttachmentV2(ctx context.Context, current task.Task) error {
	return store.commit(ctx, current, nil, task.WorkerDecisionDeliveryCASAttachV2)
}

// CommitWorkerDecisionThroughReviewCompletionV1 只提交一次明确用户接受的专属 CAS；原 Goal 行及工作流均不更新。
// App 持原排他租约核验全部实际证据；两个独立审阅行摘要必须与同一 SQLite 事务读取的原行一致。
func (store *Store) CommitWorkerDecisionThroughReviewCompletionV1(ctx context.Context, current task.Task, expectedPriorDigest, expectedGoalDigest string) error {
	r := current.WorkerDecisionThroughReviewAcceptance
	if r == nil || current.Revision != 3 || r.PriorTaskDigest != expectedPriorDigest || r.GoalDigest != expectedGoalDigest {
		return task.ErrConflict
	}
	return store.commit(ctx, current, nil, task.WorkerDecisionThroughReviewCASCompleteV1)
}

// CommitWorkerDecisionThroughReviewBoundedCompletionV3 仅一次新世代人工接受 CAS，不修改目标或工作流。
func (store *Store) CommitWorkerDecisionThroughReviewBoundedCompletionV3(ctx context.Context, current task.Task, expectedPriorDigest, expectedGoalDigest string) error {
	r := current.WorkerDecisionThroughReviewAcceptance
	if r == nil || current.Revision != 3 || r.Version != 2 || r.PriorTaskDigest != expectedPriorDigest || r.GoalDigest != expectedGoalDigest {
		return task.ErrConflict
	}
	return store.commit(ctx, current, nil, task.WorkerDecisionThroughReviewBoundedCASCompleteV3)
}

// verifyWorkerDecisionThroughReviewGoalV1 在原事务内重读确切的普通父目标与零分配；前缀依据只来自已验收的子任务。
func verifyWorkerDecisionThroughReviewGoalV1(ctx context.Context, tx *sql.Tx, current task.Task) error {
	r := current.WorkerDecisionThroughReviewAcceptance
	if r == nil || r.GoalID == current.ID {
		return task.ErrConflict
	}
	var revision uint64
	var raw []byte
	err := tx.QueryRowContext(ctx, "SELECT revision, body FROM tasks WHERE id = ?", r.GoalID).Scan(&revision, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return task.ErrConflict
	}
	if err != nil {
		return err
	}
	goal, err := decodeTask(raw, r.GoalID, revision)
	if err != nil || goal.SchemaVersion != task.SchemaVersion || goal.Revision != r.GoalRevision ||
		goal.State != task.Active || goal.WorkspaceHash != current.WorkspaceHash || goal.Definition.IssueSource != nil ||
		goal.WorkflowBinding != nil || goal.Completion != nil || goal.WorkerDecisionThroughReviewAcceptance != nil {
		return task.ErrConflict
	}
	canonical, err := json.Marshal(goal)
	digest, digestErr := task.WorkerDecisionDeliveryTaskDigestV3(goal)
	if err != nil || digestErr != nil || !bytes.Equal(canonical, raw) || digest != r.GoalDigest {
		return task.ErrConflict
	}
	var count int
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM assignments WHERE task_id = ?", goal.ID).Scan(&count); err != nil {
		return err
	}
	if count != 0 {
		return task.ErrConflict
	}
	return nil
}

// CommitWorkerDecisionDeliveryBoundedPreparationV3 仅显式新模式的准备 CAS 原子核对父 Goal，尚无同意/执行。
func (store *Store) CommitWorkerDecisionDeliveryBoundedPreparationV3(ctx context.Context, current task.Task) error {
	return store.commit(ctx, current, nil, task.WorkerDecisionDeliveryBoundedCASPrepareV3)
}

// CommitWorkerDecisionDeliveryBoundedAttachmentV3 只提交 App 已核原 Created 和实际同意 pin 的唯一挂接。
// 原 Task2/Goal 行和零分配在同一事务比较，过期或旧模式拒绝。
func (store *Store) CommitWorkerDecisionDeliveryBoundedAttachmentV3(ctx context.Context, current task.Task) error {
	return store.commit(ctx, current, nil, task.WorkerDecisionDeliveryBoundedCASAttachV3)
}

// verifyWorkerDecisionDeliveryBoundedGoalV3 核对原普通父 Goal 的完整语义和零分配，不写入该行。
func verifyWorkerDecisionDeliveryBoundedGoalV3(ctx context.Context, tx *sql.Tx, current task.Task) error {
	b := current.WorkflowBinding
	if b == nil || b.DecisionThroughReviewBounded == nil {
		return task.ErrConflict
	}
	d := b.DecisionThroughReviewBounded
	if d.GoalID == current.ID {
		return task.ErrConflict
	}
	var revision uint64
	var raw []byte
	err := tx.QueryRowContext(ctx, "SELECT revision, body FROM tasks WHERE id = ?", d.GoalID).Scan(&revision, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return task.ErrConflict
	}
	if err != nil {
		return err
	}
	goal, err := decodeTask(raw, d.GoalID, revision)
	if err != nil || goal.SchemaVersion != task.SchemaVersion || goal.Revision != d.GoalRevision || goal.State != task.Active ||
		goal.WorkspaceHash != current.WorkspaceHash || goal.Definition.IssueSource != nil || goal.WorkflowBinding != nil || goal.Completion != nil || goal.WorkerDecisionThroughReviewAcceptance != nil {
		return task.ErrConflict
	}
	canonical, err := json.Marshal(goal)
	digest, digestErr := task.WorkerDecisionDeliveryTaskDigestV3(goal)
	if err != nil || digestErr != nil || !bytes.Equal(canonical, raw) || digest != d.GoalDigest {
		return task.ErrConflict
	}
	var count int
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM assignments WHERE task_id = ?", goal.ID).Scan(&count); err != nil {
		return err
	}
	if count != 0 {
		return task.ErrConflict
	}
	return nil
}

func (store *Store) commit(ctx context.Context, current task.Task, assignment *task.Assignment, action task.GoalParallelBatchCASActionV1) error {
	current.Definition.IssueSource = current.Definition.IssueSource.Clone()
	previous := current.Revision
	current.Revision++
	body, err := json.Marshal(current)
	if err != nil {
		return err
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// 按库中确切旧修订比较，禁止对旧任务补写来源，也禁止替换或删除已冻结来源。
	var prior []byte
	err = tx.QueryRowContext(ctx, "SELECT body FROM tasks WHERE id = ? AND revision = ?", current.ID, previous).Scan(&prior)
	if errors.Is(err, sql.ErrNoRows) {
		return task.ErrConflict
	}
	if err != nil {
		return err
	}
	saved, err := decodeTask(prior, current.ID, previous)
	if err != nil {
		return err
	}
	if (saved.SchemaVersion != current.SchemaVersion && !(saved.SchemaVersion == task.SchemaVersion && current.SchemaVersion == task.WorkerDecisionDeliverySchemaVersionV1 && action == task.WorkerDecisionDeliveryCASPrepareV1) && !(saved.SchemaVersion == task.SchemaVersion && current.SchemaVersion == task.WorkerDecisionDeliverySchemaVersionV2 && action == task.WorkerDecisionDeliveryCASPrepareV2) && !(saved.SchemaVersion == task.WorkerDecisionDeliverySchemaVersionV2 && current.SchemaVersion == task.WorkerDecisionDeliveryAcceptedSchemaVersionV3 && action == task.WorkerDecisionThroughReviewCASCompleteV1) && !(saved.SchemaVersion == task.SchemaVersion && current.SchemaVersion == task.WorkerDecisionDeliveryBoundedSchemaVersionV3 && action == task.WorkerDecisionDeliveryBoundedCASPrepareV3) && !(saved.SchemaVersion == task.WorkerDecisionDeliveryBoundedSchemaVersionV3 && current.SchemaVersion == task.WorkerDecisionDeliveryBoundedAcceptedSchemaVersionV3 && action == task.WorkerDecisionThroughReviewBoundedCASCompleteV3)) || !saved.Definition.IssueSource.Equal(current.Definition.IssueSource) {
		return task.ErrConflict
	}
	if err := task.ValidateGoalParallelBatchTransitionForV1(saved, current, assignment != nil, action); err != nil {
		return err
	}
	if action == task.WorkerDecisionThroughReviewCASCompleteV1 || action == task.WorkerDecisionThroughReviewBoundedCASCompleteV3 {
		canonical, err := json.Marshal(saved)
		digest, digestErr := task.WorkerDecisionDeliveryTaskDigestV3(saved)
		if err != nil || digestErr != nil || !bytes.Equal(canonical, prior) || current.WorkerDecisionThroughReviewAcceptance == nil ||
			digest != current.WorkerDecisionThroughReviewAcceptance.PriorTaskDigest {
			return task.ErrConflict
		}
		if err := verifyWorkerDecisionThroughReviewGoalV1(ctx, tx, current); err != nil {
			return err
		}
	}
	if action == task.WorkerDecisionDeliveryBoundedCASPrepareV3 || action == task.WorkerDecisionDeliveryBoundedCASAttachV3 {
		canonical, err := json.Marshal(saved)
		if err != nil || !bytes.Equal(canonical, prior) {
			return task.ErrConflict
		}
		if err := verifyWorkerDecisionDeliveryBoundedGoalV3(ctx, tx, current); err != nil {
			return err
		}
		if action == task.WorkerDecisionDeliveryBoundedCASAttachV3 {
			consent := current.WorkflowBinding.DecisionThroughReviewBounded.Consent
			now := time.Now().UTC()
			if consent == nil || now.Before(consent.IssuedAt) || !now.Before(consent.ExpiresAt) {
				return task.ErrConflict
			}
		}
	}
	if current.WorkflowBinding.HasWorkerDecisionDeliveryBoundedV3() || current.WorkflowBinding.HasWorkerDecisionDeliveryV1() || current.WorkflowBinding.HasWorkerDecisionDeliveryV2() || current.WorkflowBinding.HasGoalParallelBatchV1() && (!saved.WorkflowBinding.HasGoalParallelBatchV1() || action != task.GoalParallelBatchCASOrdinaryV1) {
		var count int
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM assignments WHERE task_id = ?", current.ID).Scan(&count); err != nil {
			return err
		}
		if count != 0 {
			return task.ErrConflict
		}
	}
	if action == task.WorkerDecisionDeliveryBoundedCASAttachV3 && !time.Now().UTC().Before(current.WorkflowBinding.DecisionThroughReviewBounded.Consent.ExpiresAt) {
		return task.ErrConflict
	}
	result, err := tx.ExecContext(ctx, "UPDATE tasks SET revision = ?, body = ? WHERE id = ? AND revision = ?", current.Revision, body, current.ID, previous)
	if err != nil {
		return err
	}
	updated, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if updated != 1 {
		return task.ErrConflict
	}
	if assignment != nil {
		body, err := json.Marshal(assignment)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO assignments (task_id, id, run_id, task_revision, body) VALUES (?, ?, ?, ?, ?)",
			current.ID, assignment.ID, assignment.RunID, previous, body); err != nil {
			return err
		}
	}
	return tx.Commit()
}
