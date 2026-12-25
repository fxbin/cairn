// 合成无网络测试：只核显式路由审阅、拒绝旧入口、物理传输门与预算。
package app

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fxbin/cairn/internal/adapters/provider/anthropicmessages"
	"github.com/fxbin/cairn/internal/adapters/provider/openaicompat"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/ports"
)

func modelPilotScopeForTest(t *testing.T, route string) TaskScope {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, ".vidt", "task-parallel-v2-proof", "case")
	scope := TaskScope{Workspace: filepath.Join(root, "workspace"), StateDir: filepath.Join(root, "state"), Config: config.Defaults()}
	for _, d := range []string{filepath.Join(base, ".vidt"), filepath.Dir(root), root, scope.Workspace, scope.StateDir} {
		if err := os.Mkdir(d, 0700); err != nil {
			t.Fatal(err)
		}
	}
	cfg := &scope.Config
	cfg.Provider.ID = "custom"
	cfg.Provider.Model = taskParallelModelPilotModelV1
	cfg.Provider.RequestTimeout = "10s"
	cfg.Provider.Capability = &config.ProviderCapabilityConfig{ToolCalls: true, StreamingUsage: true}
	cap := 128
	cfg.Provider.Generation = &config.ProviderGenerationConfig{MaxOutputTokens: &cap}
	cfg.Provider.APIKeyEnv = "CAIRN_TEST_MODEL_PILOT_ONLY"
	cfg.Provider.Protocol = config.ProtocolAnthropicMessages
	cfg.Provider.BaseURL = "https://minimax.example.invalid/anthropic"
	cfg.Verification.VolatilePaths = nil
	if route == TaskParallelModelPilotLoopbackV1 {
		cfg.Provider.BaseURL = "http://127.0.0.1:1/v1"
		cfg.Provider.Protocol = config.ProtocolOpenAIChatCompletions
		cfg.Provider.APIKeyEnv = taskParallelNoCredentialV2
	}
	return scope
}
func TestTaskParallelModelPilotReviewV1(t *testing.T) {
	for _, route := range []string{TaskParallelModelPilotDirectV1, TaskParallelModelPilotLoopbackV1} {
		t.Run(route, func(t *testing.T) {
			scope := modelPilotScopeForTest(t, route)
			review, err := ReviewTaskParallelModelPilotProviderV1(scope, route)
			if err != nil {
				t.Fatal(err)
			}
			if review.Digest == "" || review.RootRequestCap != 2 || review.ProbeRequestCap != 2 || review.Model != taskParallelModelPilotModelV1 || review.MaxOutputTokens != 128 {
				t.Fatal("incomplete review")
			}
			if route == TaskParallelModelPilotDirectV1 {
				if _, _, err := taskParallelExecutionScopeV2(scope); err == nil {
					t.Fatal("ordinary fixture gate admitted direct endpoint")
				}
			}
			tests := []struct {
				name   string
				mutate func(*TaskScope)
			}{
				{"model", func(s *TaskScope) { s.Config.Provider.Model = "wrong" }},
				{"query", func(s *TaskScope) { s.Config.Provider.BaseURL += "?" }},
				{"optional admission", func(s *TaskScope) { s.Config.Provider.Admission = config.ProviderAdmissionOptional }},
				{"unnamed provider", func(s *TaskScope) { s.Config.Provider.ID = "" }},
				{"default output budget", func(s *TaskScope) { s.Config.Provider.Generation = nil }},
				{"prompt", func(s *TaskScope) { s.Config.Prompt.SystemPrompt = "hidden" }},
				{"write policy", func(s *TaskScope) { s.Config.Policy.Write = "allow" }},
				{"telemetry", func(s *TaskScope) { s.Config.Telemetry.Enabled = true }},
				{"credential", func(s *TaskScope) { s.Config.Provider.APIKeyEnv = "not valid" }},
				{"route scheme", func(s *TaskScope) { s.Config.Provider.BaseURL = "ftp://minimax.example.invalid" }},
			}
			for _, tc := range tests {
				t.Run(tc.name, func(t *testing.T) {
					modified := scope
					tc.mutate(&modified)
					if _, err := ReviewTaskParallelModelPilotProviderV1(modified, route); err == nil {
						t.Fatal("invalid review passed")
					}
				})
			}
			// 无网络：正确 profile 但不匹配确认摘要必须在任何凭据查找/Provider 装配前失败。
			svc := Service{NewProvider: func(config.Config) (ports.Provider, error) { t.Fatal("unexpected provider injection"); return nil, nil }}
			if _, err := svc.CheckTaskParallelModelPilotProviderV1(context.Background(), scope, review, "bad"); err == nil {
				t.Fatal("unreviewed probe passed")
			}
			if _, err := (Service{}).CheckTaskParallelModelPilotProviderV1(context.Background(), scope, review, "bad"); err == nil {
				t.Fatal("unreviewed probe passed")
			}
			if _, err := (Service{}).ReviewTaskParallelModelPilotLaunchV1(context.Background(), scope, review, "task_missing", PreparedTaskFirstStartOptions{}, nil, "", [2]string{taskParallelEvidenceDigestV2([]byte("A:37")), taskParallelEvidenceDigestV2([]byte("B:42"))}); err == nil {
				t.Fatal("unprepared task review passed")
			}
			// 不允许任何目录内数据，包括隐藏项和符号链接。
			if err := os.WriteFile(filepath.Join(scope.Workspace, ".hidden"), []byte("synthetic"), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := ReviewTaskParallelModelPilotProviderV1(scope, route); err == nil {
				t.Fatal("nonempty workspace admitted")
			}
		})
	}
}

type pilotTestTransport func(*http.Request) (*http.Response, error)

func (f pilotTestTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestTaskParallelModelPilotPhysicalBudgetV1(t *testing.T) {
	const endpoint = "https://minimax.example.invalid/anthropic/v1/messages"
	audit := &taskParallelPilotAuditV1{}
	calls := 0
	transport := &taskParallelPilotTransportV1{role: "research-a", cap: 1, audit: audit, endpoint: endpoint, next: pilotTestTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("synthetic only")), Header: make(http.Header)}, nil
	})}
	request := func(url string) *http.Request {
		req, err := http.NewRequest(http.MethodPost, url, strings.NewReader(`{"model":"synthetic"}`))
		if err != nil {
			t.Fatal(err)
		}
		return req
	}
	if _, err := transport.RoundTrip(request("https://other.example.invalid")); err == nil || calls != 0 {
		t.Fatal("unexpected endpoint dispatch")
	}
	resp, err := transport.RoundTrip(request(endpoint))
	if err != nil {
		t.Fatal(err)
	}
	if calls != 1 || audit.snapshot()[0].EndAt.IsZero() == false {
		t.Fatal("not a pending physical observation")
	}
	if err := resp.Body.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := transport.RoundTrip(request(endpoint)); err == nil || calls != 1 {
		t.Fatal("duplicate physical attempt")
	}
	row := audit.snapshot()[0]
	if !row.Closed || row.Failed || row.HTTPStatus != 200 || row.BodyBytes <= 0 || !row.StartAt.Before(row.EndAt) {
		t.Fatal("missing actual wrapper close receipt")
	}
	fail := &taskParallelPilotTransportV1{role: "research-b", cap: 1, audit: audit, endpoint: endpoint, next: pilotTestTransport(func(*http.Request) (*http.Response, error) {
		calls++
		return nil, errors.New("synthetic private detail")
	})}
	if _, err := fail.RoundTrip(request(endpoint)); err == nil || strings.Contains(err.Error(), "private detail") {
		t.Fatal("error leak or false success")
	}
	if _, err := fail.RoundTrip(request(endpoint)); err == nil || calls != 2 {
		t.Fatal("retry after uncertain transport")
	}
	if _, err := taskParallelModelPilotPhysicalPairV1(audit.snapshot()); err == nil {
		t.Fatal("failed physical receipt accepted")
	}
}
func TestTaskParallelModelPilotPhysicalOverlapV1(t *testing.T) {
	now := time.Now()
	a := TaskParallelModelPilotPhysicalRequestV1{Role: "research-a", Ordinal: 1, BodySHA256: taskParallelEvidenceDigestV2([]byte("a")), BodyBytes: 1, StartAt: now, EndAt: now.Add(2 * time.Second), HTTPStatus: 200, Closed: true}
	b := a
	b.Role = "research-b"
	b.BodySHA256 = taskParallelEvidenceDigestV2([]byte("b"))
	b.StartAt = now.Add(time.Second)
	b.EndAt = now.Add(3 * time.Second)
	overlap, err := taskParallelModelPilotPhysicalPairV1([]TaskParallelModelPilotPhysicalRequestV1{a, b})
	if err != nil || !overlap {
		t.Fatal("overlap not observed")
	}
	b.StartAt = a.EndAt
	b.EndAt = b.StartAt.Add(time.Second)
	overlap, err = taskParallelModelPilotPhysicalPairV1([]TaskParallelModelPilotPhysicalRequestV1{a, b})
	if err != nil || overlap {
		t.Fatal("sequential intervals misreported as overlap")
	}
	duplicateBody := b
	duplicateBody.BodySHA256 = a.BodySHA256
	if _, err := taskParallelModelPilotPhysicalPairV1([]TaskParallelModelPilotPhysicalRequestV1{a, duplicateBody}); err == nil {
		t.Fatal("identical physical bodies accepted")
	}
	b.Role = a.Role
	if _, err := taskParallelModelPilotPhysicalPairV1([]TaskParallelModelPilotPhysicalRequestV1{a, b}); err == nil {
		t.Fatal("duplicate role accepted")
	}
}

type pilotTestModel func(context.Context, ports.ModelRequest, func(ports.ModelEvent) error) error

func (f pilotTestModel) Stream(ctx context.Context, r ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	return f(ctx, r, emit)
}

// 使用内存合成事件验证真实入口的流式期待值检查；不构造真实 Provider/HTTP。
func TestTaskParallelModelPilotDistinctExpectedOutputV1(t *testing.T) {
	a, b := taskParallelEvidenceDigestV2([]byte("A:37")), taskParallelEvidenceDigestV2([]byte("B:42"))
	if !taskParallelModelPilotExpectedOutputsV1([2]string{a, b}) || taskParallelModelPilotExpectedOutputsV1([2]string{a, a}) || taskParallelModelPilotExpectedOutputsV1([2]string{a, taskParallelEvidenceDigestV2(nil)}) || taskParallelModelPilotExpectedOutputsV1([2]string{a, ""}) {
		t.Fatal("expected output pins not distinct and nonempty")
	}
	usage := ports.ModelEvent{Kind: ports.UsageEvent, Usage: &ports.Usage{PromptTokens: 5, CompletionTokens: 3, TotalTokens: 8}}
	done := ports.ModelEvent{Kind: ports.Done, StopReason: "end_turn"}
	text := func(v string) ports.ModelEvent { return ports.ModelEvent{Kind: ports.TextDelta, Text: v} }
	for _, tc := range []struct {
		name   string
		want   string
		events []ports.ModelEvent
		pass   bool
	}{
		{"a exact", a, []ports.ModelEvent{text("A:"), text("37"), usage, done}, true},
		{"opaque reasoning stripped", a, []ports.ModelEvent{text("A:37"), usage, {Kind: ports.Done, StopReason: "end_turn", ProtocolBlocks: []ports.ProtocolBlock{{Type: "thinking", Thinking: "synthetic opaque"}}}}, true},
		{"over cap", a, []ports.ModelEvent{text("A:37"), {Kind: ports.UsageEvent, Usage: &ports.Usage{PromptTokens: 5, CompletionTokens: 129, TotalTokens: 134}}, done}, false},
		{"b exact", b, []ports.ModelEvent{text("B:42"), usage, done}, true},
		{"swapped a", a, []ports.ModelEvent{text("B:42"), usage, done}, false},
		{"swapped b", b, []ports.ModelEvent{text("A:37"), usage, done}, false},
		{"empty", a, []ports.ModelEvent{usage, done}, false},
		{"truncated", a, []ports.ModelEvent{text("A:37"), usage, {Kind: ports.Done, StopReason: "max_tokens"}}, false},
		{"missing usage", a, []ports.ModelEvent{text("A:37"), done}, false},
		{"missing terminal", a, []ports.ModelEvent{text("A:37"), usage}, false},
		{"tool", a, []ports.ModelEvent{{Kind: ports.ToolCallEvent, ToolCall: &ports.ToolCall{Name: "read_file"}}, usage, done}, false},
		{"extra content", a, []ports.ModelEvent{text("A:37\n"), usage, done}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model := pilotTestModel(func(_ context.Context, _ ports.ModelRequest, emit func(ports.ModelEvent) error) error {
				for _, e := range tc.events {
					if err := emit(e); err != nil {
						return err
					}
				}
				return nil
			})
			terminal := 0
			err := taskParallelModelPilotRootStreamV1(context.Background(), model, ports.ModelRequest{}, TaskParallelModelPilotDirectV1, tc.want, 128, func(e ports.ModelEvent) error {
				if e.Kind == ports.Done {
					if len(e.ProtocolBlocks) != 0 {
						t.Fatal("opaque reasoning escaped")
					}
					terminal++
				}
				return nil
			})
			if (err == nil) != tc.pass || (terminal == 1) != tc.pass {
				t.Fatalf("wrong result: err=%v terminal=%d", err, terminal)
			}
		})
	}
}

// 合成声明仅核冷读配置字段门，不伪造真实 Run 或准入记录。
func TestTaskParallelModelPilotColdConfigPinsV1(t *testing.T) {
	digest := func(v string) string { return taskParallelEvidenceDigestV2([]byte(v)) }
	r := TaskParallelModelPilotLaunchReviewV1{Provider: TaskParallelModelPilotProviderReviewV1{ConfigFingerprint: digest("reviewed-config")}}
	effective := workflow.TaskParallelConfigFingerprintsV2{ResearchA: digest("a"), ResearchB: digest("b"), Worker: digest("worker"), Program: digest("program"), Review: digest("review")}
	s := &workflow.TaskParallelSnapshotV2{Created: workflow.TaskParallelCreatedPayloadV2{BaseConfigFingerprint: r.Provider.ConfigFingerprint, EffectiveConfigs: effective}}
	if !taskParallelModelPilotColdConfigPinsV1(s, r, effective) {
		t.Fatal("exact config pins rejected")
	}
	s.Created.BaseConfigFingerprint = digest("other-provider")
	if taskParallelModelPilotColdConfigPinsV1(s, r, effective) {
		t.Fatal("wrong base provider passed")
	}
	s.Created.BaseConfigFingerprint = r.Provider.ConfigFingerprint
	s.Created.EffectiveConfigs.ResearchB = digest("other-root")
	if taskParallelModelPilotColdConfigPinsV1(s, r, effective) {
		t.Fatal("wrong root config passed")
	}
	if taskParallelModelPilotColdConfigPinsV1(nil, r, effective) {
		t.Fatal("no snapshot passed")
	}
}

// Test-only private state reservation declarations, not actual Probe/Provider receipts.
func TestTaskParallelModelPilotProbeOneShotV1(t *testing.T) {
	scope := modelPilotScopeForTest(t, TaskParallelModelPilotDirectV1)
	r, err := ReviewTaskParallelModelPilotProviderV1(scope, TaskParallelModelPilotDirectV1)
	if err != nil {
		t.Fatal(err)
	}
	type win struct {
		root  *os.Root
		claim []byte
	}
	wins := make(chan win, 2)
	failures := make(chan error, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			root, claim, err := reserveTaskParallelPilotProbeV1(scope, r)
			if err != nil {
				failures <- err
				return
			}
			wins <- win{root, claim}
		}()
	}
	wg.Wait()
	close(wins)
	close(failures)
	if len(wins) != 1 || len(failures) != 1 {
		t.Fatal("one durable reservation winner required")
	}
	winner := <-wins
	defer winner.root.Close()
	if _, err := readTaskParallelPilotProbeEvidenceV1(scope, r); err == nil {
		t.Fatal("unknown reservation used as admission")
	}
	if root, _, err := reserveTaskParallelPilotProbeV1(scope, r); err == nil {
		root.Close()
		t.Fatal("same review repeated")
	}
	changed := scope
	changed.Config.Provider.BaseURL = "https://other.example.invalid/anthropic"
	r2, err := ReviewTaskParallelModelPilotProviderV1(changed, TaskParallelModelPilotDirectV1)
	if err != nil {
		t.Fatal(err)
	}
	if root, _, err := reserveTaskParallelPilotProbeV1(changed, r2); err == nil {
		root.Close()
		t.Fatal("new digest bypassed existing scope reservation")
	}
	synthetic := taskParallelEvidenceDigestV2([]byte("test only declared evidence"))
	if err := finishTaskParallelPilotProbeV1(winner.root, scope, winner.claim, synthetic); err != nil {
		t.Fatal(err)
	}
	got, err := readTaskParallelPilotProbeEvidenceV1(scope, r)
	if err != nil || got != synthetic {
		t.Fatal("exact declared receipt not readable")
	}
	if err := finishTaskParallelPilotProbeV1(winner.root, scope, winner.claim, synthetic); err == nil {
		t.Fatal("completion replaced")
	}
	if _, err := readTaskParallelPilotProbeEvidenceV1(changed, r2); err == nil {
		t.Fatal("foreign review consumed receipt")
	}
	if root, _, err := reserveTaskParallelPilotProbeV1(scope, r); err == nil {
		root.Close()
		t.Fatal("completed probe repeated")
	}
	t.Run("partial claim is not repaired", func(t *testing.T) {
		s := modelPilotScopeForTest(t, TaskParallelModelPilotLoopbackV1)
		review, err := ReviewTaskParallelModelPilotProviderV1(s, TaskParallelModelPilotLoopbackV1)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(s.StateDir, modelPilotProbeClaimFileV1), []byte("{"), 0600); err != nil {
			t.Fatal(err)
		}
		if root, _, err := reserveTaskParallelPilotProbeV1(s, review); err == nil {
			root.Close()
			t.Fatal("partial claim recreated")
		}
		if _, err := readTaskParallelPilotProbeEvidenceV1(s, review); err == nil {
			t.Fatal("partial claim accepted")
		}
		raw, err := os.ReadFile(filepath.Join(s.StateDir, modelPilotProbeClaimFileV1))
		if err != nil || string(raw) != "{" {
			t.Fatal("partial claim corrupted")
		}
	})
}

type pilotTestCloseError struct{ io.Reader }

func (pilotTestCloseError) Close() error { return errors.New("synthetic close error") }
func TestTaskParallelModelPilotPhysicalCloseBeforeSuccessV1(t *testing.T) {
	for _, mode := range []string{"closed", "close error", "not closed", "no transport"} {
		t.Run(mode, func(t *testing.T) {
			audit := &taskParallelPilotAuditV1{}
			const endpoint = "https://example.invalid/v1/messages"
			transport := &taskParallelPilotTransportV1{role: "research-a", cap: 1, audit: audit, endpoint: endpoint, next: pilotTestTransport(func(*http.Request) (*http.Response, error) {
				var body io.ReadCloser = io.NopCloser(strings.NewReader("synthetic"))
				if mode == "close error" {
					body = pilotTestCloseError{strings.NewReader("synthetic")}
				}
				return &http.Response{StatusCode: 200, Body: body}, nil
			})}
			fake := pilotTestModel(func(_ context.Context, _ ports.ModelRequest, emit func(ports.ModelEvent) error) error {
				if mode != "no transport" {
					req, _ := http.NewRequest(http.MethodPost, endpoint, strings.NewReader(`{"synthetic":true}`))
					resp, err := transport.RoundTrip(req)
					if err != nil {
						return err
					}
					if mode != "not closed" {
						_ = resp.Body.Close()
					}
				}
				return emit(ports.ModelEvent{Kind: ports.Done, StopReason: "end_turn", ProtocolBlocks: []ports.ProtocolBlock{{Type: "thinking", Thinking: "synthetic opaque"}}})
			})
			p := taskParallelPilotProviderV1{Provider: fake, audit: audit, role: "research-a", maxOutputTokens: 128}
			err := p.Stream(context.Background(), ports.ModelRequest{}, func(e ports.ModelEvent) error {
				if len(e.ProtocolBlocks) != 0 {
					t.Fatal("opaque protocol blocks forwarded")
				}
				return nil
			})
			if (err == nil) != (mode == "closed") {
				t.Fatal("transport unconfirmed treated as successful")
			}
		})
	}
}
func TestTaskParallelModelPilotColdResponseV1(t *testing.T) {
	expected := taskParallelEvidenceDigestV2([]byte("A:37"))
	exact := map[string]any{"text": "A:37", "stop_reason": "end_turn", "usage": map[string]any{"prompt_tokens": 5, "completion_tokens": 3, "total_tokens": 8}}
	for _, tc := range []struct {
		name, field string
		value       any
		pass        bool
	}{
		{"exact", "text", "A:37", true}, {"wrong event text", "text", "B:42", false}, {"wrong stop", "stop_reason", "max_tokens", false}, {"response ref", "response_ref", map[string]string{"sha256": expected}, false}, {"opaque ref", "protocol_blocks_ref", map[string]string{"sha256": expected}, false}, {"estimated usage", "usage_estimated", true, false}, {"over cap", "usage", map[string]any{"prompt_tokens": 5, "completion_tokens": 129, "total_tokens": 134}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := map[string]any{}
			for k, v := range exact {
				m[k] = v
			}
			m[tc.field] = tc.value
			raw, err := json.Marshal(m)
			if err != nil {
				t.Fatal(err)
			}
			_, err = taskParallelModelPilotColdResponseV1(raw, TaskParallelModelPilotDirectV1, expected, "A:37", 128)
			if (err == nil) != tc.pass {
				t.Fatal("wrong cold response classification")
			}
		})
	}
}

// Only synthetic error types/callback data; no network I/O or actual Provider.
type pilotDiagnosticTimeoutV1 struct{}

func (pilotDiagnosticTimeoutV1) Error() string   { return "opaque-diagnostic-secret" }
func (pilotDiagnosticTimeoutV1) Timeout() bool   { return true }
func (pilotDiagnosticTimeoutV1) Temporary() bool { return true }

func TestTaskParallelModelPilotTransportDiagnosticsFailureV1(t *testing.T) {
	timeout := pilotDiagnosticTimeoutV1{}
	dnsFailure := &net.DNSError{Err: "opaque-diagnostic-secret", Name: "private-host.invalid", Server: "203.0.113.71", IsTimeout: true}
	phaseStarted := TaskParallelModelPilotTracePhaseV1{Started: true}
	phaseTimeout := TaskParallelModelPilotTracePhaseV1{Started: true, Failed: true, TimeoutObserved: true}
	phaseSucceeded := TaskParallelModelPilotTracePhaseV1{Started: true, Succeeded: true}
	requestWritten := TaskParallelModelPilotTracePhaseV1{Succeeded: true}
	tests := []struct {
		name        string
		hooks       func(*httptrace.ClientTrace)
		returned    error
		contextMode string
		expected    TaskParallelModelPilotTransportDiagnosticsV1
	}{
		{name: "timeout without callbacks", returned: timeout, expected: TaskParallelModelPilotTransportDiagnosticsV1{TerminalOutcome: pilotTraceRoundTripErrorV1, ErrorClass: pilotTraceErrorTimeoutV1, TimeoutObserved: true, ContextState: pilotTraceContextActiveV1}},
		{name: "DNS observed timeout", hooks: func(c *httptrace.ClientTrace) {
			c.DNSStart(httptrace.DNSStartInfo{Host: "private-host.invalid"})
			c.DNSDone(httptrace.DNSDoneInfo{Addrs: []net.IPAddr{{IP: net.ParseIP("203.0.113.71"), Zone: "opaque-diagnostic-secret"}}, Err: dnsFailure})
		}, returned: dnsFailure, expected: TaskParallelModelPilotTransportDiagnosticsV1{DNS: phaseTimeout, TerminalOutcome: pilotTraceRoundTripErrorV1, ErrorClass: pilotTraceErrorTimeoutV1, TimeoutObserved: true, ContextState: pilotTraceContextActiveV1}},
		{name: "connect observed timeout", hooks: func(c *httptrace.ClientTrace) {
			c.ConnectStart("tcp", "203.0.113.71:443")
			c.ConnectDone("tcp", "203.0.113.71:443", timeout)
		}, returned: timeout, expected: TaskParallelModelPilotTransportDiagnosticsV1{Connect: phaseTimeout, TerminalOutcome: pilotTraceRoundTripErrorV1, ErrorClass: pilotTraceErrorTimeoutV1, TimeoutObserved: true, ContextState: pilotTraceContextActiveV1}},
		{name: "TLS observed timeout", hooks: func(c *httptrace.ClientTrace) {
			c.TLSHandshakeStart()
			c.TLSHandshakeDone(tls.ConnectionState{ServerName: "private-host.invalid"}, timeout)
		}, returned: timeout, expected: TaskParallelModelPilotTransportDiagnosticsV1{TLS: phaseTimeout, TerminalOutcome: pilotTraceRoundTripErrorV1, ErrorClass: pilotTraceErrorTimeoutV1, TimeoutObserved: true, ContextState: pilotTraceContextActiveV1}},
		{name: "TLS started no done callback", hooks: func(c *httptrace.ClientTrace) { c.TLSHandshakeStart() }, returned: timeout, expected: TaskParallelModelPilotTransportDiagnosticsV1{TLS: phaseStarted, TerminalOutcome: pilotTraceRoundTripErrorV1, ErrorClass: pilotTraceErrorTimeoutV1, TimeoutObserved: true, ContextState: pilotTraceContextActiveV1}},
		{name: "write failure actual callback", hooks: func(c *httptrace.ClientTrace) {
			c.GetConn("private-host.invalid:443")
			c.GotConn(httptrace.GotConnInfo{})
			c.WroteHeaders()
			c.WroteRequest(httptrace.WroteRequestInfo{Err: timeout})
		}, returned: timeout, expected: TaskParallelModelPilotTransportDiagnosticsV1{ConnectionRequested: true, ConnectionAcquired: true, HeadersWritten: true, RequestWrite: TaskParallelModelPilotTracePhaseV1{Failed: true, TimeoutObserved: true}, TerminalOutcome: pilotTraceRoundTripErrorV1, ErrorClass: pilotTraceErrorTimeoutV1, TimeoutObserved: true, ContextState: pilotTraceContextActiveV1}},
		{name: "after write before response no invented TLS failure", hooks: func(c *httptrace.ClientTrace) {
			c.TLSHandshakeStart()
			c.TLSHandshakeDone(tls.ConnectionState{ServerName: "private-host.invalid"}, nil)
			c.GotConn(httptrace.GotConnInfo{})
			c.WroteHeaders()
			c.WroteRequest(httptrace.WroteRequestInfo{})
		}, returned: timeout, expected: TaskParallelModelPilotTransportDiagnosticsV1{TLS: phaseSucceeded, ConnectionAcquired: true, HeadersWritten: true, RequestWrite: requestWritten, TerminalOutcome: pilotTraceRoundTripErrorV1, ErrorClass: pilotTraceErrorTimeoutV1, TimeoutObserved: true, ContextState: pilotTraceContextActiveV1}},
		{name: "first byte then no response", hooks: func(c *httptrace.ClientTrace) { c.GotFirstResponseByte() }, returned: errors.New("opaque-diagnostic-secret"), expected: TaskParallelModelPilotTransportDiagnosticsV1{FirstResponseByte: true, TerminalOutcome: pilotTraceRoundTripErrorV1, ErrorClass: pilotTraceErrorOtherV1, ContextState: pilotTraceContextActiveV1}},
		{name: "deadline error but context active", returned: fmt.Errorf("opaque-diagnostic-secret: %w", context.DeadlineExceeded), expected: TaskParallelModelPilotTransportDiagnosticsV1{TerminalOutcome: pilotTraceRoundTripErrorV1, ErrorClass: pilotTraceErrorDeadlineV1, TimeoutObserved: true, ContextState: pilotTraceContextActiveV1}},
		{name: "actual context deadline", returned: context.DeadlineExceeded, contextMode: "deadline", expected: TaskParallelModelPilotTransportDiagnosticsV1{TerminalOutcome: pilotTraceRoundTripErrorV1, ErrorClass: pilotTraceErrorDeadlineV1, TimeoutObserved: true, ContextState: pilotTraceContextDeadlineV1}},
		{name: "actual context cancel", returned: context.Canceled, contextMode: "cancel", expected: TaskParallelModelPilotTransportDiagnosticsV1{TerminalOutcome: pilotTraceRoundTripErrorV1, ErrorClass: pilotTraceErrorCanceledV1, ContextState: pilotTraceContextCanceledV1}},
		{name: "callback absent missing response", expected: TaskParallelModelPilotTransportDiagnosticsV1{TerminalOutcome: pilotTraceMissingResponseV1, ErrorClass: pilotTraceErrorNoneV1, ContextState: pilotTraceContextActiveV1}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			cancel := func() {}
			if tc.contextMode == "deadline" {
				ctx, cancel = context.WithDeadline(ctx, time.Now().Add(-time.Second))
			} else if tc.contextMode == "cancel" {
				ctx, cancel = context.WithCancel(ctx)
			}
			defer cancel()
			audit := &taskParallelPilotAuditV1{}
			calls := 0
			const endpoint = "https://synthetic.example.invalid/v1/messages"
			transport := &taskParallelPilotTransportV1{role: "research-a", cap: 1, audit: audit, endpoint: endpoint, next: pilotTestTransport(func(req *http.Request) (*http.Response, error) {
				calls++
				c := httptrace.ContextClientTrace(req.Context())
				if c == nil {
					t.Fatal("missing trace")
				}
				if tc.hooks != nil {
					tc.hooks(c)
				}
				if tc.contextMode == "cancel" {
					cancel()
				}
				return nil, tc.returned
			})}
			newReq := func() *http.Request {
				req, e := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(`{"prompt":"raw-prompt-synthetic"}`))
				if e != nil {
					t.Fatal(e)
				}
				req.Header.Set("x-api-key", "synthetic-header-secret")
				return req
			}
			resp, err := transport.RoundTrip(newReq())
			if err == nil || resp != nil || calls != 1 || strings.Contains(err.Error(), "opaque-diagnostic-secret") {
				t.Fatal("failure not sanitized or count changed")
			}
			if _, err = transport.RoundTrip(newReq()); err == nil || calls != 1 {
				t.Fatal("duplicate attempt allowed")
			}
			rows := audit.snapshot()
			if len(rows) != 1 || !rows[0].Failed || rows[0].Closed || rows[0].HTTPStatus != 0 || rows[0].EndAt.IsZero() {
				t.Fatal("actual failed transport receipt altered")
			}
			want := tc.expected
			want.Version = 1
			if rows[0].Diagnostics != want {
				t.Fatalf("unexpected anonymous trace: got %+v want %+v", rows[0].Diagnostics, want)
			}
			wire, err := json.Marshal(rows)
			if err != nil {
				t.Fatal(err)
			}
			for _, bad := range []string{"private-host.invalid", "203.0.113.71", "opaque-diagnostic-secret", "raw-prompt-synthetic", "synthetic-header-secret", endpoint} {
				if strings.Contains(string(wire), bad) {
					t.Fatal("raw callback or request metadata escaped")
				}
			}
		})
	}
}

func TestTaskParallelModelPilotTransportDiagnosticsResponseV1(t *testing.T) {
	for _, tc := range []struct {
		name       string
		status     int
		tls        bool
		closeFails bool
	}{{"HTTPS success concurrent dial outcomes", 200, true, false}, {"success without TLS callback", 200, false, false}, {"HTTP non200 body closed", 429, true, false}, {"HTTP200 body close error", 200, true, true}} {
		t.Run(tc.name, func(t *testing.T) {
			const endpoint = "https://synthetic.example.invalid/v1/messages"
			audit := &taskParallelPilotAuditV1{}
			calls := 0
			var saved *httptrace.ClientTrace
			transport := &taskParallelPilotTransportV1{role: "research-b", cap: 1, audit: audit, endpoint: endpoint, next: pilotTestTransport(func(req *http.Request) (*http.Response, error) {
				calls++
				saved = httptrace.ContextClientTrace(req.Context())
				if saved == nil {
					t.Fatal("trace absent")
				}
				saved.GetConn("private-host.invalid:443")
				saved.DNSStart(httptrace.DNSStartInfo{Host: "private-host.invalid"})
				saved.DNSDone(httptrace.DNSDoneInfo{Addrs: []net.IPAddr{{IP: net.ParseIP("203.0.113.71")}}})
				// Parallel address candidates, one typed timeout and one success: preserve both observations, not a guessed failing phase.
				var wg sync.WaitGroup
				wg.Add(2)
				go func() {
					defer wg.Done()
					saved.ConnectStart("tcp4", "203.0.113.71:443")
					saved.ConnectDone("tcp4", "203.0.113.71:443", pilotDiagnosticTimeoutV1{})
				}()
				go func() {
					defer wg.Done()
					saved.ConnectStart("tcp6", "[2001:db8::1]:443")
					saved.ConnectDone("tcp6", "[2001:db8::1]:443", nil)
				}()
				wg.Wait()
				if tc.tls {
					saved.TLSHandshakeStart()
					saved.TLSHandshakeDone(tls.ConnectionState{ServerName: "private-host.invalid"}, nil)
				}
				saved.GotConn(httptrace.GotConnInfo{})
				saved.WroteHeaders()
				saved.WroteRequest(httptrace.WroteRequestInfo{})
				saved.GotFirstResponseByte()
				var body io.ReadCloser = io.NopCloser(strings.NewReader("synthetic"))
				if tc.closeFails {
					body = pilotTestCloseError{strings.NewReader("synthetic")}
				}
				return &http.Response{StatusCode: tc.status, Body: body, Header: http.Header{"X-Secret": []string{"opaque-diagnostic-secret"}}}, nil
			})}
			req, err := http.NewRequest(http.MethodPost, endpoint, strings.NewReader(`{"prompt":"synthetic"}`))
			if err != nil {
				t.Fatal(err)
			}
			resp, err := transport.RoundTrip(req)
			if err != nil || resp == nil || calls != 1 {
				t.Fatal("unexpected transport result")
			}
			pending := audit.snapshot()[0]
			if pending.Diagnostics.TerminalOutcome != pilotTraceResponseBodyPendingV1 || pending.Closed || pending.Failed || pending.Diagnostics.ErrorClass != pilotTraceErrorNoneV1 || !pending.Diagnostics.FirstResponseByte || pending.HTTPStatus != tc.status {
				t.Fatal("pending response not observed")
			}
			if !pending.Diagnostics.Connect.Started || !pending.Diagnostics.Connect.Succeeded || !pending.Diagnostics.Connect.Failed || !pending.Diagnostics.Connect.TimeoutObserved || pending.Diagnostics.TimeoutObserved {
				t.Fatal("aggregate connect observations mislabeled as terminal failure")
			}
			if pending.Diagnostics.TLS.Started != tc.tls || pending.Diagnostics.TLS.Succeeded != tc.tls || pending.Diagnostics.TLS.Failed {
				t.Fatal("TLS phase incorrectly inferred")
			}
			if !pending.Diagnostics.RequestWrite.Succeeded || pending.Diagnostics.RequestWrite.Failed || pending.Diagnostics.RequestWrite.Started || !pending.Diagnostics.HeadersWritten {
				t.Fatal("request write observations not factual")
			}
			closeErr := resp.Body.Close()
			if (closeErr != nil) != tc.closeFails {
				t.Fatal("body close changed")
			}
			final := audit.snapshot()[0]
			if tc.closeFails {
				if final.Diagnostics.TerminalOutcome != pilotTraceBodyCloseErrorV1 || final.Diagnostics.ErrorClass != pilotTraceErrorOtherV1 || final.Closed || !final.Failed {
					t.Fatal("close failure unlabeled")
				}
			} else {
				if final.Diagnostics.TerminalOutcome != pilotTraceBodyClosedV1 || final.Diagnostics.ErrorClass != pilotTraceErrorNoneV1 || !final.Closed || final.Failed {
					t.Fatal("body closure mislabeled")
				}
			}
			if taskParallelPilotPhysicalSuccessV1(final) != (tc.status == 200 && !tc.closeFails) {
				t.Fatal("strict original physical success changed")
			}
			// Late callbacks after close cannot amend a terminal receipt; independent snapshots can race these hooks safely.
			var wg sync.WaitGroup
			for i := 0; i < 20; i++ {
				wg.Add(2)
				go func() {
					defer wg.Done()
					saved.TLSHandshakeStart()
					saved.TLSHandshakeDone(tls.ConnectionState{ServerName: "private-host.invalid"}, pilotDiagnosticTimeoutV1{})
					saved.WroteRequest(httptrace.WroteRequestInfo{Err: pilotDiagnosticTimeoutV1{}})
				}()
				go func() {
					defer wg.Done()
					if !reflect.DeepEqual(final, audit.snapshot()[0]) {
						t.Error("late callback changed sealed row")
					}
				}()
			}
			wg.Wait()
			if !reflect.DeepEqual(final, audit.snapshot()[0]) {
				t.Fatal("sealed row mutated")
			}
			wire, err := json.Marshal(final)
			if err != nil || strings.Contains(string(wire), "private-host.invalid") || strings.Contains(string(wire), "203.0.113.71") || strings.Contains(string(wire), "opaque-diagnostic-secret") {
				t.Fatal("raw callback/header leaked")
			}
		})
	}
}

func TestTaskParallelModelPilotTransportDiagnosticsSealedFailureV1(t *testing.T) {
	const endpoint = "https://synthetic.example.invalid/v1/messages"
	audit := &taskParallelPilotAuditV1{}
	var saved *httptrace.ClientTrace
	transport := &taskParallelPilotTransportV1{role: "probe", cap: 2, audit: audit, endpoint: endpoint, next: pilotTestTransport(func(req *http.Request) (*http.Response, error) {
		saved = httptrace.ContextClientTrace(req.Context())
		return nil, pilotDiagnosticTimeoutV1{}
	})}
	req, err := http.NewRequest(http.MethodPost, endpoint, strings.NewReader(`{"synthetic":true}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = transport.RoundTrip(req); err == nil {
		t.Fatal("fake failure accepted")
	}
	final := audit.snapshot()[0]
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			saved.DNSStart(httptrace.DNSStartInfo{Host: "private-host.invalid"})
			saved.DNSDone(httptrace.DNSDoneInfo{})
			saved.GotFirstResponseByte()
		}()
		go func() {
			defer wg.Done()
			if audit.snapshot()[0] != final {
				t.Error("sealed failure modified")
			}
		}()
	}
	wg.Wait()
	if audit.snapshot()[0] != final {
		t.Fatal("late callbacks changed failed receipt")
	}
}

// TestTaskParallelModelPilotTLSHandshakeCapV1 直接核对受审实际工厂的专属 HTTP 栈；不执行网络请求。
func TestTaskParallelModelPilotTLSHandshakeCapV1(t *testing.T) {
	for _, tc := range []struct {
		name    string
		route   string
		timeout time.Duration
		role    string
		cap     uint64
	}{
		{"direct probe total 120s", TaskParallelModelPilotDirectV1, 120 * time.Second, "probe", taskParallelModelPilotProbeCapV1},
		{"direct root shorter total 15s", TaskParallelModelPilotDirectV1, 15 * time.Second, "research-a", 1},
		{"loopback probe total 120s", TaskParallelModelPilotLoopbackV1, 120 * time.Second, "probe", taskParallelModelPilotProbeCapV1},
		{"loopback root shorter total 15s", TaskParallelModelPilotLoopbackV1, 15 * time.Second, "research-b", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scope := modelPilotScopeForTest(t, tc.route)
			scope.Config.Provider.RequestTimeout = tc.timeout.String()
			review, err := ReviewTaskParallelModelPilotProviderV1(scope, tc.route)
			if err != nil {
				t.Fatal(err)
			}
			audit := &taskParallelPilotAuditV1{}
			// 仅传入合成字符串，不读取进程凭据，也不调用 Stream。
			secret := "synthetic-never-sent"
			if tc.route == TaskParallelModelPilotLoopbackV1 {
				secret = ""
			}
			p, err := taskParallelPilotProviderForV1(scope.Config, review, tc.role, tc.cap, audit, secret)
			if err != nil {
				t.Fatal(err)
			}
			pilot, ok := p.(taskParallelPilotProviderV1)
			if !ok || pilot.audit != audit || pilot.role != tc.role || pilot.maxOutputTokens != review.MaxOutputTokens {
				t.Fatal("reviewed pilot adapter identity changed")
			}
			var client *http.Client
			switch adapter := pilot.Provider.(type) {
			case anthropicmessages.Client:
				if tc.route != TaskParallelModelPilotDirectV1 || !adapter.DisableRetry || adapter.APIKey != secret {
					t.Fatal("direct adapter policy changed")
				}
				client = adapter.HTTPClient
			case openaicompat.Client:
				if tc.route != TaskParallelModelPilotLoopbackV1 || !adapter.DisableRetry || adapter.APIKey != "" {
					t.Fatal("loopback adapter policy changed")
				}
				client = adapter.HTTPClient
			default:
				t.Fatal("unexpected adapter route")
			}
			if client == nil || client.Timeout != tc.timeout || client.CheckRedirect == nil || !errors.Is(client.CheckRedirect(nil, nil), http.ErrUseLastResponse) {
				t.Fatal("reviewed total timeout or redirect guard changed")
			}
			physical, ok := client.Transport.(*taskParallelPilotTransportV1)
			if !ok || physical.role != tc.role || physical.cap != tc.cap || physical.audit != audit {
				t.Fatal("reviewed physical attempt cap changed")
			}
			transport, ok := physical.next.(*http.Transport)
			if !ok || transport.TLSHandshakeTimeout != 30*time.Second || transport.Proxy != nil || !transport.DisableKeepAlives {
				t.Fatal("expected private 30s TLS cap with existing no-proxy and fresh-connection guards")
			}
			if len(audit.snapshot()) != 0 {
				t.Fatal("factory construction unexpectedly recorded transport attempts")
			}
		})
	}
}
