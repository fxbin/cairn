// [INPUT]: 脚本模型、无工具及自定义工具环境、内存 Journal 与显式宿主角色。
// [OUTPUT]: 验证无编码工具时的模型请求、运行终态和历史回放。
// [POS]: 仅验证执行引擎的角色注入，模型输出为预设值。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package agent

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/fxbin/cairn/internal/adapters/journal/memory"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
	"github.com/fxbin/cairn/internal/ports"
)

func TestRunWithHostRoleWithoutCodingTools(t *testing.T) {
	for _, role := range []string{"个人助手", "自动化工作流"} {
		t.Run(role, func(t *testing.T) {
			ctx := context.Background()
			journal := memory.New()
			id := domain.NewRunID()
			for i, ev := range []domain.EventDraft{
				{RunID: id, WorkspaceHash: "fixture", Type: domain.EventRunCreated, Payload: json.RawMessage(`{"task":"整理日程","workspace":"/fixture"}`)},
				{RunID: id, WorkspaceHash: "fixture", Type: domain.EventRunStarted},
			} {
				if _, err := journal.Append(ctx, uint64(i), ev); err != nil {
					t.Fatal(err)
				}
			}
			provider := &scriptedProvider{scripts: [][]ports.ModelEvent{{{Kind: ports.TextDelta, Text: "完成"}, {Kind: ports.Done}}}}
			loop := NewLoop(journal, provider, "fixture", role, TextEnvironment(roleObservation{}))
			loop.MaxTurns = 1
			result, err := loop.Run(ctx, RunInput{RunID: id, Task: "整理日程", WorkspaceHash: "fixture"})
			if err != nil || result.Response != "完成" || len(provider.requests) != 1 {
				t.Fatalf("invalid result %v %v", result, err)
			}
			req := provider.requests[0]
			if len(req.Tools) != 0 || len(req.Messages) != 2 || req.Messages[0].Role != "system" || req.Messages[0].Content != role || req.Messages[1].Content != "整理日程" {
				t.Fatalf("unexpected request %#v", req)
			}
			events, err := journal.Load(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			projected, err := domain.Replay(events)
			if err != nil || projected.State != domain.RunCompleted {
				t.Fatalf("replay: %v, %v", projected.State, err)
			}
		})
	}
}

// roleObservation 只描述宿主快照，不提供工具、改写或命令授权。
type roleObservation struct{ err error }

func (o roleObservation) Observation() (string, error) {
	return fmt.Sprintf("sha256:%x", sha256.Sum256([]byte("fixture"))), o.err
}

func TestTextEnvironmentRefusesToolBeforeStart(t *testing.T) {
	ctx := context.Background()
	journal := memory.New()
	id := domain.NewRunID()
	appendInitialRunningEvents(t, journal, id, "answer")
	provider := &scriptedProvider{scripts: [][]ports.ModelEvent{
		{{Kind: ports.ToolCallEvent, ToolCall: &ports.ToolCall{ID: "unexpected", Name: "read_file", Arguments: json.RawMessage(`{"path":"input.txt"}`)}}, {Kind: ports.Done}},
		{{Kind: ports.TextDelta, Text: "no access"}, {Kind: ports.Done}},
	}}
	loop := NewLoop(journal, provider, "fake", "helper", TextEnvironment(roleObservation{}))
	loop.MaxTurns = 2
	loop.MaxToolCalls = 1
	result, err := loop.Run(ctx, RunInput{RunID: id, Task: "answer", WorkspaceHash: "workspace"})
	if err != nil || result.Response != "no access" {
		t.Fatalf("result %v err %v", result, err)
	}
	events, err := journal.Load(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if countEvent(events, domain.EventVerificationFinished) != 1 || countEvent(events, domain.EventOperationStarted) != 0 || countEvent(events, domain.EventOperationFailed) != 1 || countEvent(events, domain.EventPolicyDecided) != 1 {
		t.Fatal("tool proposal did not fail closed")
	}
	for _, e := range events {
		if e.Type == domain.EventVerificationFinished {
			var payload domain.VerificationFinishedPayload
			if json.Unmarshal(e.Payload, &payload) != nil || payload.OK {
				t.Fatal("unearned verification")
			}
		}
	}
}

func TestTextEnvironmentRequiresObservationAndRejectsCodingPrivileges(t *testing.T) {
	provider := &scriptedProvider{}
	loop := NewLoop(memory.New(), provider, "fake", "", TextEnvironment(nil))
	if _, err := loop.Run(context.Background(), RunInput{RunID: domain.NewRunID(), Task: "answer", WorkspaceHash: "scope"}); err == nil || len(provider.requests) != 0 {
		t.Fatal("missing observer reached provider")
	}
	failure := errors.New("snapshot unavailable")
	loop.VerificationWorkspace = roleObservation{err: failure}
	if _, err := loop.verificationObservation(); !errors.Is(err, failure) {
		t.Fatal("observation failure lost")
	}
	if _, err := loop.planPatch(nil); err == nil {
		t.Fatal("non-file environment planned a patch")
	}
	if _, err := loop.decideVerification(nil, "", 0, ""); err == nil {
		t.Fatal("missing verifier was authorized")
	}
	loop.Verification = []VerificationCommand{{ID: "check"}}
	if err := loop.validateEnvironment(); err == nil {
		t.Fatal("verification silently accepted")
	}
}

// agendaHost 只认识一个读取操作。它不实现补丁或命令验证端口。
type agendaHost struct {
	textOnly
	calls int
}

func (*agendaHost) Specs() []ports.ToolSpec {
	return []ports.ToolSpec{{Name: "agenda", Parameters: json.RawMessage(`{"type":"object"}`)}}
}

func (a *agendaHost) Decide(name string, raw json.RawMessage) (AuthorizationDecision, error) {
	if name != "agenda" || string(raw) != "{}" {
		return a.textOnly.Decide(name, raw)
	}
	return AuthorizationDecision{Effect: AuthorizationAllow, RuleID: "agenda_read", Fingerprint: stableFingerprint("agenda_read")}, nil
}

func (a *agendaHost) Execute(context.Context, string, json.RawMessage) contract.ToolResult {
	a.calls++
	return contract.ToolResult{OK: true, Code: "ok", Preview: "meeting at noon"}
}

func TestNonFileToolAcrossResume(t *testing.T) {
	ctx := context.Background()
	journal := memory.New()
	id := domain.NewRunID()
	appendInitialRunningEvents(t, journal, id, "read agenda")
	closed := domain.NewTurnID()
	for i, ev := range []domain.EventDraft{
		{RunID: id, WorkspaceHash: "workspace", Type: domain.EventTurnOpened, TurnID: &closed},
		{RunID: id, WorkspaceHash: "workspace", Type: domain.EventTurnClosed, TurnID: &closed, Payload: mustJSON(domain.TurnClosedPayload{Outcome: "continue"})},
	} {
		if _, err := journal.Append(ctx, uint64(i+2), ev); err != nil {
			t.Fatal(err)
		}
	}
	host := &agendaHost{}
	provider := &scriptedProvider{scripts: [][]ports.ModelEvent{
		{{Kind: ports.ToolCallEvent, ToolCall: &ports.ToolCall{ID: "agenda1", Name: "agenda", Arguments: json.RawMessage("{}")}}, {Kind: ports.Done}},
		{{Kind: ports.TextDelta, Text: "noon"}, {Kind: ports.Done}},
	}}
	loop := NewLoop(journal, provider, "fake", "assistant", Environment{Tools: host, Gate: host, Observer: roleObservation{}})
	loop.MaxTurns = 3
	loop.MaxToolCalls = 1
	result, err := loop.Resume(ctx, RunInput{RunID: id, WorkspaceHash: "workspace"}, ports.Approval{})
	if err != nil || result.Response != "noon" || host.calls != 1 || len(provider.requests) != 2 {
		t.Fatalf("result=%v err=%v calls=%d", result, err, host.calls)
	}
	req := provider.requests[1]
	if len(req.Tools) != 1 || req.Tools[0].Name != "agenda" || !strings.Contains(req.Messages[len(req.Messages)-1].Content, "meeting at noon") {
		t.Fatal("non-file evidence missing")
	}
	events, err := journal.Load(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	history, err := domain.Replay(events)
	if err != nil || history.State != domain.RunCompleted || countEvent(events, domain.EventOperationStarted) != 1 || countEvent(events, domain.EventOperationSucceeded) != 1 {
		t.Fatalf("replay=%v err=%v", history.State, err)
	}
	for _, message := range loop.contextMessages("agenda", "", "history") {
		if strings.Contains(message.Content, "补丁") || strings.Contains(message.Content, "文件") {
			t.Fatal("coding instructions leaked into generic compaction")
		}
	}
}
