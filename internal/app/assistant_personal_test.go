// [INPUT]: 隔离状态根、只读工具调用和模拟模型。
// [OUTPUT]: 验证独立授权、预算、上下文选择、撤回与损坏拒绝。
// [POS]: 经过实际 Boot、Journal 和持久存储。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
	"github.com/fxbin/cairn/internal/ports"
)

type personalScript struct{ requests []ports.ModelRequest }

func (s *personalScript) Stream(ctx context.Context, r ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	s.requests = append(s.requests, r)
	n := len(s.requests)
	if n > len(r.Tools) {
		return (finalProvider{}).Stream(ctx, r, emit)
	}
	if err := emit(ports.ModelEvent{Kind: ports.ToolCallEvent, ToolCall: &ports.ToolCall{ID: domain.NewID("call"), Name: r.Tools[n-1].Name, Arguments: json.RawMessage("{}")}}); err != nil {
		return err
	}
	return emitTestCompletion(emit)
}

func TestPersonalToolsUseExplicitGrantsAndBudgets(t *testing.T) {
	ctx := t.Context()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())
	d, err := SelectAssistant("organizer", "")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	base := withTestProvider(config.Defaults())
	for _, c := range []contract.AgentCapability{"memory", "todo"} {
		entry := PersonalEntry{Text: "private-" + string(c)}
		if c == "memory" {
			entry.Kind = "preference"
		}
		if _, err = (PersonalScope{StateDir: root, Agent: d, Category: c}).Add(entry, 0); err != nil {
			t.Fatal(err)
		}
	}
	access, err := config.ParseAssistantAccess(d, "todo,memory,calendar")
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{"todo,todo", "workspace", "exec_command", "*", "todo,"} {
		if _, err = config.ParseAssistantAccess(d, raw); err == nil {
			t.Fatalf("accepted %q", raw)
		}
	}
	cfg, err := AssistantConfigWithAccess(base, d, access)
	if err != nil || cfg.Budget.MaxToolCalls != 2 {
		t.Fatal("invalid granted budget", err)
	}
	tight := base
	tight.Budget.MaxToolCalls = 1
	limited, err := AssistantConfigWithAccess(tight, d, access)
	if err != nil || limited.Budget.MaxToolCalls != 1 {
		t.Fatal("relaxed explicit tool budget", err)
	}
	scope := AssistantScope{StateDir: root, Config: cfg}
	script := new(personalScript)
	service := Service{NewProvider: func(config.Config) (ports.Provider, error) { return script, nil }}
	first, err := service.AskAssistant(ctx, scope, AssistantMessage{Text: "today"})
	if err != nil || len(script.requests) != 3 {
		t.Fatalf("requests %d: %v", len(script.requests), err)
	}
	request := script.requests[0]
	if len(request.Tools) != 2 || request.Tools[0].Name != "personal_calendar" || request.Tools[1].Name != "personal_todo" {
		t.Fatalf("wrong access %+v", request.Tools)
	}
	before, _ := json.Marshal(request.Messages)
	after, _ := json.Marshal(script.requests[2].Messages)
	if !strings.Contains(string(before), "private-memory") || strings.Contains(string(before), "private-todo") || !strings.Contains(string(after), "private-todo") {
		t.Fatal("incorrect snapshot disclosure")
	}
	sessionRoot, _ := assistantRoot(root)
	dir, hash, err := assistantStorage(sessionRoot, first.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	journal, err := openReadOnlyJournal(dir, hash)
	if err != nil {
		t.Fatal(err)
	}
	defer journal.Close()
	events, err := journal.Load(ctx, first.ID)
	if err != nil {
		t.Fatal(err)
	}
	var started, allowed int
	for _, e := range events {
		if e.Type == domain.EventPolicyDecided {
			allowed++
		}
		if e.Type == domain.EventOperationStarted {
			started++
		}
	}
	if started != 2 || allowed != 2 {
		t.Fatalf("expected 2 gated calls, got %d %d", allowed, started)
	}
	scope.Config, err = AssistantConfig(base, d)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.AskAssistant(ctx, scope, AssistantMessage{SessionID: first.SessionID, Text: "drift"}); !errors.Is(err, ErrConfigDrift) {
		t.Fatal(err)
	}
	if _, err = service.AskAssistant(ctx, scope, AssistantMessage{Text: "fresh"}); err != nil {
		t.Fatal(err)
	}
	fresh := script.requests[3]
	b, _ := json.Marshal(fresh.Messages)
	if len(fresh.Tools) != 0 || strings.Contains(string(b), "private-") {
		t.Fatal("new session leaked old grants")
	}
}

func TestPersonalMemoryScopeAndCorruption(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())
	d, err := SelectAssistant("explorer", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = config.ParseAssistantAccess(d, "todo"); err == nil {
		t.Fatal("role self-authorized")
	}
	root := t.TempDir()
	scope := PersonalScope{StateDir: root, Agent: d, Category: "memory"}
	for _, kind := range []string{"background", "case", "signal", "constraint"} {
		if _, err = scope.Add(PersonalEntry{Kind: kind, Text: "fixture-" + kind, Source: "user observation"}, 0); err != nil {
			t.Fatal(err)
		}
	}
	intent, err := scope.Add(PersonalEntry{Kind: "intent", Text: "non-software"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := AssistantConfigWithAccess(withTestProvider(config.Defaults()), d, []contract.AgentCapability{"memory"})
	if err != nil {
		t.Fatal(err)
	}
	ask := AssistantScope{StateDir: root, Config: cfg}
	r := new(assistantRecorder)
	svc := Service{NewProvider: func(config.Config) (ports.Provider, error) { return r, nil }}
	for i := range 2 {
		if _, err = svc.AskAssistant(t.Context(), ask, AssistantMessage{Text: "explore"}); err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(r.requests[i].Messages)
		text := string(b)
		if strings.Contains(text, "fixture-background") || !strings.Contains(text, "fixture-case") || !strings.Contains(text, "fixture-signal") || strings.Contains(text, "non-software") != (i == 0) {
			t.Fatal("incorrect recall")
		}
		if i == 0 {
			if _, err = scope.Close(intent.ID, true); err != nil {
				t.Fatal(err)
			}
		}
	}
	other := scope
	other.Agent.Instructions = "changed"
	if rows, err := other.List(false); err != nil || len(rows) > 0 {
		t.Fatal("cross-definition access", err)
	}
	dir, file, err := scope.locate()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, file.name())
	if err = os.WriteFile(path, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = scope.Add(PersonalEntry{Kind: "intent", Text: "replacement"}, 0); !errors.Is(err, ErrStateCorrupt) {
		t.Fatal("overwrote damaged state", err)
	}
	if _, err = svc.AskAssistant(t.Context(), ask, AssistantMessage{Text: "retry"}); !errors.Is(err, ErrStateCorrupt) || len(r.requests) != 2 {
		t.Fatal("corrupt state dispatched", err)
	}
}
