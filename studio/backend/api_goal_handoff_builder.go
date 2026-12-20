// [INPUT]: 原生任务中心当前工作区、显式目标及有序子计划的冻结修订。
// [OUTPUT]: 仅在内存返回由 App 复核的标准交接 JSON，不授予执行、审批或验收。
// [POS]: 原生专属；无状态根覆盖，不新增业务记录或导出文件；复用 App 的 SQLite 只读查询。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package desktop

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strconv"
	"time"

	"github.com/fxbin/cairn/internal/app"
)

const (
	// studioInitialGoalMaxChildren 与 App 单批候选上限一致。
	studioInitialGoalMaxChildren = 8
	// studioInitialGoalMaxWorkspaceBytes 为原生工作区参数留出有界路径空间。
	studioInitialGoalMaxWorkspaceBytes = 4096
	// studioInitialGoalBuildTimeout 限制一次组批的 App 查询时间。
	studioInitialGoalBuildTimeout = 20 * time.Second
)

// InitialGoalPlanSelection 冻结已保存子计划的两级修订；十进制字符串避免桥接精度损失。
type InitialGoalPlanSelection struct {
	TaskID             string `json:"task_id"`
	TaskRevision       string `json:"task_revision"`
	DefinitionRevision string `json:"definition_revision"`
}

// InitialGoalHandoffRequest 只接受当前工作区、目标及显式排序的既有子任务，不接受状态根或人工声明的匹配。
type InitialGoalHandoffRequest struct {
	Workspace    string                     `json:"workspace"`
	GoalTaskID   string                     `json:"goal_task_id"`
	GoalRevision string                     `json:"goal_revision"`
	Children     []InitialGoalPlanSelection `json:"children"`
}

// InitialGoalHandoffView 以不透明正文交付同一 App 交接；客户端不重算摘要或重编码修订。
type InitialGoalHandoffView struct {
	HandoffJSON string `json:"handoff_json"`
}

// BuildInitialGoalHandoff 只生成一份待复核初始交接，会在服务模式读取任何路径前拒绝。
func (service *Service) BuildInitialGoalHandoff(ctx context.Context, request InitialGoalHandoffRequest) (InitialGoalHandoffView, error) {
	if !nativeInitialGoalHandoffEnabled {
		return InitialGoalHandoffView{}, errInvalid("initial goal handoff is available only in native Studio")
	}
	revision, ok := initialGoalRevision(request.GoalRevision)
	if !ok || !filepath.IsAbs(request.Workspace) || len(request.Workspace) > studioInitialGoalMaxWorkspaceBytes ||
		!app.WorkflowDefinitionID(request.GoalTaskID).Valid() || len(request.Children) == 0 || len(request.Children) > studioInitialGoalMaxChildren {
		return InitialGoalHandoffView{}, errInvalid("explicit workspace, pinned local goal and one to eight ordered child plans required")
	}
	seen := map[string]bool{request.GoalTaskID: true}
	plans := make([]app.GoalSequenceItem, 0, len(request.Children))
	for _, item := range request.Children {
		r, validTask := initialGoalRevision(item.TaskRevision)
		d, validDefinition := initialGoalRevision(item.DefinitionRevision)
		if !validTask || !validDefinition || !app.WorkflowDefinitionID(item.TaskID).Valid() || seen[item.TaskID] {
			return InitialGoalHandoffView{}, errInvalid("explicit current child identifiers and exact distinct revisions required")
		}
		seen[item.TaskID] = true
		plans = append(plans, app.GoalSequenceItem{TaskID: app.TaskID(item.TaskID), TaskRevision: r, DefinitionRevision: d})
	}
	ctx, cancel := context.WithTimeout(ctx, studioInitialGoalBuildTimeout)
	defer cancel()
	scope, _, err := desktopWorkflowScope(request.Workspace, "")
	if err != nil {
		return InitialGoalHandoffView{}, err
	}
	appScope, goal := app.TaskScope(scope), app.TaskID(request.GoalTaskID)
	manifest, err := service.api.service.BuildMatchingGoalSequence(ctx, appScope, goal, revision, plans)
	if err != nil {
		return InitialGoalHandoffView{}, err
	}
	raw, err := json.Marshal(manifest)
	if err != nil {
		return InitialGoalHandoffView{}, err
	}
	handoff, err := service.api.service.ExportGoalHandoff(ctx, appScope, goal, revision, raw)
	if err != nil {
		return InitialGoalHandoffView{}, err
	}
	if p := handoff.Checkpoint; !p.ReviewOnly || p.AcceptedPrefix != 0 || p.Status != "review_required" || p.Total != len(plans) {
		return InitialGoalHandoffView{}, app.ErrTaskConflict
	}
	encoded, err := json.Marshal(handoff)
	if err != nil {
		return InitialGoalHandoffView{}, err
	}
	// App 的初始投影只扫描到首项；后续仍须是本次明确选中的冻结计划。
	observed, err := service.api.service.CheckGoalHandoffRemaining(ctx, appScope, encoded)
	if err != nil {
		return InitialGoalHandoffView{}, err
	}
	if observed.Progress.Preview != handoff.Checkpoint || len(observed.Remaining) != len(plans)-1 {
		return InitialGoalHandoffView{}, app.ErrTaskConflict
	}
	for _, item := range observed.Remaining {
		if item.Observation != "anchor_matches" {
			return InitialGoalHandoffView{}, app.ErrTaskConflict
		}
	}
	if err := ctx.Err(); err != nil {
		return InitialGoalHandoffView{}, err
	}
	return InitialGoalHandoffView{HandoffJSON: string(encoded)}, nil
}

// initialGoalRevision 要求不带符号、前导零或尾随字符的正 uint64。
func initialGoalRevision(raw string) (uint64, bool) {
	if len(raw) == 0 || len(raw) > 20 {
		return 0, false
	}
	revision, err := strconv.ParseUint(raw, 10, 64)
	return revision, err == nil && revision != 0 && strconv.FormatUint(revision, 10) == raw
}
