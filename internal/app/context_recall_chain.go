// [INPUT]: 主 Run、同一工作区、查询及绑定 Run 的游标。
// [OUTPUT]: 最近同一续链的可见历史短片段及来源。
// [POS]: 只沿 PrevRunID，不跨 fork/旁路；不把搜索结果注入模型。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 当前会话有限前驱链的历史搜索。
// Author: fxbin
package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
	"github.com/fxbin/cairn/internal/ports"
)

// MaxContextRecallChainRuns 限制一次检索可见的最近运行数，包括当前 Run。
const MaxContextRecallChainRuns = 8

// ContextRecallChainCursor 将排他序号绑定到续链中的一个运行。
type ContextRecallChainCursor struct {
	RunID     domain.RunID `json:"run_id"`
	BeforeSeq uint64       `json:"before_seq,omitempty"`
}

// ContextRecallChainOptions 不允许游标跳出起点所验证的同一条会话续链。
type ContextRecallChainOptions struct {
	ContextRecallOptions
	Cursor *ContextRecallChainCursor
}

// ContextRecallChainHit 为跨 Run 的短片段补充分辨所需的运行标识。
type ContextRecallChainHit struct {
	ContextRecallHit
	RunID domain.RunID `json:"run_id"`
}

// ContextRecallChainPage 明示扫描深度上限，没有更多页不代表无限历史已扫描。
type ContextRecallChainPage struct {
	RunID        domain.RunID              `json:"run_id"`
	Hits         []ContextRecallChainHit   `json:"hits"`
	Next         *ContextRecallChainCursor `json:"next,omitempty"`
	ChainLimited bool                      `json:"chain_limited"`
}

// recallChainSource 只持有已验证运行的读侧数据和固定历史边界。
type recallChainSource struct {
	id     domain.RunID
	events []domain.Event
}

// RecallContextChain 检索当前运行及近期同一会话的显式前驱。
func (service Service) RecallContextChain(ctx context.Context, options ContextRecallChainOptions) (ContextRecallChainPage, error) {
	query := strings.ToLower(strings.TrimSpace(options.Query))
	if !validContextPinRun(options.RunID) || query == "" || !utf8.ValidString(query) ||
		utf8.RuneCountInString(query) > MaxContextRecallQueryRunes || options.Limit < 1 ||
		options.Limit > MaxContextRecallLimit || options.BeforeSeq != 0 {
		return ContextRecallChainPage{}, fmt.Errorf("%w: chain recall requires a run, bounded query and chain cursor", ErrSessionContinuation)
	}
	_, hash, err := workspaceFor(options.Scope.Workspace, options.Scope.Config)
	if err != nil {
		return ContextRecallChainPage{}, err
	}
	journal, err := openReadOnlyJournalContext(ctx, options.Scope.StateDir, hash)
	if err != nil {
		return ContextRecallChainPage{}, err
	}
	defer journal.Close()
	chain, limited, err := readContextRecallChain(ctx, journal, options.Scope.StateDir, hash, options.RunID)
	if err != nil {
		return ContextRecallChainPage{}, err
	}

	page := ContextRecallChainPage{RunID: options.RunID, Hits: make([]ContextRecallChainHit, 0, options.Limit), ChainLimited: limited}
	start := 0
	var before uint64
	if options.Cursor != nil {
		for start < len(chain) && chain[start].id != options.Cursor.RunID {
			start++
		}
		if start == len(chain) {
			return ContextRecallChainPage{}, fmt.Errorf("%w: recall cursor is not on the verified session chain", ErrSessionContinuation)
		}
		before = options.Cursor.BeforeSeq
	}
	var scanned int
	for _, source := range chain[start:] {
		var lastSeq uint64
		for index := len(source.events) - 1; index >= 0; index-- {
			if err := ctx.Err(); err != nil {
				return ContextRecallChainPage{}, err
			}
			event := source.events[index]
			if before != 0 && event.Seq >= before {
				continue
			}
			if scanned == contextRecallScanLimit || len(page.Hits) == options.Limit {
				page.Next = &ContextRecallChainCursor{RunID: source.id, BeforeSeq: lastSeq}
				return page, nil
			}
			scanned++
			lastSeq = event.Seq
			text, name, err := contextRecallText(event)
			if err != nil {
				return ContextRecallChainPage{}, fmt.Errorf("%w: decode chain recall source", ErrStateCorrupt)
			}
			if excerpt := contextRecallExcerpt(text, query); excerpt != "" {
				page.Hits = append(page.Hits, ContextRecallChainHit{RunID: source.id,
					ContextRecallHit: ContextRecallHit{Seq: event.Seq, EventHash: "sha256:" + event.EventHash, Source: name, Excerpt: excerpt}})
			}
		}
		before = 0
	}
	return page, nil
}

// readContextRecallChain 核验来源连续性；不枚举工作区或跟随跨会话来源。
func readContextRecallChain(ctx context.Context, journal ports.Journal, stateDir, hash string, first domain.RunID) ([]recallChainSource, bool, error) {
	chain := make([]recallChainSource, 0, MaxContextRecallChainRuns)
	seen := make(map[domain.RunID]struct{}, MaxContextRecallChainRuns)
	var session string
	for id := first; id != ""; {
		if _, duplicate := seen[id]; duplicate {
			return nil, false, fmt.Errorf("%w: cycle in context recall chain", ErrStateCorrupt)
		}
		if len(chain) == MaxContextRecallChainRuns {
			return chain, true, nil
		}
		seen[id] = struct{}{}
		events, err := journal.Load(ctx, id)
		if err != nil {
			return nil, false, err
		}
		projection, err := contextPinTarget(events, hash)
		if err != nil {
			return nil, false, err
		}
		if projection.ID != id || (session != "" && (projection.SessionID != session || !projection.Terminal())) {
			return nil, false, fmt.Errorf("%w: context recall ancestor does not match a terminal run in the same session", ErrStateCorrupt)
		}
		frozen, err := readFrozenRunConfig(events, stateDir, hash)
		if err != nil {
			return nil, false, err
		}
		var configView contract.FrozenRunConfig
		if len(frozen) == 0 || json.Unmarshal(frozen, &configView) != nil || configView.Projection.Preset == config.PresetSideSession {
			return nil, false, fmt.Errorf("%w: chain recall requires an ordinary session with a supported frozen configuration", ErrSessionContinuation)
		}
		session = projection.SessionID
		chain = append(chain, recallChainSource{id: id, events: events})
		id = projection.PrevRunID
	}
	return chain, false, nil
}
