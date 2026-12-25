// [INPUT]: 纯合成角色、逻辑消息、真实 Anthropic 线协议形状及无网络 RoundTripper。
// [OUTPUT]: 专属请求/实际正文与物理前置/语义与凭据回显/闭合无重试拒绝分类、标准停止原因/预算边界与零语义/冷派发来源/一次限制的正反例。
// [POS]: 不运行真正 Provider、工具或任务，不依赖真实配置、密钥或项目。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/ports"
)

type decisionDeliveryRoundTripTestV1 func(*http.Request) (*http.Response, error)

func (f decisionDeliveryRoundTripTestV1) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

type decisionDeliveryProviderTestV1 func(context.Context, ports.ModelRequest, func(ports.ModelEvent) error) error

func (f decisionDeliveryProviderTestV1) Stream(ctx context.Context, r ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	return f(ctx, r, emit)
}

func decisionDeliveryRequestFixtureTestV1(role string) (ports.ModelRequest, config.Config, []byte) {
	model := taskParallelModelPilotModelV1
	r := ports.ModelRequest{Model: model, Messages: []ports.Message{{Role: "system", Content: "synthetic system"}, {Role: "user", Content: "synthetic user"}}, Tools: []ports.ToolSpec{{Name: "read_file"}, {Name: "list_files"}, {Name: "search_text"}}}
	var cfg config.Config
	cap := 512
	cfg.Provider.Generation = &config.ProviderGenerationConfig{MaxOutputTokens: &cap}
	raw := []byte(`{"model":"MiniMax-M3.1-Flash","max_tokens":512,"system":"synthetic system","messages":[{"role":"user","content":[{"type":"text","text":"synthetic user"}]}],"stream":true}`)
	if role == "worker" {
		r.Tools = append(r.Tools, ports.ToolSpec{Name: "exec_command"}, ports.ToolSpec{Name: "apply_patch", Description: "synthetic patch declaration", Parameters: json.RawMessage(`{"type":"object"}`)})
		raw = []byte(`{"model":"MiniMax-M3.1-Flash","max_tokens":512,"system":"synthetic system","messages":[{"role":"user","content":[{"type":"text","text":"synthetic user"}]}],"tools":[{"name":"apply_patch","description":"synthetic patch declaration","input_schema":{"type":"object"}}],"stream":true}`)
	}
	return r, cfg, raw
}

func TestWorkerDecisionDeliveryRequestWireV1(t *testing.T) {
	t.Run("cold_dispatch_runlink_prompt", func(t *testing.T) {
		for _, role := range []string{"research-a", "research-b", "worker"} {
			link := decisionDeliveryRunLinkV1{PromptSHA256: taskParallelEvidenceDigestV2([]byte("actual prompt")), PromptBytes: 13}
			s := &workflow.TaskParallelDecisionDeliverySnapshotV1{Dispatches: map[string]workflow.TaskParallelDecisionDeliveryDispatchRecordV1{}}
			if e := requireDecisionDeliveryDispatchPromptV1(s, role, link); e != nil {
				t.Fatal("pre-dispatch bound read rejected")
			}
			pin := workflow.TaskParallelDecisionDeliveryDispatchPayloadV1{StepID: role, UserPromptSHA256: link.PromptSHA256, UserPromptBytes: link.PromptBytes}
			s.Dispatches[role] = workflow.TaskParallelDecisionDeliveryDispatchRecordV1{Payload: pin}
			if e := requireDecisionDeliveryDispatchPromptV1(s, role, link); e != nil {
				t.Fatal("matching prompt rejected")
			}
			for _, change := range []workflow.TaskParallelDecisionDeliveryDispatchPayloadV1{
				{StepID: role, UserPromptSHA256: taskParallelEvidenceDigestV2([]byte("other prompt!")), UserPromptBytes: link.PromptBytes},
				{StepID: role, UserPromptSHA256: link.PromptSHA256, UserPromptBytes: link.PromptBytes + 1},
			} {
				// 声明中的派发和物理收据相互匹配，也不能代替独立原 RunLink。
				receipt := TaskParallelDecisionDeliveryPhysicalReceiptV1{Dispatch: change}
				s.Dispatches[role] = workflow.TaskParallelDecisionDeliveryDispatchRecordV1{Payload: receipt.Dispatch}
				if e := requireDecisionDeliveryDispatchPromptV1(s, role, link); !errors.Is(e, ErrStateCorrupt) {
					t.Fatal("foreign dispatch prompt accepted")
				}
			}
		}
	})
	t.Run("exact_launch_review_digest", func(t *testing.T) {
		digest := func(v WorkerDecisionDeliveryLaunchReviewV1) string {
			d, e := decisionDeliveryLaunchDigestV1(v)
			if e != nil {
				t.Fatal(e)
			}
			return d
		}
		v := WorkerDecisionDeliveryLaunchReviewV1{Version: 1, Prepared: WorkerDecisionDeliveryPreparationReviewV1{Identity: workflow.TaskParallelDecisionDeliveryIdentityV1{StateScopeHash: "original-scope", ReviewedPlanDigest: "original-plan"}}, Provider: TaskParallelModelPilotProviderReviewV1{Digest: "provider-review"}, AdmissionDecision: "decision", AdmissionEvidence: "evidence", RootPromptSHA256: [2]string{"a", "b"}, D1: workflow.WorkerDecisionHandoffProposalV1{Text: "old", Rationale: "synthetic"}, D2: workflow.WorkerDecisionHandoffProposalV1{Text: "new", Rationale: "synthetic"}, ModelRequestCap: 3}
		original := digest(v)
		v.Digest = original
		if digest(v) != original {
			t.Fatal("self digest changed")
		}
		for _, tc := range []struct {
			name   string
			mutate func(*WorkerDecisionDeliveryLaunchReviewV1)
		}{
			{"admission_decision", func(p *WorkerDecisionDeliveryLaunchReviewV1) { p.AdmissionDecision += "different" }},
			{"admission_evidence", func(p *WorkerDecisionDeliveryLaunchReviewV1) { p.AdmissionEvidence += "different" }},
			{"prepared_scope", func(p *WorkerDecisionDeliveryLaunchReviewV1) { p.Prepared.Identity.StateScopeHash += "different" }},
			{"prepared_plan", func(p *WorkerDecisionDeliveryLaunchReviewV1) { p.Prepared.Identity.ReviewedPlanDigest += "different" }},
			{"D1", func(p *WorkerDecisionDeliveryLaunchReviewV1) { p.D1.Rationale += "different" }},
			{"D2", func(p *WorkerDecisionDeliveryLaunchReviewV1) { p.D2.Rationale += "different" }},
			{"budget", func(p *WorkerDecisionDeliveryLaunchReviewV1) { p.ModelRequestCap++ }},
			{"provider", func(p *WorkerDecisionDeliveryLaunchReviewV1) { p.Provider.Digest += "different" }},
			{"root_prompt", func(p *WorkerDecisionDeliveryLaunchReviewV1) { p.RootPromptSHA256[0] += "different" }},
		} {
			t.Run(tc.name, func(t *testing.T) {
				changed := v
				tc.mutate(&changed)
				if digest(changed) == original {
					t.Fatal("wrong launch identity accepted")
				}
			})
		}
	})
	for _, role := range []string{"research-a", "research-b", "worker"} {
		t.Run(role, func(t *testing.T) {
			r, cfg, raw := decisionDeliveryRequestFixtureTestV1(role)
			exact, w, e := decisionDeliveryRequestV1(role, "synthetic user", r.Model, r)
			if e != nil {
				t.Fatal(e)
			}
			w, e = decisionDeliveryHTTPBodyV1(raw, exact, cfg, w)
			if e != nil || w.HTTPBodySHA256 != taskParallelEvidenceDigestV2(raw) || w.HTTPBodyBytes != int64(len(raw)) || w.LogicalRequestSHA256 == "" || w.UserPromptSHA256 != taskParallelEvidenceDigestV2([]byte("synthetic user")) {
				t.Fatal("wire proof", e)
			}
			for _, tc := range []struct {
				name     string
				old, new []byte
			}{
				{"wrong_user", []byte("synthetic user"), []byte("other user")},
				{"wrong_model", []byte(taskParallelModelPilotModelV1), []byte("other")},
				{"wrong_max", []byte(`"max_tokens":512`), []byte(`"max_tokens":1024`)},
				{"extra_field", []byte(`"stream":true`), []byte(`"stream":true,"extra":true`)},
				{"duplicate_field", []byte(`"stream":true`), []byte(`"stream":true,"stream":true`)},
				{"wrong_role", []byte(`"role":"user"`), []byte(`"role":"assistant"`)},
			} {
				t.Run(tc.name, func(t *testing.T) {
					if _, e := decisionDeliveryHTTPBodyV1(bytes.Replace(raw, tc.old, tc.new, 1), exact, cfg, w); e == nil {
						t.Fatal("wrong HTTP accepted")
					}
				})
			}
		})
	}
	r, _, _ := decisionDeliveryRequestFixtureTestV1("research-a")
	r.Messages = append(r.Messages, ports.Message{Role: "user", Content: "extra"})
	if _, _, e := decisionDeliveryRequestV1("research-a", "synthetic user", r.Model, r); e == nil {
		t.Fatal("extra user accepted")
	}
	r, _, _ = decisionDeliveryRequestFixtureTestV1("research-a")
	r.Tools = append(r.Tools, ports.ToolSpec{Name: "apply_patch"})
	if _, _, e := decisionDeliveryRequestV1("research-a", "synthetic user", r.Model, r); e == nil {
		t.Fatal("root writable tool accepted")
	}
}

func TestWorkerDecisionDeliveryPreSendOrderV1(t *testing.T) {
	const endpoint = "https://invalid.example/v1/messages" // no real dial; use in-process test RoundTripper.
	ctx := context.Background()
	r, cfg, body := decisionDeliveryRequestFixtureTestV1("research-a")
	exact, wire, e := decisionDeliveryRequestV1("research-a", "synthetic user", r.Model, r)
	if e != nil {
		t.Fatal(e)
	}
	for _, denied := range []bool{true, false} {
		pins, sends := 0, 0
		tr := &decisionDeliveryTransportV1{endpoint: endpoint, cfg: cfg, request: exact, wire: wire, preSend: func(_ context.Context, v decisionDeliveryWireV1) error {
			pins++
			if v.HTTPBodySHA256 != taskParallelEvidenceDigestV2(body) || sends != 0 {
				t.Fatal("pin not before physical")
			}
			if denied {
				return errors.New("synthetic unconfirmed")
			}
			return nil
		}, next: decisionDeliveryRoundTripTestV1(func(sent *http.Request) (*http.Response, error) {
			if pins != 1 {
				t.Fatal("unconfirmed dispatch reached physical")
			}
			actual, readErr := io.ReadAll(sent.Body)
			closeErr := sent.Body.Close()
			copyBody, cloneErr := sent.GetBody()
			if cloneErr != nil {
				t.Fatal("verified clone unavailable")
			}
			cloned, cloneReadErr := io.ReadAll(copyBody)
			cloneCloseErr := copyBody.Close()
			if readErr != nil || closeErr != nil || cloneReadErr != nil || cloneCloseErr != nil ||
				!bytes.Equal(actual, body) || !bytes.Equal(cloned, body) || sent.ContentLength != int64(len(body)) {
				t.Fatal("forwarded physical body does not match verified bytes")
			}
			sends++
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("synthetic closed"))}, nil
		})}
		req, e := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
		if e != nil {
			t.Fatal(e)
		}
		res, e := tr.RoundTrip(req)
		if denied {
			if e == nil || sends != 0 {
				t.Fatal("denied send")
			}
		} else {
			if e != nil || sends != 1 {
				t.Fatal("one send", e)
			}
			res.Body.Close()
		}
		if _, e = tr.RoundTrip(req); e == nil || pins != 1 || sends > 1 {
			t.Fatal("retry admitted")
		}
	}
	for _, tc := range []struct {
		name, secret      string
		mismatch, escaped bool
	}{
		{"body_getbody_mismatch", "", true, false},
		{"echoed_secret_physical_body", "synthetic user", false, false},
		{"echoed_secret_escaped_physical_body", "synthetic user", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pins, sends := 0, 0
			tr := &decisionDeliveryTransportV1{
				endpoint: endpoint, secret: tc.secret, cfg: cfg, request: exact, wire: wire,
				preSend: func(_ context.Context, _ decisionDeliveryWireV1) error {
					pins++
					return nil
				},
				next: decisionDeliveryRoundTripTestV1(func(_ *http.Request) (*http.Response, error) {
					sends++
					return nil, errors.New("unexpected physical send")
				}),
			}
			raw := body
			if tc.escaped {
				raw = bytes.Replace(body, []byte("synthetic user"), []byte("synthetic\\u0020user"), 1)
				if bytes.Contains(raw, []byte(tc.secret)) {
					t.Fatal("invalid synthetic escaped body")
				}
				if _, e := decisionDeliveryHTTPBodyV1(raw, exact, cfg, wire); e != nil {
					t.Fatal("escaped synthetic body does not otherwise satisfy contract")
				}
			}
			req, e := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
			if e != nil {
				t.Fatal(e)
			}
			if tc.mismatch {
				actual := bytes.Replace(body, []byte("synthetic user"), []byte("different user"), 1)
				if bytes.Equal(actual, body) || len(actual) != len(body) {
					t.Fatal("invalid synthetic mismatch")
				}
				req.Body = io.NopCloser(bytes.NewReader(actual))
			}
			if _, e := tr.RoundTrip(req); !errors.Is(e, ErrTaskConflict) || pins != 0 || sends != 0 {
				t.Fatal("unsafe physical body reached dispatch")
			}
		})
	}
}

// 纯合成拒绝必须以既有 ClassifiedError 接口返回固定分类、没有摘要或响应残留，且不可重试。
func verifyDecisionDeliveryFailureTestV1(t *testing.T, sem decisionDeliverySemanticV1, err error, want decisionDeliveryFailureV1) {
	t.Helper()
	var got ports.ClassifiedError
	if want == deliveryFailureNoneV1 || sem != (decisionDeliverySemanticV1{}) || !errors.Is(err, ErrTaskConflict) ||
		!errors.As(err, &got) || got.IsRetryable() || got.ErrorClass() != want.ErrorClass() || err.Error() != want.ErrorClass() {
		t.Fatal("closed, nonretryable diagnostic lost")
	}
}

func TestWorkerDecisionDeliverySemanticV1(t *testing.T) {
	args, e := workflow.WorkerDecisionDeliveryPatchArgumentsV1()
	if e != nil {
		t.Fatal(e)
	}
	tool := ports.ToolCall{ID: "synthetic-call", Name: "apply_patch", Arguments: args}
	echoID := tool
	echoID.ID = "synthetic-secret"
	usage := ports.Usage{PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15}
	for _, tc := range []struct {
		name, role, text, stop string
		tool                   *ports.ToolCall
		usage                  *ports.Usage
		err                    bool
	}{
		{"question", "research-a", `{"question":"Which harmless marker should we choose?"}`, "end_turn", nil, &usage, false},
		{"finding", "research-b", `{"finding":"The marker is absent."}`, "end_turn", nil, &usage, false},
		{"writer", "worker", "", "tool_use", &tool, &usage, false},
		{"swapped", "research-a", `{"finding":"not a question"}`, "end_turn", nil, &usage, true},
		{"noncanonical", "research-a", `{ "question":"not canonical" }`, "end_turn", nil, &usage, true},
		{"empty", "research-a", "", "end_turn", nil, &usage, true},
		{"wrong_stop", "research-a", `{"question":"Which?"}`, "max_tokens", nil, &usage, true},
		{"unexpected_tool", "research-b", `{"finding":"Observation"}`, "end_turn", &tool, &usage, true},
		{"missing_usage", "research-a", `{"question":"Which?"}`, "end_turn", nil, nil, true},
		{"writer_no_tool", "worker", "No proposal.", "tool_use", nil, &usage, true},
		{"writer_wrong_stop", "worker", "", "end_turn", &tool, &usage, true},
		{"echoed_secret_tool_id", "worker", "", "tool_use", &echoID, &usage, true},
		{"echoed_secret", "research-a", `{"question":"synthetic-secret"}`, "end_turn", nil, &usage, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			emitted, calls := 0, 0
			fake := decisionDeliveryProviderTestV1(func(_ context.Context, _ ports.ModelRequest, emit func(ports.ModelEvent) error) error {
				calls++
				if tc.text != "" {
					if e := emit(ports.ModelEvent{Kind: ports.TextDelta, Text: tc.text}); e != nil {
						return e
					}
				}
				if tc.tool != nil {
					if e := emit(ports.ModelEvent{Kind: ports.ToolCallEvent, ToolCall: tc.tool}); e != nil {
						return e
					}
				}
				if tc.usage != nil {
					if e := emit(ports.ModelEvent{Kind: ports.UsageEvent, Usage: tc.usage}); e != nil {
						return e
					}
				}
				return emit(ports.ModelEvent{Kind: ports.Done, StopReason: tc.stop, ProtocolBlocks: []ports.ProtocolBlock{{Type: "thinking", Thinking: "opaque never forwarded"}}})
			})
			sem, e := decisionDeliveryStreamV1(context.Background(), fake, tc.role, "fixture-result", "synthetic-secret", 512, ports.ModelRequest{}, func(ev ports.ModelEvent) error {
				emitted++
				if len(ev.ProtocolBlocks) != 0 {
					t.Fatal("opaque response exposed")
				}
				return nil
			})
			if calls != 1 || tc.err != (e != nil) || tc.err && emitted != 0 || !tc.err && (emitted == 0 || sem.Usage != usage) {
				t.Fatal("semantic guard", e)
			}
			if tc.err {
				expected := map[string]decisionDeliveryFailureV1{
					"swapped":               deliveryFailureRootShapeV1,
					"noncanonical":          deliveryFailureRootCanonicalV1,
					"empty":                 deliveryFailureRootBoundsV1,
					"wrong_stop":            deliveryFailureStopMaxTokensV1,
					"unexpected_tool":       deliveryFailureToolV1,
					"missing_usage":         deliveryFailureUsageMissingV1,
					"writer_no_tool":        deliveryFailureWriterProposalV1,
					"writer_wrong_stop":     deliveryFailureStopEndTurnV1,
					"echoed_secret_tool_id": deliveryFailureSecretV1,
					"echoed_secret":         deliveryFailureSecretV1,
				}
				verifyDecisionDeliveryFailureTestV1(t, sem, e, expected[tc.name])
			}
		})
	}
	t.Run("decoded_secret", func(t *testing.T) {
		const escapedSecret = "synthetic\u2028secret"
		for _, role := range []string{"research-a", "research-b"} {
			key := "question"
			if role == "research-b" {
				key = "finding"
			}
			raw := []byte("{\"" + key + "\":\"synthetic\\u2028secret\"}")
			if bytes.Contains(raw, []byte(escapedSecret)) || !decisionDeliveryJSONSecretV1(raw, escapedSecret) || decisionDeliveryRootAnswerV1(role, raw) != nil {
				t.Fatal("invalid otherwise-admissible escaped secret fixture")
			}
			fake := decisionDeliveryProviderTestV1(func(_ context.Context, _ ports.ModelRequest, emit func(ports.ModelEvent) error) error {
				if e := emit(ports.ModelEvent{Kind: ports.TextDelta, Text: string(raw)}); e != nil {
					return e
				}
				if e := emit(ports.ModelEvent{Kind: ports.UsageEvent, Usage: &usage}); e != nil {
					return e
				}
				return emit(ports.ModelEvent{Kind: ports.Done, StopReason: "end_turn"})
			})
			emitted := 0
			if _, e := decisionDeliveryStreamV1(context.Background(), fake, role, "fixture-result", escapedSecret, 512, ports.ModelRequest{}, func(_ ports.ModelEvent) error {
				emitted++
				return nil
			}); !errors.Is(e, ErrTaskConflict) || emitted != 0 {
				t.Fatal("escaped decoded root secret exposed")
			} else {
				verifyDecisionDeliveryFailureTestV1(t, decisionDeliverySemanticV1{}, e, deliveryFailureSecretV1)
			}
		}
		nested := []byte("{\"tools\":[{\"input_schema\":{\"synthetic\\u002dsecret\":\"x\"}}]}")
		if bytes.Contains(nested, []byte("synthetic-secret")) || !decisionDeliveryJSONSecretV1(nested, "synthetic-secret") ||
			decisionDeliveryJSONSecretV1(nested, "other-secret") {
			t.Fatal("nested decoded JSON secret guard")
		}
	})
	bad := tool
	bad.Arguments = bytes.Replace(args, []byte("answer.txt"), []byte("other.txt"), 1)
	if _, _, e = decisionDeliveryPatchV1(bad, "fixture-result"); e == nil {
		t.Fatal("foreign path accepted")
	}
	bad = tool
	bad.Arguments = bytes.Replace(args, []byte(`"mode":"create"`), []byte(`"mode":"create","mode":"create"`), 1)
	if _, _, e = decisionDeliveryPatchV1(bad, "fixture-result"); e == nil {
		t.Fatal("duplicate field accepted")
	}
}

// 新模式专用失败观察不接网络、不创建真实 Run、不中断或改变旧 Provider guard。
func TestWorkerDecisionDeliveryFailureDiagnosticsV1(t *testing.T) {
	t.Run("stop_reason_and_usage_cap", func(t *testing.T) {
		for _, tc := range []struct {
			name, role, stop, class string
			cap, completion         int
			want                    decisionDeliveryFailureV1
		}{
			{"root_normal_512", "research-a", "end_turn", "", 512, 512, deliveryFailureNoneV1},
			{"root_normal_1024", "research-b", "end_turn", "", 1024, 1024, deliveryFailureNoneV1},
			{"root_over_1024", "research-b", "end_turn", "decision_delivery_usage_above_cap", 1024, 1025, deliveryFailureUsageCapV1},
			{"root_max_at_512", "research-a", "max_tokens", "decision_delivery_stop_role_mismatch_max_tokens", 512, 512, deliveryFailureStopMaxTokensV1},
			{"root_max_at_1024", "research-b", "max_tokens", "decision_delivery_stop_role_mismatch_max_tokens", 1024, 1024, deliveryFailureStopMaxTokensV1},
			{"root_max_below_cap", "research-b", "max_tokens", "decision_delivery_stop_role_mismatch_max_tokens", 1024, 10, deliveryFailureStopMaxTokensV1},
			{"root_sequence", "research-a", "stop_sequence", "decision_delivery_stop_role_mismatch_stop_sequence", 1024, 10, deliveryFailureStopSequenceV1},
			{"root_tool_use_no_call", "research-b", "tool_use", "decision_delivery_stop_role_mismatch_tool_use", 1024, 10, deliveryFailureStopToolUseV1},
			{"root_pause", "research-a", "pause_turn", "decision_delivery_stop_role_mismatch_pause_turn", 1024, 10, deliveryFailureStopPauseTurnV1},
			{"root_refusal", "research-b", "refusal", "decision_delivery_stop_role_mismatch_refusal", 1024, 10, deliveryFailureStopRefusalV1},
			{"root_context", "research-a", "model_context_window_exceeded", "decision_delivery_stop_role_mismatch_model_context_window_exceeded", 1024, 10, deliveryFailureStopContextWindowV1},
			{"root_unknown", "research-b", "synthetic-untrusted-stop-value", "decision_delivery_stop_role_mismatch", 1024, 10, deliveryFailureStopRoleV1},
			{"root_missing", "research-a", "", "decision_delivery_stop_missing", 1024, 10, deliveryFailureStopMissingV1},
			{"writer_normal_1024", "worker", "tool_use", "", 1024, 1024, deliveryFailureNoneV1},
			{"writer_end_turn", "worker", "end_turn", "decision_delivery_stop_role_mismatch_end_turn", 1024, 10, deliveryFailureStopEndTurnV1},
		} {
			t.Run(tc.name, func(t *testing.T) {
				calls, emitted := 0, 0
				usage := ports.Usage{PromptTokens: 10, CompletionTokens: tc.completion, TotalTokens: 10 + tc.completion}
				fake := decisionDeliveryProviderTestV1(func(_ context.Context, _ ports.ModelRequest, emit func(ports.ModelEvent) error) error {
					calls++
					var event ports.ModelEvent
					switch tc.role {
					case "research-a":
						event = ports.ModelEvent{Kind: ports.TextDelta, Text: "{\"question\":\"Which?\"}"}
					case "research-b":
						event = ports.ModelEvent{Kind: ports.TextDelta, Text: "{\"finding\":\"Absent.\"}"}
					case "worker":
						args, err := workflow.WorkerDecisionDeliveryPatchArgumentsV1()
						if err != nil {
							t.Fatal("invalid fixture")
						}
						event = ports.ModelEvent{Kind: ports.ToolCallEvent, ToolCall: &ports.ToolCall{ID: "synthetic-call", Name: "apply_patch", Arguments: args}}
					}
					if err := emit(event); err != nil {
						return err
					}
					if err := emit(ports.ModelEvent{Kind: ports.UsageEvent, Usage: &usage}); err != nil {
						return err
					}
					return emit(ports.ModelEvent{Kind: ports.Done, StopReason: tc.stop})
				})
				sem, err := decisionDeliveryStreamV1(context.Background(), fake, tc.role, "fixture-result", "synthetic-secret", tc.cap, ports.ModelRequest{}, func(_ ports.ModelEvent) error { emitted++; return nil })
				if calls != 1 {
					t.Fatal("unexpected call count")
				}
				if tc.want == deliveryFailureNoneV1 {
					if err != nil || emitted != 3 || sem.Usage != usage || sem.StopReason != tc.stop {
						t.Fatal("valid role and boundary altered")
					}
					return
				}
				if emitted != 0 {
					t.Fatal("rejected stop leaked events")
				}
				verifyDecisionDeliveryFailureTestV1(t, sem, err, tc.want)
				var got ports.ClassifiedError
				if !errors.As(err, &got) || got.ErrorClass() != tc.class || err.Error() != tc.class {
					t.Fatal("wrong fixed standard stop reason class")
				}
			})
		}
	})
	usage := ports.Usage{PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15}
	usageEvent := ports.ModelEvent{Kind: ports.UsageEvent, Usage: &usage}
	done := ports.ModelEvent{Kind: ports.Done, StopReason: "end_turn"}
	text := func(s string) ports.ModelEvent { return ports.ModelEvent{Kind: ports.TextDelta, Text: s} }
	realText := text("{\"question\":\"Which?\"}")
	// 合成输入包括不会被记录的自由响应和底层错误，拒绝原因不携带它们。
	for _, tc := range []struct {
		name       string
		events     []ports.ModelEvent
		adapterErr error
		want       decisionDeliveryFailureV1
	}{
		{"adapter", nil, errors.New("synthetic opaque error payload"), deliveryFailureAdapterV1},
		{"stream_incomplete", []ports.ModelEvent{realText, usageEvent}, nil, deliveryFailureIncompleteV1},
		{"usage_nil", []ports.ModelEvent{{Kind: ports.UsageEvent}}, nil, deliveryFailureUsageMissingV1},
		{"usage_duplicate", []ports.ModelEvent{usageEvent, usageEvent}, nil, deliveryFailureUsageDuplicateV1},
		{"usage_zero", []ports.ModelEvent{{Kind: ports.UsageEvent, Usage: &ports.Usage{PromptTokens: 10, CompletionTokens: 0, TotalTokens: 10}}}, nil, deliveryFailureUsageNonpositiveV1},
		{"usage_above_cap", []ports.ModelEvent{{Kind: ports.UsageEvent, Usage: &ports.Usage{PromptTokens: 10, CompletionTokens: 513, TotalTokens: 523}}}, nil, deliveryFailureUsageCapV1},
		{"usage_total", []ports.ModelEvent{{Kind: ports.UsageEvent, Usage: &ports.Usage{PromptTokens: 10, CompletionTokens: 5, TotalTokens: 14}}}, nil, deliveryFailureUsageTotalV1},
		{"stop_missing", []ports.ModelEvent{usageEvent, {Kind: ports.Done}}, nil, deliveryFailureStopMissingV1},
		{"event_after_done", []ports.ModelEvent{usageEvent, done, realText}, nil, deliveryFailureAfterDoneV1},
		{"unknown_event", []ports.ModelEvent{{Kind: "synthetic-untrusted-event"}}, nil, deliveryFailureEventV1},
		{"text_limit", []ports.ModelEvent{text(strings.Repeat("x", 8193))}, nil, deliveryFailureTextLimitV1},
		{"invalid_utf8", []ports.ModelEvent{text(string([]byte{0xff})), usageEvent, done}, nil, deliveryFailureUTF8V1},
		{"redaction_changed", []ports.ModelEvent{text("{\"question\":\"Bearer syntheticopaquevalue\"}"), usageEvent, done}, nil, deliveryFailureRedactionV1},
		{"invalid_json", []ports.ModelEvent{text("NOT-JSON"), usageEvent, done}, nil, deliveryFailureRootJSONV1},
		{"duplicate_key", []ports.ModelEvent{text("{\"question\":\"Q\",\"question\":\"Q\"}"), usageEvent, done}, nil, deliveryFailureRootShapeV1},
		{"root_text_empty", []ports.ModelEvent{text("{\"question\":\"\"}"), usageEvent, done}, nil, deliveryFailureRootTextV1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls, emitted := 0, 0
			fake := decisionDeliveryProviderTestV1(func(_ context.Context, _ ports.ModelRequest, emit func(ports.ModelEvent) error) error {
				calls++
				for _, ev := range tc.events {
					if e := emit(ev); e != nil {
						// 模拟原 pilot guard 遮蔽回调错误；最先观察的固定分类仍须保留。
						return errors.New("synthetic masked callback error")
					}
				}
				return tc.adapterErr
			})
			sem, err := decisionDeliveryStreamV1(context.Background(), fake, "research-a", "fixture-result", "synthetic-secret", 512, ports.ModelRequest{}, func(_ ports.ModelEvent) error { emitted++; return nil })
			if calls != 1 || emitted != 0 {
				t.Fatal("rejected provider output escaped or second attempt")
			}
			verifyDecisionDeliveryFailureTestV1(t, sem, err, tc.want)
		})
	}
	for _, tc := range []struct {
		name       string
		event      ports.ModelEvent
		closed     bool
		adapterErr error
		want       decisionDeliveryFailureV1
	}{
		{"old_guard_usage_nil", ports.ModelEvent{Kind: ports.UsageEvent}, true, nil, deliveryFailureUsageMissingV1},
		{"old_guard_usage_negative", ports.ModelEvent{Kind: ports.UsageEvent, Usage: &ports.Usage{CompletionTokens: -1}}, true, nil, deliveryFailureUsageNonpositiveV1},
		{"old_guard_usage_cap", ports.ModelEvent{Kind: ports.UsageEvent, Usage: &ports.Usage{CompletionTokens: 513}}, true, nil, deliveryFailureUsageCapV1},
		{"closed_opaque_adapter_failure", ports.ModelEvent{}, true, errors.New("synthetic untrusted provider error"), deliveryFailureAdapterV1},
		{"physical_unconfirmed", ports.ModelEvent{}, false, nil, deliveryFailurePhysicalV1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			audit := &taskParallelPilotAuditV1{}
			calls := 0
			fake := decisionDeliveryProviderTestV1(func(_ context.Context, _ ports.ModelRequest, emit func(ports.ModelEvent) error) error {
				calls++
				// 仅合成旧 guard 的内存审计声明；没有真实 HTTP 或制品。
				audit.rows = append(audit.rows, TaskParallelModelPilotPhysicalRequestV1{Role: "research-b", Ordinal: 1, BodySHA256: taskParallelEvidenceDigestV2([]byte("synthetic")), BodyBytes: 9, StartAt: time.Unix(1, 0).UTC(), EndAt: time.Unix(2, 0).UTC(), HTTPStatus: 200, Closed: tc.closed})
				if tc.event.Kind != "" {
					if e := emit(tc.event); e != nil {
						return e
					}
				}
				return tc.adapterErr
			})
			observer := &decisionDeliveryPilotObserverV1{provider: fake, maxOutputTokens: 512}
			client := decisionDeliveryCheckedPilotV1{observed: observer, guarded: taskParallelPilotProviderV1{Provider: observer, audit: audit, role: "research-b", maxOutputTokens: 512}}
			emitted := 0
			sem, err := decisionDeliveryStreamV1(context.Background(), client, "research-b", "fixture-result", "synthetic-secret", 512, ports.ModelRequest{}, func(_ ports.ModelEvent) error { emitted++; return nil })
			if calls != 1 || emitted != 0 {
				t.Fatal("old guard rejection changed")
			}
			verifyDecisionDeliveryFailureTestV1(t, sem, err, tc.want)
		})
	}
}
