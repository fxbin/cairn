// [INPUT]: 已解析工作区、调度登记库与独占分页边界。
// [OUTPUT]: 在同一读取快照中返回经过解码验证的有界登记页。
// [POS]: 只读调度目录，不创建数据库、不保存授权、不写入领取。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package sqlite

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

// MaxScheduleCatalogRows 为应用一页的 100 项与一项后续探针预留边界。
const MaxScheduleCatalogRows = 101

// ListRegistrations 按冻结 ID 升序读取当前工作区，不跨工作区扫描。
func (store *ScheduleRegistrationStore) ListRegistrations(ctx context.Context, workspaceHash, after string, limit int) ([]workflow.ScheduleRegistration, error) {
	if limit < 1 || limit > MaxScheduleCatalogRows {
		return nil, fmt.Errorf("invalid schedule catalog limit")
	}
	tx, err := store.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `
		SELECT schedule_id FROM schedule_registrations
		WHERE workspace_hash = ? AND schedule_id > ? ORDER BY schedule_id LIMIT ?`, workspaceHash, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := make([]string, 0, limit)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	registrations := make([]workflow.ScheduleRegistration, 0, len(ids))
	for _, id := range ids {
		registration, err := loadScheduleRegistration(ctx, tx, workspaceHash, id)
		if err != nil {
			return nil, err
		}
		registrations = append(registrations, registration)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return registrations, nil
}
