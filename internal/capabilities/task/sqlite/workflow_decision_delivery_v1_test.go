// 独立临时 Task SQLite 专属准备与挂接声明测试；不启动工作流或 Run。
package sqlite

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/task"
	"github.com/fxbin/cairn/internal/contract"
)

func decisionTaskSHA(s string) string { return fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(s))) }
func TestWorkerDecisionDeliveryTaskCASV1(t *testing.T) {
	ctx := context.Background()
	path, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store, err := Open(ctx, filepath.Join(path, "tasks.db"), false)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	original, err := task.New(decisionTaskSHA("workspace"), task.Definition{Goal: "Synthetic declaration", Criteria: []contract.AcceptanceCriterion{{ID: "criterion", Statement: "Inspect synthetic fixture", Required: true, Checks: []string{"check"}}}}, time.Unix(1, 0).UTC())
	if err != nil {
		t.Fatal(err)
	}
	if err = store.Create(ctx, original); err != nil {
		t.Fatal(err)
	}
	old, err := json.Marshal(original)
	if err != nil || strings.Contains(string(old), "worker_decision_delivery_v1") {
		t.Fatal("old schema emitted new field", err)
	}
	b := task.WorkflowBinding{WorkflowID: "wf_task_parallel_v2_decision_v1_" + strings.TrimPrefix(decisionTaskSHA("declared identity"), "sha256:"), PlanMode: task.WorkerDecisionDeliveryBindingModeV1, PreparedGoalSequenceDigest: decisionTaskSHA("sequence"), DefinitionID: "wfl_task_parallel_v2_plan_" + string(original.ID), DefinitionRevision: 1, DefinitionArtifact: contract.Ref{SHA256: decisionTaskSHA("definition"), Bytes: 10, MediaType: "application/json"}, ConfigFingerprint: decisionTaskSHA("config"), AuthorizedRevision: 1, ReviewedPlanDigest: decisionTaskSHA("review plan"), MaxModelRequests: 4, DecisionDelivery: &task.WorkerDecisionDeliveryBindingV1{Version: 1, GoalID: "task_goal_fixture", GoalRevision: 1, GoalSequenceDigest: decisionTaskSHA("sequence"), StateScopeHash: decisionTaskSHA("state identity"), ProviderReviewDigest: decisionTaskSHA("provider review shape"), HandoffSHA256: decisionTaskSHA("raw handoff"), PreparationReviewDigest: decisionTaskSHA("review"), AcceptanceDigest: original.Definition.AcceptanceDigest, DispatchCap: 3}}
	draft := original
	if err = draft.PrepareWorkflow(b); !errors.Is(err, task.ErrTransition) {
		t.Fatalf("generic prepare: %v", err)
	}
	if err = draft.PrepareWorkerDecisionDeliveryV1(b); err != nil {
		t.Fatal(err)
	}
	if err = store.Commit(ctx, draft, nil); !errors.Is(err, task.ErrConflict) {
		t.Fatalf("ordinary CAS accepted schema migration: %v", err)
	}
	if err = store.CommitWorkerDecisionDeliveryPreparationV1(ctx, draft); err != nil {
		t.Fatal(err)
	}
	prepared, assignments, err := store.Read(ctx, original.ID)
	if err != nil || len(assignments) != 0 || prepared.SchemaVersion != 3 || prepared.Revision != 2 || prepared.WorkflowBinding.Attached {
		t.Fatal("prepared exact row", err)
	}
	if err = store.Create(ctx, prepared); !errors.Is(err, task.ErrConflict) {
		t.Fatalf("prebound create: %v", err)
	}
	downgrade := prepared
	downgrade.SchemaVersion = task.SchemaVersion
	if downgrade.ValidateSchema() == nil {
		t.Fatal("downgrade typed binding")
	}
	dropped := prepared
	dropped.WorkflowBinding = nil
	if dropped.ValidateSchema() == nil {
		t.Fatal("schema3 missing binding")
	}
	if err = prepared.AttachWorkflow(); !errors.Is(err, task.ErrTransition) {
		t.Fatalf("ordinary attach: %v", err)
	}
	if err = prepared.AttachWorkerDecisionDeliveryV1(b.WorkflowID, b.PreparedGoalSequenceDigest); err != nil {
		t.Fatal(err)
	}
	if err = store.Commit(ctx, prepared, nil); !errors.Is(err, task.ErrConflict) {
		t.Fatalf("ordinary attach CAS: %v", err)
	}
	if err = store.CommitWorkerDecisionDeliveryAttachmentV1(ctx, prepared); err != nil {
		t.Fatal(err)
	}
	attached, assignments, err := store.Read(ctx, original.ID)
	if err != nil || len(assignments) != 0 || attached.SchemaVersion != 3 || attached.Revision != 3 || attached.State != task.Active || attached.Completion != nil || !attached.WorkflowBinding.Attached {
		t.Fatal("attached exact row", err)
	}
	if err = attached.RecordProgress(task.Progress{Summary: "wrong"}); !errors.Is(err, task.ErrTransition) {
		t.Fatalf("generic progress: %v", err)
	}
	if err = attached.Transition(task.Paused, nil); !errors.Is(err, task.ErrTransition) {
		t.Fatalf("generic transition: %v", err)
	}
	if err = store.Commit(ctx, attached, nil); !errors.Is(err, task.ErrConflict) {
		t.Fatalf("generic bound CAS: %v", err)
	}
	if err = store.CommitWorkerDecisionDeliveryAttachmentV1(ctx, attached); !errors.Is(err, task.ErrConflict) {
		t.Fatalf("repeat attach: %v", err)
	}
	final, _, err := store.Read(ctx, original.ID)
	if err != nil || final.Revision != 3 || final.SchemaVersion != 3 || !final.WorkflowBinding.Attached {
		t.Fatal("immutable final", err)
	}
}
