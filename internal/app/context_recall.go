// [INPUT]: 同工作区的普通 Run、按可见内容规范空白的明确查询、可选来源筛选和有界分页参数。
// [OUTPUT]: 任务及用户可见答复中的脱敏片段，绑定原 Journal 事件及有记录的答复轮次。
// [POS]: 只读历史检索。不访问工具正文、模型请求、内部推理或长期记忆。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 当前运行的安全历史查找。
// Author: fxbin
package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
)

const (
	// DefaultContextRecallLimit 是默认返回的历史片段数。
	DefaultContextRecallLimit = 10
	// MaxContextRecallLimit 限制单页命中数。
	MaxContextRecallLimit = 40
	// MaxContextRecallQueryRunes 限制查询长度以保持匹配明确。
	MaxContextRecallQueryRunes = 128
	contextRecallScanLimit     = 2048
	contextRecallSnippetRunes  = 240
	contextRecallBeforeRunes   = 48
)

// ContextRecallOptions 限定工作区、明确的普通 Run 和排他分页游标。
type ContextRecallOptions struct {
	Scope     SideSessionScope
	RunID     domain.RunID
	Query     string
	Source    string
	BeforeSeq uint64
	Limit     int
}

// ContextRecallHit 只展示可供人复核的来源位置和脱敏短片段。
type ContextRecallHit struct {
	Seq       uint64        `json:"seq"`
	EventHash string        `json:"event_hash"`
	Source    string        `json:"source"`
	TurnID    domain.TurnID `json:"turn_id,omitempty"`
	Excerpt   string        `json:"excerpt"`
}

// ContextRecallPage 的游标标记扫描位置，即使一页没有命中也可继续查找。
type ContextRecallPage struct {
	RunID         domain.RunID       `json:"run_id"`
	Hits          []ContextRecallHit `json:"hits"`
	NextBeforeSeq uint64             `json:"next_before_seq,omitempty"`
}

// RecallContext 从当前同一 Run 的日志投影只读检索，不自动注入任何模型请求。
func (service Service) RecallContext(ctx context.Context, options ContextRecallOptions) (ContextRecallPage, error) {
	query, err := options.normalizedQuery()
	if err != nil {
		return ContextRecallPage{}, err
	}
	events, _, _, err := readManualCompactionTarget(ctx, ManualCompactionOptions{Scope: options.Scope, RunID: options.RunID})
	if err != nil {
		return ContextRecallPage{}, err
	}
	page := ContextRecallPage{RunID: options.RunID, Hits: make([]ContextRecallHit, 0, options.Limit)}
	scanned := 0
	var lastSeq uint64
	for index := len(events) - 1; index >= 0; index-- {
		if err := ctx.Err(); err != nil {
			return ContextRecallPage{}, err
		}
		event := events[index]
		if options.BeforeSeq != 0 && event.Seq >= options.BeforeSeq {
			continue
		}
		if scanned == contextRecallScanLimit || len(page.Hits) == options.Limit {
			page.NextBeforeSeq = lastSeq
			break
		}
		scanned++
		lastSeq = event.Seq
		hit, matched, err := contextRecallMatch(event, query, options.Source)
		if err != nil {
			return ContextRecallPage{}, fmt.Errorf("%w: decode recall source at sequence %d", ErrStateCorrupt, event.Seq)
		}
		if matched {
			page.Hits = append(page.Hits, hit)
		}
	}
	return page, nil
}

// normalizedQuery 统一两种召回的查询与来源白名单；未筛选时保留原范围。
func (options ContextRecallOptions) normalizedQuery() (string, error) {
	query := strings.TrimSpace(options.Query)
	if query == "" || !utf8.ValidString(query) || utf8.RuneCountInString(query) > MaxContextRecallQueryRunes ||
		options.Limit < 1 || options.Limit > MaxContextRecallLimit {
		return "", fmt.Errorf("%w: context recall requires a query and a bounded limit", ErrSessionContinuation)
	}
	if options.Source != "" && options.Source != "task" && options.Source != "assistant" {
		return "", fmt.Errorf("%w: recall source must be task or assistant", ErrSessionContinuation)
	}
	query = strings.TrimSpace(contextRecallVisibleSpacing(query))
	if query == "" {
		return "", fmt.Errorf("%w: context recall requires a query and a bounded limit", ErrSessionContinuation)
	}
	return strings.ToLower(query), nil
}

// contextRecallMatch 只返回可见来源的脱敏命中。轮次来自答复事件本身，不推测归属。
func contextRecallMatch(event domain.Event, query, filter string) (ContextRecallHit, bool, error) {
	text, source, err := contextRecallText(event)
	if err != nil || source == "" || (filter != "" && source != filter) {
		return ContextRecallHit{}, false, err
	}
	excerpt := contextRecallExcerpt(text, query)
	if excerpt == "" {
		return ContextRecallHit{}, false, nil
	}
	hit := ContextRecallHit{Seq: event.Seq, EventHash: "sha256:" + event.EventHash, Source: source, Excerpt: excerpt}
	if source == "assistant" && event.TurnID != nil {
		hit.TurnID = *event.TurnID
	}
	return hit, true, nil
}

// contextRecallText 枚举用户可见来源，不从内部模型事件抽取文字。
func contextRecallText(event domain.Event) (string, string, error) {
	switch event.Type {
	case domain.EventRunCreated:
		var data domain.RunCreatedPayload
		err := json.Unmarshal(event.Payload, &data)
		return data.Task, "task", err
	case domain.EventAssistantMessageAppended:
		var data domain.AssistantMessagePayload
		err := json.Unmarshal(event.Payload, &data)
		return data.Text, "assistant", err
	default:
		return "", "", nil
	}
}

// contextRecallVisibleSpacing 统一可见片段与查询中的控制和格式字符，每个此类字符映射为一个空格。
func contextRecallVisibleSpacing(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, text)
}

// contextRecallExcerpt 先脱敏并去除终端控制字符，再定位并截取匹配附近的 Unicode 文字。
func contextRecallExcerpt(text, query string) string {
	text = contextRecallVisibleSpacing(string(contract.Redact([]byte(text))))
	lower := strings.ToLower(text)
	offset := strings.Index(lower, query)
	if offset < 0 {
		return ""
	}
	index := utf8.RuneCountInString(lower[:offset])
	runes := []rune(text)
	start := max(0, index-contextRecallBeforeRunes)
	end := min(len(runes), start+contextRecallSnippetRunes)
	snippet := string(runes[start:end])
	if start > 0 {
		snippet = "…" + snippet
	}
	if end < len(runes) {
		snippet += "…"
	}
	return snippet
}
