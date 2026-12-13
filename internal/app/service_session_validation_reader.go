// [INPUT]: 同一次续链校验在工作区锁内读取的 Run Journal。
// [OUTPUT]: 有界复用当前终态事件，调用方逐处继续核对事实。
// [POS]: 只读，不影响写入、前情、授权或跨进程快照。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package app

import (
	"context"

	"github.com/fxbin/cairn/internal/domain"
	"github.com/fxbin/cairn/internal/ports"
)

const (
	sessionValidationCacheMaxEvents  = 4096
	sessionValidationCacheMaxPayload = 4 << 20
)

// sessionHistoryReader 是会话验证所需的只读端口，不暴露追加。
type sessionHistoryReader interface {
	ports.RunLister
	Load(context.Context, domain.RunID) ([]domain.Event, error)
}

// sessionValidationReader 在当前工作区锁的同一个校验阶段复用终态事件，不跨运行保留。
type sessionValidationReader struct {
	sessionHistoryReader
	entries map[domain.RunID][]domain.Event
	events  int
	payload int
}

// Load 只保留带终态结尾的小型账本，校验代码仍需重新核对完整性和冻结制品。
func (reader *sessionValidationReader) Load(ctx context.Context, id domain.RunID) ([]domain.Event, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if events, ok := reader.entries[id]; ok {
		return events, nil
	}
	events, err := reader.sessionHistoryReader.Load(ctx, id)
	if err != nil || len(events) == 0 || len(events) > sessionValidationCacheMaxEvents-reader.events {
		return events, err
	}
	switch events[len(events)-1].Type {
	case domain.EventRunCompleted, domain.EventRunFailed, domain.EventRunCancelled:
	default:
		return events, nil
	}
	size := 0
	for _, event := range events {
		size += len(event.Payload)
		if size > sessionValidationCacheMaxPayload-reader.payload {
			return events, nil
		}
	}
	reader.entries[id] = events
	reader.events += len(events)
	reader.payload += size
	return events, nil
}
