//go:build darwin

// [INPUT]: 本地模拟请求及私有临时目录。
// [OUTPUT]: 冻结上限、发送前持久化、断线拒绝重派和冷读篡改检查。
// [POS]: 驻留宿主离线回归，不读取凭据。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package app

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/fxbin/cairn/internal/app/internal/pilot"
	"github.com/fxbin/cairn/internal/ports"
)

func TestResidentWorkerBudget(t *testing.T) {
	const limit = taskParallelDecisionThroughReviewMaxOutputV2
	for _, c := range []struct {
		spent, limit int
		ok           bool
	}{
		{0, limit, false}, {1, limit, false}, {2, limit, true}, {limit, limit, true}, {limit + 1, limit, false}, {2 * limit, limit, false}, {2, limit - 1, false},
	} {
		if residentWorkerFits(c.spent, c.limit) != c.ok {
			t.Fatalf("累计输出校验错误 %+v", c)
		}
	}
}

func TestResidentProbeDurableBeforeSend(t *testing.T) {
	scope := modelPilotScopeForTest(t, TaskParallelModelPilotDirectV1)
	limit := taskParallelDecisionThroughReviewMaxOutputV2
	scope.Config.Provider.Generation.MaxOutputTokens = &limit
	scope.Config.Budget.MaxOutputTokens = taskParallelDecisionThroughReviewAggregateOutputV2
	review, err := reviewTaskParallelModelPilotProviderSelectedV1(scope, TaskParallelDecisionThroughReviewDirectV2, true)
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(scope.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	claim, err := taskParallelPilotProbeClaimBytesV1(review)
	if err != nil || pilot.WriteReceipt(root, modelPilotProbeClaimFileV1, claim) != nil {
		t.Fatal("无法建立测试领取")
	}
	const first = `{"model":"MiniMax-M3.1-Flash","max_tokens":16384}`
	const second = `{"model":"MiniMax-M3.1-Flash","max_tokens":16384,"stream":true}`
	digest := residentDigest([]byte(first))
	name, expected, err := residentProbeIntent(review, 1, 0, digest)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	transport := taskParallelPilotTransportV1{
		role: "probe", cap: 2, endpoint: "https://example.invalid/v1/messages",
		audit: &taskParallelPilotAuditV1{beforeSend: func(i uint64, b []byte) error { return reserveResidentProbeSend(root, scope, review, i, [2]int{}, b) }},
		next: pilotTestTransport(func(*http.Request) (*http.Response, error) {
			calls++
			if v, e := root.ReadFile(name); e != nil || string(v) != string(expected) {
				t.Fatal("发送前未落盘")
			}
			return nil, errors.New("模拟传输中断")
		}),
	}
	for range 2 {
		req, e := http.NewRequest(http.MethodPost, transport.endpoint, strings.NewReader(first))
		if e != nil {
			t.Fatal(e)
		}
		if _, e = transport.RoundTrip(req); e == nil {
			t.Fatal("中断被当作成功")
		}
		transport.audit.rows = nil
	}
	if calls != 1 {
		t.Fatalf("传输次数 %d", calls)
	}
	if err := reserveResidentProbeSend(root, scope, review, 2, [2]int{}, []byte(second)); err == nil {
		t.Fatal("缺少首轮用量")
	}
	if err := reserveResidentProbeSend(root, scope, review, 2, [2]int{10}, []byte(second)); err != nil {
		t.Fatal(err)
	}
	proof := residentMiniMaxStrictProbeEvidenceV2{Outputs: [2]int{10, 11}, LegBodySHA256: [2]string{digest, residentDigest([]byte(second))}}
	if err := verifyResidentProbeSends(root, review, proof); err != nil {
		t.Fatal(err)
	}
	proof.Outputs[0]++
	if err := verifyResidentProbeSends(root, review, proof); err == nil {
		t.Fatal("首轮用量漂移未阻断")
	}
	proof.Outputs[0]--
	if err := os.WriteFile(scope.StateDir+"/"+name, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := verifyResidentProbeSends(root, review, proof); err == nil {
		t.Fatal("发送意图损坏未阻断")
	}
}

// residentProbeStub 仅模拟严格工具回合，不接入外部模型。
type residentProbeStub struct{ extraText bool }

func (s residentProbeStub) Stream(_ context.Context, r ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	if len(r.Messages) < 2 || r.Messages[0].Role != "system" || r.Messages[0].Content != residentProbeSystem {
		return errors.New("缺失固定约束")
	}
	if s.extraText {
		return emit(ports.ModelEvent{Kind: ports.TextDelta, Text: "unexpected"})
	}
	stop := "end_turn"
	if len(r.Messages) == 2 {
		stop = "tool_use"
		if err := emit(ports.ModelEvent{Kind: ports.ToolCallEvent, ToolCall: &ports.ToolCall{ID: "test", Name: "contract_probe", Arguments: []byte(`{"value":7}`)}}); err != nil {
			return err
		}
	} else if err := emit(ports.ModelEvent{Kind: ports.TextDelta, Text: "ok"}); err != nil {
		return err
	}
	if err := emit(ports.ModelEvent{Kind: ports.UsageEvent, Usage: &ports.Usage{PromptTokens: 10, CompletionTokens: 7, TotalTokens: 17}}); err != nil {
		return err
	}
	return emit(ports.ModelEvent{Kind: ports.Done, StopReason: stop})
}

func TestResidentProbeExactRoundTrip(t *testing.T) {
	r := ports.ModelRequest{Model: taskParallelModelPilotModelV1, Messages: []ports.Message{{Role: "user", Content: residentMiniMaxProbePromptV2}}, Tools: []ports.ToolSpec{{Name: "contract_probe", Description: residentMiniMaxProbeDescriptionV2, Parameters: []byte(residentMiniMaxProbeSchemaV2)}}}
	emit := func(ports.ModelEvent) error { return nil }
	invalid := residentMiniMaxStrictProbeProviderV2{client: residentProbeStub{true}, model: r.Model, maxOutput: taskParallelDecisionThroughReviewMaxOutputV2}
	if invalid.Stream(t.Context(), r, emit) == nil || invalid.first != nil || invalid.rejection != "text" {
		t.Fatal("额外正文未拒绝")
	}
	p := residentMiniMaxStrictProbeProviderV2{client: residentProbeStub{}, model: r.Model, maxOutput: taskParallelDecisionThroughReviewMaxOutputV2}
	if err := p.Stream(t.Context(), r, emit); err != nil || p.first == nil {
		t.Fatal("首轮未通过", err)
	}
	r.Messages = append(r.Messages, ports.Message{Role: "assistant", ToolCalls: []ports.ToolCall{*p.first}}, ports.Message{Role: "tool", ToolCallID: p.first.ID, Content: providerProbeToolResult})
	if err := p.Stream(t.Context(), r, emit); err != nil || p.outputs != [2]int{7, 7} {
		t.Fatal("用量未分别记录", err)
	}
	if p.Stream(t.Context(), r, emit) == nil {
		t.Fatal("不应允许第三次探测")
	}
}
