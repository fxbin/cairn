// [INPUT]: 用户隔离资料、结构化模型替身和真实任务存储。
// [OUTPUT]: 验证证据边界、依赖顺序、重复派发保护和用户确认立项。
// [POS]: 通过两次独立的 Service.Run 及 SQLite Journal 复核跨角色交接。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/fxbin/cairn/internal/capabilities/workbench/assistant"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/ports"
)

// discoveryFixture 为两个角色提供不同的结构化回执，记录模型实际收到的内容。
type discoveryFixture struct {
	responses  []string
	requests   []ports.ModelRequest
	afterFirst func()
}

func (p *discoveryFixture) Stream(_ context.Context, r ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	p.requests = append(p.requests, r)
	if len(p.requests) > len(p.responses) {
		return errors.New("unexpected dispatch")
	}
	if len(p.requests) == 1 && p.afterFirst != nil {
		p.afterFirst()
	}
	if err := emit(ports.ModelEvent{Kind: ports.TextDelta, Text: p.responses[len(p.requests)-1]}); err != nil {
		return err
	}
	return emitTestCompletion(emit)
}

func setupDiscovery(t *testing.T) (Service, DiscoveryRequest, *discoveryFixture, PersonalScope, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	d, err := SelectAssistant("explorer", "")
	if err != nil {
		t.Fatal(err)
	}
	scope := PersonalScope{StateDir: t.TempDir(), Agent: d, Category: "memory"}
	ids := map[string]string{}
	for _, kind := range []string{"intent", "case", "signal", "constraint", "counterexample", "background"} {
		r, err := scope.Add(PersonalEntry{Text: "example-" + kind, Kind: kind, Source: "source-" + kind}, 0)
		if err != nil {
			t.Fatal(err)
		}
		ids[kind] = r.ID
	}
	var p assistant.Proposals
	var c assistant.Challenges
	for i, title := range []string{"人工访谈", "纸质样品"} {
		p.Options = append(p.Options, assistant.Hypothesis{Title: title, Customer: "家长", Claim: title + "存在需求", Experiment: "进行" + title, Success: "愿意付费", Stop: "无人愿意付费", CaseID: ids["case"], SignalID: ids["signal"]})
		c.Reviews = append(c.Reviews, assistant.Challenge{Title: title, Objection: "渠道不同", Gap: "核实成交", CounterexampleID: ids["counterexample"], Verdict: []string{"test", "hold"}[i]})
	}
	options, _ := json.Marshal(p)
	reviews, _ := json.Marshal(c)
	mock := &discoveryFixture{responses: []string{string(options), string(reviews)}}
	svc := Service{NewProvider: func(cfg config.Config) (ports.Provider, error) {
		if cfg.Budget.MaxTurns != 1 || len(cfg.AssistantAccess) != 0 || cfg.Policy.Exec != "deny" || cfg.Policy.Write != "deny" {
			return nil, errors.New("excessive authority")
		}
		return mock, nil
	}}
	preview, err := svc.PreviewDiscovery(scope.StateDir, "week1")
	if err != nil || preview.Digest == "" || len(preview.Input.Evidence) != 5 {
		t.Fatal(preview, err)
	}
	req := DiscoveryRequest{Trial: "week1", StateDir: scope.StateDir, Config: withTestProvider(config.Defaults()), Confirm: preview.Digest, AllowMemory: true}
	return svc, req, mock, scope, ids["signal"]
}

func TestDiscoveryEvidenceToTask(t *testing.T) {
	svc, req, mock, _, _ := setupDiscovery(t)
	ctx := t.Context()
	denied := req
	denied.AllowMemory = false
	if _, err := svc.RunDiscovery(ctx, denied); err == nil {
		t.Fatal("implicit authorization")
	}
	denied = req
	denied.Config.Budget.MaxTurns = 1
	if _, err := svc.RunDiscovery(ctx, denied); err == nil || len(mock.requests) != 0 {
		t.Fatal("over budget")
	}
	report, err := svc.RunDiscovery(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if len(mock.requests) != 2 || report.Phase != "awaiting_choice" || report.Planner.Session == report.Reviewer.Session || report.Planner.ID == report.Reviewer.ID {
		t.Fatalf("invalid report %+v", report)
	}
	for i, r := range mock.requests {
		if len(r.Tools) != 0 || len(r.Messages) != 2 || r.Messages[0].Content != assistant.DiscoveryRole(i == 1).Instructions || strings.Contains(r.Messages[1].Content, "example-background") || strings.Contains(r.Messages[1].Content, "人工访谈") != (i == 1) {
			t.Fatal("unexpected request", i)
		}
	}
	cold, err := (Service{}).DiscoveryHistory(ctx, req.StateDir, report.ID)
	if err != nil || cold.Digest != report.Digest || cold.Options[0].Title != "人工访谈" {
		t.Fatal(err)
	}
	if _, err = svc.RunDiscovery(ctx, req); err == nil || len(mock.requests) != 2 {
		t.Fatal("duplicate study")
	}
	a := Adoption{ID: report.ID, Pick: 2, Workspace: t.TempDir(), StateDir: req.StateDir, Confirm: report.Digest}
	if _, err = svc.AdoptDiscovery(ctx, a); err == nil {
		t.Fatal("adopted held proposal")
	}
	a.Pick = 1
	a.Confirm = report.InputDigest
	if _, err = svc.AdoptDiscovery(ctx, a); err == nil {
		t.Fatal("wrong report digest")
	}
	a.Confirm = report.Digest
	adopted, err := svc.AdoptDiscovery(ctx, a)
	if err != nil || adopted.Task.ID == "" || adopted.Task.WorkflowBinding != nil || len(adopted.Plan.Definition.Nodes) != 2 {
		t.Fatal(err)
	}
	if _, err = svc.AdoptDiscovery(ctx, a); err == nil {
		t.Fatal("duplicate task")
	}
	b, err := svc.Brief(ctx, BriefScope{Workspace: a.Workspace, StateDir: a.StateDir, GoalID: string(adopted.Task.ID)})
	if err != nil || b.Goal == nil || b.Goal.State != "active" || len(mock.requests) != 2 {
		t.Fatal(b, err)
	}
}

func TestDiscoveryRejectsChangedEvidence(t *testing.T) {
	for _, point := range []string{"before", "between", "after"} {
		t.Run(point, func(t *testing.T) {
			svc, req, mock, scope, id := setupDiscovery(t)
			forget := func() {
				if _, err := scope.Close(id, true); err != nil {
					t.Error(err)
				}
			}
			if point == "before" {
				forget()
			}
			if point == "between" {
				mock.afterFirst = forget
			}
			r, err := svc.RunDiscovery(t.Context(), req)
			if point == "after" {
				if err != nil {
					t.Fatal(err)
				}
				forget()
				_, err = svc.AdoptDiscovery(t.Context(), Adoption{StateDir: req.StateDir, Workspace: t.TempDir(), Confirm: r.Digest, ID: r.ID, Pick: 1})
			}
			want := map[string]int{"before": 0, "between": 1, "after": 2}[point]
			if err == nil || len(mock.requests) != want {
				t.Fatalf("%s calls=%d err=%v", point, len(mock.requests), err)
			}
		})
	}
}

func TestDiscoveryMalformedOutputStopsWithoutReplay(t *testing.T) {
	for _, mode := range []string{"duplicate_key", "invalid_case", "missing_review", "bad_counterexample"} {
		t.Run(mode, func(t *testing.T) {
			svc, req, mock, _, _ := setupDiscovery(t)
			preview, _ := svc.PreviewDiscovery(req.StateDir, req.Trial)
			want := 1
			switch mode {
			case "duplicate_key":
				mock.responses[0] = strings.Replace(mock.responses[0], `"options":`, `"options":[],"options":`, 1)
			case "invalid_case":
				mock.responses[0] = strings.Replace(mock.responses[0], `"case_id":"`, `"case_id":"unknown`, 1)
			case "missing_review":
				mock.responses[1] = `{"reviews":[]}`
				want = 2
			case "bad_counterexample":
				mock.responses[1] = strings.Replace(mock.responses[1], `"counterexample_id":"`, `"counterexample_id":"unknown`, 1)
				want = 2
			}
			for range 2 {
				if _, err := svc.RunDiscovery(t.Context(), req); err == nil {
					t.Fatal("accepted invalid output")
				}
			}
			cold, err := svc.DiscoveryHistory(t.Context(), req.StateDir, preview.ID)
			if err != nil || !strings.HasSuffix(cold.Phase, "_stopped") || len(mock.requests) != want || cold.Digest != "" {
				t.Fatal(cold, err)
			}
		})
	}
}
