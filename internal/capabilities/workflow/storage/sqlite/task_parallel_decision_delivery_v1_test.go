// [INPUT]: 新的隔离临时 workflow.db 与确定性的 schema5 声明夹具。
// [OUTPUT]: 真实 SQL CAS、跨保留世代冲突、冷进程 ACK 未确认与坏行拒绝回归。
// [POS]: 只测试持久声明，无实际 Run、网络、模型、工具或批准执行。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package sqlite

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
)

type decisionDeliverySQLiteFixtureV1 struct {
	definition []byte
	created    workflow.TaskParallelDecisionDeliveryCreatedPayloadV1
	events     []workflow.Event
}

func decisionDeliverySQLiteSHA(s string) string {
	return fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(s)))
}
func decisionDeliverySQLiteBare(s string) string {
	return strings.TrimPrefix(decisionDeliverySQLiteSHA(s), "sha256:")
}
func decisionDeliverySQLiteAnchor(s string, n uint64) workflow.RunAnchor {
	return workflow.RunAnchor{Sequence: n, EventHash: decisionDeliverySQLiteBare(s)}
}
func decisionDeliverySQLiteRef(s string) contract.Ref {
	return contract.Ref{SHA256: decisionDeliverySQLiteSHA(s), Bytes: int64(len(s)), MediaType: "application/json"}
}
func decisionDeliverySQLiteDraft(e workflow.Event) workflow.EventDraft {
	return workflow.EventDraft{WorkflowID: e.WorkflowID, WorkspaceHash: e.WorkspaceHash, Type: e.Type, OccurredAt: e.OccurredAt, Payload: e.Payload}
}
func makeDecisionDeliverySQLiteFixtureV1(t *testing.T) decisionDeliverySQLiteFixtureV1 {
	t.Helper()
	wh := decisionDeliverySQLiteSHA("isolated workspace")
	accept, err := contract.NewAcceptanceContract([]contract.AcceptanceCriterion{{ID: "fixture", Statement: "Inspect the synthetic fixture", Required: true, Checks: []string{"verify"}}})
	if err != nil {
		t.Fatal(err)
	}
	def, err := workflow.NewTaskParallelDefinitionV2(wh, workflow.DefinitionDraft{
		ID: workflow.DefinitionID(workflow.TaskParallelPlanDefinitionPrefix + "task_fixture"), Name: "Decision delivery SQLite declarations", Verification: &accept,
		Nodes: []workflow.Node{
			{ID: "research-a", Kind: workflow.StepKindExecute, Prompt: "State a fixture question", ReadOnly: true, MaxAttempts: 1},
			{ID: "research-b", Kind: workflow.StepKindExecute, Prompt: "Inspect fixture context", ReadOnly: true, MaxAttempts: 1},
			{ID: "worker", Kind: workflow.StepKindExecute, Prompt: "Work on the synthetic fixture", MaxAttempts: 1, Inputs: []string{"research-a", "research-b"}},
			{ID: "program", Kind: workflow.StepKindVerify, MaxAttempts: 1, Inputs: []string{"worker"}},
			{ID: "review", Kind: workflow.StepKindReview, MaxAttempts: 1},
			{ID: "accept", Kind: workflow.StepKindAccept, MaxAttempts: 1},
		},
	}, 1, workflow.TaskParallelBudgetsV2{ResearchA: 1, ResearchB: 1, Worker: 1, Review: 1})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(def)
	if err != nil {
		t.Fatal(err)
	}
	c := workflow.TaskParallelDecisionDeliveryCreatedPayloadV1{
		TaskParallelCreatedPayloadV2: workflow.TaskParallelCreatedPayloadV2{
			PlanMode: workflow.TaskParallelDecisionDeliveryModeV1, TaskID: "task_fixture", AuthorizedRevision: 1, PreparedRevision: 2,
			ReviewedPlanDigest: decisionDeliverySQLiteSHA("plan"), GoalID: "task_goal", GoalRevision: 1, GoalSequenceDigest: decisionDeliverySQLiteSHA("goal"),
			HostLaunch:       workflow.HostLaunchRecordV1{LaunchSHA256: decisionDeliverySQLiteSHA("host"), PreparedRevision: 2},
			Definition:       workflow.DefinitionRef{ID: def.ID, Revision: 1, Artifact: decisionDeliverySQLiteRef(string(raw))},
			AcceptanceDigest: accept.Digest, BaseConfigFingerprint: decisionDeliverySQLiteSHA("config"),
			EffectiveConfigs:    workflow.TaskParallelConfigFingerprintsV2{ResearchA: decisionDeliverySQLiteSHA("research-a config"), ResearchB: decisionDeliverySQLiteSHA("research-b config"), Worker: decisionDeliverySQLiteSHA("worker config"), Program: decisionDeliverySQLiteSHA("program config"), Review: decisionDeliverySQLiteSHA("review config")},
			AuthorizationSource: workflow.TaskWorkflowAuthorization,
		},
		Delivery:           workflow.TaskParallelDecisionDeliveryBindingV1{Version: 1, StateScopeHash: decisionDeliverySQLiteSHA("state"), ProviderReviewDigest: decisionDeliverySQLiteSHA("provider review declaration"), DispatchCap: 3},
		LaunchReviewDigest: decisionDeliverySQLiteSHA("launch review declaration"),
	}
	wid, err := workflow.TaskParallelDecisionDeliveryWorkflowIDV1(c.IdentityV1(wh))
	if err != nil {
		t.Fatal(err)
	}
	c.ExecutionDigest, err = workflow.TaskParallelDecisionDeliveryExecutionDigestV1(wid, wh, c)
	if err != nil {
		t.Fatal(err)
	}
	f := decisionDeliverySQLiteFixtureV1{definition: raw, created: c}
	var s *workflow.TaskParallelDecisionDeliverySnapshotV1
	at := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	add := func(kind workflow.EventType, p any) {
		t.Helper()
		seq := uint64(len(f.events) + 1)
		prev := workflow.GenesisHash
		if len(f.events) > 0 {
			prev = f.events[len(f.events)-1].EventHash
		}
		payload, err := workflow.EncodeTaskParallelPayloadV2(p)
		if err != nil {
			t.Fatal(err)
		}
		e, err := workflow.NewTaskParallelDecisionDeliveryEventV1(workflow.EventDraft{WorkflowID: wid, WorkspaceHash: wh, Type: kind, OccurredAt: at.Add(time.Duration(seq) * time.Second), Payload: payload}, fmt.Sprintf("delivery_event_%02d", seq), seq, prev)
		if err != nil {
			t.Fatalf("construct %d: %v", seq, err)
		}
		f.events = append(f.events, e)
		s, err = workflow.ProjectTaskParallelDecisionDeliveryV1(f.events, raw)
		if err != nil {
			t.Fatalf("project %d: %v", seq, err)
		}
	}
	add(workflow.TaskParallelDecisionDeliveryCreatedV1, c)
	observation := decisionDeliverySQLiteSHA("observation")
	claims := []workflow.TaskParallelClaimV2{
		{StepID: "research-a", Attempt: 1, RunID: "run_fixture_a", CreationEventID: "creation_a", SessionID: "session_a", ConfigFingerprint: c.EffectiveConfigs.ResearchA, Allowance: 1, Dependencies: []workflow.TaskParallelDependencyV2{}},
		{StepID: "research-b", Attempt: 1, RunID: "run_fixture_b", CreationEventID: "creation_b", SessionID: "session_b", ConfigFingerprint: c.EffectiveConfigs.ResearchB, Allowance: 1, Dependencies: []workflow.TaskParallelDependencyV2{}},
	}
	wave := workflow.TaskParallelDecisionDeliveryWavePayloadV1{TaskParallelWavePayloadV2: workflow.TaskParallelWavePayloadV2{AttachedRevision: 3, WorkspaceObservation: observation, Claims: claims}, ExecutionDigest: c.ExecutionDigest}
	wave.ClaimDigest, err = s.WaveDigestV1(wave)
	if err != nil {
		t.Fatal(err)
	}
	add(workflow.TaskParallelDecisionDeliveryWaveClaimedV1, wave)
	bind := func(claim workflow.TaskParallelClaimV2, hash string) {
		add(workflow.TaskParallelDecisionDeliveryRunBoundV1, workflow.TaskParallelDecisionDeliveryBoundPayloadV1{
			TaskParallelBoundPayloadV2: workflow.TaskParallelBoundPayloadV2{ClaimEventHash: hash, StepID: claim.StepID, Attempt: 1, RunID: claim.RunID, CreationEventID: claim.CreationEventID, SessionID: claim.SessionID, WorkspaceHash: wh, ConfigFingerprint: claim.ConfigFingerprint, CreationAnchor: decisionDeliverySQLiteAnchor("created "+claim.StepID, 1)}, ExecutionDigest: c.ExecutionDigest,
		})
	}
	dispatch := func(claim workflow.TaskParallelClaimV2, ch, prompt string) {
		add(workflow.TaskParallelDecisionDeliveryDispatchPinnedV1, workflow.TaskParallelDecisionDeliveryDispatchPayloadV1{
			ExecutionDigest: c.ExecutionDigest, StepID: claim.StepID, RunID: claim.RunID, ClaimEventHash: ch, CreationAnchor: decisionDeliverySQLiteAnchor("created "+claim.StepID, 1),
			ModelRequestStarted: decisionDeliverySQLiteAnchor("request "+claim.StepID, 4), TurnID: domain.TurnID("turn_" + claim.StepID), AttemptID: domain.AttemptID("attempt_" + claim.StepID), RequestOrdinal: 1,
			UserPromptSHA256: decisionDeliverySQLiteSHA(prompt), LogicalRequestSHA256: decisionDeliverySQLiteSHA("logical " + claim.StepID), HTTPBodySHA256: decisionDeliverySQLiteSHA("wire " + claim.StepID),
			UserPromptBytes: int64(len(prompt)), LogicalRequestBytes: 64, HTTPBodyBytes: 96,
		})
	}
	rootClaimHash := s.HeadHash
	for _, claim := range claims {
		bind(claim, rootClaimHash)
	}
	for i, claim := range claims {
		dispatch(claim, rootClaimHash, def.Nodes[i].Prompt)
	}
	question := "Which fixture?"
	questionRaw, err := canonicaljson.Marshal(struct {
		Question string `json:"question"`
	}{question})
	if err != nil {
		t.Fatal(err)
	}
	for i, claim := range claims {
		text := "Other fixture context"
		if i == 0 {
			text = string(questionRaw)
		}
		ref := decisionDeliverySQLiteRef("unique output " + claim.StepID)
		add(workflow.TaskParallelDecisionDeliveryRootObservedV1, workflow.TaskParallelDecisionDeliveryRootObservedPayloadV1{
			TaskParallelObservedPayloadV2: workflow.TaskParallelObservedPayloadV2{ClaimEventHash: rootClaimHash, StepID: claim.StepID, Attempt: 1, RunID: claim.RunID, State: workflow.StepSucceeded, RunHead: decisionDeliverySQLiteAnchor("terminal "+claim.StepID, 9), ModelRequests: 1, Output: &ref, WorkspaceObservation: observation},
			ExecutionDigest:               c.ExecutionDigest, DispatchEventHash: s.Dispatches[claim.StepID].EventHash, ResponseAnchor: decisionDeliverySQLiteAnchor("response "+claim.StepID, 5),
			PhysicalReceiptRef: decisionDeliverySQLiteRef("unique receipt " + claim.StepID), OutputTextSHA256: decisionDeliverySQLiteSHA(text), OutputTextBytes: int64(len(text)),
		})
	}
	source, err := s.QuestionSourceV1(question)
	if err != nil {
		t.Fatal(err)
	}
	sd, err := source.Digest()
	if err != nil {
		t.Fatal(err)
	}
	add(workflow.TaskParallelDecisionDeliveryQuestionV1, workflow.TaskParallelDecisionDeliveryQuestionPayloadV1{ExecutionDigest: c.ExecutionDigest, Source: source, Question: question})
	add(workflow.TaskParallelDecisionDeliveryProposalV1, workflow.TaskParallelDecisionDeliveryProposalPayloadV1{ExecutionDigest: c.ExecutionDigest, SourceDigest: sd, PriorEventHash: s.HeadHash, Proposal: workflow.WorkerDecisionHandoffProposalV1{Text: "fixture-old-choice", Rationale: "Initial synthetic proposal"}})
	add(workflow.TaskParallelDecisionDeliverySupersessionV1, workflow.TaskParallelDecisionDeliveryProposalPayloadV1{ExecutionDigest: c.ExecutionDigest, SourceDigest: sd, PriorEventHash: s.HeadHash, Proposal: workflow.WorkerDecisionHandoffProposalV1{Text: "fixture-result", Rationale: "Final synthetic proposal"}})
	prompt, pin, err := s.BuildWriterDeliveryV1(def.Nodes[2].Prompt)
	if err != nil {
		t.Fatal(err)
	}
	deps, err := s.Dependencies("worker")
	if err != nil {
		t.Fatal(err)
	}
	writer := workflow.TaskParallelClaimV2{StepID: "worker", Attempt: 1, RunID: "run_fixture_writer", CreationEventID: "creation_writer", SessionID: "session_writer", ConfigFingerprint: c.EffectiveConfigs.Worker, Allowance: 1, Dependencies: deps}
	wave = workflow.TaskParallelDecisionDeliveryWavePayloadV1{TaskParallelWavePayloadV2: workflow.TaskParallelWavePayloadV2{AttachedRevision: 3, WorkspaceObservation: observation, Claims: []workflow.TaskParallelClaimV2{writer}}, ExecutionDigest: c.ExecutionDigest, Delivery: &pin}
	wave.ClaimDigest, err = s.WaveDigestV1(wave)
	if err != nil {
		t.Fatal(err)
	}
	add(workflow.TaskParallelDecisionDeliveryWaveClaimedV1, wave)
	writerHash := s.HeadHash
	bind(writer, writerHash)
	dispatch(writer, writerHash, prompt)
	args, err := workflow.WorkerDecisionDeliveryPatchArgumentsV1()
	if err != nil {
		t.Fatal(err)
	}
	ask := decisionDeliverySQLiteAnchor("writer-ask", 8)
	add(workflow.TaskParallelDecisionDeliveryWriterAskObservedV1, workflow.TaskParallelDecisionDeliveryWriterAskPayloadV1{
		ExecutionDigest: c.ExecutionDigest, DispatchEventHash: s.Dispatches["worker"].EventHash, RunID: writer.RunID, ClaimEventHash: writerHash, RunHead: ask, ResponseAnchor: decisionDeliverySQLiteAnchor("writer-response", 5), Proposed: decisionDeliverySQLiteAnchor("writer-proposed", 6), PolicyDecided: decisionDeliverySQLiteAnchor("writer-policy", 7), ApprovalRequested: ask,
		PhysicalReceiptRef: decisionDeliverySQLiteRef("unique writer receipt"), OperationID: "op_fixture_writer", ToolName: "apply_patch", Fingerprint: decisionDeliverySQLiteSHA("fingerprint"), ArgumentsSHA256: decisionDeliverySQLiteSHA(string(args)), ArgumentsBytes: int64(len(args)),
	})
	if len(f.events) != 15 || s.WriterAsk == nil || len(s.Dispatches) != 3 || s.Delivery == nil {
		t.Fatal("incomplete pure fixture")
	}
	return f
}

func decisionDeliverySQLiteOpenV1(t *testing.T, f decisionDeliverySQLiteFixtureV1) (string, *Store) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "workflow.db")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err = store.SaveDefinition(context.Background(), f.events[0].WorkspaceHash, f.created.Definition, 0); err != nil {
		t.Fatal(err)
	}
	return path, store
}
func decisionDeliverySQLiteAppendV1(t *testing.T, store *Store, f decisionDeliverySQLiteFixtureV1, from, to int) {
	t.Helper()
	ctx := context.Background()
	for _, e := range f.events[from:to] {
		head := TaskParallelHeadV2{Sequence: e.Seq - 1, Hash: e.PrevHash}
		r, err := store.AppendTaskParallelDecisionDeliveryV1(ctx, head, decisionDeliverySQLiteDraft(e), e.EventID, f.definition)
		if err != nil || !r.Confirmed || !equalTaskParallelEventV2(r.Attempted, e) || r.ReadbackHead != (TaskParallelHeadV2{Sequence: e.Seq, Hash: e.EventHash}) {
			t.Fatalf("append exact seq %d: %v", e.Seq, err)
		}
	}
}
func decisionDeliverySQLiteAssertHeadV1(t *testing.T, store *Store, f decisionDeliverySQLiteFixtureV1, n int) {
	t.Helper()
	r, err := store.ReadTaskParallelDecisionDeliveryV1(context.Background(), f.events[0].WorkflowID, f.definition)
	if err != nil || len(r.Events) != n || r.Snapshot.HeadHash != f.events[n-1].EventHash {
		t.Fatalf("cold head %d: %v", n, err)
	}
	for i, e := range r.Events {
		if !equalTaskParallelEventV2(e, f.events[i]) {
			t.Fatalf("raw event %d changed", i+1)
		}
	}
}

func TestTaskParallelDecisionDeliverySQLiteExactCASV1(t *testing.T) {
	ctx := context.Background()
	f := makeDecisionDeliverySQLiteFixtureV1(t)
	path, s := decisionDeliverySQLiteOpenV1(t, f)
	decisionDeliverySQLiteAppendV1(t, s, f, 0, 2)
	wh := f.events[0].WorkspaceHash
	id := f.events[0].WorkflowID
	owner, err := s.ReadTaskParallelDecisionDeliveryRunOwnerV1(ctx, wh, "run_fixture_a", f.definition)
	if err != nil || owner.WorkflowID != id || owner.Node.State != workflow.TaskParallelClaimedV2 || owner.Node.CreationAnchor != nil {
		t.Fatalf("claim-only actual SQLite owner: %v", err)
	}
	for _, run := range []domain.RunID{"run_fixture_a", "run_fixture_b"} {
		generic, err := s.HasTaskParallelRunReservationV2(ctx, wh, run)
		exact, err2 := s.HasTaskParallelDecisionDeliveryRunReservationV1(ctx, wh, run)
		if err != nil || err2 != nil || !generic || !exact {
			t.Fatalf("claim not reserved: %v %v", err, err2)
		}
		if _, err = s.ReadTaskParallelRunOwnerV2(ctx, wh, run, f.definition); err == nil {
			t.Fatal("old Run owner read accepted new mode")
		}
	}
	if yes, err := s.HasTaskParallelDecisionDeliveryRunReservationV1(ctx, wh, "run_fixture_writer"); err != nil || yes {
		t.Fatalf("unclaimed receiver guessed: %v", err)
	}
	if _, err := s.ReadTaskParallelV2(ctx, id, f.definition); err == nil {
		t.Fatal("old V2 read accepted schema5")
	}
	if _, err := s.Append(ctx, 2, decisionDeliverySQLiteDraft(f.events[2])); err == nil {
		t.Fatal("ordinary append accepted new mode")
	}
	e3 := f.events[2]
	if r, err := s.AppendTaskParallelDecisionDeliveryV1(ctx, TaskParallelHeadV2{Sequence: 2, Hash: decisionDeliverySQLiteBare("foreign-head")}, decisionDeliverySQLiteDraft(e3), e3.EventID, f.definition); !errors.Is(err, workflow.ErrConflict) || r.Confirmed {
		t.Fatalf("foreign same sequence accepted: %v", err)
	}
	decisionDeliverySQLiteAppendV1(t, s, f, 2, 11)
	decisionDeliverySQLiteAssertHeadV1(t, s, f, 11)
	decisionDeliverySQLiteAppendV1(t, s, f, 11, 12)
	for _, index := range []int{1, 4, 5, 8, 9, 10, 11} {
		e := f.events[index]
		if r, err := s.AppendTaskParallelDecisionDeliveryV1(ctx, TaskParallelHeadV2{Sequence: e.Seq - 1, Hash: e.PrevHash}, decisionDeliverySQLiteDraft(e), e.EventID+"_again", f.definition); err == nil || r.Confirmed {
			t.Fatalf("duplicate/stale seq %d accepted", e.Seq)
		}
	}
	decisionDeliverySQLiteAssertHeadV1(t, s, f, 12)
	if yes, err := s.HasTaskParallelDecisionDeliveryRunReservationV1(ctx, wh, "run_fixture_writer"); err != nil || !yes {
		t.Fatalf("writer reservation missing: %v", err)
	}
	decisionDeliverySQLiteAppendV1(t, s, f, 12, 15)
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	cold, err := OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	defer cold.Close()
	decisionDeliverySQLiteAssertHeadV1(t, cold, f, 15)
	read, err := cold.ReadTaskParallelDecisionDeliveryV1(ctx, id, f.definition)
	if err != nil || read.Snapshot.WriterAsk == nil || read.Snapshot.Delivery == nil || len(read.Snapshot.Dispatches) != 3 {
		t.Fatalf("cold final exact facts: %v", err)
	}
	var version int
	if err = cold.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil || version != 2 {
		t.Fatalf("unexpected schema migration: %v", err)
	}
}

func TestTaskParallelDecisionDeliverySQLiteCommitUnknownV1(t *testing.T) {
	ctx := context.Background()
	f := makeDecisionDeliverySQLiteFixtureV1(t)
	if os.Getenv("CAIRN_DECISION_DELIVERY_SQLITE_CHILD") == "cold-only" {
		s, err := OpenReadOnly(os.Getenv("CAIRN_DECISION_DELIVERY_SQLITE_PATH"))
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		decisionDeliverySQLiteAssertHeadV1(t, s, f, 12)
		read, err := s.ReadTaskParallelDecisionDeliveryV1(ctx, f.events[0].WorkflowID, f.definition)
		if err != nil || read.Snapshot.HeadHash != os.Getenv("CAIRN_DECISION_DELIVERY_SQLITE_HASH") || read.Snapshot.Delivery == nil || read.Snapshot.WriterAsk != nil {
			t.Fatalf("actual cold unknown slot: %v", err)
		}
		fmt.Printf("COLD_DECISION_DELIVERY:%d:%s\n", os.Getpid(), read.Snapshot.HeadHash)
		return
	}
	path, s := decisionDeliverySQLiteOpenV1(t, f)
	decisionDeliverySQLiteAppendV1(t, s, f, 0, 11)
	e := f.events[11]
	h := TaskParallelHeadV2{Sequence: e.Seq - 1, Hash: e.PrevHash}
	injected := errors.New("test-only acknowledgement loss after actual commit")
	r, err := s.appendTaskParallelDecisionDeliveryV1(ctx, h, decisionDeliverySQLiteDraft(e), e.EventID, f.definition, func() error { return injected })
	if !errors.Is(err, ErrTaskParallelCommitUnconfirmedV2) || !errors.Is(err, injected) || r.Confirmed || r.ReadbackHead != (TaskParallelHeadV2{}) || !equalTaskParallelEventV2(r.Attempted, e) {
		t.Fatalf("invalid actual unknown receipt: %v", err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	childCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(childCtx, exe, "-test.run=^TestTaskParallelDecisionDeliverySQLiteCommitUnknownV1$", "-test.v")
	cmd.Env = []string{"HOME=" + filepath.Dir(path), "TMPDIR=" + filepath.Dir(path), "PATH=/usr/bin:/bin", "CAIRN_DECISION_DELIVERY_SQLITE_CHILD=cold-only", "CAIRN_DECISION_DELIVERY_SQLITE_PATH=" + path, "CAIRN_DECISION_DELIVERY_SQLITE_HASH=" + e.EventHash}
	out, err := cmd.CombinedOutput()
	if err != nil || cmd.ProcessState == nil || cmd.ProcessState.Pid() == os.Getpid() || !strings.Contains(string(out), fmt.Sprintf("COLD_DECISION_DELIVERY:%d:%s", cmd.ProcessState.Pid(), e.EventHash)) {
		t.Fatalf("independent cold reader failed: %v %s", err, out)
	}
	t.Logf("actual committed writer reservation cold-confirmed by distinct pid %d without replay", cmd.ProcessState.Pid())
	again, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if _, err = again.AppendTaskParallelDecisionDeliveryV1(ctx, h, decisionDeliverySQLiteDraft(e), e.EventID+"_retry", f.definition); !errors.Is(err, workflow.ErrConflict) {
		t.Fatalf("stale original claim not rejected: %v", err)
	}
	decisionDeliverySQLiteAssertHeadV1(t, again, f, 12)
}

// decisionDeliverySQLiteOldV2V1 构造真实旧纯领域声明，保留原 schema2 编码和同一领取身份。
func decisionDeliverySQLiteOldV2V1(t *testing.T, f decisionDeliverySQLiteFixtureV1) (workflow.Event, workflow.Event) {
	t.Helper()
	p := f.created.TaskParallelCreatedPayloadV2
	p.PlanMode = workflow.TaskParallelPlanMode
	wid, err := workflow.TaskParallelWorkflowIDV2(p.ReviewedPlanDigest, p.Definition.Artifact.SHA256, p.BaseConfigFingerprint, 4)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := workflow.EncodeTaskParallelPayloadV2(p)
	if err != nil {
		t.Fatal(err)
	}
	e, err := workflow.NewTaskParallelEventV2(workflow.EventDraft{WorkflowID: wid, WorkspaceHash: f.events[0].WorkspaceHash, Type: workflow.TaskParallelCreatedV2, OccurredAt: f.events[0].OccurredAt, Payload: raw}, "old_created", 1, workflow.GenesisHash)
	if err != nil {
		t.Fatal(err)
	}
	old, err := workflow.ProjectTaskParallelV2([]workflow.Event{e}, f.definition)
	if err != nil {
		t.Fatal(err)
	}
	var newWave workflow.TaskParallelDecisionDeliveryWavePayloadV1
	if err = json.Unmarshal(f.events[1].Payload, &newWave); err != nil {
		t.Fatal(err)
	}
	wave := newWave.TaskParallelWavePayloadV2
	wave.ClaimDigest, err = old.WaveDigestV2(wave)
	if err != nil {
		t.Fatal(err)
	}
	raw, err = workflow.EncodeTaskParallelPayloadV2(wave)
	if err != nil {
		t.Fatal(err)
	}
	b, err := workflow.NewTaskParallelEventV2(workflow.EventDraft{WorkflowID: wid, WorkspaceHash: f.events[0].WorkspaceHash, Type: workflow.TaskParallelWaveClaimedV2, OccurredAt: f.events[1].OccurredAt, Payload: raw}, "old_wave", 2, e.EventHash)
	if err != nil {
		t.Fatal(err)
	}
	return e, b
}

func TestTaskParallelDecisionDeliverySQLiteMixedReservationV1(t *testing.T) {
	ctx := context.Background()
	f := makeDecisionDeliverySQLiteFixtureV1(t)
	oldCreated, oldWave := decisionDeliverySQLiteOldV2V1(t, f)
	for _, newFirst := range []bool{false, true} {
		t.Run(fmt.Sprintf("new_first_%t", newFirst), func(t *testing.T) {
			_, s := decisionDeliverySQLiteOpenV1(t, f)
			addOld := func(e workflow.Event) error {
				r, err := s.AppendTaskParallelV2(ctx, TaskParallelHeadV2{Sequence: e.Seq - 1, Hash: e.PrevHash}, decisionDeliverySQLiteDraft(e), e.EventID, f.definition)
				if err == nil && (!r.Confirmed || !equalTaskParallelEventV2(r.Attempted, e)) {
					t.Fatal("old original row changed")
				}
				return err
			}
			if newFirst {
				decisionDeliverySQLiteAppendV1(t, s, f, 0, 2)
				if err := addOld(oldCreated); err != nil {
					t.Fatal(err)
				}
				if err := addOld(oldWave); !errors.Is(err, workflow.ErrConflict) {
					t.Fatalf("old conflicting Run not rejected: %v", err)
				}
				decisionDeliverySQLiteAssertHeadV1(t, s, f, 2)
			} else {
				if err := addOld(oldCreated); err != nil {
					t.Fatal(err)
				}
				if err := addOld(oldWave); err != nil {
					t.Fatal(err)
				}
				decisionDeliverySQLiteAppendV1(t, s, f, 0, 1)
				e := f.events[1]
				if _, err := s.AppendTaskParallelDecisionDeliveryV1(ctx, TaskParallelHeadV2{Sequence: 1, Hash: e.PrevHash}, decisionDeliverySQLiteDraft(e), e.EventID, f.definition); !errors.Is(err, workflow.ErrConflict) {
					t.Fatalf("new conflicting Run not rejected: %v", err)
				}
				decisionDeliverySQLiteAssertHeadV1(t, s, f, 1)
			}
			old, err := s.ReadTaskParallelV2(ctx, oldCreated.WorkflowID, f.definition)
			expected := 1
			if !newFirst {
				expected = 2
			}
			if err != nil || len(old.Events) != expected || !equalTaskParallelEventV2(old.Events[0], oldCreated) || expected == 2 && !equalTaskParallelEventV2(old.Events[1], oldWave) {
				t.Fatalf("old schema2 bytes changed: %v", err)
			}
			generic, err := s.HasTaskParallelRunReservationV2(ctx, f.events[0].WorkspaceHash, "run_fixture_a")
			exact, err2 := s.HasTaskParallelDecisionDeliveryRunReservationV1(ctx, f.events[0].WorkspaceHash, "run_fixture_a")
			if err != nil || err2 != nil || !generic || exact != newFirst {
				t.Fatalf("mixed selected owner mismatch: %v %v", err, err2)
			}
		})
	}
}

func TestTaskParallelDecisionDeliverySQLiteCorruptRowsV1(t *testing.T) {
	ctx := context.Background()
	f := makeDecisionDeliverySQLiteFixtureV1(t)
	for _, tc := range []struct{ name, sql string }{
		{"text_payload", "UPDATE workflow_events SET payload_json=CAST(payload_json AS TEXT) WHERE seq=2"},
		{"noncanonical_utc", "UPDATE workflow_events SET occurred_at=replace(occurred_at,'Z','+00:00') WHERE seq=2"},
		{"missing_claim_hash", "UPDATE workflow_events SET event_hash=prev_hash WHERE seq=2"},
		{"foreign_schema", "UPDATE workflow_events SET schema_version=4 WHERE seq=2"},
		{"foreign_workspace", "UPDATE workflow_events SET workspace_hash='foreign' WHERE seq=2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, s := decisionDeliverySQLiteOpenV1(t, f)
			decisionDeliverySQLiteAppendV1(t, s, f, 0, 2)
			if _, err := s.db.ExecContext(ctx, tc.sql); err != nil {
				t.Fatal(err)
			}
			wh, id := f.events[0].WorkspaceHash, f.events[0].WorkflowID
			if yes, err := s.HasTaskParallelRunReservationV2(ctx, wh, "run_fixture_a"); err == nil || yes {
				t.Fatal("generic negative admission silently skipped damaged schema5")
			}
			if yes, err := s.HasTaskParallelDecisionDeliveryRunReservationV1(ctx, wh, "run_fixture_a"); err == nil || yes {
				t.Fatal("new negative admission silently skipped damaged schema5")
			}
			if _, err := s.ReadTaskParallelDecisionDeliveryV1(ctx, id, f.definition); err == nil {
				t.Fatal("damaged new owner accepted")
			}
			e := f.events[2]
			if r, err := s.AppendTaskParallelDecisionDeliveryV1(ctx, TaskParallelHeadV2{Sequence: 2, Hash: e.PrevHash}, decisionDeliverySQLiteDraft(e), e.EventID, f.definition); err == nil || r.Confirmed {
				t.Fatal("damaged chain appended")
			}
			var count int
			if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM workflow_events").Scan(&count); err != nil || count != 2 {
				t.Fatalf("unexpected row after rejection: %v", err)
			}
		})
	}
}

func TestTaskParallelDecisionDeliverySQLiteDurabilityAndGenericV1(t *testing.T) {
	ctx := context.Background()
	f := makeDecisionDeliverySQLiteFixtureV1(t)
	_, s := decisionDeliverySQLiteOpenV1(t, f)
	e := f.events[0]
	if _, err := s.db.ExecContext(ctx, "PRAGMA synchronous=OFF"); err != nil {
		t.Fatal(err)
	}
	if r, err := s.AppendTaskParallelDecisionDeliveryV1(ctx, TaskParallelHeadV2{Hash: workflow.GenesisHash}, decisionDeliverySQLiteDraft(e), e.EventID, f.definition); err == nil || r.Confirmed {
		t.Fatal("weak durability admitted")
	}
	if _, err := s.ReadTaskParallelDecisionDeliveryV1(ctx, e.WorkflowID, f.definition); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("unexpected write under weak sync: %v", err)
	}
	if _, err := s.db.ExecContext(ctx, "PRAGMA synchronous=FULL"); err != nil {
		t.Fatal(err)
	}
	decisionDeliverySQLiteAppendV1(t, s, f, 0, 2)
	// 旧普通 StepStarted 也不能抢占已持久领取的新世代 Run 或创建身份。
	legacyCreated, err := json.Marshal(workflow.RunCreatedPayload{Steps: []workflow.StepSpec{{ID: "legacy", Index: 0, Kind: workflow.StepKindExecute}}, PlanSHA256: decisionDeliverySQLiteSHA("old-plan"), ConfigFingerprint: decisionDeliverySQLiteSHA("old-cfg"), AuthorizationSource: "user"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Append(ctx, 0, workflow.EventDraft{WorkflowID: "legacy-fixture", WorkspaceHash: e.WorkspaceHash, Type: workflow.EventRunCreated, OccurredAt: e.OccurredAt, Payload: legacyCreated}); err != nil {
		t.Fatal(err)
	}
	for _, p := range []workflow.StepStartedPayload{{StepID: "legacy", RunID: "run_fixture_a"}, {StepID: "legacy", CreationEventID: "creation_b"}} {
		raw, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = s.Append(ctx, 1, workflow.EventDraft{WorkflowID: "legacy-fixture", WorkspaceHash: e.WorkspaceHash, Type: workflow.EventStepStarted, OccurredAt: e.OccurredAt, Payload: raw}); !errors.Is(err, workflow.ErrConflict) {
			t.Fatalf("generic old StepStarted reservation rejection: %v", err)
		}
	}
	decisionDeliverySQLiteAssertHeadV1(t, s, f, 2)
}
