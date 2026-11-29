// [INPUT]: 工作区任务库、只读任务投影与工作区绑定游标。
// [OUTPUT]: 返回任务摘要及已核验的运行和工作流身份。保留不可核实记录。
// [POS]: CLI 与 Studio 共用的发现入口。Task 与 Journal 保持权威。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package app

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/fxbin/cairn/internal/capabilities/task"
	tasksqlite "github.com/fxbin/cairn/internal/capabilities/task/sqlite"
	"github.com/fxbin/cairn/internal/contract"
)

const (
	defaultTaskCatalogLimit = 20
	maxTaskCatalogLimit     = 100
	maxTaskCatalogCursor    = 512
)

// ErrTaskCatalogRequest 表示页大小或当前工作区游标无效。
var ErrTaskCatalogRequest = errors.New("invalid task catalog request")

// TaskCatalogOptions 指定页大小与上一页所返回的游标。
type TaskCatalogOptions struct {
	Limit  int
	Cursor string
}

// TaskCatalogItem 返回已通过详情投影核验的任务状态与修订。
// 来源不可核实时仅保留查询用任务标识与原因码。
type TaskCatalogItem struct {
	ID          TaskID                     `json:"id"`
	Goal        string                     `json:"goal,omitempty"`
	State       task.State                 `json:"state,omitempty"`
	Revision    uint64                     `json:"revision,omitempty"`
	SourceState contract.TaskFactStatus    `json:"source_state"`
	Reason      contract.TaskContextReason `json:"reason,omitempty"`
	LatestRun   *TaskCatalogRun            `json:"latest_run,omitempty"`
	WorkflowID  string                     `json:"workflow_id,omitempty"`
}

// TaskCatalogRun 保留最近手工分配的运行身份和最后一次程序验证结果。
type TaskCatalogRun struct {
	RunID              string `json:"run_id"`
	State              string `json:"state,omitempty"`
	VerificationFailed bool   `json:"verification_failed,omitempty"`
}

// TaskCatalogPage 按不可变任务 ID 倒序返回摘要。不同页面是独立的只读查询。
type TaskCatalogPage struct {
	Tasks      []TaskCatalogItem `json:"tasks"`
	NextCursor string            `json:"next_cursor,omitempty"`
}

// ListTasks 查询当前工作区的一页任务，复用详情完整性检查。
func (Service) ListTasks(ctx context.Context, scope TaskScope, options TaskCatalogOptions) (TaskCatalogPage, error) {
	if err := ctx.Err(); err != nil {
		return TaskCatalogPage{}, err
	}
	limit := options.Limit
	if limit == 0 {
		limit = defaultTaskCatalogLimit
	}
	if limit < 1 || limit > maxTaskCatalogLimit {
		return TaskCatalogPage{}, fmt.Errorf("%w: limit must be between 1 and %d", ErrTaskCatalogRequest, maxTaskCatalogLimit)
	}
	scope, hash, err := scope.resolve()
	if err != nil {
		return TaskCatalogPage{}, err
	}
	before, err := decodeTaskCatalogCursor(hash, options.Cursor)
	if err != nil {
		return TaskCatalogPage{}, err
	}
	page := TaskCatalogPage{Tasks: make([]TaskCatalogItem, 0, limit)}
	store, err := tasksqlite.Open(ctx, scope.databasePath(hash), true)
	if errors.Is(err, os.ErrNotExist) {
		return page, nil
	}
	if err != nil {
		return TaskCatalogPage{}, err
	}
	defer store.Close()
	ids, err := store.ListIDs(ctx, before, limit+1)
	if err != nil {
		return TaskCatalogPage{}, err
	}
	if len(ids) > limit {
		ids = ids[:limit]
		page.NextCursor = base64.RawURLEncoding.EncodeToString([]byte(hash + "\n" + string(ids[limit-1])))
	}
	for _, id := range ids {
		view, err := readTaskView(ctx, store, scope.StateDir, hash, id)
		if ctx.Err() != nil {
			return TaskCatalogPage{}, ctx.Err()
		}
		if err != nil {
			page.Tasks = append(page.Tasks, TaskCatalogItem{
				ID: id, SourceState: contract.TaskFactBlocked, Reason: contract.TaskReasonReferenceViewInvalid,
			})
			continue
		}
		goal, _, _ := strings.Cut(view.Definition.Goal, "\n")
		item := TaskCatalogItem{
			ID: view.ID, Goal: goal, State: view.State, Revision: view.Revision, SourceState: contract.TaskFactKnown,
		}
		if view.WorkflowBinding != nil {
			item.WorkflowID = view.WorkflowBinding.WorkflowID
		}
		if n := len(view.Assignments); n > 0 {
			latest := view.Assignments[n-1]
			item.LatestRun = &TaskCatalogRun{
				RunID:              string(latest.RunID),
				State:              string(latest.State),
				VerificationFailed: latest.Verification.VerificationSeq > 0 && !latest.Verification.VerificationOK,
			}
		}
		page.Tasks = append(page.Tasks, item)
	}
	return page, nil
}

// decodeTaskCatalogCursor 只从绑定当前工作区的游标恢复独占边界。
func decodeTaskCatalogCursor(hash, cursor string) (TaskID, error) {
	if cursor == "" {
		return "", nil
	}
	if len(cursor) > maxTaskCatalogCursor {
		return "", ErrTaskCatalogRequest
	}
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return "", ErrTaskCatalogRequest
	}
	workspace, id, found := strings.Cut(string(raw), "\n")
	if !found || workspace != hash || id == "" || strings.TrimSpace(id) != id || strings.ContainsAny(id, "\r\n\x00") {
		return "", ErrTaskCatalogRequest
	}
	return TaskID(id), nil
}
