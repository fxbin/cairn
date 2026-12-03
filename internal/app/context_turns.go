// [INPUT]: 已校验的同工作区 Run Journal，以及可选分页上界。
// [OUTPUT]: 已关闭模型轮次的元数据和精确事件锚点，正文不出现在目录中。
// [POS]: App 只读投影，为选择性上下文提供可复核的来源。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 会话轮次目录不发送模型请求或修改运行事件。
// Author: fxbin
package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/fxbin/cairn/internal/domain"
)

// DefaultContextTurnPageSize 是轮次目录的默认展示条数。
const DefaultContextTurnPageSize = 20

// MaxContextTurnPageSize 限定单页返回体，避免把完整运行变成客户端目录。
const MaxContextTurnPageSize = 100

// ContextTurnAnchor 标识已关闭模型轮次；关闭事件的哈希绑定该轮历史边界。
type ContextTurnAnchor struct {
	TurnID          domain.TurnID `json:"turn_id"`
	ClosedSeq       uint64        `json:"closed_seq"`
	ClosedEventHash string        `json:"closed_event_hash"`
	Outcome         string        `json:"outcome"`
}

// ContextTurnPage 返回降序目录。下一页用关闭序号作为排他上界。
type ContextTurnPage struct {
	RunID         domain.RunID        `json:"run_id"`
	Turns         []ContextTurnAnchor `json:"turns"`
	NextBeforeSeq uint64              `json:"next_before_seq,omitempty"`
}

// ListContextTurns 校验当前工作区的运行并返回已关闭模型轮次，不返回模型正文、
// 工具参数或推理。这里不写 pin，也不提前承诺任意轮次都能装进请求预算。
func (service Service) ListContextTurns(ctx context.Context, options ContextSnapshotOptions, beforeSeq uint64, limit int) (ContextTurnPage, error) {
	if strings.TrimSpace(string(options.RunID)) == "" || options.RunID == domain.QueueRunID || options.LastSeq != 0 || options.LastEventHash != "" {
		return ContextTurnPage{}, fmt.Errorf("%w: context turns requires one run ID and uses before_seq for pagination", ErrSessionContinuation)
	}
	if limit < 1 || limit > MaxContextTurnPageSize {
		return ContextTurnPage{}, fmt.Errorf("%w: context turns limit must be between 1 and %d", ErrSessionContinuation, MaxContextTurnPageSize)
	}
	result, err := service.Inspect(ctx, options.Workspace, options.StateDir, options.Config, options.RunID, true)
	if err != nil {
		return ContextTurnPage{}, err
	}
	return contextTurnPage(ctx, options.RunID, result.Events, beforeSeq, limit)
}

// contextTurnPage 从同一已校验日志生成降序目录；失败、中止或无模型响应的
// 轮次不进入目录。反向扫描只保留一页和当前待匹配的关闭事件。
func contextTurnPage(ctx context.Context, runID domain.RunID, events []domain.Event, beforeSeq uint64, limit int) (ContextTurnPage, error) {
	page := ContextTurnPage{RunID: runID, Turns: make([]ContextTurnAnchor, 0, limit)}
	var pending ContextTurnAnchor
	for index := len(events) - 1; index >= 0; index-- {
		if err := ctx.Err(); err != nil {
			return ContextTurnPage{}, err
		}
		event := events[index]
		if event.TurnID == nil || (beforeSeq != 0 && event.Seq >= beforeSeq) {
			continue
		}
		switch event.Type {
		case domain.EventTurnClosed:
			pending = ContextTurnAnchor{}
			var closed domain.TurnClosedPayload
			if err := json.Unmarshal(event.Payload, &closed); err != nil {
				return ContextTurnPage{}, fmt.Errorf("decode verified turn close: %w", err)
			}
			if closed.Outcome == "continue" || closed.Outcome == "final" {
				pending = ContextTurnAnchor{TurnID: *event.TurnID, ClosedSeq: event.Seq, ClosedEventHash: "sha256:" + event.EventHash, Outcome: closed.Outcome}
			}
		case domain.EventModelResponseFinished:
			if pending.ClosedSeq == 0 || pending.TurnID != *event.TurnID {
				continue
			}
			if len(page.Turns) == limit {
				page.NextBeforeSeq = page.Turns[len(page.Turns)-1].ClosedSeq
				return page, nil
			}
			page.Turns = append(page.Turns, pending)
			pending = ContextTurnAnchor{}
		case domain.EventTurnOpened:
			pending = ContextTurnAnchor{}
		}
	}
	return page, nil
}
