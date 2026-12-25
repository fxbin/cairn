// 纯 schema5 领域声明回归；不创建 Task、Run、数据库或网络。
package workflow

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
	"slices"
	"strings"
	"testing"
	"time"
)

type decisionDeliveryDomainFixtureV1 struct {
	definition []byte
	created    TaskParallelDecisionDeliveryCreatedPayloadV1
	events     []Event
}

func decisionDeliveryDomainSHA(s string) string {
	return fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(s)))
}
func decisionDeliveryDomainBare(s string) string {
	return strings.TrimPrefix(decisionDeliveryDomainSHA(s), "sha256:")
}
func decisionDeliveryDomainAnchor(s string, n uint64) RunAnchor {
	return RunAnchor{Sequence: n, EventHash: decisionDeliveryDomainBare(s)}
}
func decisionDeliveryDomainRef(s string) contract.Ref {
	return contract.Ref{SHA256: decisionDeliveryDomainSHA(s), Bytes: int64(len(s)), MediaType: "application/json"}
}
func decisionDeliveryDomainDraft(e Event) EventDraft {
	return EventDraft{WorkflowID: e.WorkflowID, WorkspaceHash: e.WorkspaceHash, Type: e.Type, OccurredAt: e.OccurredAt, Payload: e.Payload}
}
func makeDecisionDeliveryDomainFixtureV1(t *testing.T) decisionDeliveryDomainFixtureV1 {
	t.Helper()
	wh := decisionDeliveryDomainSHA("isolated workspace")
	accept, err := contract.NewAcceptanceContract([]contract.AcceptanceCriterion{{ID: "fixture", Statement: "Inspect the synthetic fixture", Required: true, Checks: []string{"verify"}}})
	if err != nil {
		t.Fatal(err)
	}
	def, err := NewTaskParallelDefinitionV2(wh, DefinitionDraft{
		ID: DefinitionID(TaskParallelPlanDefinitionPrefix + "task_fixture"), Name: "Decision delivery SQLite declarations", Verification: &accept,
		Nodes: []Node{
			{ID: "research-a", Kind: StepKindExecute, Prompt: "State a fixture question", ReadOnly: true, MaxAttempts: 1},
			{ID: "research-b", Kind: StepKindExecute, Prompt: "Inspect fixture context", ReadOnly: true, MaxAttempts: 1},
			{ID: "worker", Kind: StepKindExecute, Prompt: "Work on the synthetic fixture", MaxAttempts: 1, Inputs: []string{"research-a", "research-b"}},
			{ID: "program", Kind: StepKindVerify, MaxAttempts: 1, Inputs: []string{"worker"}},
			{ID: "review", Kind: StepKindReview, MaxAttempts: 1},
			{ID: "accept", Kind: StepKindAccept, MaxAttempts: 1},
		},
	}, 1, TaskParallelBudgetsV2{ResearchA: 1, ResearchB: 1, Worker: 1, Review: 1})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(def)
	if err != nil {
		t.Fatal(err)
	}
	c := TaskParallelDecisionDeliveryCreatedPayloadV1{
		TaskParallelCreatedPayloadV2: TaskParallelCreatedPayloadV2{
			PlanMode: TaskParallelDecisionDeliveryModeV1, TaskID: "task_fixture", AuthorizedRevision: 1, PreparedRevision: 2,
			ReviewedPlanDigest: decisionDeliveryDomainSHA("plan"), GoalID: "task_goal", GoalRevision: 1, GoalSequenceDigest: decisionDeliveryDomainSHA("goal"),
			HostLaunch:       HostLaunchRecordV1{LaunchSHA256: decisionDeliveryDomainSHA("host"), PreparedRevision: 2},
			Definition:       DefinitionRef{ID: def.ID, Revision: 1, Artifact: decisionDeliveryDomainRef(string(raw))},
			AcceptanceDigest: accept.Digest, BaseConfigFingerprint: decisionDeliveryDomainSHA("config"),
			EffectiveConfigs:    TaskParallelConfigFingerprintsV2{ResearchA: decisionDeliveryDomainSHA("research-a config"), ResearchB: decisionDeliveryDomainSHA("research-b config"), Worker: decisionDeliveryDomainSHA("worker config"), Program: decisionDeliveryDomainSHA("program config"), Review: decisionDeliveryDomainSHA("review config")},
			AuthorizationSource: TaskWorkflowAuthorization,
		},
		Delivery:           TaskParallelDecisionDeliveryBindingV1{Version: 1, StateScopeHash: decisionDeliveryDomainSHA("state"), ProviderReviewDigest: decisionDeliveryDomainSHA("provider review declaration"), DispatchCap: 3},
		LaunchReviewDigest: decisionDeliveryDomainSHA("exact launch review declaration"),
	}
	wid, err := TaskParallelDecisionDeliveryWorkflowIDV1(c.IdentityV1(wh))
	if err != nil {
		t.Fatal(err)
	}
	c.ExecutionDigest, err = TaskParallelDecisionDeliveryExecutionDigestV1(wid, wh, c)
	if err != nil {
		t.Fatal(err)
	}
	f := decisionDeliveryDomainFixtureV1{definition: raw, created: c}
	var s *TaskParallelDecisionDeliverySnapshotV1
	at := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	add := func(kind EventType, p any) {
		t.Helper()
		seq := uint64(len(f.events) + 1)
		prev := GenesisHash
		if len(f.events) > 0 {
			prev = f.events[len(f.events)-1].EventHash
		}
		payload, err := EncodeTaskParallelPayloadV2(p)
		if err != nil {
			t.Fatal(err)
		}
		e, err := NewTaskParallelDecisionDeliveryEventV1(EventDraft{WorkflowID: wid, WorkspaceHash: wh, Type: kind, OccurredAt: at.Add(time.Duration(seq) * time.Second), Payload: payload}, fmt.Sprintf("delivery_event_%02d", seq), seq, prev)
		if err != nil {
			t.Fatalf("construct %d: %v", seq, err)
		}
		f.events = append(f.events, e)
		s, err = ProjectTaskParallelDecisionDeliveryV1(f.events, raw)
		if err != nil {
			t.Fatalf("project %d: %v", seq, err)
		}
	}
	add(TaskParallelDecisionDeliveryCreatedV1, c)
	observation := decisionDeliveryDomainSHA("observation")
	claims := []TaskParallelClaimV2{
		{StepID: "research-a", Attempt: 1, RunID: "run_fixture_a", CreationEventID: "creation_a", SessionID: "session_a", ConfigFingerprint: c.EffectiveConfigs.ResearchA, Allowance: 1, Dependencies: []TaskParallelDependencyV2{}},
		{StepID: "research-b", Attempt: 1, RunID: "run_fixture_b", CreationEventID: "creation_b", SessionID: "session_b", ConfigFingerprint: c.EffectiveConfigs.ResearchB, Allowance: 1, Dependencies: []TaskParallelDependencyV2{}},
	}
	wave := TaskParallelDecisionDeliveryWavePayloadV1{TaskParallelWavePayloadV2: TaskParallelWavePayloadV2{AttachedRevision: 3, WorkspaceObservation: observation, Claims: claims}, ExecutionDigest: c.ExecutionDigest}
	wave.ClaimDigest, err = s.WaveDigestV1(wave)
	if err != nil {
		t.Fatal(err)
	}
	add(TaskParallelDecisionDeliveryWaveClaimedV1, wave)
	bind := func(claim TaskParallelClaimV2, hash string) {
		add(TaskParallelDecisionDeliveryRunBoundV1, TaskParallelDecisionDeliveryBoundPayloadV1{
			TaskParallelBoundPayloadV2: TaskParallelBoundPayloadV2{ClaimEventHash: hash, StepID: claim.StepID, Attempt: 1, RunID: claim.RunID, CreationEventID: claim.CreationEventID, SessionID: claim.SessionID, WorkspaceHash: wh, ConfigFingerprint: claim.ConfigFingerprint, CreationAnchor: decisionDeliveryDomainAnchor("created "+claim.StepID, 1)}, ExecutionDigest: c.ExecutionDigest,
		})
	}
	dispatch := func(claim TaskParallelClaimV2, ch, prompt string) {
		add(TaskParallelDecisionDeliveryDispatchPinnedV1, TaskParallelDecisionDeliveryDispatchPayloadV1{
			ExecutionDigest: c.ExecutionDigest, StepID: claim.StepID, RunID: claim.RunID, ClaimEventHash: ch, CreationAnchor: decisionDeliveryDomainAnchor("created "+claim.StepID, 1),
			ModelRequestStarted: decisionDeliveryDomainAnchor("request "+claim.StepID, 4), TurnID: domain.TurnID("turn_" + claim.StepID), AttemptID: domain.AttemptID("attempt_" + claim.StepID), RequestOrdinal: 1,
			UserPromptSHA256: decisionDeliveryDomainSHA(prompt), LogicalRequestSHA256: decisionDeliveryDomainSHA("logical " + claim.StepID), HTTPBodySHA256: decisionDeliveryDomainSHA("wire " + claim.StepID),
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
		ref := decisionDeliveryDomainRef("unique output " + claim.StepID)
		add(TaskParallelDecisionDeliveryRootObservedV1, TaskParallelDecisionDeliveryRootObservedPayloadV1{
			TaskParallelObservedPayloadV2: TaskParallelObservedPayloadV2{ClaimEventHash: rootClaimHash, StepID: claim.StepID, Attempt: 1, RunID: claim.RunID, State: StepSucceeded, RunHead: decisionDeliveryDomainAnchor("terminal "+claim.StepID, 9), ModelRequests: 1, Output: &ref, WorkspaceObservation: observation},
			ExecutionDigest:               c.ExecutionDigest, DispatchEventHash: s.Dispatches[claim.StepID].EventHash, ResponseAnchor: decisionDeliveryDomainAnchor("response "+claim.StepID, 5),
			PhysicalReceiptRef: decisionDeliveryDomainRef("unique receipt " + claim.StepID), OutputTextSHA256: decisionDeliveryDomainSHA(text), OutputTextBytes: int64(len(text)),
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
	add(TaskParallelDecisionDeliveryQuestionV1, TaskParallelDecisionDeliveryQuestionPayloadV1{ExecutionDigest: c.ExecutionDigest, Source: source, Question: question})
	add(TaskParallelDecisionDeliveryProposalV1, TaskParallelDecisionDeliveryProposalPayloadV1{ExecutionDigest: c.ExecutionDigest, SourceDigest: sd, PriorEventHash: s.HeadHash, Proposal: WorkerDecisionHandoffProposalV1{Text: "fixture-old-choice", Rationale: "Initial synthetic proposal"}})
	add(TaskParallelDecisionDeliverySupersessionV1, TaskParallelDecisionDeliveryProposalPayloadV1{ExecutionDigest: c.ExecutionDigest, SourceDigest: sd, PriorEventHash: s.HeadHash, Proposal: WorkerDecisionHandoffProposalV1{Text: "fixture-result", Rationale: "Final synthetic proposal"}})
	prompt, pin, err := s.BuildWriterDeliveryV1(def.Nodes[2].Prompt)
	if err != nil {
		t.Fatal(err)
	}
	deps, err := s.Dependencies("worker")
	if err != nil {
		t.Fatal(err)
	}
	writer := TaskParallelClaimV2{StepID: "worker", Attempt: 1, RunID: "run_fixture_writer", CreationEventID: "creation_writer", SessionID: "session_writer", ConfigFingerprint: c.EffectiveConfigs.Worker, Allowance: 1, Dependencies: deps}
	wave = TaskParallelDecisionDeliveryWavePayloadV1{TaskParallelWavePayloadV2: TaskParallelWavePayloadV2{AttachedRevision: 3, WorkspaceObservation: observation, Claims: []TaskParallelClaimV2{writer}}, ExecutionDigest: c.ExecutionDigest, Delivery: &pin}
	wave.ClaimDigest, err = s.WaveDigestV1(wave)
	if err != nil {
		t.Fatal(err)
	}
	add(TaskParallelDecisionDeliveryWaveClaimedV1, wave)
	writerHash := s.HeadHash
	bind(writer, writerHash)
	dispatch(writer, writerHash, prompt)
	args, err := WorkerDecisionDeliveryPatchArgumentsV1()
	if err != nil {
		t.Fatal(err)
	}
	ask := decisionDeliveryDomainAnchor("writer-ask", 8)
	add(TaskParallelDecisionDeliveryWriterAskObservedV1, TaskParallelDecisionDeliveryWriterAskPayloadV1{
		ExecutionDigest: c.ExecutionDigest, DispatchEventHash: s.Dispatches["worker"].EventHash, RunID: writer.RunID, ClaimEventHash: writerHash, RunHead: ask, ResponseAnchor: decisionDeliveryDomainAnchor("writer-response", 5), Proposed: decisionDeliveryDomainAnchor("writer-proposed", 6), PolicyDecided: decisionDeliveryDomainAnchor("writer-policy", 7), ApprovalRequested: ask,
		PhysicalReceiptRef: decisionDeliveryDomainRef("unique writer receipt"), OperationID: "op_fixture_writer", ToolName: "apply_patch", Fingerprint: decisionDeliveryDomainSHA("fingerprint"), ArgumentsSHA256: decisionDeliveryDomainSHA(string(args)), ArgumentsBytes: int64(len(args)),
	})
	if len(f.events) != 15 || s.WriterAsk == nil || len(s.Dispatches) != 3 || s.Delivery == nil {
		t.Fatal("incomplete pure fixture")
	}
	return f
}

// TestTaskParallelDecisionDeliveryDomainIsolationV1 重放所有原声明前缀，严格拒绝改变来源、领取和尾路径的候选。
func TestTaskParallelDecisionDeliveryDomainIsolationV1(t *testing.T) {
	f := makeDecisionDeliveryDomainFixtureV1(t)
	for i := 1; i <= 15; i++ {
		s, err := ProjectTaskParallelDecisionDeliveryV1(f.events[:i], f.definition)
		if err != nil || s.HeadSeq != uint64(i) {
			t.Fatalf("prefix %d: %v", i, err)
		}
		if i == 1 {
			if !slices.Equal(s.ReadyNodes, []string{"research-a", "research-b"}) {
				t.Fatal("root readiness")
			}
		} else if i == 11 {
			if !slices.Equal(s.ReadyNodes, []string{"worker"}) {
				t.Fatal("selected writer readiness")
			}
		} else if len(s.ReadyNodes) != 0 {
			t.Fatal("unearned readiness", i)
		}
	}
	s, err := ProjectTaskParallelDecisionDeliveryV1(f.events, f.definition)
	if err != nil || s.WriterAsk == nil || s.Nodes[2].State != TaskParallelBoundV2 || s.Nodes[2].Output != nil || s.Nodes[2].RunHead != nil || len(s.Dispatches) != 3 || s.Nodes[3].Claim != nil || s.Nodes[4].Claim != nil || s.Nodes[5].Claim != nil {
		t.Fatal("ask is not success", err)
	}
	claims, slots, err := TaskParallelDecisionDeliveryReservationsV1(f.events)
	if err != nil || len(claims) != 3 || len(slots) != 1 || slots[0] != s.Delivery.Slot {
		t.Fatal("reservation identity", err)
	}
	if _, err := ProjectTaskParallelV2(f.events, f.definition); err == nil {
		t.Fatal("legacy codec admitted new mode")
	}
	if _, err := ProjectTaskParallelDecisionDeliveryV1(f.events, append(slices.Clone(f.definition), ' ')); err == nil {
		t.Fatal("definition artifact drift")
	}
	before, _ := ProjectTaskParallelDecisionDeliveryV1(f.events[:11], f.definition)
	prompt, pin, err := before.BuildWriterDeliveryV1("Exact independent root context")
	if err != nil || !strings.Contains(prompt, "fixture-result") || strings.Contains(prompt, "fixture-old-choice") || pin.SelectedD2EventHash != f.events[10].EventHash || pin.PromptSHA256 != decisionDeliveryDomainSHA(prompt) {
		t.Fatal("canonical selected D2", err)
	}
	if _, _, err = s.BuildWriterDeliveryV1("late"); err == nil {
		t.Fatal("late or replayed delivery")
	}
	reject := func(name string, seq int, mutate func(any)) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			old := f.events[seq-1]
			v, e := decisionDeliveryDecodeEventV1(old)
			if e != nil {
				t.Fatal(e)
			}
			mutate(v)
			raw, e := EncodeTaskParallelPayloadV2(v)
			if e != nil {
				t.Fatal(e)
			}
			d := decisionDeliveryDomainDraft(old)
			d.Payload = raw
			event, e := NewTaskParallelDecisionDeliveryEventV1(d, old.EventID, old.Seq, old.PrevHash)
			if e != nil {
				return
			}
			prefix := append(slices.Clone(f.events[:seq-1]), event)
			if _, e = ProjectTaskParallelDecisionDeliveryV1(prefix, f.definition); e == nil {
				t.Fatal("accepted altered typed event")
			}
			if _, _, e = TaskParallelDecisionDeliveryReservationsV1(prefix); e == nil {
				t.Fatal("reservation path accepted altered typed event")
			}
		})
	}
	reject("creator_mode", 1, func(v any) { v.(*TaskParallelDecisionDeliveryCreatedPayloadV1).PlanMode = TaskParallelPlanMode })
	reject("launch_review_drift", 1, func(v any) {
		v.(*TaskParallelDecisionDeliveryCreatedPayloadV1).LaunchReviewDigest = decisionDeliveryDomainSHA("other launch review")
	})
	reject("launch_review_missing", 1, func(v any) { v.(*TaskParallelDecisionDeliveryCreatedPayloadV1).LaunchReviewDigest = "" })
	reject("root_cap", 2, func(v any) { v.(*TaskParallelDecisionDeliveryWavePayloadV1).Claims[0].Allowance = 2 })
	reject("foreign_dispatch", 5, func(v any) { v.(*TaskParallelDecisionDeliveryDispatchPayloadV1).RunID = "run_foreign" })
	reject("duplicate_dispatch", 6, func(v any) {
		x := v.(*TaskParallelDecisionDeliveryDispatchPayloadV1)
		var prior TaskParallelDecisionDeliveryDispatchPayloadV1
		_ = json.Unmarshal(f.events[4].Payload, &prior)
		*x = prior
	})
	reject("root_ungrounded_response", 7, func(v any) { v.(*TaskParallelDecisionDeliveryRootObservedPayloadV1).ResponseAnchor.Sequence = 1 })
	reject("question_drift", 9, func(v any) { v.(*TaskParallelDecisionDeliveryQuestionPayloadV1).Question = "Other question?" })
	reject("D1_wrong_text", 10, func(v any) { v.(*TaskParallelDecisionDeliveryProposalPayloadV1).Proposal.Text = "other" })
	reject("D2_stale", 11, func(v any) { v.(*TaskParallelDecisionDeliveryProposalPayloadV1).PriorEventHash = f.events[8].EventHash })
	reject("writer_old_D1", 12, func(v any) {
		v.(*TaskParallelDecisionDeliveryWavePayloadV1).Delivery.SelectedD2EventHash = f.events[9].EventHash
	})
	reject("writer_foreign_slot", 12, func(v any) {
		v.(*TaskParallelDecisionDeliveryWavePayloadV1).Delivery.Slot.StateScopeHash = decisionDeliveryDomainSHA("foreign")
	})
	reject("writer_wire_prompt", 14, func(v any) {
		v.(*TaskParallelDecisionDeliveryDispatchPayloadV1).UserPromptSHA256 = decisionDeliveryDomainSHA("different prompt")
	})
	reject("writer_wrong_args", 15, func(v any) {
		v.(*TaskParallelDecisionDeliveryWriterAskPayloadV1).ArgumentsSHA256 = decisionDeliveryDomainSHA("other args")
	})
	reject("writer_wrong_tool", 15, func(v any) { v.(*TaskParallelDecisionDeliveryWriterAskPayloadV1).ToolName = "exec_command" })
	reject("writer_receipt_reuse", 15, func(v any) {
		var r TaskParallelDecisionDeliveryRootObservedPayloadV1
		_ = json.Unmarshal(f.events[6].Payload, &r)
		v.(*TaskParallelDecisionDeliveryWriterAskPayloadV1).PhysicalReceiptRef = r.PhysicalReceiptRef
	})
	last := f.events[14]
	d := decisionDeliveryDomainDraft(last)
	d.Type = TaskParallelFinishedV2
	if _, e := NewTaskParallelDecisionDeliveryEventV1(d, "additional_tail", 16, last.EventHash); e == nil {
		t.Fatal("accepted tail after pending Ask")
	}
}
