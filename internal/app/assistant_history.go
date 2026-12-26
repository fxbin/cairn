// [INPUT]: 独立会话的 SQLite 只读快照和冻结制品。
// [OUTPUT]: 按前驱关系排列的问答与会话目录。
// [POS]: 不加载当前配置和凭据。损坏、分叉或混入其他宿主时拒绝投影。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"time"

	"github.com/fxbin/cairn/internal/adapters/journal/sqlite"
	"github.com/fxbin/cairn/internal/capabilities/workbench/assistant"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/domain"
)

// AssistantTurn 是助手工作台消费的已核验问答。
type AssistantTurn = assistant.Turn

// AssistantSession 列表只提供定位信息，避免默认打印个人对话。
type AssistantSession struct {
	ID        string          `json:"session_id"`
	Turns     int             `json:"turns"`
	UpdatedAt time.Time       `json:"updated_at"`
	State     domain.RunState `json:"state"`
}

// AssistantHistory 只接受本入口签发的会话标识，不从当前目录寻找对话。
func (Service) AssistantHistory(ctx context.Context, stateDir, id string) ([]AssistantTurn, error) {
	root, err := assistantRoot(stateDir)
	if err != nil {
		return nil, err
	}
	dir, hash, err := assistantStorage(root, id)
	if err != nil {
		return nil, err
	}
	return readAssistantHistory(ctx, dir, hash, id)
}

var errEmptyAssistantSession = fmt.Errorf("%w: assistant session is empty", ErrSessionContinuation)

// readAssistantHistory 在同一快照核验完整链。顺序由前驱决定，不依赖时钟。
func readAssistantHistory(ctx context.Context, dir, hash, id string) (turns []AssistantTurn, err error) {
	journal, err := openReadOnlyJournalContext(ctx, dir, hash)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, journal.Close()) }()
	err = journal.WithRunReadSnapshot(ctx, func(snapshot *sqlite.RunReadSnapshot) error {
		ids, err := snapshot.RunIDs(ctx)
		if err != nil {
			return err
		}
		if len(ids) == 0 {
			return errEmptyAssistantSession
		}
		next := make(map[domain.RunID]AssistantTurn, len(ids))
		for _, runID := range ids {
			events, err := snapshot.Load(ctx, runID)
			if err != nil {
				return err
			}
			p, err := domain.Replay(events)
			if err != nil || p.ID != runID || p.SessionID != id || p.WorkspaceHash != hash || p.ParentRunID != "" || p.ForkSource != nil {
				return fmt.Errorf("%w: invalid assistant session", ErrStateCorrupt)
			}
			if _, exists := next[p.PrevRunID]; exists {
				return ErrStateCorrupt
			}
			if err = checkRunArtifactReferences(events, dir, hash); err != nil {
				return errors.Join(ErrStateCorrupt, err)
			}
			manifest, err := runManifest(events, p, dir, hash)
			if err != nil || manifest.Preset != config.PresetAssistant {
				return errors.Join(ErrStateCorrupt, err)
			}
			turn := AssistantTurn{SessionID: id, RunID: runID, State: p.State, Question: p.Task, CreatedAt: p.CreatedAt, ConfigFingerprint: p.ConfigFingerprint, AgentDigest: manifest.AgentDigest}
			if p.State == domain.RunCompleted {
				var final domain.RunCompletedPayload
				if json.Unmarshal(events[len(events)-1].Payload, &final) != nil {
					return ErrStateCorrupt
				}
				turn.Response = final.FinalResponse
			}
			next[p.PrevRunID] = turn
		}
		var cursor domain.RunID
		for len(next) > 0 {
			t, ok := next[cursor]
			if !ok || (len(turns) > 0 && (turns[0].ConfigFingerprint != t.ConfigFingerprint || turns[0].AgentDigest != t.AgentDigest)) {
				return ErrStateCorrupt
			}
			if len(next) > 1 && t.State != domain.RunCompleted && t.State != domain.RunFailed && t.State != domain.RunCancelled {
				return ErrStateCorrupt
			}
			turns = append(turns, t)
			delete(next, cursor)
			cursor = t.RunID
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return turns, nil
}

// ListAssistantSessions 按最近一轮的时间倒序展示已有对话。空目录不构成会话。
func (service Service) ListAssistantSessions(ctx context.Context, stateDir string) ([]AssistantSession, error) {
	root, err := assistantRoot(stateDir)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return []AssistantSession{}, nil
	}
	if err != nil {
		return nil, err
	}
	sessions := make([]AssistantSession, 0, len(entries))
	for _, entry := range entries {
		if !assistantSessionID.MatchString(entry.Name()) {
			continue
		}
		history, err := service.AssistantHistory(ctx, stateDir, entry.Name())
		if errors.Is(err, errEmptyAssistantSession) || (errors.Is(err, os.ErrNotExist) && !errors.Is(err, ErrStateCorrupt)) {
			continue
		}
		if err != nil {
			return nil, err
		}
		last := history[len(history)-1]
		sessions = append(sessions, AssistantSession{ID: last.SessionID, Turns: len(history), UpdatedAt: last.CreatedAt, State: last.State})
	}
	sort.SliceStable(sessions, func(i, j int) bool { return sessions[i].UpdatedAt.After(sessions[j].UpdatedAt) })
	return sessions, nil
}
