// [INPUT]: 原第二项准备、原双配置、已保存来源、实际新模式 Host gate 与真实 schema4 Created 回执。
// [OUTPUT]: 原工作区锁内只核真实 Created 并通过唯一专属 Task 挂接 CAS。
// [POS]: 不领取、执行、恢复或验收；未知创建/挂接停止，不改变第一项历史。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package app

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/task"
	tasksqlite "github.com/fxbin/cairn/internal/capabilities/task/sqlite"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/cairn/internal/capabilities/workflow/storage/sqlite"
)

// goalParallelBatchSecondPreparedPinsV2 只映射真实无实例定位的精确声明，不签发首启。
func goalParallelBatchSecondPreparedPinsV2(loc GoalParallelBatchSecondPreparedLocationV2) (RuntimeHostParallelBatchSecondV2AdmissionPins, error) {
	var empty RuntimeHostParallelBatchSecondV2AdmissionPins
	if loc.PlanMode != task.GoalParallelBatchSecondBindingModeV2 || loc.Ordinal != 2 || loc.AcceptedPrefix != 1 || loc.Total != 2 ||
		loc.TaskRevision != 2 || loc.Attached || loc.InstanceObserved || loc.ExecutionAvailable || !loc.ReviewOnly {
		return empty, ErrTaskConflict
	}
	s := loc.SecondSource
	pins := RuntimeHostParallelBatchSecondV2AdmissionPins{TaskID: loc.TaskID, PreparedRevision: loc.TaskRevision, WorkflowID: loc.WorkflowID,
		DefinitionRevision: loc.DefinitionRevision, BatchPlanDomainDigest: loc.BatchDigest, BatchPlanSHA256: loc.BatchPlanRef.SHA256,
		TargetPinDigest: loc.TargetPinDigest, SourceReceiptSHA256: s.SourceReceiptRef.SHA256, SourceReviewDomainDigest: s.SourceReviewDomainDigest,
		MaterialSHA256: s.MaterialRef.SHA256, MaterialDomainDigest: s.MaterialDomainDigest, AcceptedProofDigest: s.AcceptedProofDigest}
	if err := CheckRuntimeHostParallelBatchSecondV2Pins(pins); err != nil {
		return empty, err
	}
	return pins, nil
}

// requireGoalParallelBatchSecondCreationAbsentV2 只接受原专属无事件响应，不把数据错误降级成首次创建许可。
func requireGoalParallelBatchSecondCreationAbsentV2(ctx context.Context, stateDir, hash string, id workflow.ID, frozen goalParallelBatchSecondPreparedArtifactsV2) error {
	store, err := openWorkflowStoreReadOnly(stateDir, hash)
	if err != nil {
		return err
	}
	defer store.Close()
	_, err = store.ReadTaskParallelBatchSecondV2(ctx, id, frozen.definitionRaw, frozen.planRaw, frozen.receiptRaw, frozen.materialRaw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return ErrTaskConflict
}

// requireGoalParallelBatchSecondOnlyPairV2 核原私有固定批次仅有第一项及当前第二项实例。
func requireGoalParallelBatchSecondOnlyPairV2(ctx context.Context, stateDir, hash string, a, b workflow.ID) error {
	if a == b {
		return ErrTaskConflict
	}
	store, err := openWorkflowStoreReadOnly(stateDir, hash)
	if err != nil {
		return err
	}
	defer store.Close()
	ids, err := store.ListInstances(ctx, hash)
	if err != nil {
		return err
	}
	if len(ids) != 2 || !slices.Contains(ids, a) || !slices.Contains(ids, b) {
		return ErrTaskConflict
	}
	return ctx.Err()
}

// checkGoalParallelBatchSecondCreatedHeadV2 比较独立冷读与本次真实唯一追加回执及原 Host。
// typed ledger reader 已验证完整原四制品和领域重放，此处拒绝任何超过首条 Created 的事实。
func checkGoalParallelBatchSecondCreatedHeadV2(current task.Task, frozen goalParallelBatchSecondPreparedArtifactsV2, loc GoalParallelBatchSecondPreparedLocationV2,
	launch workflow.HostLaunchRecordV1, receipt workflowsqlite.TaskParallelAppendReceiptV2, read workflowsqlite.TaskParallelBatchSecondReadV2) error {
	s := read.Snapshot
	if s == nil || len(read.Events) != 1 || !receipt.Confirmed || receipt.ReadbackHead.Sequence != 1 ||
		s.HeadSeq != 1 || s.WorkflowID != loc.WorkflowID || s.WorkspaceHash != current.WorkspaceHash || len(s.Nodes) != 6 ||
		len(frozen.definition.Nodes) != 6 || len(frozen.plan.Items) != 2 || s.Finished || s.HumanReview || s.RootObservation != "" ||
		!slices.Equal(s.ReadyNodes, []string{"research-a", "research-b"}) {
		return ErrStateCorrupt
	}
	first, attempted := read.Events[0], receipt.Attempted
	if first.SchemaVersion != workflow.TaskParallelBatchSecondEventSchemaV2 || first.Type != workflow.TaskParallelBatchSecondCreatedV2 ||
		first.Seq != 1 || first.WorkflowID != loc.WorkflowID || first.WorkspaceHash != current.WorkspaceHash ||
		!validIssueDigest("sha256:"+first.EventHash) || first.EventHash != s.HeadHash || receipt.ReadbackHead.Hash != first.EventHash ||
		attempted.EventHash != first.EventHash || attempted.Seq != first.Seq || attempted.SchemaVersion != first.SchemaVersion ||
		attempted.Type != first.Type || attempted.EventID != first.EventID || attempted.WorkflowID != first.WorkflowID ||
		attempted.WorkspaceHash != first.WorkspaceHash || attempted.PrevHash != first.PrevHash || !attempted.OccurredAt.Equal(first.OccurredAt) || !bytes.Equal(attempted.Payload, first.Payload) {
		return ErrStateCorrupt
	}
	b := current.WorkflowBinding
	if b == nil || validateTaskWorkflowBinding(current) != nil || b.Attached || current.Revision != 2 || current.State != task.Active || current.Completion != nil {
		return ErrTaskConflict
	}
	identity, err := goalParallelBatchSecondIdentityPinsV2(current, *b)
	if err != nil {
		return err
	}
	x := s.Created
	if x.HostLaunch != launch || launch.PreparedRevision != 2 || !validIssueDigest(launch.LaunchSHA256) ||
		x.PlanMode != workflow.TaskParallelBatchSecondModeV2 || x.TaskID != string(current.ID) || x.AuthorizedRevision != 1 || x.PreparedRevision != 2 ||
		x.GoalID != string(frozen.plan.GoalTaskID) || x.GoalRevision != frozen.plan.GoalRevision || x.GoalSequenceDigest != loc.BatchDigest ||
		x.ReviewedPlanDigest != b.ReviewedPlanDigest || x.Definition != taskWorkflowDefinitionRef(*b) || x.AcceptanceDigest != current.Definition.AcceptanceDigest ||
		x.BaseConfigFingerprint != loc.ConfigFingerprint || x.AuthorizationSource != workflow.TaskWorkflowAuthorization ||
		x.Batch.Version != 2 || x.Batch.BatchPlanRef != loc.BatchPlanRef || x.Batch.BatchPlanDomainDigest != loc.BatchDigest || x.Batch.Ordinal != 2 ||
		x.Batch.Target != workflow.TaskParallelBatchTargetPinV1(frozen.plan.Items[1].Target) || x.Batch.TargetPinDigest != loc.TargetPinDigest ||
		x.Batch.RowCap != 9 || x.Batch.TotalCap != 18 || x.Batch.Source != identity.Source || !validIssueDigest(x.ExecutionDigest) ||
		x.Batch.RootPrompts.ResearchA != identity.Source.RecipientPromptSHA256 ||
		x.Batch.RootPrompts.ResearchA != taskParallelEvidenceDigestV2([]byte(frozen.definition.Nodes[0].Prompt)) ||
		x.Batch.RootPrompts.ResearchB != taskParallelEvidenceDigestV2([]byte(frozen.definition.Nodes[1].Prompt)) ||
		s.SourceWorkspaceObservation != frozen.accepted.choice.Anchor.WorkspaceObservation {
		return ErrStateCorrupt
	}
	for i, n := range s.Nodes {
		want := workflow.TaskParallelNodeV2{ID: frozen.definition.Nodes[i].ID, Kind: frozen.definition.Nodes[i].Kind, State: workflow.TaskParallelPendingV2}
		if !reflect.DeepEqual(n, want) {
			return ErrStateCorrupt
		}
	}
	return nil
}

// checkGoalParallelBatchSecondAttachedV2 仅为后续专属阶段核当前活动挂接、原批与实际历史来源。
// A 目标仍须完整；B 写入后不以旧 A 整工作区观察冒充当前状态，首波另核原观察及 B 缺失。
// 不领取、不调度、不证明实际 Run 或验收。
func (service Service) checkGoalParallelBatchSecondAttachedV2(ctx context.Context, input GoalParallelBatchScopeV1, current task.Task, handoff []byte, batchDigest string) (TaskScope, string, GoalParallelBatchPlanV1, error) {
	var empty GoalParallelBatchPlanV1
	h, err := readGoalParallelBatchAnchorHandoffV1(handoff)
	if err != nil || h.Review.Digest != batchDigest {
		return TaskScope{}, "", empty, ErrTaskConflict
	}
	p := h.Review.Plan
	scopes, hash, err := goalParallelBatchExecutionScopesV1(input, p)
	if err != nil {
		return TaskScope{}, "", empty, err
	}
	b := current.WorkflowBinding
	if current.ID != p.Items[1].TaskID || current.WorkspaceHash != hash || current.Revision != 3 || current.State != task.Active || current.Completion != nil ||
		b == nil || b.PlanMode != task.GoalParallelBatchSecondBindingModeV2 || !b.Attached || b.GoalSequenceDigest != batchDigest || b.PreparedGoalSequenceDigest != batchDigest {
		return TaskScope{}, "", empty, ErrTaskConflict
	}
	frozen, err := readGoalParallelBatchSecondFrozenArtifactsV2(ctx, scopes[1].StateDir, hash, current)
	if err != nil {
		return TaskScope{}, "", empty, err
	}
	if !reflect.DeepEqual(frozen.plan, p) || frozen.receipt.BatchPlanDomainDigest != batchDigest {
		return TaskScope{}, "", empty, ErrTaskConflict
	}
	if _, err := readTaskParallelBatchSecondCreationV2(ctx, scopes[1].StateDir, hash, current, frozen); err != nil {
		return TaskScope{}, "", empty, err
	}
	if err := requireTaskParallelBatchMarkerV1(scopes[0], workflow.TaskParallelBatchTargetPinV1(p.Items[0].Target)); err != nil {
		return TaskScope{}, "", empty, err
	}
	return scopes[1], hash, p, nil
}

// attachPreparedGoalParallelBatchSecondV2 是第二项专属 Host 内部挂接入口。
// 原锁内实际 Created 后只提交唯一 Task CAS。任何未知结果停止，不能从存在的实例自动补挂接。
func (service Service) attachPreparedGoalParallelBatchSecondV2(ctx context.Context, input GoalParallelBatchScopeV1, id TaskID, options PreparedTaskFirstStartOptions,
	rawHandoff []byte, pins RuntimeHostParallelBatchSecondV2AdmissionPins, gate *RuntimeHostParallelBatchSecondV2ClaimGate) (TaskView, error) {
	if gate == nil || id == "" || id != pins.TaskID || options.Revision != pins.PreparedRevision || options.WorkflowID != pins.WorkflowID ||
		options.DefinitionRevision != pins.DefinitionRevision || options.recurringClaim != nil || options.goal != nil || options.manualHost ||
		options.hostLaunchDigest != "" || options.fanoutRoots != nil || CheckRuntimeHostParallelBatchSecondV2Pins(pins) != nil ||
		gate.selection.admissionPins() != pins {
		return TaskView{}, ErrTaskConflict
	}
	h, err := readGoalParallelBatchAnchorHandoffV1(rawHandoff)
	if err != nil || h.Review.Digest != pins.BatchPlanDomainDigest || h.Review.Plan.Items[1].TaskID != id {
		return TaskView{}, ErrTaskConflict
	}
	p := h.Review.Plan
	scopes, hash, err := goalParallelBatchExecutionScopesV1(input, p)
	if err != nil {
		return TaskView{}, err
	}
	scope := scopes[1]
	lease, err := acquireWorkspaceLock(scope.StateDir, hash)
	if err != nil {
		return TaskView{}, err
	}
	defer lease.Release()
	loc, err := service.LocatePreparedGoalParallelBatchSecondV2(ctx, input, rawHandoff)
	if err != nil {
		return TaskView{}, err
	}
	expected, err := goalParallelBatchSecondPreparedPinsV2(loc)
	if err != nil || expected != pins {
		return TaskView{}, ErrTaskConflict
	}
	store, err := tasksqlite.Open(ctx, scope.databasePath(hash), false)
	if err != nil {
		return TaskView{}, err
	}
	defer store.Close()
	current, assignments, err := store.Read(ctx, id)
	if err != nil {
		return TaskView{}, err
	}
	b := current.WorkflowBinding
	if len(assignments) != 0 || current.Revision != 2 || current.State != task.Active || current.Completion != nil ||
		b == nil || b.Attached || b.PlanMode != loc.PlanMode || b.GoalParallelBatch == nil || b.GoalParallelBatch.SecondSource == nil ||
		*b.GoalParallelBatch.SecondSource != loc.SecondSource || b.GoalParallelBatch.BatchPlanRef != loc.BatchPlanRef ||
		b.GoalParallelBatch.TargetPinDigest != loc.TargetPinDigest || b.ConfigFingerprint != loc.ConfigFingerprint ||
		b.WorkflowID != string(loc.WorkflowID) || b.DefinitionRevision != loc.DefinitionRevision || b.PreparedGoalSequenceDigest != loc.BatchDigest {
		return TaskView{}, ErrTaskConflict
	}
	frozen, err := readGoalParallelBatchSecondPreparedArtifactsV2(ctx, scope.StateDir, hash, current)
	if err != nil {
		return TaskView{}, err
	}
	if !reflect.DeepEqual(frozen.plan, p) || frozen.receipt.BatchPlanDomainDigest != loc.BatchDigest {
		return TaskView{}, ErrTaskConflict
	}
	if err := service.checkGoalParallelBatchSecondInitialObservationV2(ctx, scopes, frozen); err != nil {
		return TaskView{}, err
	}
	if err := gate.checkBatchSecondBinding(ctx, input, current, p, false); err != nil {
		return TaskView{}, err
	}
	if err := gate.checkBatchSecondFirstTarget(ctx, input, p); err != nil {
		return TaskView{}, err
	}
	if err := requireGoalParallelBatchSecondCreationAbsentV2(ctx, scope.StateDir, hash, loc.WorkflowID, frozen); err != nil {
		return TaskView{}, err
	}
	launch := gate.LaunchRecord()
	if launch.PreparedRevision != loc.TaskRevision || !validIssueDigest(launch.LaunchSHA256) {
		return TaskView{}, ErrTaskConflict
	}
	receipt, err := createTaskParallelBatchSecondInstanceV2(ctx, input, current, rawHandoff, loc.BatchDigest, gate)
	if err != nil || !receipt.Confirmed {
		return TaskView{}, fmt.Errorf("second-task creation unconfirmed; inspect original workflow %s attempted sequence %d head %s, do not retry: %w", loc.WorkflowID, receipt.Attempted.Seq, receipt.Attempted.EventHash, errors.Join(ErrStateCorrupt, err))
	}
	// 实际 Created 后不可再次使用须无实例的定位器。重读原 Task 与历史制品后核唯一原回执。
	fresh, assignments, err := store.Read(ctx, id)
	if err != nil || len(assignments) != 0 || !reflect.DeepEqual(fresh, current) {
		return TaskView{}, fmt.Errorf("second-task created; original Task not confirmed, do not retry attachment: %w", errors.Join(ErrTaskConflict, err))
	}
	frozen, err = readGoalParallelBatchSecondFrozenArtifactsV2(ctx, scope.StateDir, hash, fresh)
	if err != nil || !reflect.DeepEqual(frozen.plan, p) || frozen.receipt.BatchPlanDomainDigest != loc.BatchDigest {
		return TaskView{}, fmt.Errorf("second-task created; source readback not confirmed, do not retry attachment: %w", errors.Join(ErrStateCorrupt, err))
	}
	read, err := readTaskParallelBatchSecondCreationV2(ctx, scope.StateDir, hash, fresh, frozen)
	if err != nil {
		return TaskView{}, fmt.Errorf("second-task created; ledger readback unconfirmed, do not retry attachment: %w", err)
	}
	if err := checkGoalParallelBatchSecondCreatedHeadV2(fresh, frozen, loc, launch, receipt, read); err != nil {
		return TaskView{}, err
	}
	if err := requireGoalParallelBatchSecondOnlyPairV2(ctx, scope.StateDir, hash, workflow.ID(loc.SecondSource.SourceWorkflowID), loc.WorkflowID); err != nil {
		return TaskView{}, err
	}
	if err := service.checkGoalParallelBatchSecondInitialObservationV2(ctx, scopes, frozen); err != nil {
		return TaskView{}, err
	}
	if err := gate.checkBatchSecondBinding(ctx, input, fresh, p, false); err != nil {
		return TaskView{}, err
	}
	if err := gate.checkBatchSecondFirstTarget(ctx, input, p); err != nil {
		return TaskView{}, err
	}
	if err := fresh.AttachGoalParallelBatchSecondWorkflowV2(string(loc.WorkflowID), loc.BatchDigest, loc.SecondSource); err != nil {
		return TaskView{}, err
	}
	fresh.UpdatedAt = time.Now().UTC()
	if err := store.CommitGoalParallelBatchSecondAttachmentV2(ctx, fresh); err != nil {
		return TaskView{}, fmt.Errorf("second-task attachment CAS not confirmed; inspect original Task, do not retry: %w", err)
	}
	fresh.Revision++
	actual, err := readTaskView(ctx, store, scope.StateDir, hash, id)
	if err != nil {
		return TaskView{}, fmt.Errorf("second-task attachment cold readback not confirmed; do not retry: %w", err)
	}
	w := actual.Workflow
	if !reflect.DeepEqual(actual.Task, fresh) || len(actual.Assignments) != 0 || w == nil || w.PlanMode != workflow.TaskParallelBatchSecondModeV2 ||
		w.ParallelV2 != nil || w.ParallelBatchV1 != nil || w.ParallelBatchSecondV2 == nil || w.WorkflowID != string(loc.WorkflowID) ||
		w.TaskID != string(id) || w.TaskState != string(task.Active) || w.WorkspaceHash != hash || w.ConfigFingerprint != loc.ConfigFingerprint ||
		w.PlanSHA256 != fresh.WorkflowBinding.ReviewedPlanDigest || w.Authorization != workflow.TaskWorkflowAuthorization ||
		w.Definition == nil || *w.Definition != taskWorkflowDefinitionRef(*fresh.WorkflowBinding) || w.HostLaunch == nil || *w.HostLaunch != launch ||
		w.Sequence != 1 || w.Phase != "batch_second_attached" || w.ResumeIndex != -1 || w.Finished || w.Paused ||
		w.Verification != nil || w.PendingApproval != nil || w.PendingReconcile != nil || len(w.RequiresReconcile) != 0 ||
		w.ParallelBatchSecondV2.HeadHash != read.Snapshot.HeadHash || w.ParallelBatchSecondV2.ExecutionDigest != read.Snapshot.Created.ExecutionDigest ||
		!reflect.DeepEqual(w.ParallelBatchSecondV2.Batch, read.Snapshot.Created.Batch) || !slices.Equal(w.ParallelBatchSecondV2.ReadyNodes, read.Snapshot.ReadyNodes) ||
		len(w.ParallelBatchSecondV2.ActiveNodes) != 0 || len(w.ParallelBatchSecondV2.Nodes) != 6 {
		return TaskView{}, fmt.Errorf("second-task attachment cold projection not exact; do not retry: %w", ErrStateCorrupt)
	}
	for i, n := range w.ParallelBatchSecondV2.Nodes {
		if n.StepID != read.Snapshot.Nodes[i].ID || n.State != workflow.TaskParallelPendingV2 || n.RunID != "" || n.ClaimEventHash != "" ||
			n.CreationEventID != "" || n.CreationAnchor != nil || n.RunHead != nil || n.Output != nil || n.ModelRequests != 0 {
			return TaskView{}, ErrStateCorrupt
		}
	}
	if err := service.checkGoalParallelBatchSecondInitialObservationV2(ctx, scopes, frozen); err != nil {
		return TaskView{}, err
	}
	if err := gate.checkBatchSecondBinding(ctx, input, actual.Task, p, true); err != nil {
		return TaskView{}, err
	}
	if err := gate.checkBatchSecondFirstTarget(ctx, input, p); err != nil {
		return TaskView{}, err
	}
	return actual, nil
}
