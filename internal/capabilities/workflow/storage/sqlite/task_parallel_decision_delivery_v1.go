// [INPUT]: 同一 workflow.db、冻结定义原始字节、独立 schema5 决策交付事件及精确链头。
// [OUTPUT]: 原子领取/派发事实 CAS、全工作区跨世代排重与独立冷读归属；不证明实际 HTTP 或 Run。
// [POS]: 不启动、不授权、不恢复、不迁移旧库；未知提交保留原尝试，绝不重放。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package sqlite

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/domain"
)

const taskParallelDecisionDeliveryStorePayloadMaxV1 = 64 << 10

// TaskParallelDecisionDeliveryReadV1 保留同一冷读快照中的原始新世代链及完整领域投影。
type TaskParallelDecisionDeliveryReadV1 struct {
	Events   []workflow.Event
	Snapshot *workflow.TaskParallelDecisionDeliverySnapshotV1
}

// TaskParallelDecisionDeliveryRunOwnerV1 表示唯一持久领取声明，不表示 Run 已启动或执行可用。
type TaskParallelDecisionDeliveryRunOwnerV1 struct {
	WorkflowID    workflow.ID
	WorkspaceHash string
	Head          TaskParallelHeadV2
	Created       workflow.TaskParallelDecisionDeliveryCreatedPayloadV1
	Node          workflow.TaskParallelNodeV2
}

// taskParallelDecisionDeliveryStoreIDV1 仅核专属标识的规范词法；实际 WID 由原定义完整投影核对。
func taskParallelDecisionDeliveryStoreIDV1(id workflow.ID) bool {
	raw, ok := strings.CutPrefix(string(id), workflow.TaskParallelDecisionDeliveryWorkflowIDPrefixV1)
	if !ok || len(raw) != 64 || raw == workflow.GenesisHash {
		return false
	}
	b, err := hex.DecodeString(raw)
	return err == nil && hex.EncodeToString(b) == raw
}

// taskParallelDecisionDeliveryHeadV1 返回当前领域快照的完整原链头。
func taskParallelDecisionDeliveryHeadV1(s *workflow.TaskParallelDecisionDeliverySnapshotV1) TaskParallelHeadV2 {
	return TaskParallelHeadV2{Sequence: s.HeadSeq, Hash: s.HeadHash}
}

// scanTaskParallelDecisionDeliveryReservationsV1 在其他链没有定义制品时核严格原链及全部领取/材料槽。
// 不把跨链保留声明冒充完整定义、真实 Run、HTTP 或人工授权证明。
func scanTaskParallelDecisionDeliveryReservationsV1(events []workflow.Event, id workflow.ID, workspace string, claimed map[domain.RunID]bool, creations map[string]bool, slots map[workflow.WorkerDecisionDeliverySlotV1]bool) error {
	if !taskParallelDecisionDeliveryStoreIDV1(id) || len(events) == 0 || len(events) > workflow.TaskParallelDecisionDeliveryMaxEventsV1 {
		return fmt.Errorf("%w: decision delivery reservation chain identity or bound", ErrPersistedContent)
	}
	for _, event := range events {
		if event.WorkflowID != id || event.WorkspaceHash != workspace {
			return fmt.Errorf("%w: decision delivery reservation scope mismatch", ErrPersistedContent)
		}
	}
	claims, reserved, err := workflow.TaskParallelDecisionDeliveryReservationsV1(events)
	if err != nil {
		return fmt.Errorf("%w: invalid decision delivery reservation chain: %v", ErrPersistedContent, err)
	}
	for _, c := range claims {
		if c.RunID == "" || c.CreationEventID == "" || claimed[c.RunID] || creations[c.CreationEventID] {
			return fmt.Errorf("%w: decision delivery reservation identity collision", ErrPersistedContent)
		}
		claimed[c.RunID] = true
		creations[c.CreationEventID] = true
	}
	for _, slot := range reserved {
		if slot.WorkflowID != id || slot.WorkspaceHash != workspace || slots[slot] {
			return fmt.Errorf("%w: decision delivery recipient reservation collision", ErrPersistedContent)
		}
		slots[slot] = true
	}
	return nil
}

// projectTaskParallelDecisionDeliveryTxV1 重放同一事务的全链，并核实际保存的定义索引。
func projectTaskParallelDecisionDeliveryTxV1(ctx context.Context, tx *sql.Tx, id workflow.ID, definitionJSON []byte) (TaskParallelDecisionDeliveryReadV1, error) {
	if !taskParallelDecisionDeliveryStoreIDV1(id) {
		return TaskParallelDecisionDeliveryReadV1{}, fmt.Errorf("%w: decision delivery requires its exact reserved identity", workflow.ErrConflict)
	}
	events, err := loadTaskParallelEventsV2(ctx, tx, id)
	if err != nil {
		return TaskParallelDecisionDeliveryReadV1{}, err
	}
	if len(events) == 0 {
		return TaskParallelDecisionDeliveryReadV1{}, sql.ErrNoRows
	}
	s, err := workflow.ProjectTaskParallelDecisionDeliveryV1(events, definitionJSON)
	if err != nil || s == nil || s.WorkflowID != id {
		return TaskParallelDecisionDeliveryReadV1{}, fmt.Errorf("%w: invalid decision delivery chain: %v", ErrPersistedContent, err)
	}
	if err := verifyTaskParallelDefinitionRefV2(ctx, tx, s.WorkspaceHash, s.Created.Definition); err != nil {
		return TaskParallelDecisionDeliveryReadV1{}, err
	}
	return TaskParallelDecisionDeliveryReadV1{Events: events, Snapshot: s}, nil
}

// ReadTaskParallelDecisionDeliveryV1 独立冷读真正新世代本链；其它链仅核原始保留事实。
func (store *Store) ReadTaskParallelDecisionDeliveryV1(ctx context.Context, id workflow.ID, definitionJSON []byte) (TaskParallelDecisionDeliveryReadV1, error) {
	if store == nil || store.path == "" {
		return TaskParallelDecisionDeliveryReadV1{}, errors.New("decision delivery read requires path-bound Store")
	}
	file, err := taskParallelDecisionDeliveryFileV1(store.path, nil)
	if err != nil {
		return TaskParallelDecisionDeliveryReadV1{}, err
	}
	cold, tx, err := store.openTaskParallelReadV2(ctx)
	if err != nil {
		return TaskParallelDecisionDeliveryReadV1{}, err
	}
	defer cold.Close()
	defer tx.Rollback()
	r, err := projectTaskParallelDecisionDeliveryTxV1(ctx, tx, id, definitionJSON)
	if err != nil {
		return TaskParallelDecisionDeliveryReadV1{}, err
	}
	if _, _, err = taskParallelReservationsTxV2(ctx, tx, r.Snapshot.WorkspaceHash); err != nil {
		return TaskParallelDecisionDeliveryReadV1{}, err
	}
	if _, err = taskParallelDecisionDeliveryFileV1(store.path, file); err != nil {
		return TaskParallelDecisionDeliveryReadV1{}, err
	}
	return r, nil
}

// ReadTaskParallelDecisionDeliveryRunOwnerV1 仅接受同一工作区唯一新世代 Run/创建身份并完整重放本链。
func (store *Store) ReadTaskParallelDecisionDeliveryRunOwnerV1(ctx context.Context, workspace string, runID domain.RunID, definitionJSON []byte) (TaskParallelDecisionDeliveryRunOwnerV1, error) {
	if workspace == "" || runID == "" {
		return TaskParallelDecisionDeliveryRunOwnerV1{}, errors.New("decision delivery owner requires exact workspace and RunID")
	}
	cold, tx, err := store.openTaskParallelReadV2(ctx)
	if err != nil {
		return TaskParallelDecisionDeliveryRunOwnerV1{}, err
	}
	defer cold.Close()
	defer tx.Rollback()
	parallel, err := taskParallelOwnerIDsV2(ctx, tx, workspace, runID, "", false)
	if err != nil {
		return TaskParallelDecisionDeliveryRunOwnerV1{}, err
	}
	if len(parallel) == 0 {
		return TaskParallelDecisionDeliveryRunOwnerV1{}, sql.ErrNoRows
	}
	all, err := taskParallelOwnerIDsV2(ctx, tx, workspace, runID, "", true)
	if err != nil {
		return TaskParallelDecisionDeliveryRunOwnerV1{}, err
	}
	if len(parallel) != 1 || len(all) != 1 || all[0] != parallel[0] || !taskParallelDecisionDeliveryStoreIDV1(parallel[0]) {
		return TaskParallelDecisionDeliveryRunOwnerV1{}, fmt.Errorf("%w: wrong mode or nonunique decision delivery Run owner", ErrPersistedContent)
	}
	r, err := projectTaskParallelDecisionDeliveryTxV1(ctx, tx, parallel[0], definitionJSON)
	if err != nil {
		return TaskParallelDecisionDeliveryRunOwnerV1{}, err
	}
	s := r.Snapshot
	if s.WorkspaceHash != workspace {
		return TaskParallelDecisionDeliveryRunOwnerV1{}, ErrPersistedContent
	}
	for _, n := range s.Nodes {
		if n.Claim == nil || n.Claim.RunID != runID {
			continue
		}
		ids, err := taskParallelOwnerIDsV2(ctx, tx, workspace, "", n.Claim.CreationEventID, true)
		if err != nil {
			return TaskParallelDecisionDeliveryRunOwnerV1{}, err
		}
		if len(ids) != 1 || ids[0] != parallel[0] {
			return TaskParallelDecisionDeliveryRunOwnerV1{}, fmt.Errorf("%w: nonunique decision delivery creation identity", ErrPersistedContent)
		}
		return TaskParallelDecisionDeliveryRunOwnerV1{WorkflowID: s.WorkflowID, WorkspaceHash: s.WorkspaceHash, Head: taskParallelDecisionDeliveryHeadV1(s), Created: s.Created, Node: n}, nil
	}
	return TaskParallelDecisionDeliveryRunOwnerV1{}, fmt.Errorf("%w: decision delivery owner index mismatch", ErrPersistedContent)
}

// verifyTaskParallelDecisionDeliveryDurabilityV1 核原实际写事务连接仍使用 WAL 与 FULL 同步承诺。
func verifyTaskParallelDecisionDeliveryDurabilityV1(ctx context.Context, tx *sql.Tx) error {
	var mode string
	var syncLevel int
	if err := tx.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&mode); err != nil {
		return err
	}
	if err := tx.QueryRowContext(ctx, "PRAGMA synchronous").Scan(&syncLevel); err != nil {
		return err
	}
	if mode != "wal" || syncLevel < 2 {
		return fmt.Errorf("%w: decision delivery requires WAL and durable FULL synchronization", ErrPersistedContent)
	}
	return nil
}

// taskParallelDecisionDeliveryFileV1 拒绝非普通库文件并为提交前后独立观察保留真实文件身份。
func taskParallelDecisionDeliveryFileV1(path string, expected os.FileInfo) (os.FileInfo, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || (expected != nil && !os.SameFile(info, expected)) {
		return nil, fmt.Errorf("%w: decision delivery workflow file identity changed", ErrPersistedContent)
	}
	return info, nil
}

// HasTaskParallelDecisionDeliveryRunReservationV1 只用于否定准入，不推断实际 Run、授权或恢复机会。
func (store *Store) HasTaskParallelDecisionDeliveryRunReservationV1(ctx context.Context, workspace string, runID domain.RunID) (bool, error) {
	if workspace == "" || runID == "" {
		return false, errors.New("decision delivery reservation requires exact workspace and RunID")
	}
	cold, tx, err := store.openTaskParallelReadV2(ctx)
	if err != nil {
		return false, err
	}
	defer cold.Close()
	defer tx.Rollback()
	ids, err := taskParallelOwnerIDsV2(ctx, tx, workspace, runID, "", false)
	if err != nil {
		return false, err
	}
	if len(ids) == 0 {
		return false, nil
	}
	if len(ids) != 1 {
		return false, fmt.Errorf("%w: nonunique decision delivery reservation", ErrPersistedContent)
	}
	return taskParallelDecisionDeliveryStoreIDV1(ids[0]), nil
}

// AppendTaskParallelDecisionDeliveryV1 以单个实际 SQLite 写事务追加完整已核验候选。
// 同一事务比较原 seq/hash、核现有混合保留、一次领取与材料槽排重；提交后精确冷查原尝试。
// 提交或冷查未知保留 Attempted，不重派，不将已推进的链头当作当前可派发凭证。
func (store *Store) AppendTaskParallelDecisionDeliveryV1(ctx context.Context, expected TaskParallelHeadV2, draft workflow.EventDraft, eventID string, definitionJSON []byte) (TaskParallelAppendReceiptV2, error) {
	return store.appendTaskParallelDecisionDeliveryV1(ctx, expected, draft, eventID, definitionJSON, nil)
}

// appendTaskParallelDecisionDeliveryV1 的 afterCommit 仅供同包测试模拟已提交但未收到确认；生产入口永远为 nil。
func (store *Store) appendTaskParallelDecisionDeliveryV1(ctx context.Context, expected TaskParallelHeadV2, draft workflow.EventDraft, eventID string, definitionJSON []byte, afterCommit func() error) (TaskParallelAppendReceiptV2, error) {
	if store == nil || store.path == "" || store.readOnly || !taskParallelDecisionDeliveryStoreIDV1(draft.WorkflowID) ||
		expected.Sequence >= uint64(workflow.TaskParallelDecisionDeliveryMaxEventsV1) || draft.OccurredAt.IsZero() || len(definitionJSON) == 0 {
		return TaskParallelAppendReceiptV2{}, errors.New("decision delivery append requires writable exact Store, head, draft and definition")
	}
	file, err := taskParallelDecisionDeliveryFileV1(store.path, nil)
	if err != nil {
		return TaskParallelAppendReceiptV2{}, err
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return TaskParallelAppendReceiptV2{}, err
	}
	defer tx.Rollback()
	if err = verifyTaskParallelDecisionDeliveryDurabilityV1(ctx, tx); err != nil {
		return TaskParallelAppendReceiptV2{}, err
	}
	events, err := loadTaskParallelEventsV2(ctx, tx, draft.WorkflowID)
	if err != nil {
		return TaskParallelAppendReceiptV2{}, err
	}
	head := TaskParallelHeadV2{Hash: workflow.GenesisHash}
	if len(events) != 0 {
		s, err := workflow.ProjectTaskParallelDecisionDeliveryV1(events, definitionJSON)
		if err != nil || s == nil || s.WorkflowID != draft.WorkflowID {
			return TaskParallelAppendReceiptV2{}, fmt.Errorf("%w: invalid decision delivery previous chain: %v", ErrPersistedContent, err)
		}
		head = taskParallelDecisionDeliveryHeadV1(s)
		if err = verifyTaskParallelDefinitionRefV2(ctx, tx, s.WorkspaceHash, s.Created.Definition); err != nil {
			return TaskParallelAppendReceiptV2{}, err
		}
	}
	if head != expected {
		return TaskParallelAppendReceiptV2{}, fmt.Errorf("%w: decision delivery exact head changed", workflow.ErrConflict)
	}
	event, err := workflow.NewTaskParallelDecisionDeliveryEventV1(draft, eventID, head.Sequence+1, head.Hash)
	if err != nil {
		return TaskParallelAppendReceiptV2{}, err
	}
	candidate, err := workflow.ProjectTaskParallelDecisionDeliveryV1(append(events, event), definitionJSON)
	if err != nil {
		return TaskParallelAppendReceiptV2{}, err
	}
	if candidate == nil || candidate.WorkflowID != event.WorkflowID || candidate.WorkspaceHash != event.WorkspaceHash ||
		taskParallelDecisionDeliveryHeadV1(candidate) != (TaskParallelHeadV2{Sequence: event.Seq, Hash: event.EventHash}) {
		return TaskParallelAppendReceiptV2{}, ErrPersistedContent
	}
	if err = verifyTaskParallelDefinitionRefV2(ctx, tx, candidate.WorkspaceHash, candidate.Created.Definition); err != nil {
		return TaskParallelAppendReceiptV2{}, err
	}
	slots := make(map[workflow.WorkerDecisionDeliverySlotV1]bool)
	if _, _, err = taskParallelReservationsWithDeliverySlotsTxV1(ctx, tx, event.WorkspaceHash, slots); err != nil {
		return TaskParallelAppendReceiptV2{}, err
	}
	if event.Type == workflow.TaskParallelDecisionDeliveryWaveClaimedV1 {
		var wave workflow.TaskParallelDecisionDeliveryWavePayloadV1
		if err = json.Unmarshal(event.Payload, &wave); err != nil {
			return TaskParallelAppendReceiptV2{}, err
		}
		if wave.Delivery != nil && slots[wave.Delivery.Slot] {
			return TaskParallelAppendReceiptV2{}, fmt.Errorf("%w: decision delivery recipient slot already reserved", workflow.ErrConflict)
		}
		for _, c := range wave.Claims {
			ids, err := taskParallelOwnerIDsV2(ctx, tx, event.WorkspaceHash, c.RunID, c.CreationEventID, true)
			if err != nil {
				return TaskParallelAppendReceiptV2{}, err
			}
			if len(ids) != 0 {
				return TaskParallelAppendReceiptV2{}, fmt.Errorf("%w: decision delivery Run or creation already reserved", workflow.ErrConflict)
			}
		}
	}
	if _, err = taskParallelDecisionDeliveryFileV1(store.path, file); err != nil {
		return TaskParallelAppendReceiptV2{}, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO workflow_events(workflow_id,workspace_hash,seq,event_id,schema_version,occurred_at,event_type,payload_json,prev_hash,event_hash) VALUES (?,?,?,?,?,?,?,?,?,?)`,
		event.WorkflowID, event.WorkspaceHash, event.Seq, event.EventID, event.SchemaVersion, event.OccurredAt.UTC().Format(time.RFC3339Nano), event.Type, []byte(event.Payload), event.PrevHash, event.EventHash); err != nil {
		return TaskParallelAppendReceiptV2{}, err
	}
	receipt := TaskParallelAppendReceiptV2{Attempted: event}
	if err = tx.Commit(); err != nil {
		return receipt, errors.Join(ErrTaskParallelCommitUnconfirmedV2, err)
	}
	if afterCommit != nil {
		if err := afterCommit(); err != nil {
			return receipt, errors.Join(ErrTaskParallelCommitUnconfirmedV2, err)
		}
	}
	if _, err = taskParallelDecisionDeliveryFileV1(store.path, file); err != nil {
		return receipt, errors.Join(ErrTaskParallelCommitUnconfirmedV2, err)
	}
	readback, err := store.ReadTaskParallelDecisionDeliveryV1(ctx, event.WorkflowID, definitionJSON)
	if err != nil {
		return receipt, errors.Join(ErrTaskParallelCommitUnconfirmedV2, err)
	}
	readHead := taskParallelDecisionDeliveryHeadV1(readback.Snapshot)
	if uint64(len(readback.Events)) != event.Seq || !equalTaskParallelEventV2(readback.Events[event.Seq-1], event) ||
		readHead != (TaskParallelHeadV2{Sequence: event.Seq, Hash: event.EventHash}) {
		return receipt, ErrTaskParallelCommitUnconfirmedV2
	}
	if _, err = taskParallelDecisionDeliveryFileV1(store.path, file); err != nil {
		return receipt, errors.Join(ErrTaskParallelCommitUnconfirmedV2, err)
	}
	if err = ctx.Err(); err != nil {
		return receipt, errors.Join(ErrTaskParallelCommitUnconfirmedV2, err)
	}
	receipt.Confirmed = true
	receipt.ReadbackHead = readHead
	return receipt, nil
}
