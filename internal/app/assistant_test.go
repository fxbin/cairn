// [INPUT]: 模拟模型、隔离状态目录和可选能力。
// [OUTPUT]: 校验定义、准入、冻结身份、会话隔离与冷读。
// [POS]: 经过应用门面和真实 SQLite 日志，不向外发送请求。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package app

import (
	"context"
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

type assistantRecorder struct{ requests []ports.ModelRequest }

func (r *assistantRecorder) Stream(ctx context.Context, request ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	r.requests = append(r.requests, request)
	return (finalProvider{}).Stream(ctx, request, emit)
}

func TestAssistantDefinitionAndAssembly(t *testing.T) {
	base := withTestProvider(config.Defaults())
	base.Tools.Web, base.Tools.DelegateAsync, base.Tools.ExecSession = true, true, true
	base.Prompt.Resolved = "coding override"
	base.Budget.MaxTurns = 2
	base.Budget.MaxWallTime = "30s"
	base.Policy.Write = "allow"
	base.Policy.Exec = "allow"
	base.Telemetry.Enabled = true
	base.Verification.AutoAfterPatch = true
	base.Skills = &config.SkillsConfig{Enabled: true}
	d := PersonalAssistant()
	cfg, err := AssistantConfig(base, d)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Policy.Exec != "deny" || cfg.Policy.Write != "deny" || cfg.Budget.MaxTurns != 2 || cfg.Budget.MaxWallTime != "30s" || cfg.Tools != (config.ToolsConfig{}) || cfg.Skills != nil || cfg.Telemetry.Enabled || cfg.Verification.AutoAfterPatch || cfg.Prompt.Resolved != d.Instructions {
		t.Fatal("coding resources or relaxed limits reached assistant")
	}
	d.Capabilities[0], d.Capabilities[1] = d.Capabilities[1], d.Capabilities[0]
	swapped, err := AssistantConfig(base, d)
	if err != nil || cfg.Fingerprint() != swapped.Fingerprint() {
		t.Fatalf("capability order changed identity: %v", err)
	}
	for _, mutate := range []func(*contract.AgentDefinition){
		func(d *contract.AgentDefinition) { d.Version++ },
		func(d *contract.AgentDefinition) { d.ID = "../escape" },
		func(d *contract.AgentDefinition) { d.Instructions = " " },
		func(d *contract.AgentDefinition) { d.Capabilities = []contract.AgentCapability{"exec_command"} },
		func(d *contract.AgentDefinition) {
			d.Capabilities = []contract.AgentCapability{contract.CapabilityWorkspace}
		},
		func(d *contract.AgentDefinition) {
			d.Capabilities = []contract.AgentCapability{contract.CapabilityHistory, contract.CapabilityHistory}
		},
	} {
		invalid := PersonalAssistant()
		mutate(&invalid)
		if _, err = AssistantConfig(base, invalid); err == nil {
			t.Fatal("accepted invalid definition")
		}
	}
	for _, mutate := range []func(*contract.AgentDefinition){
		func(d *contract.AgentDefinition) { d.ID = "planner" },
		func(d *contract.AgentDefinition) { d.Instructions = "只制定计划" },
		func(d *contract.AgentDefinition) { d.Capabilities = nil },
	} {
		changed := PersonalAssistant()
		mutate(&changed)
		other, err := AssistantConfig(base, changed)
		if err != nil || cfg.Fingerprint() == other.Fingerprint() {
			t.Fatalf("unbound definition: %v", err)
		}
	}
	state := t.TempDir()
	if _, err = (Service{}).Run(t.Context(), RunOptions{Config: cfg, StateDir: state, Task: "direct"}); err == nil {
		t.Fatal("ordinary Run admitted assistant")
	}
	assertStateDirEmpty(t, state)
}

func TestAssistantConversationIsolationAndDrift(t *testing.T) {
	ctx := t.Context()
	cfg, err := AssistantConfig(withTestProvider(config.Defaults()), PersonalAssistant())
	if err != nil {
		t.Fatal(err)
	}
	recorder := new(assistantRecorder)
	service := Service{NewProvider: func(config.Config) (ports.Provider, error) { return recorder, nil }}
	scope := AssistantScope{StateDir: t.TempDir(), Config: cfg}
	denied := scope
	denied.Config.Provider.Admission = config.ProviderAdmissionRequired
	if _, err = service.AskAssistant(ctx, denied, AssistantMessage{Text: "no evidence"}); err == nil || len(recorder.requests) != 0 {
		t.Fatal("missing evidence reached provider")
	}
	first, err := service.AskAssistant(ctx, scope, AssistantMessage{Text: "项目旅行时间是周六"})
	if err != nil {
		t.Fatal(err)
	}
	if first.Result.Manifest.AgentDigest != cfg.Agent.Fingerprint() || first.Result.Manifest.Preset != config.PresetAssistant {
		t.Fatal("missing frozen identity")
	}
	second, err := service.AskAssistant(ctx, scope, AssistantMessage{SessionID: first.SessionID, Text: "带什么？"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.AskAssistant(ctx, scope, AssistantMessage{SessionID: first.SessionID, Previous: first.ID, Text: "过期续问"})
	if !errors.Is(err, ErrSessionContinuation) {
		t.Fatalf("stale continuation: %v", err)
	}
	changed := scope
	changed.Config.Provider.Model = "another"
	if _, err = service.AskAssistant(ctx, changed, AssistantMessage{SessionID: first.SessionID, Text: "模型变化"}); !errors.Is(err, ErrConfigDrift) {
		t.Fatalf("model drift: %v", err)
	}
	if _, err = service.AskAssistant(ctx, scope, AssistantMessage{SessionID: "../chat", Text: "bad"}); !errors.Is(err, ErrSessionContinuation) {
		t.Fatal(err)
	}
	other, err := service.AskAssistant(ctx, scope, AssistantMessage{Text: "new conversation"})
	if err != nil || other.SessionID == first.SessionID || len(recorder.requests) != 3 {
		t.Fatalf("unexpected dispatch: %v", err)
	}
	for i, r := range recorder.requests {
		if len(r.Tools) > 0 || r.Messages[0].Content != cfg.Agent.Instructions {
			t.Fatalf("unexpected environment %d", i)
		}
		var prior string
		for _, m := range r.Messages[1 : len(r.Messages)-1] {
			prior += m.Content
		}
		if !strings.Contains(prior, "本地日期") || strings.Contains(prior, "周六") != (i == 1) || strings.Contains(prior, "done") != (i == 1) || strings.Contains(prior, "验证:") {
			t.Fatalf("context leak at %d: %s", i, prior)
		}
	}
	history, err := (Service{}).AssistantHistory(ctx, scope.StateDir, first.SessionID)
	if err != nil || len(history) != 2 || history[0].RunID != first.ID || history[1].RunID != second.ID || history[0].Response != "done" {
		t.Fatalf("cold history: %v %v", history, err)
	}
	root, err := assistantRoot(scope.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	dir, hash, err := assistantStorage(root, first.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	refs, err := filepath.Glob(filepath.Join(manifestArtifactRoot(dir, hash), "sha256", "*", "*"))
	if err != nil || len(refs) == 0 {
		t.Fatalf("no frozen content: %v", err)
	}
	for _, path := range refs {
		if err = os.WriteFile(path, []byte("tampered"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = service.AskAssistant(ctx, scope, AssistantMessage{SessionID: first.SessionID, Text: "继续"}); !errors.Is(err, ErrStateCorrupt) || len(recorder.requests) != 3 {
		t.Fatalf("accepted corrupt history: %v", err)
	}
}

func TestAssistantOptionalCapabilities(t *testing.T) {
	d := PersonalAssistant()
	d.Capabilities = nil
	d.Instructions = "只做本次对话的翻译。"
	cfg, err := AssistantConfig(withTestProvider(config.Defaults()), d)
	if err != nil {
		t.Fatal(err)
	}
	recorder := new(assistantRecorder)
	service := Service{NewProvider: func(config.Config) (ports.Provider, error) { return recorder, nil }}
	scope := AssistantScope{StateDir: t.TempDir(), Config: cfg}
	first, err := service.AskAssistant(t.Context(), scope, AssistantMessage{Text: "should not repeat"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.AskAssistant(t.Context(), scope, AssistantMessage{SessionID: first.SessionID, Text: "only current"}); err != nil {
		t.Fatal(err)
	}
	r := recorder.requests[1]
	if len(r.Messages) != 2 || r.Messages[0].Content != d.Instructions || r.Messages[1].Content != "only current" {
		t.Fatalf("unexpected history %v", r.Messages)
	}
}

func TestAssistantInterruptedConversation(t *testing.T) {
	ctx := t.Context()
	cfg, err := AssistantConfig(withTestProvider(config.Defaults()), PersonalAssistant())
	if err != nil {
		t.Fatal(err)
	}
	scope := AssistantScope{StateDir: t.TempDir(), Config: cfg}
	root, err := scope.prepare()
	if err != nil {
		t.Fatal(err)
	}
	id := domain.NewID("chat")
	dir, hash, err := assistantStorage(root, id)
	if err != nil {
		t.Fatal(err)
	}
	journal, err := openJournal(dir, hash)
	if err != nil {
		t.Fatal(err)
	}
	run := domain.NewRunID()
	ref := putTestFrozenRunConfig(t, dir, hash, cfg)
	_, err = journal.Append(ctx, 0, domain.EventDraft{RunID: run, WorkspaceHash: hash, Type: domain.EventRunCreated, Payload: contract.MustEncodeRedactedJSON(struct {
		domain.RunCreatedPayload
		ConfigRef contract.Ref `json:"config_ref"`
	}{domain.RunCreatedPayload{Task: "interrupted", Workspace: root, SessionID: id, ConfigFingerprint: cfg.Fingerprint()}, ref})})
	if closeErr := journal.Close(); err != nil || closeErr != nil {
		t.Fatal(err, closeErr)
	}
	recorder := new(assistantRecorder)
	service := Service{NewProvider: func(config.Config) (ports.Provider, error) { return recorder, nil }}
	message := AssistantMessage{SessionID: id, Text: "only next"}
	if _, err = service.AskAssistant(ctx, scope, message); !errors.Is(err, ErrActiveRun) {
		t.Fatalf("unexpected active state: %v", err)
	}
	if err = service.AbortAssistant(ctx, scope, id, domain.NewRunID()); !errors.Is(err, ErrSessionContinuation) {
		t.Fatalf("wrong tail: %v", err)
	}
	if err = service.AbortAssistant(ctx, scope, id, run); err != nil {
		t.Fatal(err)
	}
	if _, err = service.AskAssistant(ctx, scope, message); err != nil || len(recorder.requests) != 1 {
		t.Fatalf("unexpected dispatch: %v", err)
	}
	for _, m := range recorder.requests[0].Messages {
		if strings.Contains(m.Content, "interrupted") {
			t.Fatal("replayed incomplete input")
		}
	}
}
