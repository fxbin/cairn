// [INPUT]: 无实际 Run 的固定合成来源声明及规范事实。
// [OUTPUT]: 有界链验证、原 D1 保存及错误 epoch/来源/摘要拒绝。
// [POS]: 纯领域声明测试，不证明实际运行、消费或批准。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package workflow

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
)

func workerDecisionHandoffDomainFixtureV1(t *testing.T) WorkerDecisionHandoffSourceV1 {
	t.Helper()
	pin := func(c string) string { return "sha256:" + strings.Repeat(c, 64) }
	bare := func(c string) string { return strings.Repeat(c, 64) }
	id, err := TaskParallelWorkflowIDV2(pin("1"), pin("2"), pin("3"), 4)
	if err != nil {
		t.Fatal(err)
	}
	return WorkerDecisionHandoffSourceV1{
		WorkspaceHash: pin("4"), StateScopeHash: pin("5"), TaskID: "task_fixture", TaskRevision: 3, WorkflowID: id,
		GoalID: "task_goal", GoalRevision: 1, GoalSequenceDigest: pin("6"), ReviewedPlanDigest: pin("1"), AcceptanceDigest: pin("7"), BaseConfigFingerprint: pin("3"),
		Definition: DefinitionRef{ID: DefinitionID(TaskParallelPlanDefinitionPrefix + "task_fixture"), Revision: 1, Artifact: contract.Ref{SHA256: pin("2"), Bytes: 150, MediaType: "application/json"}},
		HostLaunch: HostLaunchRecordV1{LaunchSHA256: pin("8"), PreparedRevision: 2}, AuthorizedRevision: 1, TotalModelRequests: 4,
		SourceHead: WorkerDecisionHandoffHeadV1{Sequence: 6, Hash: bare("9")}, RootObservation: pin("a"),
		StepID: "research-a", Attempt: 1, RunID: domain.RunID("run_fixture"), CreationEventID: "event_fixture", SessionID: "session_fixture", ConfigFingerprint: pin("b"), ClaimEventHash: bare("c"),
		CreationAnchor: RunAnchor{Sequence: 1, EventHash: bare("d")}, TerminalAnchor: RunAnchor{Sequence: 9, EventHash: bare("e")},
		Output: contract.Ref{SHA256: pin("f"), Bytes: 100, MediaType: "application/json"}, RecipientStepID: "worker", RecipientAttempt: 1,
		QuestionSHA256: fmtWorkerDecisionHandoffSHA("Which fixture?"), QuestionBytes: int64(len("Which fixture?")),
	}
}

func TestWorkerDecisionHandoffV1ExactChain(t *testing.T) {
	src := workerDecisionHandoffDomainFixtureV1(t)
	at := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	head := WorkerDecisionHandoffHeadV1{Hash: GenesisHash}
	var events []WorkerDecisionHandoffEventV1
	for i, draft := range []WorkerDecisionHandoffDraftV1{
		{Source: src, Kind: WorkerDecisionHandoffQuestionKindV1, Question: "Which fixture?", OccurredAt: at},
		{Source: src, Kind: WorkerDecisionHandoffProposalKindV1, Proposal: &WorkerDecisionHandoffProposalV1{Text: "Alpha", Rationale: "First proposal"}, OccurredAt: at.Add(time.Second)},
		{Source: src, Kind: WorkerDecisionHandoffSupersessionKindV1, Proposal: &WorkerDecisionHandoffProposalV1{Text: "Beta", Rationale: "Revised proposal"}, OccurredAt: at.Add(2 * time.Second)},
	} {
		if i == 2 {
			draft.Supersedes = head.Hash
		}
		e, err := NewWorkerDecisionHandoffEventV1(head, draft)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := EncodeWorkerDecisionHandoffEventV1(e)
		if err != nil {
			t.Fatal(err)
		}
		decoded, err := DecodeWorkerDecisionHandoffEventV1(raw)
		if err != nil || decoded.EventHash != e.EventHash {
			t.Fatal("round trip", err)
		}
		events = append(events, decoded)
		head = WorkerDecisionHandoffHeadV1{Sequence: e.Sequence, Hash: e.EventHash}
	}
	v, err := ProjectWorkerDecisionHandoffV1(src, events)
	if err != nil || v.Head != head || v.Question == nil || v.Proposal == nil || v.Supersession == nil ||
		v.Proposal.Draft.Proposal.Text != "Alpha" || v.Supersession.Draft.Proposal.Text != "Beta" || v.Supersession.Draft.Supersedes != v.Proposal.EventHash {
		t.Fatal("exact immutable chain", err)
	}
	if _, err := NewWorkerDecisionHandoffEventV1(head, events[2].Draft); err == nil {
		t.Fatal("fourth fact accepted")
	}
	if _, err := ProjectWorkerDecisionHandoffV1(src, events[1:]); err == nil {
		t.Fatal("missing question accepted")
	}
	foreign := src
	foreign.HostLaunch.LaunchSHA256 = "sha256:" + strings.Repeat("0", 63) + "1"
	if _, err := ProjectWorkerDecisionHandoffV1(foreign, events); err == nil {
		t.Fatal("epoch reused")
	}
	changed := append([]WorkerDecisionHandoffEventV1(nil), events...)
	clone := *changed[1].Draft.Proposal
	clone.Text = "rewrite"
	changed[1].Draft.Proposal = &clone
	if _, err := ProjectWorkerDecisionHandoffV1(src, changed); err == nil {
		t.Fatal("rewritten D1 accepted")
	}
	raw, _ := EncodeWorkerDecisionHandoffEventV1(events[1])
	var obj map[string]any
	_ = json.Unmarshal(raw, &obj)
	obj["authority"] = true
	bad, _ := json.Marshal(obj)
	if _, err := DecodeWorkerDecisionHandoffEventV1(bad); err == nil {
		t.Fatal("unknown authority field accepted")
	}
}

func TestWorkerDecisionHandoffV1SourceAndQuestionReject(t *testing.T) {
	src := workerDecisionHandoffDomainFixtureV1(t)
	if src.Validate() != nil {
		t.Fatal("fixture shape invalid")
	}
	for _, change := range []func(*WorkerDecisionHandoffSourceV1){
		func(s *WorkerDecisionHandoffSourceV1) { s.TaskRevision++ },
		func(s *WorkerDecisionHandoffSourceV1) { s.RecipientStepID = "research-b" },
		func(s *WorkerDecisionHandoffSourceV1) { s.RecipientAttempt = 2 },
		func(s *WorkerDecisionHandoffSourceV1) { s.SourceHead.Sequence = 2 },
		func(s *WorkerDecisionHandoffSourceV1) { s.TerminalAnchor.Sequence = 1 },
		func(s *WorkerDecisionHandoffSourceV1) { s.Output.TruncatedPreview = "x" },
		func(s *WorkerDecisionHandoffSourceV1) { s.Definition.ID = "foreign_definition" },
	} {
		bad := src
		change(&bad)
		if bad.Validate() == nil {
			t.Fatal("foreign source shape accepted")
		}
	}
	q, err := DecodeWorkerDecisionHandoffQuestionV1([]byte(`{"question":"Which fixture?"}`))
	if err != nil || q != "Which fixture?" {
		t.Fatal("canonical question", err)
	}
	for _, bad := range []string{`{"question":"a","question":"b"}`, `{"question":"a","authority":true}`, ` {"question":"a"}`, "unstructured"} {
		if _, err := DecodeWorkerDecisionHandoffQuestionV1([]byte(bad)); err == nil {
			t.Fatal("ambiguous question accepted")
		}
	}
	if _, err := NewWorkerDecisionHandoffEventV1(WorkerDecisionHandoffHeadV1{Hash: GenesisHash}, WorkerDecisionHandoffDraftV1{Source: src, Kind: WorkerDecisionHandoffQuestionKindV1, Question: "Other question", OccurredAt: time.Now().UTC()}); err == nil {
		t.Fatal("foreign question accepted")
	}
}
