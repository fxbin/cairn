//go:build darwin || linux

// 仅私有临时合成 Task 准备和拒绝回归；无凭据、Provider、真实 Run 或网络。
package app

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/fxbin/cairn/internal/capabilities/task"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/ports"
)

func TestWorkerDecisionDeliveryPreparationV1(t *testing.T) {
	ctx := context.Background()
	scope := modelPilotScopeForTest(t, TaskParallelModelPilotDirectV1)
	scope.Config.Policy.EnvAllow = nil
	scope.Config.Verification.Commands = []config.VerificationCommand{{ID: "check", Argv: []string{"/usr/bin/grep", "-x", "fixture-result", "answer.txt"}, CWD: ".", Timeout: "1s", MaxOutputBytes: 1024}}
	svc := Service{NewProvider: func(config.Config) (ports.Provider, error) { panic("offline prepare must not create provider") }}
	goal, err := svc.CreateTask(ctx, scope, WorkerDecisionDeliverySyntheticGoalDefinitionV1())
	if err != nil {
		t.Fatal(err)
	}
	child, err := svc.CreateTask(ctx, scope, WorkerDecisionDeliverySyntheticTaskDefinitionV1())
	if err != nil {
		t.Fatal(err)
	}
	budgets := workflow.TaskParallelBudgetsV2{ResearchA: 1, ResearchB: 1, Worker: 1, Review: 1}
	plan, err := svc.PreviewTaskParallelPlanV2(ctx, scope, child.ID, 0, budgets)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := svc.SaveTaskParallelPlanV2(ctx, scope, child.ID, child.Revision, 0, plan.Digest, budgets)
	if err != nil {
		t.Fatal(err)
	}
	seq, err := svc.BuildGoalSequenceParallelV2(ctx, scope, goal.ID, goal.Revision, []GoalSequenceItem{{TaskID: child.ID, CriterionID: "criterion", TaskRevision: child.Revision, DefinitionRevision: saved.Revision}})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(seq)
	if err != nil {
		t.Fatal(err)
	}
	handoff, err := svc.ExportGoalHandoffParallelV2(ctx, scope, goal.ID, goal.Revision, raw)
	if err != nil {
		t.Fatal(err)
	}
	raw, err = json.Marshal(handoff)
	if err != nil {
		t.Fatal(err)
	}
	pr, err := ReviewTaskParallelModelPilotProviderV1(scope, TaskParallelModelPilotDirectV1)
	if err != nil {
		t.Fatal(err)
	}
	review, err := svc.ReviewGoalNextDecisionDeliveryV1(ctx, scope, raw, pr)
	if err != nil {
		t.Fatal(err)
	}
	if review.Identity.DispatchCap != 3 || !workflow.IsTaskParallelDecisionDeliveryWorkflowIDV1(review.WorkflowID) {
		t.Fatal("new exact identity")
	}
	bad := review
	bad.ReviewDigest = taskParallelEvidenceDigestV2([]byte("unreviewed"))
	if _, err = svc.PrepareGoalNextDecisionDeliveryV1(ctx, scope, raw, pr, bad); err == nil {
		t.Fatal("unreviewed choice accepted")
	}
	before, err := svc.GetTask(ctx, scope, child.ID)
	if err != nil || before.Revision != 1 || before.WorkflowBinding != nil {
		t.Fatal("negative changed actual private draft", err)
	}
	prepared, err := svc.PrepareGoalNextDecisionDeliveryV1(ctx, scope, raw, pr, review)
	if err != nil {
		t.Fatal(err)
	}
	if prepared.Task.SchemaVersion != task.WorkerDecisionDeliverySchemaVersionV1 || prepared.Task.Revision != 2 || prepared.Task.WorkflowBinding.Attached || prepared.Task.State != task.Active || prepared.Goal.Revision != 1 || prepared.Goal.Completion != nil {
		t.Fatal("not exact prepared private facts")
	}
	if _, err = svc.GetTask(ctx, scope, child.ID); err == nil {
		t.Fatal("legacy task projection admitted new mode")
	}
	if _, err = svc.PrepareGoalNextTaskParallelV2(ctx, scope, raw, GoalNextPreparation{TaskID: child.ID, SequenceDigest: review.Identity.GoalSequenceDigest, PlanDigest: review.Identity.ReviewedPlanDigest, ConfigFingerprint: review.Identity.BaseConfigFingerprint}); err == nil {
		t.Fatal("old prepare admitted new mode")
	}
	if _, err = svc.ReadPreparedDecisionDeliveryV1(ctx, scope, child.ID, append(append([]byte(nil), raw...), byte(' ')), pr); err == nil {
		t.Fatal("different exact handoff admitted")
	}
	fresh, err := svc.ReadPreparedDecisionDeliveryV1(ctx, scope, child.ID, raw, pr)
	if err != nil || fresh.Review != review || fresh.Task.Revision != 2 {
		t.Fatal("final exact read", err)
	}
	if _, err = svc.attachWorkerDecisionDeliveryTaskLockedV1(ctx, scope, child.ID, raw, pr, nil, review.ReviewDigest); err == nil {
		t.Fatal("no host/Created admitted")
	}
	if _, err = svc.ReadPreparedDecisionDeliveryV1(ctx, scope, child.ID, raw, pr); err != nil {
		t.Fatal("negative changed prepared actual private row", err)
	}
}
