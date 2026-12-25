// [INPUT]: 原第二项已核验的实际报告、原人门审阅选择与明确人工决定。
// [OUTPUT]: 专属 schema4 Gate 和 Finish 两次独立、精确且可冷核的追加。
// [POS]: 不启动、恢复或完成 Task，不终结父 Goal；不确定回执即停，不补领或重试。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/task"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/cairn/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/cairn/internal/domain"
)

// TaskParallelBatchSecondGateDecisionV2 明确提交原完整只读选择及新的第二项人工决定。
// 原第一项审批、前序来源和审阅摘要本身不授予权限。
type TaskParallelBatchSecondGateDecisionV2 struct {
	Review   GoalParallelBatchSecondGateReviewV2 `json:"review"`
	Decision string                              `json:"decision"`
	Reason   string                              `json:"reason"`
}

// goalParallelBatchSecondGateSelectionV2 在任何锁或追加前拒绝错世代、非原人门选择和缺省决定。
// 完整选择仍由原锁内实际 Task、来源和报告重建，不能信任此形状检查。
func goalParallelBatchSecondGateSelectionV2(id TaskID, revision uint64, decision TaskParallelBatchSecondGateDecisionV2) error {
	a := decision.Review.Anchor
	suffix, ok := strings.CutPrefix(string(a.WorkflowID), workflow.TaskParallelBatchSecondWorkflowIDPrefixV2)
	if !decision.Review.ReviewOnly || id == "" || id != a.TaskID || revision != 3 || a.TaskRevision != revision ||
		a.Ordinal != 2 || a.PlanMode != workflow.TaskParallelBatchSecondModeV2 || a.Sequence != 15 ||
		!ok || !validIssueDigest("sha256:"+suffix) || !validIssueDigest("sha256:"+a.HeadHash) ||
		!validIssueDigest(a.BatchPlanDomainDigest) || !validIssueDigest(a.ExecutionDigest) ||
		(decision.Decision != workflow.GateApproved && decision.Decision != workflow.GateRejected) || strings.TrimSpace(decision.Reason) == "" {
		return ErrTaskConflict
	}
	return nil
}

// goalParallelBatchSecondGatePayloadV2 仅从真实已审阅的原十五个事件和确切选择计算本世代决定摘要。
// 纯构造不确认实际来源或报告；调用者必须先在原锁中核真实证据并逐字段比较完整审阅选择。
func goalParallelBatchSecondGatePayloadV2(read workflowsqlite.TaskParallelBatchSecondReadV2, actual GoalParallelBatchSecondGateReviewV2, decision TaskParallelBatchSecondGateDecisionV2) (workflow.TaskParallelBatchSecondGatePayloadV2, error) {
	var empty workflow.TaskParallelBatchSecondGatePayloadV2
	a := actual.Anchor
	if err := goalParallelBatchSecondGateSelectionV2(a.TaskID, a.TaskRevision, decision); err != nil || !reflect.DeepEqual(actual, decision.Review) {
		return empty, errors.Join(ErrTaskConflict, err)
	}
	s := read.Snapshot
	if s == nil || !s.HumanReview || s.Finished || s.HeadSeq != 15 || len(read.Events) != 15 || len(s.Nodes) != 6 || len(s.ReadyNodes) != 0 ||
		read.Events[0].Type != workflow.TaskParallelBatchSecondCreatedV2 || read.Events[0].EventHash != a.CreatedEventHash ||
		read.Events[14].Type != workflow.TaskParallelBatchSecondAttemptObservedV2 || read.Events[14].EventHash != a.HeadHash ||
		s.WorkflowID != a.WorkflowID || s.HeadHash != a.HeadHash || s.Created.PlanMode != a.PlanMode ||
		s.Created.TaskID != string(a.TaskID) || s.Created.PreparedRevision+1 != a.TaskRevision ||
		s.Created.GoalID != string(a.GoalTaskID) || s.Created.GoalRevision != a.GoalRevision ||
		s.Created.GoalSequenceDigest != a.BatchPlanDomainDigest || s.Created.Batch.BatchPlanRef != a.BatchPlanRef ||
		s.Created.Batch.BatchPlanDomainDigest != a.BatchPlanDomainDigest || s.Created.Batch.TargetPinDigest != a.TargetPinDigest ||
		s.Created.Batch.Version != 2 || s.Created.Batch.Ordinal != a.Ordinal || s.Created.Batch.RowCap != 9 || s.Created.Batch.TotalCap != 18 ||
		s.Created.Definition != a.Definition || s.Created.ReviewedPlanDigest != a.ReviewedPlanDigest ||
		s.Created.BaseConfigFingerprint != a.ConfigFingerprint || s.Created.HostLaunch != a.HostLaunch ||
		s.Created.ExecutionDigest != a.ExecutionDigest || s.Nodes[2].WorkspaceObservation != a.WorkspaceObservation {
		return empty, ErrTaskConflict
	}
	b := a.SecondSource
	source := workflow.TaskParallelBatchSecondSourceBindingV1{Version: b.Version, GoalTaskID: string(b.GoalTaskID), GoalRevision: b.GoalRevision,
		SourceTaskID: string(b.SourceTaskID), SourceTaskRevision: b.SourceTaskRevision, SourceWorkflowID: workflow.ID(b.SourceWorkflowID),
		SourceReceiptRef: b.SourceReceiptRef, SourceReviewDomainDigest: b.SourceReviewDomainDigest, AcceptedProofDigest: b.AcceptedProofDigest,
		MaterialRef: b.MaterialRef, MaterialDomainDigest: b.MaterialDomainDigest, Recipient: b.Recipient, RecipientPromptSHA256: b.RecipientPromptSHA256}
	if source != s.Created.Batch.Source {
		return empty, ErrTaskConflict
	}
	for _, n := range s.Nodes[:5] {
		if n.State != workflow.TaskParallelSucceededV2 || n.Claim == nil || n.CreationAnchor == nil || n.RunHead == nil || n.Output == nil {
			return empty, ErrTaskUnverified
		}
	}
	review, accept := s.Nodes[4], s.Nodes[5]
	if review.ID != "review" || review.Claim.RunID != a.ReviewRunID || *review.CreationAnchor != a.ReviewCreationAnchor ||
		*review.RunHead != a.ReviewTerminalAnchor || *review.Output != a.ReviewOutputRef ||
		review.VerificationDigest != a.VerificationDigest || review.ResearchProvenanceDigest != a.ResearchProvenanceDigest ||
		review.WorkspaceObservation != a.WorkspaceObservation ||
		accept.ID != "accept" || accept.State != workflow.TaskParallelPendingV2 || accept.GateDecision != "" || accept.GateEvidenceDigest != "" {
		return empty, ErrTaskUnverified
	}
	deps, err := s.Dependencies("accept")
	if err != nil {
		return empty, err
	}
	p := workflow.TaskParallelBatchSecondGatePayloadV2{ExecutionDigest: s.Created.ExecutionDigest, TaskParallelGatePayloadV2: workflow.TaskParallelGatePayloadV2{
		StepID: "accept", Attempt: 1, Decision: decision.Decision, Reason: decision.Reason, Dependencies: deps,
		WorkspaceObservation: a.WorkspaceObservation, VerificationDigest: a.VerificationDigest, ResearchProvenanceDigest: a.ResearchProvenanceDigest,
	}}
	p.ReviewDigest, err = s.GateDigestV2(p)
	if err != nil {
		return empty, err
	}
	return p, nil
}

// sameGoalParallelBatchSecondGatePrefixV2 只确认原事件没有被替换，且冷读包含唯一确切追加。
// 调用者另核新事件的专属语义及持续真实来源；无确认或链头多一步都不能继续。
func sameGoalParallelBatchSecondGatePrefixV2(before, after workflowsqlite.TaskParallelBatchSecondReadV2, receipt workflowsqlite.TaskParallelAppendReceiptV2) bool {
	old, next := before.Snapshot, after.Snapshot
	if old == nil || next == nil || !receipt.Confirmed || old.HeadSeq != uint64(len(before.Events)) ||
		next.HeadSeq != uint64(len(after.Events)) || next.HeadSeq != old.HeadSeq+1 || next.HeadSeq != receipt.Attempted.Seq ||
		receipt.ReadbackHead.Sequence != next.HeadSeq || receipt.ReadbackHead.Hash != next.HeadHash ||
		next.HeadHash != receipt.Attempted.EventHash || receipt.Attempted.PrevHash != old.HeadHash ||
		next.WorkflowID != old.WorkflowID || next.WorkspaceHash != old.WorkspaceHash ||
		!reflect.DeepEqual(next.Created, old.Created) || next.RootObservation != old.RootObservation ||
		next.SourceWorkspaceObservation != old.SourceWorkspaceObservation ||
		!sameTaskParallelBatchSecondCreatedEventV2(after.Events[len(after.Events)-1], receipt.Attempted) ||
		len(old.Nodes) != 6 || len(next.Nodes) != 6 || !reflect.DeepEqual(old.Nodes[:5], next.Nodes[:5]) {
		return false
	}
	for i, event := range before.Events {
		if !sameTaskParallelBatchSecondCreatedEventV2(event, after.Events[i]) {
			return false
		}
	}
	return true
}

// goalParallelBatchSecondFinishPayloadV2 仅根据已确认且实际冷读的人门决定选择独立收束状态。
// 明确拒绝不能转成成功；未经确认、原摘要漂移或已收束的决定不能补写。
func goalParallelBatchSecondFinishPayloadV2(before, after workflowsqlite.TaskParallelBatchSecondReadV2, receipt workflowsqlite.TaskParallelAppendReceiptV2, gate workflow.TaskParallelBatchSecondGatePayloadV2) (workflow.TaskParallelBatchSecondFinishedPayloadV2, error) {
	var empty workflow.TaskParallelBatchSecondFinishedPayloadV2
	if !sameGoalParallelBatchSecondGatePrefixV2(before, after, receipt) ||
		before.Snapshot.HeadSeq != 15 || after.Snapshot.HeadSeq != 16 || receipt.Attempted.Type != workflow.TaskParallelBatchSecondGateDecidedV2 ||
		after.Snapshot.Finished || after.Snapshot.HumanReview || len(after.Snapshot.ReadyNodes) != 0 {
		return empty, workflowsqlite.ErrTaskParallelCommitUnconfirmedV2
	}
	var actual workflow.TaskParallelBatchSecondGatePayloadV2
	if json.Unmarshal(after.Events[15].Payload, &actual) != nil || !reflect.DeepEqual(actual, gate) ||
		actual.ExecutionDigest != after.Snapshot.Created.ExecutionDigest || actual.StepID != "accept" || actual.Attempt != 1 {
		return empty, ErrStateCorrupt
	}
	digest, err := before.Snapshot.GateDigestV2(actual)
	if err != nil || digest != actual.ReviewDigest {
		return empty, errors.Join(ErrStateCorrupt, err)
	}
	accept := after.Snapshot.Nodes[5]
	if accept.ID != "accept" || accept.Claim != nil || accept.GateDecision != actual.Decision || accept.Reason != actual.Reason ||
		accept.GateEvidenceDigest != actual.VerificationDigest {
		return empty, ErrStateCorrupt
	}
	state := workflow.RunStateCompleted
	if actual.Decision == workflow.GateRejected && accept.State == workflow.TaskParallelFailedV2 {
		state = workflow.RunStateFailed
	} else if actual.Decision != workflow.GateApproved || accept.State != workflow.TaskParallelSucceededV2 {
		return empty, ErrStateCorrupt
	}
	return workflow.TaskParallelBatchSecondFinishedPayloadV2{ExecutionDigest: actual.ExecutionDigest,
		TaskParallelFinishedPayloadV2: workflow.TaskParallelFinishedPayloadV2{State: state, Reason: "明确原批第二项人工审阅决定已持久化"}}, nil
}

// confirmGoalParallelBatchSecondFinishV2 验证唯一 Finish17 原回执和明确 Gate 的既有结算状态。
// 此核验不改变 Task，也不代替报告的实际冷读。
func confirmGoalParallelBatchSecondFinishV2(before, after workflowsqlite.TaskParallelBatchSecondReadV2, receipt workflowsqlite.TaskParallelAppendReceiptV2, finish workflow.TaskParallelBatchSecondFinishedPayloadV2) error {
	if !sameGoalParallelBatchSecondGatePrefixV2(before, after, receipt) || before.Snapshot.HeadSeq != 16 ||
		after.Snapshot.HeadSeq != 17 || receipt.Attempted.Type != workflow.TaskParallelBatchSecondFinishedV2 ||
		!after.Snapshot.Finished || after.Snapshot.HumanReview || len(after.Snapshot.ReadyNodes) != 0 ||
		after.Snapshot.FinishState != finish.State || after.Snapshot.FinishReason != finish.Reason ||
		!reflect.DeepEqual(before.Snapshot.Nodes[5], after.Snapshot.Nodes[5]) {
		return workflowsqlite.ErrTaskParallelCommitUnconfirmedV2
	}
	var actual workflow.TaskParallelBatchSecondFinishedPayloadV2
	if json.Unmarshal(after.Events[16].Payload, &actual) != nil || actual != finish || actual.ExecutionDigest != after.Snapshot.Created.ExecutionDigest {
		return ErrStateCorrupt
	}
	return nil
}

// appendGoalParallelBatchSecondGateEventV2 仅追加已核人门/收束的一个 schema4 事件。
// 保留本次原生成事件及实际回执；不确认即报原尝试，不重新生成身份或重试。
func appendGoalParallelBatchSecondGateEventV2(ctx context.Context, store *workflowsqlite.Store, read workflowsqlite.TaskParallelBatchSecondReadV2, a taskParallelBatchSecondArtifactsV2, kind workflow.EventType, payload any) (workflowsqlite.TaskParallelAppendReceiptV2, error) {
	var empty workflowsqlite.TaskParallelAppendReceiptV2
	s := read.Snapshot
	if s == nil || (kind != workflow.TaskParallelBatchSecondGateDecidedV2 || s.HeadSeq != 15) &&
		(kind != workflow.TaskParallelBatchSecondFinishedV2 || s.HeadSeq != 16) {
		return empty, ErrTaskConflict
	}
	raw, err := workflow.EncodeTaskParallelPayloadV2(payload)
	if err != nil {
		return empty, err
	}
	draft := workflow.EventDraft{WorkflowID: s.WorkflowID, WorkspaceHash: s.WorkspaceHash, Type: kind, OccurredAt: time.Now().UTC(), Payload: raw}
	eventID := domain.NewID("wfe")
	expected, err := workflow.NewTaskParallelBatchSecondEventV2(draft, eventID, s.HeadSeq+1, s.HeadHash)
	if err != nil {
		return empty, err
	}
	head := workflowsqlite.TaskParallelHeadV2{Sequence: s.HeadSeq, Hash: s.HeadHash}
	receipt, err := store.AppendTaskParallelBatchSecondV2(ctx, head, draft, eventID, a.DefinitionJSON, a.BatchPlanJSON, a.SourceReceiptJSON, a.MaterialJSON)
	if err != nil || !receipt.Confirmed || receipt.ReadbackHead.Sequence != expected.Seq || receipt.ReadbackHead.Hash != expected.EventHash ||
		!sameTaskParallelBatchSecondCreatedEventV2(receipt.Attempted, expected) {
		return receipt, fmt.Errorf("second-task %s append not confirmed; inspect original attempt %s/%s, do not retry: %w", kind, expected.EventID, expected.EventHash, errors.Join(workflowsqlite.ErrTaskParallelCommitUnconfirmedV2, err))
	}
	return receipt, nil
}

// goalParallelBatchSecondGateArtifactsEqualV2 确认每轮冷读仍为原四制品，不替换来源或材料。
func goalParallelBatchSecondGateArtifactsEqualV2(a, b taskParallelBatchSecondArtifactsV2) bool {
	return bytes.Equal(a.DefinitionJSON, b.DefinitionJSON) && bytes.Equal(a.BatchPlanJSON, b.BatchPlanJSON) &&
		bytes.Equal(a.SourceReceiptJSON, b.SourceReceiptJSON) && bytes.Equal(a.MaterialJSON, b.MaterialJSON)
}

// DecideTaskParallelBatchSecondGateV2 仅接受第二项实际 head15 的另一次明确人工决定。
// 先原实例锁再工作区锁，逐字段复核公开审阅选择及真实来源、报告与两个标记；Gate16 与 Finish17 各提交一次。
// 任一不确定状态停止，绝不自动完成 Task、发起下一项、恢复或调用模型。
func (service Service) DecideTaskParallelBatchSecondGateV2(ctx context.Context, input GoalParallelBatchScopeV1, id TaskID, revision uint64, handoff []byte, decision TaskParallelBatchSecondGateDecisionV2) (TaskView, error) {
	if err := goalParallelBatchSecondGateSelectionV2(id, revision, decision); err != nil {
		return TaskView{}, err
	}
	anchor := decision.Review.Anchor
	h, err := readGoalParallelBatchAnchorHandoffV1(handoff)
	if err != nil || h.Review.Digest != anchor.BatchPlanDomainDigest || h.Review.Plan.Items[1].TaskID != id {
		return TaskView{}, ErrTaskConflict
	}
	p := h.Review.Plan
	scopes, hash, err := goalParallelBatchExecutionScopesV1(input, p)
	if err != nil {
		return TaskView{}, err
	}
	scope := scopes[1]
	instance, err := lockWorkflowInstance(scope.StateDir, hash, anchor.WorkflowID)
	if err != nil {
		return TaskView{}, err
	}
	defer instance.Release()
	lease, err := acquireWorkspaceLock(scope.StateDir, hash)
	if err != nil {
		return TaskView{}, err
	}
	defer lease.Release()
	current, err := service.GetTask(ctx, scope, id)
	if err != nil {
		return TaskView{}, err
	}
	if current.Revision != revision || current.State != task.Active || current.Completion != nil ||
		current.WorkflowBinding == nil || current.WorkflowBinding.WorkflowID != string(anchor.WorkflowID) {
		return TaskView{}, ErrTaskConflict
	}
	actual, err := service.deriveGoalParallelBatchSecondGateReviewV2(ctx, input, current.Task, handoff, anchor.BatchPlanDomainDigest)
	if err != nil || !reflect.DeepEqual(actual, decision.Review) {
		return TaskView{}, errors.Join(ErrTaskConflict, err)
	}
	_, artifacts, read, err := taskParallelBatchSecondOwnedReadV2(ctx, scope.StateDir, hash, current.Task)
	if err != nil {
		return TaskView{}, err
	}
	report, err := taskParallelBatchSecondVerifiedReportV2(ctx, scope.StateDir, read, artifacts)
	if err != nil {
		return TaskView{}, err
	}
	coldAnchor, err := goalParallelBatchSecondExecutionAnchorV2(current, read, artifacts, report)
	if err != nil || !reflect.DeepEqual(coldAnchor, anchor) {
		return TaskView{}, errors.Join(ErrTaskConflict, err)
	}
	gate, err := goalParallelBatchSecondGatePayloadV2(read, actual, decision)
	if err != nil {
		return TaskView{}, err
	}
	if err := checkGoalParallelBatchSecondCurrentAcceptanceV2(input, p, report); err != nil {
		return TaskView{}, err
	}
	if err := requireTaskParallelBatchNoActiveV1(ctx, scope, hash, false); err != nil {
		return TaskView{}, err
	}
	store, err := openWorkflowStoreExisting(scope.StateDir, hash)
	if err != nil {
		return TaskView{}, err
	}
	defer store.Close()
	gateReceipt, err := appendGoalParallelBatchSecondGateEventV2(ctx, store, read, artifacts, workflow.TaskParallelBatchSecondGateDecidedV2, gate)
	if err != nil {
		return TaskView{}, err
	}
	// 不重新使用 head15 的审阅入口。核实际 Gate16、原 Task 与历史 A，再决定唯一合法收束。
	afterGateErr := func(err error) error {
		return fmt.Errorf("second-task Gate16 %s committed; finish not confirmed, inspect original history, do not retry: %w", gateReceipt.Attempted.EventHash, err)
	}
	_, gateArtifacts, afterGate, err := taskParallelBatchSecondOwnedReadV2(ctx, scope.StateDir, hash, current.Task)
	if err != nil || !goalParallelBatchSecondGateArtifactsEqualV2(artifacts, gateArtifacts) {
		return TaskView{}, afterGateErr(errors.Join(ErrStateCorrupt, err))
	}
	finish, err := goalParallelBatchSecondFinishPayloadV2(read, afterGate, gateReceipt, gate)
	if err != nil {
		return TaskView{}, afterGateErr(err)
	}
	gateReport, err := taskParallelBatchSecondVerifiedReportV2(ctx, scope.StateDir, afterGate, gateArtifacts)
	if err != nil || !reflect.DeepEqual(gateReport, report) {
		return TaskView{}, afterGateErr(errors.Join(ErrTaskUnverified, err))
	}
	if err := checkGoalParallelBatchSecondCurrentAcceptanceV2(input, p, gateReport); err != nil {
		return TaskView{}, afterGateErr(err)
	}
	if err := requireTaskParallelBatchNoActiveV1(ctx, scope, hash, false); err != nil {
		return TaskView{}, afterGateErr(err)
	}
	finishReceipt, err := appendGoalParallelBatchSecondGateEventV2(ctx, store, afterGate, gateArtifacts, workflow.TaskParallelBatchSecondFinishedV2, finish)
	if err != nil {
		return TaskView{}, afterGateErr(err)
	}
	afterFinishErr := func(err error) error {
		return fmt.Errorf("second-task Gate16 %s and Finish17 %s committed; final readback not confirmed, inspect original history, do not retry: %w", gateReceipt.Attempted.EventHash, finishReceipt.Attempted.EventHash, err)
	}
	_, finalArtifacts, final, err := taskParallelBatchSecondOwnedReadV2(ctx, scope.StateDir, hash, current.Task)
	if err != nil || !goalParallelBatchSecondGateArtifactsEqualV2(artifacts, finalArtifacts) {
		return TaskView{}, afterFinishErr(errors.Join(ErrStateCorrupt, err))
	}
	if err := confirmGoalParallelBatchSecondFinishV2(afterGate, final, finishReceipt, finish); err != nil {
		return TaskView{}, afterFinishErr(err)
	}
	var finalReport *WorkflowVerificationReport
	if finish.State == workflow.RunStateCompleted {
		finalReport, err = taskParallelBatchSecondAcceptedReportV2(ctx, scope.StateDir, final, finalArtifacts)
	} else {
		finalReport, err = taskParallelBatchSecondVerifiedReportV2(ctx, scope.StateDir, final, finalArtifacts)
	}
	if err != nil || !reflect.DeepEqual(finalReport, report) {
		return TaskView{}, afterFinishErr(errors.Join(ErrTaskUnverified, err))
	}
	view, err := service.GetTask(ctx, scope, id)
	if err != nil || !reflect.DeepEqual(view.Task, current.Task) || view.Workflow == nil || view.Workflow.Phase != finish.State {
		return TaskView{}, afterFinishErr(errors.Join(ErrStateCorrupt, err))
	}
	finalAnchor, err := goalParallelBatchSecondExecutionAnchorV2(view, final, finalArtifacts, finalReport)
	anchor.Sequence, anchor.HeadHash = 17, final.Snapshot.HeadHash
	if err != nil || !reflect.DeepEqual(finalAnchor, anchor) {
		return TaskView{}, afterFinishErr(errors.Join(ErrStateCorrupt, err))
	}
	return view, nil
}
