// [INPUT]: 原 workflow.db、冻结第二项定义/批计划/B1 来源与材料的原始字节、schema4 事件声明和预期链头。
// [OUTPUT]: 同表独立 typed CAS、完整本链候选重放、原尝试的冷读回执及唯一 Run/creation 保留归属。
// [POS]: 不迁移、不保存材料、不验证真正 A Task/Journal 或签发执行授权；不派发。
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
	"math"
	"strings"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/domain"
)

// TaskParallelBatchSecondReadV2 保留同一冷读快照的全部原始 schema4 事件与完整专属领域声明。
type TaskParallelBatchSecondReadV2 struct {
	Events   []workflow.Event
	Snapshot *workflow.TaskParallelBatchSecondSnapshotV2
}

// TaskParallelBatchSecondRunOwnerV2 是持久领取声明，不证明实际 Run 创建、运行或来源真实。
type TaskParallelBatchSecondRunOwnerV2 struct {
	WorkflowID    workflow.ID
	WorkspaceHash string
	Head          TaskParallelHeadV2
	Created       workflow.TaskParallelBatchSecondCreatedPayloadV2
	Node          workflow.TaskParallelNodeV2
}

func taskParallelBatchSecondHeadV2(s *workflow.TaskParallelBatchSecondSnapshotV2) TaskParallelHeadV2 {
	return TaskParallelHeadV2{Sequence: s.HeadSeq, Hash: s.HeadHash}
}

// taskParallelBatchSecondStoreIDV2 只做专属路径词法检查；真正 WID 由纯领域原字节重放核对。
func taskParallelBatchSecondStoreIDV2(id workflow.ID) bool {
	raw, ok := strings.CutPrefix(string(id), workflow.TaskParallelBatchSecondWorkflowIDPrefixV2)
	if !ok || len(raw) != 64 || raw == workflow.GenesisHash {
		return false
	}
	b, err := hex.DecodeString(raw)
	return err == nil && hex.EncodeToString(b) == raw
}

func projectTaskParallelBatchSecondTxV2(ctx context.Context, tx *sql.Tx, id workflow.ID, definitionJSON, batchPlanJSON, sourceReceiptJSON, materialJSON []byte) (TaskParallelBatchSecondReadV2, error) {
	if !taskParallelBatchSecondStoreIDV2(id) {
		return TaskParallelBatchSecondReadV2{}, fmt.Errorf("%w: task parallel batch second requires exact reserved identity", workflow.ErrConflict)
	}
	events, err := loadTaskParallelEventsV2(ctx, tx, id)
	if err != nil {
		return TaskParallelBatchSecondReadV2{}, err
	}
	if len(events) == 0 {
		return TaskParallelBatchSecondReadV2{}, sql.ErrNoRows
	}
	s, err := workflow.ProjectTaskParallelBatchSecondV2(events, definitionJSON, batchPlanJSON, sourceReceiptJSON, materialJSON)
	if err != nil || s.WorkflowID != id {
		return TaskParallelBatchSecondReadV2{}, fmt.Errorf("%w: invalid task parallel batch second chain: %v", ErrPersistedContent, err)
	}
	if err := verifyTaskParallelDefinitionRefV2(ctx, tx, s.WorkspaceHash, s.Created.Definition); err != nil {
		return TaskParallelBatchSecondReadV2{}, err
	}
	return TaskParallelBatchSecondReadV2{Events: events, Snapshot: s}, nil
}

// ReadTaskParallelBatchSecondV2 独立只读本链及提供的四个精确制品原字节。
// 同一事务核全部混合世代保留原链与身份交集；其它链无制品，不能称完整语义重放。
func (store *Store) ReadTaskParallelBatchSecondV2(ctx context.Context, id workflow.ID, definitionJSON, batchPlanJSON, sourceReceiptJSON, materialJSON []byte) (TaskParallelBatchSecondReadV2, error) {
	cold, tx, err := store.openTaskParallelReadV2(ctx)
	if err != nil {
		return TaskParallelBatchSecondReadV2{}, err
	}
	defer cold.Close()
	defer tx.Rollback()
	r, err := projectTaskParallelBatchSecondTxV2(ctx, tx, id, definitionJSON, batchPlanJSON, sourceReceiptJSON, materialJSON)
	if err != nil {
		return TaskParallelBatchSecondReadV2{}, err
	}
	if _, _, err = taskParallelReservationsTxV2(ctx, tx, r.Snapshot.WorkspaceHash); err != nil {
		return TaskParallelBatchSecondReadV2{}, err
	}
	return r, nil
}

// ReadTaskParallelBatchSecondRunOwnerV2 冷查同一工作区唯一 Run 和其创建事件的领取。
// 无专属领取返回无行；其它专属世代、重复归属或坏链失败关闭。
func (store *Store) ReadTaskParallelBatchSecondRunOwnerV2(ctx context.Context, workspace string, runID domain.RunID, definitionJSON, batchPlanJSON, sourceReceiptJSON, materialJSON []byte) (TaskParallelBatchSecondRunOwnerV2, error) {
	if workspace == "" || runID == "" {
		return TaskParallelBatchSecondRunOwnerV2{}, errors.New("task parallel batch second owner requires workspace and RunID")
	}
	cold, tx, err := store.openTaskParallelReadV2(ctx)
	if err != nil {
		return TaskParallelBatchSecondRunOwnerV2{}, err
	}
	defer cold.Close()
	defer tx.Rollback()
	parallel, err := taskParallelOwnerIDsV2(ctx, tx, workspace, runID, "", false)
	if err != nil {
		return TaskParallelBatchSecondRunOwnerV2{}, err
	}
	if len(parallel) == 0 {
		return TaskParallelBatchSecondRunOwnerV2{}, sql.ErrNoRows
	}
	all, err := taskParallelOwnerIDsV2(ctx, tx, workspace, runID, "", true)
	if err != nil {
		return TaskParallelBatchSecondRunOwnerV2{}, err
	}
	if len(parallel) != 1 || len(all) != 1 || all[0] != parallel[0] || !taskParallelBatchSecondStoreIDV2(parallel[0]) {
		return TaskParallelBatchSecondRunOwnerV2{}, fmt.Errorf("%w: wrong mode or nonunique task parallel batch second Run owner", ErrPersistedContent)
	}
	r, err := projectTaskParallelBatchSecondTxV2(ctx, tx, parallel[0], definitionJSON, batchPlanJSON, sourceReceiptJSON, materialJSON)
	if err != nil {
		return TaskParallelBatchSecondRunOwnerV2{}, err
	}
	s := r.Snapshot
	if s.WorkspaceHash != workspace {
		return TaskParallelBatchSecondRunOwnerV2{}, fmt.Errorf("%w: task parallel batch second owner workspace mismatch", ErrPersistedContent)
	}
	for _, n := range s.Nodes {
		if n.Claim != nil && n.Claim.RunID == runID {
			ids, err := taskParallelOwnerIDsV2(ctx, tx, workspace, "", n.Claim.CreationEventID, true)
			if err != nil {
				return TaskParallelBatchSecondRunOwnerV2{}, err
			}
			if len(ids) != 1 || ids[0] != parallel[0] {
				return TaskParallelBatchSecondRunOwnerV2{}, fmt.Errorf("%w: nonunique task parallel batch second creation identity", ErrPersistedContent)
			}
			return TaskParallelBatchSecondRunOwnerV2{WorkflowID: s.WorkflowID, WorkspaceHash: s.WorkspaceHash, Head: taskParallelBatchSecondHeadV2(s), Created: s.Created, Node: n}, nil
		}
	}
	return TaskParallelBatchSecondRunOwnerV2{}, fmt.Errorf("%w: task parallel batch second claim owner index mismatch", ErrPersistedContent)
}

// AppendTaskParallelBatchSecondV2 仅在既有 Store 中写入完整已核声明候选的一个原始事件。
// 预期 seq/hash 比较、同一事务全局保留排重、单次构造及 Commit 后独立原身份冷读。
// Unknown 返回原尝试，不重试；源和材料原字节只作为读取输入，不保存它们。
func (store *Store) AppendTaskParallelBatchSecondV2(ctx context.Context, expected TaskParallelHeadV2, draft workflow.EventDraft, eventID string, definitionJSON, batchPlanJSON, sourceReceiptJSON, materialJSON []byte) (TaskParallelAppendReceiptV2, error) {
	if store == nil || store.path == "" || store.readOnly || !taskParallelBatchSecondStoreIDV2(draft.WorkflowID) ||
		expected.Sequence >= math.MaxInt64 || draft.OccurredAt.IsZero() || len(definitionJSON) == 0 || len(batchPlanJSON) == 0 || len(sourceReceiptJSON) == 0 || len(materialJSON) == 0 {
		return TaskParallelAppendReceiptV2{}, errors.New("task parallel batch second requires writable path-bound Store, exact draft and all source artifacts")
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return TaskParallelAppendReceiptV2{}, err
	}
	defer tx.Rollback()
	events, err := loadTaskParallelEventsV2(ctx, tx, draft.WorkflowID)
	if err != nil {
		return TaskParallelAppendReceiptV2{}, err
	}
	head := TaskParallelHeadV2{Hash: workflow.GenesisHash}
	if len(events) != 0 {
		s, err := workflow.ProjectTaskParallelBatchSecondV2(events, definitionJSON, batchPlanJSON, sourceReceiptJSON, materialJSON)
		if err != nil {
			return TaskParallelAppendReceiptV2{}, fmt.Errorf("%w: task parallel batch second old chain: %v", ErrPersistedContent, err)
		}
		head = taskParallelBatchSecondHeadV2(s)
		if err := verifyTaskParallelDefinitionRefV2(ctx, tx, s.WorkspaceHash, s.Created.Definition); err != nil {
			return TaskParallelAppendReceiptV2{}, err
		}
	}
	if head != expected {
		return TaskParallelAppendReceiptV2{}, fmt.Errorf("%w: task parallel batch second exact head changed", workflow.ErrConflict)
	}
	event, err := workflow.NewTaskParallelBatchSecondEventV2(draft, eventID, head.Sequence+1, head.Hash)
	if err != nil {
		return TaskParallelAppendReceiptV2{}, err
	}
	s, err := workflow.ProjectTaskParallelBatchSecondV2(append(events, event), definitionJSON, batchPlanJSON, sourceReceiptJSON, materialJSON)
	if err != nil {
		return TaskParallelAppendReceiptV2{}, err
	}
	if err := verifyTaskParallelDefinitionRefV2(ctx, tx, s.WorkspaceHash, s.Created.Definition); err != nil {
		return TaskParallelAppendReceiptV2{}, err
	}
	// 对所有 schema4 追加（含 Created）核现有同工作区保留原链；未提供制品的其它链仅是保留核验。
	if _, _, err := taskParallelReservationsTxV2(ctx, tx, event.WorkspaceHash); err != nil {
		return TaskParallelAppendReceiptV2{}, err
	}
	if event.Type == workflow.TaskParallelBatchSecondWaveClaimedV2 {
		var wave workflow.TaskParallelBatchSecondWavePayloadV2
		if err := json.Unmarshal(event.Payload, &wave); err != nil {
			return TaskParallelAppendReceiptV2{}, err
		}
		for _, c := range wave.Claims {
			ids, err := taskParallelOwnerIDsV2(ctx, tx, event.WorkspaceHash, c.RunID, c.CreationEventID, true)
			if err != nil {
				return TaskParallelAppendReceiptV2{}, err
			}
			if len(ids) != 0 {
				return TaskParallelAppendReceiptV2{}, fmt.Errorf("%w: task parallel batch second Run or creation identity already reserved", workflow.ErrConflict)
			}
		}
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO workflow_events(workflow_id,workspace_hash,seq,event_id,schema_version,occurred_at,event_type,payload_json,prev_hash,event_hash) VALUES (?,?,?,?,?,?,?,?,?,?)`,
		event.WorkflowID, event.WorkspaceHash, event.Seq, event.EventID, event.SchemaVersion, event.OccurredAt.UTC().Format(time.RFC3339Nano), event.Type, []byte(event.Payload), event.PrevHash, event.EventHash); err != nil {
		return TaskParallelAppendReceiptV2{}, err
	}
	result := TaskParallelAppendReceiptV2{Attempted: event}
	if err := tx.Commit(); err != nil {
		return result, errors.Join(ErrTaskParallelCommitUnconfirmedV2, err)
	}
	readback, err := store.ReadTaskParallelBatchSecondV2(ctx, event.WorkflowID, definitionJSON, batchPlanJSON, sourceReceiptJSON, materialJSON)
	if err != nil {
		return result, errors.Join(ErrTaskParallelCommitUnconfirmedV2, err)
	}
	if uint64(len(readback.Events)) < event.Seq || !equalTaskParallelEventV2(readback.Events[event.Seq-1], event) {
		return result, ErrTaskParallelCommitUnconfirmedV2
	}
	result.Confirmed = true
	result.ReadbackHead = taskParallelBatchSecondHeadV2(readback.Snapshot)
	return result, nil
}
