// [INPUT]: 已打开的 SQLite 日志与受调用方上下文约束的只读回调。
// [OUTPUT]: 同一事务视图中的运行标识和事件。
// [POS]: 不提供事务写入或状态迁移；快照仅在回调期间可用。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package sqlite

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/fxbin/cairn/internal/domain"
)

// RunReadSnapshot 只在回调期间提供同一数据库快照中的日志读取。
type RunReadSnapshot struct {
	tx *sql.Tx
}

// WithRunReadSnapshot 为一组有关联的查询固定 SQLite 读视图。
func (journal *Journal) WithRunReadSnapshot(ctx context.Context, read func(*RunReadSnapshot) error) error {
	tx, err := journal.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return fmt.Errorf("open journal read snapshot: %w", err)
	}
	defer tx.Rollback()
	if err := read(&RunReadSnapshot{tx: tx}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("close journal read snapshot: %w", err)
	}
	return nil
}

// RunIDs 列出与本快照事件一致的运行标识。
func (snapshot *RunReadSnapshot) RunIDs(ctx context.Context) ([]domain.RunID, error) {
	return runIDsFrom(ctx, snapshot.tx)
}

// Load 读取此视图中一条运行的全部事件，不切到事务外的连接。
func (snapshot *RunReadSnapshot) Load(ctx context.Context, runID domain.RunID) ([]domain.Event, error) {
	return queryEventsFrom(ctx, snapshot.tx, loadRunEventsSQL, runID)
}
