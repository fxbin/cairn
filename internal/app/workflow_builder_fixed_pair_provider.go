// [INPUT]: 独立确认的冻结双根与逐根显式输入、固定响应。
// [OUTPUT]: 可复现的本机双 Worker 观察；没有外部模型、工作区文件或工具面。
// [POS]: 同步前台排练；等待双根入场的本机屏障没有授权或调度作用。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/ports"
)

// builderFixedRootPairMode 持久区分本机固定答复与真实模型尝试。
const builderFixedRootPairMode = "local_fixed_response"

// builderFixedRootHoldLimitMS 限制可显式选取的响应等待。
const builderFixedRootHoldLimitMS = 5000

// BuilderFixedRootFixture 仅供本机双根排练，响应正文不进入持久回执。
type BuilderFixedRootFixture struct {
	NodeID   string  `json:"node_id"`
	Text     string  `json:"text"`
	Response *string `json:"response"`
	HoldMS   int     `json:"hold_ms,omitempty"`
}

// builderFixedRootBarrier 统计实际进入同进程端口的并发观察，不代表外部模型请求。
type builderFixedRootBarrier struct {
	ready               chan struct{}
	calls, active, peak atomic.Int32
}

// builderFixedRootProvider 是只返回调用者已审阅固定答复的窄端口。
type builderFixedRootProvider struct {
	barrier  *builderFixedRootBarrier
	response string
	hold     time.Duration
}

// Stream 等两个端口都已进场才放行，不执行响应文本或工具。
func (p builderFixedRootProvider) Stream(ctx context.Context, request ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	if request.Model != builderFixedRootPairMode || len(request.Tools) != 0 || len(request.Messages) != 2 {
		return workflow.ErrConflict
	}
	b := p.barrier
	n := b.active.Add(1)
	defer b.active.Add(-1)
	for old := b.peak.Load(); n > old && !b.peak.CompareAndSwap(old, n); old = b.peak.Load() {
	}
	if b.calls.Add(1) == builderAgentRootPairSize {
		close(b.ready)
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-b.ready:
	}
	if p.hold != 0 {
		timer := time.NewTimer(p.hold)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := emit(ports.ModelEvent{Kind: ports.TextDelta, Text: p.response}); err != nil {
		return err
	}
	return emit(ports.ModelEvent{Kind: ports.Done, StopReason: "stop"})
}
