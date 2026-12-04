// [INPUT]: 当前工作区和有界调度目录分页请求。
// [OUTPUT]: 只读登记摘要，不提供权限、凭证或运行就绪判断。
// [POS]: App 解析作用域与归属，供 Studio 自动化中心读取。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/cairn/internal/capabilities/workflow/storage/sqlite"
)

const (
	defaultScheduleCatalogLimit = 20
	maxScheduleCatalogLimit     = workflowsqlite.MaxScheduleCatalogRows - 1
	maxScheduleCatalogCursor    = 512
	scheduleCatalogCursorPrefix = "schedule-catalog-v1"
)

// ErrScheduleCatalogRequest 表示目录页大小或工作区游标不合法。
var ErrScheduleCatalogRequest = errors.New("invalid schedule catalog request")

// WorkflowScheduleCatalogOptions 指定页大小和上一页返回的独占边界。
type WorkflowScheduleCatalogOptions struct {
	Limit  int
	Cursor string
}

// WorkflowScheduleCatalogItem 只含冻结登记事实，不包含实时确认或执行状态。
type WorkflowScheduleCatalogItem struct {
	ID           string    `json:"id"`
	TaskID       TaskID    `json:"task_id"`
	TaskRevision uint64    `json:"task_revision"`
	FirstAt      time.Time `json:"first_at"`
}

// WorkflowScheduleCatalogPage 只列出当前工作区中的登记，不解释为已启用。
type WorkflowScheduleCatalogPage struct {
	Registrations []WorkflowScheduleCatalogItem `json:"registrations"`
	NextCursor    string                        `json:"next_cursor,omitempty"`
}

// ListWorkflowScheduleRegistrations 返回一页经过归属检查的摘要，缺库时不创建状态。
func (Service) ListWorkflowScheduleRegistrations(ctx context.Context, scope TaskScope, options WorkflowScheduleCatalogOptions) (WorkflowScheduleCatalogPage, error) {
	if err := ctx.Err(); err != nil {
		return WorkflowScheduleCatalogPage{}, err
	}
	limit := options.Limit
	if limit == 0 {
		limit = defaultScheduleCatalogLimit
	}
	if limit < 1 || limit > maxScheduleCatalogLimit {
		return WorkflowScheduleCatalogPage{}, fmt.Errorf("%w: limit must be between 1 and %d", ErrScheduleCatalogRequest, maxScheduleCatalogLimit)
	}
	scope, hash, err := scope.resolve()
	if err != nil {
		return WorkflowScheduleCatalogPage{}, err
	}
	prefix := scheduleCatalogCursorPrefix + "\n" + hash + "\n"
	after, err := decodeScheduleCatalogCursor(prefix, options.Cursor)
	if err != nil {
		return WorkflowScheduleCatalogPage{}, err
	}
	page := WorkflowScheduleCatalogPage{Registrations: make([]WorkflowScheduleCatalogItem, 0, limit)}
	store, err := workflowsqlite.OpenScheduleRegistrationStore(ctx, scheduleRegistrationDBPath(scope.StateDir, hash), true)
	if errors.Is(err, os.ErrNotExist) {
		return page, nil
	}
	if err != nil {
		return WorkflowScheduleCatalogPage{}, err
	}
	defer store.Close()
	registrations, err := store.ListRegistrations(ctx, hash, after, limit+1)
	if err != nil {
		return WorkflowScheduleCatalogPage{}, err
	}
	if len(registrations) > limit {
		registrations = registrations[:limit]
		page.NextCursor = base64.RawURLEncoding.EncodeToString([]byte(prefix + registrations[limit-1].ID))
	}
	for _, row := range registrations {
		taskID := TaskID(row.TaskID)
		if row.Definition.ID != taskPlanDefinitionID(taskID) {
			return WorkflowScheduleCatalogPage{}, fmt.Errorf("%w: schedule definition does not belong to the recorded task", ErrStateCorrupt)
		}
		page.Registrations = append(page.Registrations, WorkflowScheduleCatalogItem{
			ID: row.ID, TaskID: taskID, TaskRevision: row.TaskRevision, FirstAt: row.FirstAt,
		})
	}
	return page, nil
}

// decodeScheduleCatalogCursor 拒绝其他工作区或其他目录类型的边界。
func decodeScheduleCatalogCursor(prefix, cursor string) (string, error) {
	if cursor == "" {
		return "", nil
	}
	if len(cursor) > maxScheduleCatalogCursor {
		return "", ErrScheduleCatalogRequest
	}
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return "", ErrScheduleCatalogRequest
	}
	id, ok := strings.CutPrefix(string(raw), prefix)
	if !ok || !workflow.DefinitionID(id).Valid() {
		return "", ErrScheduleCatalogRequest
	}
	return id, nil
}
