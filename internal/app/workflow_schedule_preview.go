// [INPUT]: 显式提供的假设时间、间隔、错过策略及运行条件。
// [OUTPUT]: 不落盘、不授予权限的工作流调度判断。
// [POS]: App 的纯计算入口，供 CLI 展示，未接入执行路径。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 工作流调度预览只回答假设，不读取真实运行或配置。
// Author: fxbin
package app

import (
	"fmt"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

// WorkflowScheduleScenario 是用户显式给出的演练条件，不引用受信任的 Run。
type WorkflowScheduleScenario struct {
	At, DueAt     time.Time
	Interval      time.Duration
	MissPolicy    string
	Paused        bool
	AssumeRuntime bool
	AssumeOwner   bool
}

// WorkflowSchedulePreview 表示假设性规则判断，不证明真实授权或执行结果。
type WorkflowSchedulePreview struct {
	Mode       string    `json:"mode"`
	ObservedAt time.Time `json:"observed_at"`
	DueAt      time.Time `json:"due_at"`
	Decision   string    `json:"decision"`
	Reason     string    `json:"reason,omitempty"`
	CatchUp    bool      `json:"catch_up"`
}

// PreviewWorkflowSchedule 用单个临时调度器演练规则，不装配应用运行时。
func PreviewWorkflowSchedule(scenario WorkflowScheduleScenario) (WorkflowSchedulePreview, error) {
	if scenario.At.IsZero() || scenario.DueAt.IsZero() {
		return WorkflowSchedulePreview{}, fmt.Errorf("--at and --due are required")
	}
	miss := workflow.MissPolicy(scenario.MissPolicy)
	switch miss {
	case workflow.MissSkip, workflow.MissRunOnce, workflow.MissFail:
	default:
		return WorkflowSchedulePreview{}, fmt.Errorf("--miss must be skip, run_once, or fail")
	}
	const scenarioID = "preview"
	scheduler := workflow.NewScheduler(scenario.AssumeRuntime)
	spec := workflow.ScheduleSpec{ID: scenarioID, NextAt: scenario.DueAt, Interval: scenario.Interval, Miss: miss}
	if scenario.AssumeOwner {
		spec.OwnerRun = scenarioID
	}
	if err := scheduler.Upsert(spec); err != nil {
		return WorkflowSchedulePreview{}, err
	}
	if scenario.Paused {
		if err := scheduler.Pause(scenarioID); err != nil {
			return WorkflowSchedulePreview{}, err
		}
	}
	preview, err := scheduler.Preview(scenarioID, scenario.At)
	if err != nil {
		return WorkflowSchedulePreview{}, err
	}
	return WorkflowSchedulePreview{
		Mode: "simulation", ObservedAt: preview.ObservedAt, DueAt: preview.DueAt,
		Decision: preview.Decision, Reason: preview.Reason, CatchUp: preview.CatchUp,
	}, nil
}
