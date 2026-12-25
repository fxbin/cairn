// [INPUT]: 双验证专属回执库的原 SQLite 连接。
// [OUTPUT]: 同一只读事务中全部有界历史原回执；未知、撤销、损坏或超限失败关闭。
// [POS]: 只为双验证准入做否定核对；不变更原通用回执读取、schema 或执行权。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package sqlite

import (
	"context"
	"database/sql"
	"fmt"
)

// ProjectVerificationPairReservationRecordLimit 限定一次完整历史核对的容量。
// 超过容量不得截断、跳过或使旧领取重新可用。
const ProjectVerificationPairReservationRecordLimit = 2048

// ReadProjectVerificationPairReservationSnapshotV1 仅在已选专属库冷读全部回执。
// 使用同一读事务先确认原普通表及唯一主键索引，再读取每一条记录；不改变通用 ReadBatch。
func (s *ScheduleContinuationStore) ReadProjectVerificationPairReservationSnapshotV1(ctx context.Context) (map[string]ScheduleContinuationRecord, error) {
	if s == nil || s.db == nil {
		return nil, ErrPersistedContent
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err := checkProjectVerificationPairReservationSchemaV1(ctx, tx); err != nil {
		return nil, err
	}
	// CASE 在读取正文前拒绝非规范列类型或超限值，不把坏记录过滤成不存在。
	rows, err := tx.QueryContext(ctx, `SELECT
		CASE WHEN typeof(workflow_id)='text' AND length(CAST(workflow_id AS BLOB)) BETWEEN 1 AND 135 THEN workflow_id END,
		CASE WHEN typeof(body)='blob' AND length(body) BETWEEN 1 AND 8192 THEN body END,
		CASE WHEN typeof(digest)='text' AND length(CAST(digest AS BLOB))=71 THEN digest END,
		CASE WHEN typeof(confirmed_at)='text' AND length(CAST(confirmed_at AS BLOB)) BETWEEN 1 AND 64 THEN confirmed_at END,
		CASE WHEN revoked_at IS NULL THEN 1 ELSE 0 END
		FROM schedule_continuations ORDER BY workflow_id COLLATE BINARY LIMIT ?`, ProjectVerificationPairReservationRecordLimit+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	found := make(map[string]ScheduleContinuationRecord)
	for rows.Next() {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if len(found) == ProjectVerificationPairReservationRecordLimit {
			return nil, fmt.Errorf("%w: project verification pair reservation history exceeds the complete read limit", ErrPersistedContent)
		}
		var id, confirmed string
		var r ScheduleContinuationRecord
		var available int
		if err := rows.Scan(&id, &r.Body, &r.Digest, &confirmed, &available); err != nil || available != 1 {
			return nil, ErrPersistedContent
		}
		r, err = decodeScheduleContinuationRecord(r, confirmed, sql.NullString{})
		if err != nil {
			return nil, err
		}
		if _, duplicate := found[id]; duplicate {
			return nil, ErrPersistedContent
		}
		found[id] = r
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return found, nil
}

// checkProjectVerificationPairReservationSchemaV1 不接受用视图、额外触发器或未知对象
// 替换本专属独立回执库。原 schema v1 的普通表与隐式主键索引必须同时存在。
func checkProjectVerificationPairReservationSchemaV1(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, `SELECT type,name,tbl_name FROM sqlite_schema ORDER BY type,name LIMIT 3`)
	if err != nil {
		return err
	}
	defer rows.Close()
	table, index := false, false
	for rows.Next() {
		var kind, name, owner string
		if err := rows.Scan(&kind, &name, &owner); err != nil || owner != "schedule_continuations" {
			return ErrPersistedContent
		}
		switch {
		case kind == "table" && name == "schedule_continuations" && !table:
			table = true
		case kind == "index" && name == "sqlite_autoindex_schedule_continuations_1" && !index:
			index = true
		default:
			return ErrPersistedContent
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if !table || !index {
		return ErrPersistedContent
	}
	return rows.Close()
}
