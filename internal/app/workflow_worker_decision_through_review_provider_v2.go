// [INPUT]: 原实际唯一领取、模型请求 ordinal 与已审 MiniMax 直连配置；第二请求必须来自同一真实 Run。
// [OUTPUT]: 专属已审生成额度、物理请求及响应、同一字节摘要与严格角色语义；高生成不扩大可见内容或操作权限。
// [POS]: schema6 新模式私有桥；不授予工具权限、不重试、不持久化未接受模型响应。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/ports"
)

// 每个角色的实际独立请求上限；Program 不装配 Provider，不能借用另一角色额度。
func decisionThroughReviewRoleAllowanceV2(role string) uint64 {
	switch role {
	case "research-a", "research-b":
		return 1
	case "worker", "review":
		return 2
	}
	return 0
}

// 预审的唯一完整读取；不接受其他路径、默认分页或行模式。
func decisionThroughReviewReadArgumentsV2(raw []byte) (string, int64, error) {
	const expected = `{"limit":1024,"offset":0,"path":"answer.txt"}`
	canonical, e := canonicaljson.NormalizeObjectMembers(raw)
	if e != nil || !bytes.Equal(canonical, []byte(expected)) || !bytes.Equal(raw, contract.Redact(raw)) {
		return "", 0, ErrTaskConflict
	}
	return taskParallelEvidenceDigestV2(canonical), int64(len(canonical)), nil
}

// 不允许任意响应工具标识进入原日志、下一次请求或持久化语义证据。
func decisionThroughReviewToolIDV2(id string) bool {
	return len(id) > 0 && len(id) <= 128 && !strings.ContainsFunc(id, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' || r == '.')
	})
}

// 只保留本次原消息中经窄化的真实工具声明。第二次请求保留相同声明（与原准入
// 两程协议一致），但下游响应禁止任何新工具提议；并不因此授予实际工具权限。
func decisionThroughReviewRequestV2(role, prompt, model, secret string, ordinal uint64, in ports.ModelRequest) (ports.ModelRequest, decisionDeliveryWireV1, error) {
	var wire decisionDeliveryWireV1
	if ordinal < 1 || ordinal > decisionThroughReviewRoleAllowanceV2(role) || len(in.Messages) != int(ordinal*2) {
		return in, wire, ErrTaskConflict
	}
	base := in
	base.Messages = in.Messages[:2]
	validateRole := role
	if role == "review" {
		validateRole = "research-a"
	}
	narrow, _, e := decisionDeliveryRequestV1(validateRole, prompt, model, base)
	if e != nil {
		return in, wire, ErrTaskConflict
	}
	in.Tools = narrow.Tools
	if role == "review" {
		// 原 read-only registry 必须就是已验证的三个工具；只声明 read_file。
		for _, tool := range base.Tools {
			if tool.Name == "read_file" && json.Valid(tool.Parameters) {
				in.Tools = []ports.ToolSpec{tool}
			}
		}
		if len(in.Tools) != 1 {
			return in, wire, ErrTaskConflict
		}
	}
	if ordinal == 2 {
		a, result := in.Messages[2], in.Messages[3]
		if a.Role != "assistant" || a.ToolCallID != "" || len(a.ToolCalls) != 1 || len(a.ProtocolBlocks) != 0 ||
			result.Role != "tool" || len(result.ToolCalls) != 0 || len(result.ProtocolBlocks) != 0 ||
			len(a.Content) > 1024 || result.Content == "" || len(result.Content) > 16384 ||
			!json.Valid([]byte(result.Content)) {
			return in, wire, ErrTaskConflict
		}
		c := a.ToolCalls[0]
		if !decisionThroughReviewToolIDV2(c.ID) || c.ID != result.ToolCallID || decisionDeliveryJSONSecretV1(c.Arguments, secret) ||
			secret != "" && strings.Contains(c.ID, secret) {
			return in, wire, ErrTaskConflict
		}
		switch role {
		case "worker":
			if _, _, e = decisionDeliveryPatchV1(c, "fixture-result"); e != nil {
				return in, wire, ErrTaskConflict
			}
		case "review":
			if c.Name != "read_file" {
				return in, wire, ErrTaskConflict
			}
			if _, _, e = decisionThroughReviewReadArgumentsV2(c.Arguments); e != nil {
				return in, wire, ErrTaskConflict
			}
		default:
			return in, wire, ErrTaskConflict
		}
		if decisionDeliveryJSONSecretV1([]byte(result.Content), secret) {
			return in, wire, ErrTaskConflict
		}
	}
	for _, m := range in.Messages {
		if !utf8.ValidString(m.Content) || string(contract.Redact([]byte(m.Content))) != m.Content ||
			secret != "" && strings.Contains(m.Content, secret) {
			return in, wire, ErrTaskConflict
		}
	}
	raw, e := canonicaljson.Marshal(in)
	if e != nil || len(raw) == 0 || len(raw) > taskParallelModelPilotMaxBodyV1 || decisionDeliveryJSONSecretV1(raw, secret) {
		return in, wire, ErrTaskConflict
	}
	return in, decisionDeliveryWireV1{UserPromptSHA256: taskParallelEvidenceDigestV2([]byte(prompt)), UserPromptBytes: int64(len(prompt)), LogicalRequestSHA256: taskParallelEvidenceDigestV2(raw), LogicalRequestBytes: int64(len(raw))}, nil
}

// 与实际 Anthropic 适配器闭合字段同形，但独立核验真实 HTTP 载荷，包含第二程 tool_use 和 tool_result。
type decisionThroughReviewHTTPBlockV2 struct {
	Type      string          `json:"type"`
	Text      string          `json:"text,omitempty"`
	ID        string          `json:"id,omitempty"`
	Name      string          `json:"name,omitempty"`
	Input     json.RawMessage `json:"input,omitempty"`
	ToolUseID string          `json:"tool_use_id,omitempty"`
	Content   string          `json:"content,omitempty"`
}

type decisionThroughReviewHTTPMessageV2 struct {
	Role    string                             `json:"role"`
	Content []decisionThroughReviewHTTPBlockV2 `json:"content"`
}

type decisionThroughReviewHTTPToolV2 struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"input_schema"`
}

// 严格核对保留的逻辑消息、唯一工具、已审生成参数及实际转发的原正文。
func decisionThroughReviewHTTPBodyV2(raw []byte, request ports.ModelRequest, cfg config.Config, wire decisionDeliveryWireV1) (decisionDeliveryWireV1, error) {
	gen := cfg.Provider.Generation
	if len(raw) == 0 || len(raw) > taskParallelModelPilotMaxBodyV1 || !utf8.Valid(raw) || gen == nil || gen.MaxOutputTokens == nil ||
		gen.ToolChoice != "" || len(request.Messages) < 2 || request.Messages[0].Role != "system" {
		return wire, ErrTaskConflict
	}
	want := struct {
		Model       string                               `json:"model"`
		MaxTokens   int                                  `json:"max_tokens"`
		System      string                               `json:"system"`
		Messages    []decisionThroughReviewHTTPMessageV2 `json:"messages"`
		Tools       []decisionThroughReviewHTTPToolV2    `json:"tools,omitempty"`
		Stream      bool                                 `json:"stream"`
		Temperature *float64                             `json:"temperature,omitempty"`
		TopP        *float64                             `json:"top_p,omitempty"`
	}{Model: request.Model, MaxTokens: *gen.MaxOutputTokens, System: request.Messages[0].Content, Stream: true}
	if gen.TemperatureMilli != nil {
		v := float64(*gen.TemperatureMilli) / 1000
		want.Temperature = &v
	}
	if gen.TopPMilli != nil {
		v := float64(*gen.TopPMilli) / 1000
		want.TopP = &v
	}
	for _, m := range request.Messages[1:] {
		item := decisionThroughReviewHTTPMessageV2{Role: m.Role}
		if m.Role == "tool" {
			item.Role = "user"
			item.Content = append(item.Content, decisionThroughReviewHTTPBlockV2{Type: "tool_result", ToolUseID: m.ToolCallID, Content: m.Content})
		} else {
			if m.Content != "" {
				item.Content = append(item.Content, decisionThroughReviewHTTPBlockV2{Type: "text", Text: m.Content})
			}
			for _, c := range m.ToolCalls {
				item.Content = append(item.Content, decisionThroughReviewHTTPBlockV2{Type: "tool_use", ID: c.ID, Name: c.Name, Input: c.Arguments})
			}
		}
		if len(item.Content) == 0 || (item.Role != "user" && item.Role != "assistant") {
			return wire, ErrTaskConflict
		}
		want.Messages = append(want.Messages, item)
	}
	for _, spec := range request.Tools {
		want.Tools = append(want.Tools, decisionThroughReviewHTTPToolV2{Name: spec.Name, Description: spec.Description, InputSchema: spec.Parameters})
	}
	expected, e := json.Marshal(want)
	actual, e2 := canonicaljson.NormalizeObjectMembers(raw)
	canonical, e3 := canonicaljson.NormalizeObjectMembers(expected)
	if e != nil || e2 != nil || e3 != nil || !bytes.Equal(actual, canonical) {
		return wire, ErrTaskConflict
	}
	wire.HTTPBodySHA256, wire.HTTPBodyBytes = taskParallelEvidenceDigestV2(raw), int64(len(raw))
	return wire, nil
}

// 每次 ordinal 都有新的单次传输对象，不将 GetBody 或重复回调视为派发许可。
type decisionThroughReviewTransportV2 struct {
	next             http.RoundTripper
	endpoint, secret string
	cfg              config.Config
	request          ports.ModelRequest
	wire             decisionDeliveryWireV1
	preSend          func(context.Context, decisionDeliveryWireV1) error
	once             atomic.Bool
}

// 实际 Body 与 GetBody 必须同字节；只有唯一已确认 schema6 派发后才进入原物理层。
func (t *decisionThroughReviewTransportV2) RoundTrip(req *http.Request) (*http.Response, error) {
	if req == nil || req.URL == nil || req.Method != http.MethodPost || req.URL.String() != t.endpoint || req.Body == nil || req.GetBody == nil ||
		t.next == nil || t.preSend == nil || !t.once.CompareAndSwap(false, true) {
		return nil, ErrTaskConflict
	}
	raw, e := io.ReadAll(io.LimitReader(req.Body, taskParallelModelPilotMaxBodyV1+1))
	closeErr := req.Body.Close()
	if e != nil || closeErr != nil || len(raw) == 0 || len(raw) > taskParallelModelPilotMaxBodyV1 || req.ContentLength != int64(len(raw)) ||
		decisionDeliveryJSONSecretV1(raw, t.secret) {
		return nil, ErrTaskConflict
	}
	other, e := req.GetBody()
	if e != nil || other == nil {
		return nil, ErrTaskConflict
	}
	clone, e := io.ReadAll(io.LimitReader(other, taskParallelModelPilotMaxBodyV1+1))
	ce := other.Close()
	if e != nil || ce != nil || !bytes.Equal(clone, raw) {
		return nil, ErrTaskConflict
	}
	t.wire, e = decisionThroughReviewHTTPBodyV2(raw, t.request, t.cfg, t.wire)
	if e != nil || t.preSend(req.Context(), t.wire) != nil {
		return nil, ErrTaskConflict
	}
	forward := req.Clone(req.Context())
	forward.Body = io.NopCloser(bytes.NewReader(raw))
	forward.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(raw)), nil }
	return t.next.RoundTrip(forward)
}

// 除两根及原 Writer Ask 外，Reviewer 首次只准提出完整只读工具，第二程只准正常终结。
// 先缓冲并核验，拒绝时不把响应文字、用量、ID 或摘要交给 Core；无修补或重试。
func decisionThroughReviewTailStreamV2(ctx context.Context, client ports.Provider, role, secret string, ordinal uint64, cap int, req ports.ModelRequest, emit func(ports.ModelEvent) error) (decisionDeliverySemanticV1, error) {
	var zero, sem decisionDeliverySemanticV1
	var text strings.Builder
	var usage *ports.Usage
	var call *ports.ToolCall
	done := false
	first := deliveryFailureNoneV1
	reject := func(c decisionDeliveryFailureV1) error {
		if first == deliveryFailureNoneV1 {
			first = c
		}
		return first
	}
	wantRead := role == "review" && ordinal == 1
	err := client.Stream(ctx, req, func(e ports.ModelEvent) error {
		if done {
			return reject(deliveryFailureAfterDoneV1)
		}
		switch e.Kind {
		case ports.TextDelta:
			if e.ToolCall != nil {
				return reject(deliveryFailureEventV1)
			}
			if text.Len()+len(e.Text) > 8192 {
				return reject(deliveryFailureTextLimitV1)
			}
			text.WriteString(e.Text)
		case ports.ToolCallEvent:
			if !wantRead || call != nil || e.ToolCall == nil {
				return reject(deliveryFailureToolV1)
			}
			c := *e.ToolCall
			c.Arguments = bytes.Clone(c.Arguments)
			call = &c
		case ports.UsageEvent:
			switch {
			case usage != nil:
				return reject(deliveryFailureUsageDuplicateV1)
			case e.Usage == nil:
				return reject(deliveryFailureUsageMissingV1)
			case e.Usage.PromptTokens <= 0 || e.Usage.CompletionTokens <= 0:
				return reject(deliveryFailureUsageNonpositiveV1)
			case e.Usage.CompletionTokens > cap:
				return reject(deliveryFailureUsageCapV1)
			case e.Usage.TotalTokens != e.Usage.PromptTokens+e.Usage.CompletionTokens:
				return reject(deliveryFailureUsageTotalV1)
			}
			u := *e.Usage
			usage = &u
		case ports.Done:
			if usage == nil {
				return reject(deliveryFailureUsageMissingV1)
			}
			if e.StopReason == "" {
				return reject(deliveryFailureStopMissingV1)
			}
			if wantRead && e.StopReason != "tool_use" || !wantRead && e.StopReason != "end_turn" {
				return reject(decisionDeliveryStopFailureV1(e.StopReason))
			}
			done = true
			sem.StopReason = e.StopReason
		default:
			return reject(deliveryFailureEventV1)
		}
		return nil
	})
	if first != deliveryFailureNoneV1 {
		return zero, first
	}
	if err != nil {
		if c := decisionDeliveryContextFailureV1(ctx); c != deliveryFailureNoneV1 {
			return zero, c
		}
		var c decisionDeliveryFailureV1
		if errors.As(err, &c) {
			return zero, c
		}
		return zero, deliveryFailureAdapterV1
	}
	if usage == nil {
		return zero, deliveryFailureUsageMissingV1
	}
	if !done {
		return zero, deliveryFailureIncompleteV1
	}
	body := text.String()
	if !utf8.ValidString(body) {
		return zero, deliveryFailureUTF8V1
	}
	if secret != "" && strings.Contains(body, secret) {
		return zero, deliveryFailureSecretV1
	}
	if string(contract.Redact([]byte(body))) != body {
		return zero, deliveryFailureRedactionV1
	}
	if wantRead {
		if call == nil || len(body) > 1024 || call.Name != "read_file" || !decisionThroughReviewToolIDV2(call.ID) {
			return zero, deliveryFailureToolV1
		}
		if secret != "" && strings.Contains(call.ID, secret) || decisionDeliveryJSONSecretV1(call.Arguments, secret) {
			return zero, deliveryFailureSecretV1
		}
		sem.ArgumentsSHA256, sem.ArgumentsBytes, err = decisionThroughReviewReadArgumentsV2(call.Arguments)
		if err != nil {
			return zero, deliveryFailureToolV1
		}
		sem.ToolID = call.ID
	} else {
		if call != nil || strings.TrimSpace(body) == "" {
			return zero, ErrTaskUnverified
		}
		if role == "review" {
			if _, e := decodeVerifierOutput(strings.TrimSpace(body)); e != nil {
				return zero, ErrTaskUnverified
			}
			// 结构化正文原字节保持不变；额外验证其解码后的凭据回显。
			raw := strings.TrimSpace(body)
			if f, ok := strings.CutPrefix(raw, "```json\n"); ok {
				raw, _ = strings.CutSuffix(f, "\n```")
			}
			if decisionDeliveryJSONSecretV1([]byte(raw), secret) {
				return zero, deliveryFailureSecretV1
			}
		}
	}
	sem.TextSHA256, sem.TextBytes, sem.Usage = taskParallelEvidenceDigestV2([]byte(body)), int64(len(body)), *usage
	if body != "" && emit(ports.ModelEvent{Kind: ports.TextDelta, Text: body}) != nil {
		return zero, deliveryFailureCoreEmitV1
	}
	if call != nil && emit(ports.ModelEvent{Kind: ports.ToolCallEvent, ToolCall: call}) != nil {
		return zero, deliveryFailureCoreEmitV1
	}
	if emit(ports.ModelEvent{Kind: ports.UsageEvent, Usage: usage}) != nil || emit(ports.ModelEvent{Kind: ports.Done, StopReason: sem.StopReason}) != nil {
		return zero, deliveryFailureCoreEmitV1
	}
	return sem, nil
}

// 同一真实 Run 的两个允许序号共享原物理审计；每个序号独立构造一次性 transport。
type decisionDeliveryThroughReviewProviderV2 struct {
	cfg                            config.Config
	review                         TaskParallelModelPilotProviderReviewV1
	role, prompt, selected, secret string
	audit                          *taskParallelPilotAuditV1
	preSend                        func(context.Context, uint64, ports.ModelRequest, decisionDeliveryWireV1) error
	calls                          atomic.Uint64
	streaming                      atomic.Bool
	mu                             sync.Mutex
	systemSHA                      string
	semantics                      map[uint64]decisionDeliverySemanticV1
}

// semanticAtV2 仅返回本地实际接受的该次语义；未确认序号没有合法结果。
func (p *decisionDeliveryThroughReviewProviderV2) semanticAtV2(ordinal uint64) (decisionDeliverySemanticV1, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	v, ok := p.semantics[ordinal]
	return v, ok
}

// Stream 在精确原消息与真实 Journal 派发确认后才允许单次物理请求；第二程无权自动执行。
func (p *decisionDeliveryThroughReviewProviderV2) Stream(ctx context.Context, req ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	if p == nil || !p.streaming.CompareAndSwap(false, true) {
		return ErrTaskConflict
	}
	defer p.streaming.Store(false)
	ordinal := p.calls.Add(1)
	if ordinal > decisionThroughReviewRoleAllowanceV2(p.role) || validateTaskParallelDecisionThroughReviewProviderV2(p.cfg, p.review) != nil {
		return ErrTaskConflict
	}
	exact, wire, e := decisionThroughReviewRequestV2(p.role, p.prompt, p.review.Model, p.secret, ordinal, req)
	if e != nil {
		return e
	}
	sys := taskParallelEvidenceDigestV2([]byte(exact.Messages[0].Content))
	p.mu.Lock()
	valid := ordinal == 1 && p.systemSHA == "" || ordinal == 2 && p.systemSHA == sys
	if ordinal == 1 && valid {
		p.systemSHA = sys
	}
	p.mu.Unlock()
	if !valid {
		return ErrTaskConflict
	}
	if ordinal == 2 {
		if _, ok := p.semanticAtV2(1); !ok {
			return ErrTaskConflict
		}
	}
	endpoint := strings.TrimRight(p.cfg.Provider.BaseURL, "/") + "/v1/messages"
	physical := &taskParallelPilotTransportV1{next: &http.Transport{Proxy: nil, DisableKeepAlives: true, TLSHandshakeTimeout: 30 * time.Second}, endpoint: endpoint, role: p.role, cap: decisionThroughReviewRoleAllowanceV2(p.role), audit: p.audit}
	tr := &decisionThroughReviewTransportV2{next: physical, endpoint: endpoint, secret: p.secret, cfg: p.cfg, request: exact, wire: wire, preSend: func(c context.Context, v decisionDeliveryWireV1) error { return p.preSend(c, ordinal, exact, v) }}
	client, e := (Service{}).providerWithDecisionThroughReviewRequestPolicyV2(p.cfg, p.review, tr, p.secret)
	if e != nil {
		return ErrTaskConflict
	}
	observed := &decisionDeliveryPilotObserverV1{provider: client, maxOutputTokens: p.review.MaxOutputTokens}
	closed := decisionDeliveryCheckedPilotV1{observed: observed, guarded: taskParallelPilotProviderV1{Provider: observed, audit: p.audit, role: p.role, maxOutputTokens: p.review.MaxOutputTokens}}
	var sem decisionDeliverySemanticV1
	if ordinal == 1 && p.role != "review" {
		sem, e = decisionDeliveryStreamV1(ctx, closed, p.role, p.selected, p.secret, p.review.MaxOutputTokens, exact, emit)
	} else {
		sem, e = decisionThroughReviewTailStreamV2(ctx, closed, p.role, p.secret, ordinal, p.review.MaxOutputTokens, exact, emit)
	}
	if e != nil {
		return e
	}
	p.mu.Lock()
	p.semantics[ordinal] = sem
	p.mu.Unlock()
	return nil
}

// 构造不发请求；凭据仅由外部原已确认实际入口提供，绝不读取默认配置或密钥文件。
func newDecisionDeliveryThroughReviewProviderV2(cfg config.Config, review TaskParallelModelPilotProviderReviewV1, role, prompt, selected, secret string, audit *taskParallelPilotAuditV1, preSend func(context.Context, uint64, ports.ModelRequest, decisionDeliveryWireV1) error) (*decisionDeliveryThroughReviewProviderV2, error) {
	if review.Model != taskParallelModelPilotModelV1 || secret == "" || audit == nil || preSend == nil ||
		decisionThroughReviewRoleAllowanceV2(role) == 0 || validateTaskParallelDecisionThroughReviewProviderV2(cfg, review) != nil {
		return nil, ErrTaskConflict
	}
	return &decisionDeliveryThroughReviewProviderV2{cfg: cfg, review: review, role: role, prompt: prompt, selected: selected, secret: secret, audit: audit, preSend: preSend, semantics: map[uint64]decisionDeliverySemanticV1{}}, nil
}
