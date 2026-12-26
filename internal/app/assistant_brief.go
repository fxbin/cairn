// [INPUT]: 已选择的本地资料类别、可选的工作区任务与观察时间。
// [OUTPUT]: 工作接续简报、待审批状态、宿主启动摘要与来源核对状态。
// [POS]: 只读任务和已授权的助手记录。不读取项目配置或装配模型。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"errors"
	"os"
	"slices"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/personal"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/contract"
)

// AssistantBrief 供 CLI 和长期委托共用相同的观察口径。
type AssistantBrief = personal.Brief

// BriefScope 只允许读取操作者选择的来源。工作区仅用于定位已指定的任务。
type BriefScope struct {
	StateDir  string
	Workspace string
	GoalID    string
	Sources   []contract.AgentCapability
}

// organizer 只绑定固定工作接续角色，用户目录不能替换该身份。
func organizer() (contract.AgentDefinition, error) { return SelectAssistant("organizer", "") }

// agendaSources 将未声明或非日程权限拒绝在读取前。
func agendaSources(d contract.AgentDefinition, sources []contract.AgentCapability) error {
	if slices.Contains(sources, contract.CapabilityMemory) {
		return errors.New("工作接续不接受记忆权限")
	}
	return config.ValidateAssistantAccess(d, sources)
}

// readAgenda 读取一类资料。未初始化与已经检查但为空使用不同状态。
func readAgenda(scope PersonalScope) ([]PersonalRecord, string) {
	dir, f, err := scope.locate()
	if err != nil {
		return nil, personal.Unavailable
	}
	root, err := os.OpenRoot(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, personal.Missing
	}
	if err != nil {
		return nil, personal.Unavailable
	}
	defer root.Close()
	if f.read(root) != nil {
		return nil, personal.Unavailable
	}
	if f.Digest == "" {
		return nil, personal.Missing
	}
	return f.Records, personal.Checked
}

// Brief 只读汇总当前范围。把不可读取的来源显式标为未知。
func (service Service) Brief(ctx context.Context, s BriefScope) (AssistantBrief, error) {
	d, err := organizer()
	if err != nil {
		return AssistantBrief{}, err
	}
	return service.briefAt(ctx, s, d, time.Now())
}

// briefAt 冻结同一观察时间。任务和关联工作流只从已验证的持久视图提取。
func (service Service) briefAt(ctx context.Context, s BriefScope, d contract.AgentDefinition, now time.Time) (AssistantBrief, error) {
	if err := agendaSources(d, s.Sources); err != nil {
		return AssistantBrief{}, err
	}
	if (s.GoalID == "") != (s.Workspace == "") {
		return AssistantBrief{}, errors.New("--goal 和 --workspace 必须同时指定")
	}
	var coverage []personal.Coverage
	var rows []PersonalRecord
	for _, c := range []contract.AgentCapability{contract.CapabilityCalendar, contract.CapabilityTodo, contract.CapabilityReminder} {
		item := personal.Coverage{Category: c, Status: personal.Excluded}
		if slices.Contains(s.Sources, c) {
			data, status := readAgenda(PersonalScope{StateDir: s.StateDir, Agent: d, Category: c})
			item.Status = status
			rows = append(rows, data...)
		}
		coverage = append(coverage, item)
	}
	var goal *personal.GoalObservation
	if s.GoalID != "" {
		c := personal.Coverage{Category: "goal", Status: personal.Unavailable}
		v, err := service.GetTask(ctx, TaskScope{Workspace: s.Workspace, StateDir: s.StateDir, Config: config.Defaults()}, TaskID(s.GoalID))
		if err == nil {
			goal = &personal.GoalObservation{ID: string(v.ID), State: string(v.State), Revision: v.Revision, Remaining: len(v.Progress.Remaining)}
			if v.Workflow != nil {
				goal.Workflow = v.Workflow.WorkflowID
				goal.WorkflowStep = v.Workflow.ResumeIndex
				goal.Reconcile = len(v.Workflow.RequiresReconcile)
				goal.WorkflowState = v.Workflow.Phase
				if v.Workflow.Finished {
					goal.WorkflowState = v.Workflow.FinishState
				}
				goal.Approval = v.Workflow.PendingApproval != nil
				goal.Sequence = v.Workflow.Sequence
				if launch := v.Workflow.HostLaunch; launch != nil {
					goal.HostLaunch = launch.LaunchSHA256
				}
				if v.Workflow.PendingReconcile != nil && goal.Reconcile == 0 {
					goal.Reconcile = 1
				}
			}
			c.Status = personal.Checked
		}
		coverage = append(coverage, c)
	}
	if err := ctx.Err(); err != nil {
		return AssistantBrief{}, err
	}
	return personal.BuildBrief(now, coverage, rows, goal)
}
