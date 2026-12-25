//go:build darwin || linux

// [INPUT]: 显式本地提交、独立私有状态、普通任务和原审阅锚。
// [OUTPUT]: 只读本地双检查准入及明确的普通任务创建/计划保存。
// [POS]: 本地基线只进入双检查合同，不写入通用计划，不授予执行或验收权限。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
package app

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"os"
	"strings"

	"github.com/fxbin/cairn/internal/capabilities/task"
	tasksqlite "github.com/fxbin/cairn/internal/capabilities/task/sqlite"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/cairn/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/cairn/internal/runtime/lock"
)

// projectVerificationPairLocalBaseline 独立核验明确的本地基线；不从 HEAD 补齐。
func projectVerificationPairLocalBaseline(ctx context.Context, input TaskScope, base string) (TaskScope, string, workflow.ProjectedPlanBaseline, error) {
	var zero workflow.ProjectedPlanBaseline
	if len(base) != 40 || strings.Trim(base, "0") == "" || strings.Trim(base, "0123456789abcdef") != "" {
		return TaskScope{}, "", zero, ErrTaskConflict
	}
	scope, hash, _, err := projectVerificationPairScope(input)
	if err != nil {
		return TaskScope{}, "", zero, err
	}
	// 新本地入口不采用普通验证命令的隐式超时/输出默认值。
	for _, command := range scope.Config.Verification.Commands {
		if command.Timeout == "" || command.MaxOutputBytes <= 0 {
			return TaskScope{}, "", zero, ErrTaskConflict
		}
	}
	if _, err := projectVerificationPairCommands(scope.Config); err != nil {
		return TaskScope{}, "", zero, err
	}
	ws, actual, err := workspaceFor(scope.Workspace, scope.Config)
	if err != nil || actual != hash {
		return TaskScope{}, "", zero, ErrTaskConflict
	}
	b, err := ws.ObservationView(scope.Config.Verification.VolatilePaths).CheckProjectedGitBaseline(ctx, base)
	if err != nil {
		return TaskScope{}, "", zero, err
	}
	return scope, hash, workflow.ProjectedPlanBaseline{
		Base: b.Base, Tree: b.Tree, Observation: b.Observation,
		Files: b.Files, Bytes: b.Bytes, Omitted: b.Omitted, Projection: b.Projection,
		ProtectedDigest: b.ProtectedDigest, ConfigFingerprint: scope.Config.Fingerprint(),
	}, nil
}

// projectVerificationPairLocalTask 仅承认普通活动任务及可选择的完整双检查标准。
func projectVerificationPairLocalTask(scope TaskScope, hash string, current Task, assignments int) error {
	if current.WorkspaceHash != hash || current.ValidateSchema() != nil {
		return ErrStateCorrupt
	}
	if current.SchemaVersion != task.SchemaVersion || current.State != task.Active || current.Definition.IssueSource != nil ||
		current.WorkflowBinding != nil || current.Completion != nil || assignments != 0 {
		return ErrTaskTransition
	}
	acceptance, ok, err := current.Definition.Contract()
	if err != nil || !ok {
		return ErrTaskTransition
	}
	commands, err := projectVerificationPairCommands(scope.Config)
	if err != nil {
		return err
	}
	for _, check := range acceptance.RequiredCheckIDs() {
		if check != commands[0].ID && check != commands[1].ID {
			return ErrTaskConflict
		}
	}
	for _, criterion := range acceptance.Criteria {
		if projectVerificationPairCriterion(acceptance, criterion.ID, commands) == nil {
			return nil
		}
	}
	return ErrTaskConflict
}

// readProjectVerificationPairLocalTask 先核裸任务角色，避免投影无关工作流。
func readProjectVerificationPairLocalTask(ctx context.Context, scope TaskScope, hash string, id TaskID) (TaskView, error) {
	if id == "" || !taskPlanDefinitionID(id).Valid() {
		return TaskView{}, ErrTaskConflict
	}
	current, assignments, err := tasksqlite.ReadColdTask(ctx, scope.databasePath(hash), id)
	if err != nil {
		return TaskView{}, err
	}
	if current.ID != id {
		return TaskView{}, ErrStateCorrupt
	}
	if err := projectVerificationPairLocalTask(scope, hash, current, len(assignments)); err != nil {
		return TaskView{}, err
	}
	return TaskView{Task: current}, nil
}

func projectVerificationPairOrdinaryDefinition(saved WorkflowDefinition) bool {
	return saved.Validate() == nil && saved.SchemaVersion == workflow.DefinitionSchemaVersion &&
		saved.PlanMode == "" && saved.ParallelBudgets == nil && saved.ProjectedBaseline == nil &&
		saved.IssueSourceDigest == "" && saved.MaxModelRequests == 0 && saved.Verification != nil
}

// readProjectVerificationPairPlan 分流原 Issue 和本地源；本地观察不是通用保存模板的一部分。
func readProjectVerificationPairPlan(ctx context.Context, scope TaskScope, id TaskID, anchor TaskPlanReviewAnchor, localBase string) (TaskPlanReadiness, TaskView, error) {
	if localBase == "" {
		return readIssuePlan(ctx, scope, id, anchor)
	}
	var zero TaskPlanReadiness
	if anchor.TaskRevision == 0 || anchor.TaskRevision > math.MaxInt64 || anchor.DefinitionRevision == 0 ||
		anchor.DefinitionRevision > math.MaxInt64 || !validIssueDigest(anchor.Digest) {
		return zero, TaskView{}, ErrTaskConflict
	}
	scope, hash, baseline, err := projectVerificationPairLocalBaseline(ctx, scope, localBase)
	if err != nil {
		return zero, TaskView{}, err
	}
	view, err := readProjectVerificationPairLocalTask(ctx, scope, hash, id)
	if err != nil {
		return zero, TaskView{}, err
	}
	if view.Revision != anchor.TaskRevision {
		return zero, TaskView{}, ErrTaskConflict
	}
	ref, err := workflowsqlite.ReadColdDefinition(ctx, workflowDBPath(scope.StateDir, hash), hash, taskPlanDefinitionID(id))
	if err != nil {
		return zero, TaskView{}, err
	}
	saved, err := readWorkflowDefinitionArtifact(scope.StateDir, hash, ref)
	if err != nil {
		return zero, TaskView{}, err
	}
	if !projectVerificationPairOrdinaryDefinition(saved) {
		return zero, TaskView{}, ErrTaskTransition
	}
	ready, err := compareSavedTaskPlan(ctx, scope, view, anchor, saved, ref)
	if err != nil {
		return zero, TaskView{}, err
	}
	ready.ProjectedBaseline = &baseline
	return ready, view, nil
}

// projectVerificationPairLocalPlanRevision 核对首次保存或原普通模板的确切修订，未知缺失不放行。
func projectVerificationPairLocalPlanRevision(ctx context.Context, scope TaskScope, hash string, id TaskID, expected uint64) error {
	path := workflowDBPath(scope.StateDir, hash)
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		for _, suffix := range []string{"-journal", "-wal", "-shm"} {
			if _, sideErr := os.Lstat(path + suffix); !errors.Is(sideErr, os.ErrNotExist) {
				return ErrStateCorrupt
			}
		}
		if expected != 0 {
			return ErrTaskConflict
		}
		return nil
	} else if err != nil {
		return err
	}
	ref, err := workflowsqlite.ReadColdDefinition(ctx, path, hash, taskPlanDefinitionID(id))
	if errors.Is(err, sql.ErrNoRows) && expected == 0 {
		return nil
	}
	if err != nil {
		return err
	}
	if ref.Revision != expected {
		return ErrTaskConflict
	}
	saved, err := readWorkflowDefinitionArtifact(scope.StateDir, hash, ref)
	if err != nil {
		return err
	}
	if !projectVerificationPairOrdinaryDefinition(saved) {
		return ErrTaskTransition
	}
	return nil
}

// CreateLocalProjectVerificationPairTask 显式创建一个普通任务；在已有工作区锁内再次核验本地源。
func (service Service) CreateLocalProjectVerificationPairTask(ctx context.Context, input TaskScope, definition TaskDefinition, localBase string) (Task, error) {
	if definition.IssueSource != nil || len(definition.Criteria) == 0 {
		return Task{}, ErrTaskTransition
	}
	scope, hash, first, err := projectVerificationPairLocalBaseline(ctx, input, localBase)
	if err != nil {
		return Task{}, err
	}
	// 已存在的锁必须为原私有普通文件；只有明确缺失才允许 CreateTask 建立它。
	if _, err := projectVerificationPairPrivateFile(workspaceLockPath(scope.StateDir, hash)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return Task{}, err
	}
	return service.createTaskChecked(ctx, scope, definition, func(locked TaskScope, hash string, current Task) error {
		_, actual, last, err := projectVerificationPairLocalBaseline(ctx, locked, localBase)
		if err != nil {
			return err
		}
		if actual != hash || first != last {
			return ErrTaskConflict
		}
		return projectVerificationPairLocalTask(locked, hash, current, 0)
	})
}

// PreviewLocalProjectVerificationPairTaskPlan 只提出普通计划，不创建任务、锁或计划。
func (Service) PreviewLocalProjectVerificationPairTaskPlan(ctx context.Context, input TaskScope, id TaskID, expected uint64, localBase string) (plan TaskPlan, err error) {
	scope, hash, first, err := projectVerificationPairLocalBaseline(ctx, input, localBase)
	if err != nil {
		return TaskPlan{}, err
	}
	lease, err := lock.AcquireExisting(workspaceLockPath(scope.StateDir, hash))
	if err != nil {
		return TaskPlan{}, err
	}
	defer func() {
		if releaseErr := lease.Release(); releaseErr != nil {
			plan = TaskPlan{}
			err = errors.Join(err, releaseErr)
		}
	}()
	_, actual, last, err := projectVerificationPairLocalBaseline(ctx, scope, localBase)
	if err != nil || actual != hash || first != last {
		return TaskPlan{}, ErrTaskConflict
	}
	view, err := readProjectVerificationPairLocalTask(ctx, scope, hash, id)
	if err != nil {
		return TaskPlan{}, err
	}
	if err := projectVerificationPairLocalPlanRevision(ctx, scope, hash, id, expected); err != nil {
		return TaskPlan{}, err
	}
	return proposeTaskPlan(view, expected)
}

// SaveLocalProjectVerificationPairTaskPlan 单独明确保存原普通计划，不保存本地投影或启动验证。
func (service Service) SaveLocalProjectVerificationPairTaskPlan(ctx context.Context, input TaskScope, id TaskID, taskRevision, expected uint64, digest, localBase string) (WorkflowDefinition, error) {
	scope, hash, first, err := projectVerificationPairLocalBaseline(ctx, input, localBase)
	if err != nil {
		return WorkflowDefinition{}, err
	}
	if _, err := projectVerificationPairPrivateFile(workspaceLockPath(scope.StateDir, hash)); err != nil {
		return WorkflowDefinition{}, err
	}
	return service.saveTaskPlanChecked(ctx, scope, id, taskRevision, expected, digest, 0, "", nil, func(locked TaskScope, lockedHash string) (TaskView, error) {
		_, actual, last, err := projectVerificationPairLocalBaseline(ctx, locked, localBase)
		if err != nil || actual != lockedHash || actual != hash || first != last {
			return TaskView{}, ErrTaskConflict
		}
		view, err := readProjectVerificationPairLocalTask(ctx, locked, hash, id)
		if err != nil {
			return TaskView{}, err
		}
		if err := projectVerificationPairLocalPlanRevision(ctx, locked, hash, id, expected); err != nil {
			return TaskView{}, err
		}
		return view, nil
	})
}
