// [INPUT]: 当前工作区、已审阅计划版本、配置指纹与明确的定时规则。
// [OUTPUT]: 新建或查询停用的调度登记，不产生执行绑定。
// [POS]: App 核验同一工作区的审阅锚点并连接独立登记库。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 本文件不调用工作流调度器或模型。
// Author: fxbin
package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/cairn/internal/capabilities/workflow/storage/sqlite"
)

// RegisterWorkflowScheduleOptions 绑定用户提供的审阅锚点和定时规则，不包含启用选项。
type RegisterWorkflowScheduleOptions struct {
	ID                string
	TaskID            TaskID
	Anchor            TaskPlanReviewAnchor
	ConfigFingerprint string
	FirstAt           time.Time
	Interval          time.Duration
	Miss              string
}

// WorkflowScheduleRegistrationView 只展示冻结登记，本切片始终为 draft 且未启用。
type WorkflowScheduleRegistrationView struct {
	workflow.ScheduleRegistration
	State   string `json:"state"`
	Enabled bool   `json:"enabled"`
}

// RegisterWorkflowSchedule 校验精确审阅后持久化草案，不创建绑定、实例或运行。
func (service Service) RegisterWorkflowSchedule(ctx context.Context, scope TaskScope, options RegisterWorkflowScheduleOptions) (WorkflowScheduleRegistrationView, error) {
	scope, hash, err := scope.resolve()
	if err != nil {
		return WorkflowScheduleRegistrationView{}, err
	}
	if options.ConfigFingerprint == "" || options.ConfigFingerprint != scope.Config.Fingerprint() {
		return WorkflowScheduleRegistrationView{}, ErrConfigDrift
	}
	lease, err := acquireWorkspaceLock(scope.StateDir, hash)
	if err != nil {
		return WorkflowScheduleRegistrationView{}, err
	}
	defer lease.Release()
	admission, err := service.CheckReviewedTaskExecution(ctx, scope, options.TaskID, options.Anchor)
	if err != nil {
		return WorkflowScheduleRegistrationView{}, err
	}
	registration := workflow.ScheduleRegistration{
		ID: options.ID, WorkspaceHash: hash, TaskID: string(admission.TaskID), TaskRevision: admission.Anchor.TaskRevision,
		Definition: admission.Definition, PlanDigest: admission.Anchor.Digest, ConfigFingerprint: admission.ConfigFingerprint,
		FirstAt: options.FirstAt.UTC(), Interval: options.Interval, Miss: workflow.MissPolicy(options.Miss),
	}
	if err := registration.Validate(); err != nil {
		return WorkflowScheduleRegistrationView{}, err
	}
	store, err := workflowsqlite.OpenScheduleRegistrationStore(ctx, scheduleRegistrationDBPath(scope.StateDir, hash), false)
	if err != nil {
		return WorkflowScheduleRegistrationView{}, err
	}
	defer store.Close()
	if err := store.Register(ctx, registration); err != nil {
		return WorkflowScheduleRegistrationView{}, err
	}
	return draftScheduleRegistrationView(registration), nil
}

// ReadWorkflowScheduleRegistration 不创建文件，也不把冻结草案解释为当前就绪。
func (Service) ReadWorkflowScheduleRegistration(ctx context.Context, scope TaskScope, id string) (WorkflowScheduleRegistrationView, error) {
	scope, hash, err := scope.resolve()
	if err != nil {
		return WorkflowScheduleRegistrationView{}, err
	}
	store, err := workflowsqlite.OpenScheduleRegistrationStore(ctx, scheduleRegistrationDBPath(scope.StateDir, hash), true)
	if os.IsNotExist(err) {
		return WorkflowScheduleRegistrationView{}, fmt.Errorf("%w: no schedule registration in this workspace", ErrWorkflowNotFound)
	}
	if err != nil {
		return WorkflowScheduleRegistrationView{}, err
	}
	defer store.Close()
	registration, err := store.Read(ctx, hash, id)
	if errors.Is(err, sql.ErrNoRows) {
		return WorkflowScheduleRegistrationView{}, fmt.Errorf("%w: no schedule registration in this workspace", ErrWorkflowNotFound)
	}
	if err != nil {
		return WorkflowScheduleRegistrationView{}, err
	}
	if registration.Definition.ID != taskPlanDefinitionID(TaskID(registration.TaskID)) {
		return WorkflowScheduleRegistrationView{}, fmt.Errorf("%w: schedule definition does not belong to the recorded task", ErrStateCorrupt)
	}
	return draftScheduleRegistrationView(registration), nil
}

// draftScheduleRegistrationView 用固定展示状态强调登记不具备执行权限。
func draftScheduleRegistrationView(registration workflow.ScheduleRegistration) WorkflowScheduleRegistrationView {
	return WorkflowScheduleRegistrationView{ScheduleRegistration: registration, State: "draft", Enabled: false}
}

// scheduleRegistrationDBPath 使用独立文件，避免升级或变更普通工作流数据库。
func scheduleRegistrationDBPath(stateDir, workspaceHash string) string {
	return filepath.Join(stateDir, "workspaces", safeWorkspaceDir(workspaceHash), "schedule-registrations.db")
}
