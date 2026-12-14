// [INPUT]: 已校验的 Run Journal、制品与可选命令存活观测。
// [OUTPUT]: Run 详情、历史和验证证据。
// [POS]: 只读查询。命令观测仅进入历史展示。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 查询用例：Inspect / ListRuns / Evidence。
// Author: fxbin
package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"

	"github.com/fxbin/cairn/internal/adapters/journal/sqlite"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
)

// Inspect 从一致的只读快照检查目标运行和当前工作区全部制品引用。
func (service Service) Inspect(ctx context.Context, workspacePath, stateDir string, config config.Config, runID domain.RunID, includeEvents bool) (InspectResult, error) {
	_, hash, err := workspaceFor(workspacePath, config)
	if err != nil {
		return InspectResult{}, err
	}
	return service.inspectRun(ctx, stateDir, hash, runID, includeEvents, nil)
}

// inspectRun 可在同一 Journal 快照内校验额外的 Run 归属。不变更原制品与证据检查。
func (service Service) inspectRun(ctx context.Context, stateDir, hash string, runID domain.RunID, includeEvents bool,
	check func([]domain.Event, domain.RunProjection) error) (InspectResult, error) {
	journal, err := openReadOnlyJournalContext(ctx, stateDir, hash)
	if err != nil {
		return InspectResult{}, err
	}
	defer journal.Close()
	var result InspectResult
	err = journal.WithRunReadSnapshot(ctx, func(snapshot *sqlite.RunReadSnapshot) error {
		events, err := snapshot.Load(ctx, runID)
		if err != nil {
			return err
		}
		if len(events) == 0 {
			if check != nil {
				if err := check(events, domain.RunProjection{}); err != nil {
					return err
				}
			}
			return fmt.Errorf("run %s not found", runID)
		}
		projection, err := domain.Replay(events)
		if err != nil {
			return fmt.Errorf("%w: %v", ErrStateCorrupt, err)
		}
		if check != nil {
			if err := check(events, projection); err != nil {
				return err
			}
		}
		load := func(ctx context.Context, id domain.RunID) ([]domain.Event, error) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if id == runID {
				return events, nil
			}
			return snapshot.Load(ctx, id)
		}
		if err := checkArtifactReferencesFrom(ctx, snapshot.RunIDs, load, stateDir, hash); err != nil {
			return fmt.Errorf("%w: %v", ErrStateCorrupt, err)
		}
		contractResult, err := runResultFromEvents(events, projection, stateDir, hash)
		if err != nil {
			return fmt.Errorf("%w: %v", ErrStateCorrupt, err)
		}
		summary := SummarizeRun(events, projection, contractResult.Evidence.Trusted)
		observeInspectOperation(&summary, service.liveness.stateFor(stateDir, projection))
		result = InspectResult{Projection: projection, Summary: summary, Manifest: &contractResult.Manifest}
		if includeEvents {
			result.Events = events
		}
		return nil
	})
	if err != nil {
		return InspectResult{}, err
	}
	return result, nil
}

// ListRuns 只读列出当前工作区的历史运行；每条记录均经过完整事件回放，按
// 创建时间降序、同时间 RunID 升序返回。首次使用尚无日志时返回空列表。
func (service Service) ListRuns(ctx context.Context, workspacePath, stateDir string, configuration config.Config) ([]RunHistoryItem, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	_, workspaceHash, err := workspaceFor(workspacePath, configuration)
	if err != nil {
		return nil, err
	}
	journal, err := openReadOnlyJournalContext(ctx, stateDir, workspaceHash)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []RunHistoryItem{}, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if sqlite.IsStateCorruptError(err) {
			return nil, fmt.Errorf("%w: open run journal: %w", ErrStateCorrupt, err)
		}
		return nil, err
	}
	defer journal.Close()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	items, err := listRunHistory(ctx, journal, workspaceHash, func(projection domain.RunProjection) OperationLivenessState {
		return service.liveness.stateFor(stateDir, projection)
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(items, func(left, right int) bool {
		if items[left].CreatedAt.Equal(items[right].CreatedAt) {
			return items[left].ID < items[right].ID
		}
		return items[left].CreatedAt.After(items[right].CreatedAt)
	})
	return items, nil
}

// listRunHistory 从已打开的日志完整回放当前工作区运行；调用方决定排序与
// 失败分类与完成证据。只读，不依赖当前配置漂移与否。
func (service Service) Evidence(ctx context.Context, workspacePath, stateDir string, configuration config.Config, runID domain.RunID) (contract.Result, error) {
	_, hash, err := workspaceFor(workspacePath, configuration)
	if err != nil {
		return contract.Result{}, err
	}
	journal, err := openReadOnlyJournal(stateDir, hash)
	if err != nil {
		return contract.Result{}, err
	}
	defer journal.Close()
	events, err := journal.Load(ctx, runID)
	if err != nil {
		return contract.Result{}, err
	}
	if len(events) == 0 {
		return contract.Result{}, fmt.Errorf("run %s not found", runID)
	}
	projection, err := domain.Replay(events)
	if err != nil {
		return contract.Result{}, fmt.Errorf("%w: %v", ErrStateCorrupt, err)
	}
	if err := checkRunArtifactReferences(events, stateDir, hash); err != nil {
		return contract.Result{}, fmt.Errorf("%w: %v", ErrStateCorrupt, err)
	}
	result, err := runResultFromEvents(events, projection, stateDir, hash)
	if err != nil {
		return contract.Result{}, fmt.Errorf("%w: %v", ErrStateCorrupt, err)
	}
	return result, nil
}

// Resume 在校验冻结配置、日志和制品后恢复等待审批或普通运行；返回前关闭

// ListActiveRuns 列出尚未进入终态的运行，供多会话/子代理面板使用；只读。
func (service Service) ListActiveRuns(ctx context.Context, workspacePath, stateDir string, configuration config.Config) ([]RunHistoryItem, error) {
	items, err := service.ListRuns(ctx, workspacePath, stateDir, configuration)
	if err != nil {
		return nil, err
	}
	active := make([]RunHistoryItem, 0, len(items))
	for _, item := range items {
		switch item.State {
		case domain.RunCompleted, domain.RunFailed, domain.RunCancelled:
			continue
		default:
			active = append(active, item)
		}
	}
	return active, nil
}
