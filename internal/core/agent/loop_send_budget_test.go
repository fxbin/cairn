// [INPUT]: 内存 Journal、既有恢复夹具和脚本响应。
// [OUTPUT]: 验证中断不重发、等额耗尽和剩余输出量。
// [POS]: Core 在真实网络之前的预算与恢复合同。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package agent

import (
	"context"
	"github.com/fxbin/cairn/internal/domain"
	"github.com/fxbin/cairn/internal/ports"
	"testing"
)

func TestNoReplayOnInterruptedAttempt(t *testing.T) {
	loop, input, j, client, _ := checkpointFixture(t, nil, false, "test")
	loop.NoReplayOnInterrupt = true
	turn, attempt := domain.NewTurnID(), domain.NewAttemptID()
	for i, e := range []domain.EventDraft{
		{Type: domain.EventTurnOpened, Payload: []byte(`{"turn":1}`)},
		{Type: domain.EventModelRequestStarted, AttemptID: &attempt, Payload: []byte(`{"provider":"fake","model":"fake"}`)},
	} {
		e.RunID = input.RunID
		e.WorkspaceHash = input.WorkspaceHash
		e.TurnID = &turn
		if _, err := j.Append(t.Context(), uint64(i+2), e); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if _, err := loop.Resume(t.Context(), input, ports.Approval{}); err == nil {
			t.Fatal("不应续发")
		}
	}
	events, err := j.Load(t.Context(), input.RunID)
	if err != nil || len(client.requests) != 0 || events[len(events)-1].Type != domain.EventRunFailed {
		t.Fatalf("未安全关闭 %v", err)
	}
	if _, err := domain.Replay(events); err != nil {
		t.Fatal(err)
	}
}

type remainingProbe struct {
	t      *testing.T
	client ports.Provider
}

func (r remainingProbe) Stream(ctx context.Context, req ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	a, ok := ports.CurrentModelAttempt(ctx)
	if !ok || a.ID == "" || a.RunID == "" || a.RemainingOutput != 1 {
		r.t.Fatalf("剩余额度 %+v", a)
	}
	return r.client.Stream(ctx, req, emit)
}

func TestRestoredOutputAllowance(t *testing.T) {
	for _, limit := range []int{2, 3} {
		loop, input, _, provider, _ := persistedBudgetFixture(t, "continue closed")
		loop.MaxOutputTokens = limit
		loop.Provider = remainingProbe{t, provider}
		_, err := loop.Run(t.Context(), input)
		if limit == 2 && (err == nil || len(provider.requests) != 0) {
			t.Fatal("等额耗尽后不应发送")
		}
		if limit == 3 && (err != nil || len(provider.requests) != 1) {
			t.Fatalf("无法使用最后额度 %v", err)
		}
	}
}
