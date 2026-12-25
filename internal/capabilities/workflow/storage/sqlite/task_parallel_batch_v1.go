/*
 * [INPUT]: 现有 workflow.db、第一项原批计划及定义制品、专属规范事件和精确链头。
 * [OUTPUT]: 同表世代隔离的 CAS、完整候选重放、原身份冷读和唯一领取归属。
 * [POS]: 不迁移数据库，不创建真实 Run、Host 或用户许可。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 */
// 持久化独立批次第一项的领域声明，普通 Store 仍不接执行。
// Author: fxbin
package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/domain"
)

// TaskParallelBatchReadV1 是同一事务的原始新事件及其完整第一项领域投影。
type TaskParallelBatchReadV1 struct {
	Events   []workflow.Event
	Snapshot *workflow.TaskParallelBatchSnapshotV1
}

// TaskParallelBatchRunOwnerV1 是准确领取声明，未验证真实 Journal 所有权。
type TaskParallelBatchRunOwnerV1 struct {
	WorkflowID    workflow.ID
	WorkspaceHash string
	Head          TaskParallelHeadV2
	Created       workflow.TaskParallelBatchCreatedPayloadV1
	Node          workflow.TaskParallelNodeV2
}

// taskParallelBatchHeadV1 读取新独立世代的精确链头。
func taskParallelBatchHeadV1(s *workflow.TaskParallelBatchSnapshotV1) TaskParallelHeadV2 {
	return TaskParallelHeadV2{Sequence: s.HeadSeq, Hash: s.HeadHash}
}

// verifyTaskParallelBatchDefinitionIndexV1 验证已返回领域投影的原保存定义索引。
func verifyTaskParallelBatchDefinitionIndexV1(ctx context.Context, tx *sql.Tx, s *workflow.TaskParallelBatchSnapshotV1) error {
	return verifyTaskParallelDefinitionRefV2(ctx, tx, s.WorkspaceHash, s.Created.Definition)
}

// projectTaskParallelBatchTxV1 完整重放专属第一项原链和实际提供的制品原字节。
func projectTaskParallelBatchTxV1(ctx context.Context, tx *sql.Tx, id workflow.ID, definitionJSON, batchPlanJSON []byte) (TaskParallelBatchReadV1, error) {
	events, err := loadTaskParallelEventsV2(ctx, tx, id)
	if err != nil {
		return TaskParallelBatchReadV1{}, err
	}
	if len(events) == 0 {
		return TaskParallelBatchReadV1{}, sql.ErrNoRows
	}
	s, err := workflow.ProjectTaskParallelBatchV1(events, definitionJSON, batchPlanJSON)
	if err != nil || s.WorkflowID != id {
		return TaskParallelBatchReadV1{}, fmt.Errorf("%w: invalid task parallel batch chain: %v", ErrPersistedContent, err)
	}
	if err := verifyTaskParallelBatchDefinitionIndexV1(ctx, tx, s); err != nil {
		return TaskParallelBatchReadV1{}, err
	}
	return TaskParallelBatchReadV1{Events: events, Snapshot: s}, nil
}

// ReadTaskParallelBatchV1 从既有数据库独立冷读第一项原链，未匹配返回无行而非新建。
func (store *Store) ReadTaskParallelBatchV1(ctx context.Context, id workflow.ID, definitionJSON, batchPlanJSON []byte) (TaskParallelBatchReadV1, error) {
	cold, tx, err := store.openTaskParallelReadV2(ctx)
	if err != nil {
		return TaskParallelBatchReadV1{}, err
	}
	defer cold.Close()
	defer tx.Rollback()
	return projectTaskParallelBatchTxV1(ctx, tx, id, definitionJSON, batchPlanJSON)
}

// ReadTaskParallelBatchRunOwnerV1 冷查唯一新批领取，并在同一读取快照重放其真实保存定义与完整链。
// 仅旧实例归属或无匹配返回 sql.ErrNoRows；单任务 V2、重复或不完整新链失败关闭。
func (store *Store) ReadTaskParallelBatchRunOwnerV1(ctx context.Context, workspace string, runID domain.RunID, definitionJSON, batchPlanJSON []byte) (TaskParallelBatchRunOwnerV1, error) {
	if workspace == "" || runID == "" {
		return TaskParallelBatchRunOwnerV1{}, errors.New("task parallel batch owner requires workspace and RunID")
	}
	cold, tx, err := store.openTaskParallelReadV2(ctx)
	if err != nil {
		return TaskParallelBatchRunOwnerV1{}, err
	}
	defer cold.Close()
	defer tx.Rollback()
	v2, err := taskParallelOwnerIDsV2(ctx, tx, workspace, runID, "", false)
	if err != nil {
		return TaskParallelBatchRunOwnerV1{}, err
	}
	if len(v2) == 0 {
		return TaskParallelBatchRunOwnerV1{}, sql.ErrNoRows
	}
	all, err := taskParallelOwnerIDsV2(ctx, tx, workspace, runID, "", true)
	if err != nil {
		return TaskParallelBatchRunOwnerV1{}, err
	}
	if len(v2) != 1 || len(all) != 1 || all[0] != v2[0] {
		return TaskParallelBatchRunOwnerV1{}, fmt.Errorf("%w: nonunique task parallel batch Run owner", ErrPersistedContent)
	}
	loaded, err := projectTaskParallelBatchTxV1(ctx, tx, v2[0], definitionJSON, batchPlanJSON)
	if err != nil {
		return TaskParallelBatchRunOwnerV1{}, err
	}
	s := loaded.Snapshot
	if s.WorkspaceHash != workspace {
		return TaskParallelBatchRunOwnerV1{}, fmt.Errorf("%w: task parallel batch owner workspace mismatch", ErrPersistedContent)
	}
	for _, n := range s.Nodes {
		if n.Claim != nil && n.Claim.RunID == runID {
			ids, err := taskParallelOwnerIDsV2(ctx, tx, workspace, "", n.Claim.CreationEventID, true)
			if err != nil {
				return TaskParallelBatchRunOwnerV1{}, err
			}
			if len(ids) != 1 || ids[0] != v2[0] {
				return TaskParallelBatchRunOwnerV1{}, fmt.Errorf("%w: nonunique task parallel batch creation identity", ErrPersistedContent)
			}
			return TaskParallelBatchRunOwnerV1{WorkflowID: s.WorkflowID, WorkspaceHash: s.WorkspaceHash, Head: taskParallelBatchHeadV1(s), Created: s.Created, Node: n}, nil
		}
	}
	return TaskParallelBatchRunOwnerV1{}, fmt.Errorf("%w: task parallel batch claim owner index mismatch", ErrPersistedContent)
}

// AppendTaskParallelBatchV1 在现有 workflow.db 中以 exact seq/hash CAS、完整候选重放及一次身份追加声明。
// 返回成功仅表示独立冷读确认；未知提交保留原尝试身份供显式查询，不重试。
func (store *Store) AppendTaskParallelBatchV1(ctx context.Context, expected TaskParallelHeadV2, draft workflow.EventDraft, eventID string, definitionJSON, batchPlanJSON []byte) (TaskParallelAppendReceiptV2, error) {
	if store == nil || store.path == "" || store.readOnly || !workflow.IsTaskParallelBatchWorkflowIDV1(draft.WorkflowID) ||
		expected.Sequence >= math.MaxInt64 || draft.OccurredAt.IsZero() || len(definitionJSON) == 0 || len(batchPlanJSON) == 0 {
		return TaskParallelAppendReceiptV2{}, errors.New("task parallel batch requires a writable path-bound Store, exact draft and definition")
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
		s, err := workflow.ProjectTaskParallelBatchV1(events, definitionJSON, batchPlanJSON)
		if err != nil {
			return TaskParallelAppendReceiptV2{}, fmt.Errorf("%w: task parallel batch old chain: %v", ErrPersistedContent, err)
		}
		head = taskParallelBatchHeadV1(s)
		if err := verifyTaskParallelBatchDefinitionIndexV1(ctx, tx, s); err != nil {
			return TaskParallelAppendReceiptV2{}, err
		}
	}
	if head != expected {
		return TaskParallelAppendReceiptV2{}, fmt.Errorf("%w: task parallel batch exact head changed", workflow.ErrConflict)
	}
	event, err := workflow.NewTaskParallelBatchEventV1(draft, eventID, head.Sequence+1, head.Hash)
	if err != nil {
		return TaskParallelAppendReceiptV2{}, err
	}
	candidate, err := workflow.ProjectTaskParallelBatchV1(append(events, event), definitionJSON, batchPlanJSON)
	if err != nil {
		return TaskParallelAppendReceiptV2{}, err
	}
	if err := verifyTaskParallelBatchDefinitionIndexV1(ctx, tx, candidate); err != nil {
		return TaskParallelAppendReceiptV2{}, err
	}
	if event.Type == workflow.TaskParallelBatchWaveClaimedV1 {
		var wave workflow.TaskParallelBatchWavePayloadV1
		// 已由完整候选重放精确规范解码，此处只索引冻结的 Run 和创建身份。
		if err := json.Unmarshal(event.Payload, &wave); err != nil {
			return TaskParallelAppendReceiptV2{}, err
		}
		for _, c := range wave.Claims {
			ids, err := taskParallelOwnerIDsV2(ctx, tx, event.WorkspaceHash, c.RunID, c.CreationEventID, true)
			if err != nil {
				return TaskParallelAppendReceiptV2{}, err
			}
			if len(ids) != 0 {
				return TaskParallelAppendReceiptV2{}, fmt.Errorf("%w: task parallel batch Run or creation identity already reserved", workflow.ErrConflict)
			}
		}
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO workflow_events(workflow_id,workspace_hash,seq,event_id,schema_version,occurred_at,event_type,payload_json,prev_hash,event_hash) VALUES (?,?,?,?,?,?,?,?,?,?)`,
		event.WorkflowID, event.WorkspaceHash, event.Seq, event.EventID, event.SchemaVersion, event.OccurredAt.UTC().Format(time.RFC3339Nano),
		event.Type, []byte(event.Payload), event.PrevHash, event.EventHash); err != nil {
		return TaskParallelAppendReceiptV2{}, err
	}
	result := TaskParallelAppendReceiptV2{Attempted: event}
	if err := tx.Commit(); err != nil {
		return result, errors.Join(ErrTaskParallelCommitUnconfirmedV2, err)
	}
	readback, err := store.ReadTaskParallelBatchV1(ctx, event.WorkflowID, definitionJSON, batchPlanJSON)
	if err != nil {
		return result, errors.Join(ErrTaskParallelCommitUnconfirmedV2, err)
	}
	if uint64(len(readback.Events)) < event.Seq || !equalTaskParallelEventV2(readback.Events[event.Seq-1], event) {
		return result, ErrTaskParallelCommitUnconfirmedV2
	}
	result.Confirmed = true
	result.ReadbackHead = taskParallelBatchHeadV1(readback.Snapshot)
	return result, nil
}
