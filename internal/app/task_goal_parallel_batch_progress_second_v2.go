// [INPUT]: 原批交接、两个原配置、实际第一项验收与真实第二项 Task/工作流来源。
// [OUTPUT]: 混合原批只读已验收前缀及第二项阻塞原因。
// [POS]: 不改变 A-only scanner，不从 B 声明推断验收或终结父 Goal。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"reflect"

	"github.com/fxbin/cairn/internal/capabilities/task"
	tasksqlite "github.com/fxbin/cairn/internal/capabilities/task/sqlite"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/cairn/internal/capabilities/workflow/storage/sqlite"
)

// ReadGoalParallelBatchProgressSecondV2 只从原冻结批和实际 Task 事实计算前缀。
// B 准备/挂接不等于验收；B 独立完成后至多列出两项已验收，父 Goal 仍不是终态。
func (service Service) ReadGoalParallelBatchProgressSecondV2(ctx context.Context, input GoalParallelBatchScopeV1, raw []byte) (GoalProgressView, error) {
	h, err := readGoalParallelBatchAnchorHandoffV1(raw)
	if err != nil {
		return GoalProgressView{}, err
	}
	p := h.Review.Plan
	scopes, hash, err := goalParallelBatchExecutionScopesV1(input, p)
	if err != nil {
		return GoalProgressView{}, err
	}
	scope := scopes[1]
	tasks, err := tasksqlite.Open(ctx, scope.databasePath(hash), true)
	if err != nil {
		return GoalProgressView{}, err
	}
	defer tasks.Close()
	current, assignments, err := tasks.Read(ctx, p.Items[1].TaskID)
	if err != nil {
		return GoalProgressView{}, err
	}
	b := current.WorkflowBinding
	if len(assignments) != 0 || b == nil || b.PlanMode != task.GoalParallelBatchSecondBindingModeV2 || validateTaskWorkflowBinding(current) != nil {
		return GoalProgressView{}, ErrTaskConflict
	}
	preview := goalParallelBatchCheckpointV1(h.Review)
	preview.AcceptedPrefix = 1
	preview.TaskID = p.Items[1].TaskID
	preview.CriterionID = p.Items[1].CriterionID
	preview.Status = goalNextBlocked
	items := []GoalProgressItem{{Position: 1, TaskID: p.Items[0].TaskID, CriterionID: p.Items[0].CriterionID, Status: "accepted"},
		{Position: 2, TaskID: p.Items[1].TaskID, CriterionID: p.Items[1].CriterionID, Status: goalNextBlocked, Blocker: &GoalProgressBlocker{Reason: "batch_second_requires_explicit_acceptance", TaskState: task.Active, WorkflowID: b.WorkflowID}}}
	if current.Revision == 2 {
		// 未开始的 B 仍使用原严格准备定位（含当前 A 物理观察和 B 缺失）。
		loc, err := service.LocatePreparedGoalParallelBatchSecondV2(ctx, input, raw)
		if err != nil {
			return GoalProgressView{}, err
		}
		if loc.BatchDigest != h.Review.Digest || loc.TaskID != current.ID || loc.TaskRevision != 2 || string(loc.WorkflowID) != b.WorkflowID ||
			loc.Ordinal != 2 || loc.AcceptedPrefix != 1 || loc.Total != 2 || loc.Attached || loc.InstanceObserved || loc.ExecutionAvailable || !loc.ReviewOnly {
			return GoalProgressView{}, ErrTaskConflict
		}
		items[1].Blocker.Reason = "batch_second_prepared_not_executed"
		return GoalProgressView{Preview: preview, Items: items}, nil
	}
	frozen, err := readGoalParallelBatchSecondFrozenArtifactsV2(ctx, scope.StateDir, hash, current)
	if err != nil {
		return GoalProgressView{}, err
	}
	if !reflect.DeepEqual(frozen.plan, p) || frozen.receipt.BatchPlanDomainDigest != h.Review.Digest ||
		b.GoalSequenceDigest != h.Review.Digest || b.PreparedGoalSequenceDigest != h.Review.Digest {
		return GoalProgressView{}, ErrTaskConflict
	}
	read, err := readTaskParallelBatchSecondCreationV2(ctx, scope.StateDir, hash, current, frozen)
	if err != nil {
		return GoalProgressView{}, err
	}
	// 不能跳过损坏的真实 B 投影；已挂接但未确认的声明也不是运行事实。
	view, err := service.GetTask(ctx, scope, current.ID)
	if err != nil {
		return GoalProgressView{}, err
	}
	if !reflect.DeepEqual(view.Task, current) || view.Workflow == nil || view.Workflow.ParallelBatchSecondV2 == nil ||
		read.Snapshot == nil || view.Workflow.WorkflowID != b.WorkflowID || view.Workflow.Sequence != read.Snapshot.HeadSeq ||
		view.Workflow.ParallelBatchSecondV2.HeadHash != read.Snapshot.HeadHash ||
		view.Workflow.ParallelBatchSecondV2.ExecutionDigest != read.Snapshot.Created.ExecutionDigest {
		return GoalProgressView{}, ErrTaskConflict
	}
	if current.Revision == 3 && current.State == task.Active && current.Completion == nil {
		// A 的历史验收仍计 1/2；B 即使已有独立 Gate/Finish，尚未完成 Task 就不能增加前缀。
		reason, err := goalParallelBatchSecondProgressBlockerV2(read, view.Workflow)
		if err != nil {
			return GoalProgressView{}, err
		}
		items[1].Blocker.Reason = reason
		return GoalProgressView{Preview: preview, Items: items}, nil
	}
	if current.Revision != 4 || current.State != task.Completed || current.Completion == nil {
		return GoalProgressView{}, ErrTaskUnverified
	}
	proof, err := readTaskParallelBatchSecondCompletionProofV2(ctx, scope.StateDir, hash, view)
	if err != nil {
		return GoalProgressView{}, err
	}
	a := proof.choice.Anchor
	if !current.Completion.Equal(proof.choice.Evidence) || a.TaskID != current.ID || a.TaskRevision != 4 || a.Ordinal != 2 ||
		a.GoalTaskID != p.GoalTaskID || a.GoalRevision != p.GoalRevision || a.BatchPlanDomainDigest != h.Review.Digest ||
		a.SecondSource != *b.GoalParallelBatch.SecondSource {
		return GoalProgressView{}, ErrTaskUnverified
	}
	preview.AcceptedPrefix = 2
	preview.TaskID = ""
	preview.CriterionID = ""
	preview.Status = goalNextListAccepted
	items[1].Status = "accepted"
	items[1].Blocker = nil
	return GoalProgressView{Preview: preview, Items: items}, nil
}

// goalParallelBatchSecondProgressBlockerV2 仅在真实 B 投影匹配 typed ledger 时区分人门未收束和已失败。
// 两种事实仍阻塞原 Goal；不表示可重复决定、可恢复或可直接完成 Task。
func goalParallelBatchSecondProgressBlockerV2(read workflowsqlite.TaskParallelBatchSecondReadV2, w *WorkflowStatusView) (string, error) {
	s := read.Snapshot
	if s == nil || w == nil || w.PlanMode != workflow.TaskParallelBatchSecondModeV2 || w.ParallelV2 != nil || w.ParallelBatchV1 != nil ||
		w.ParallelBatchSecondV2 == nil || w.WorkflowID != string(s.WorkflowID) || w.Sequence != s.HeadSeq ||
		w.ParallelBatchSecondV2.HeadHash != s.HeadHash || w.ParallelBatchSecondV2.ExecutionDigest != s.Created.ExecutionDigest ||
		s.HeadSeq == 0 || s.HeadSeq != uint64(len(read.Events)) || !workflow.IsTaskParallelBatchSecondWorkflowIDV2(s.WorkflowID) ||
		len(s.Nodes) != 6 || len(w.ParallelBatchSecondV2.Nodes) != 6 ||
		w.Finished != s.Finished || w.FinishState != s.FinishState {
		return "", ErrStateCorrupt
	}
	accept := s.Nodes[5]
	row := w.ParallelBatchSecondV2.Nodes[5]
	if accept.ID != "accept" || row.StepID != accept.ID || row.State != accept.State || row.RunID != "" {
		return "", ErrStateCorrupt
	}
	if s.Finished && s.FinishState == workflow.RunStateFailed {
		if w.Phase != workflow.RunStateFailed || len(w.ParallelBatchSecondV2.ActiveNodes) != 0 || len(w.ParallelBatchSecondV2.ReadyNodes) != 0 {
			return "", ErrStateCorrupt
		}
		if accept.GateDecision == workflow.GateRejected {
			if s.HeadSeq != 17 || read.Events[15].Type != workflow.TaskParallelBatchSecondGateDecidedV2 ||
				read.Events[16].Type != workflow.TaskParallelBatchSecondFinishedV2 || accept.State != workflow.TaskParallelFailedV2 {
				return "", ErrStateCorrupt
			}
			return "batch_second_gate_rejected", nil
		}
		return "batch_second_workflow_failed", nil
	}
	if s.HeadSeq == 16 && !s.Finished && !s.HumanReview && read.Events[15].Type == workflow.TaskParallelBatchSecondGateDecidedV2 {
		if w.Phase != "parallel_blocked" || len(s.ReadyNodes) != 0 || len(w.ParallelBatchSecondV2.ActiveNodes) != 0 || len(w.ParallelBatchSecondV2.ReadyNodes) != 0 ||
			(accept.GateDecision != workflow.GateApproved || accept.State != workflow.TaskParallelSucceededV2) &&
				(accept.GateDecision != workflow.GateRejected || accept.State != workflow.TaskParallelFailedV2) {
			return "", ErrStateCorrupt
		}
		return "batch_second_gate_finish_unconfirmed", nil
	}
	return "batch_second_requires_explicit_acceptance", nil
}
