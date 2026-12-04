// [INPUT]: 已审阅的精确流程时段及明确标记的模拟节点结果。
// [OUTPUT]: 虚拟时段内的只读依赖传播，不启动或批准任何环节。
// [POS]: 复用已保存版本与时隙投影，不接运行时、日志或工具。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"fmt"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

// BuilderScheduleDryRun 固定一个虚拟时段与它的只读图演练。
type BuilderScheduleDryRun struct {
	Window BuilderScheduleSimulation `json:"window"`
	Graph  workflow.BuilderDryRun    `json:"graph"`
}

// DryRunBuilderSchedule 只在精确预览的模拟时窗内传播假结果，永不执行或补跑。
func (service Service) DryRunBuilderSchedule(ctx context.Context, scope WorkflowScope, opt BuilderScheduleOptions, expected string, at time.Time, fixture []byte) (BuilderScheduleDryRun, error) {
	view, err := service.SimulateBuilderSchedule(ctx, scope, opt, expected, at)
	if err != nil {
		return BuilderScheduleDryRun{}, err
	}
	if view.Next.State != "within_window" || view.Next.Slot == nil {
		return BuilderScheduleDryRun{}, fmt.Errorf("%w: dry run needs a virtual time inside a reviewed slot", workflow.ErrConflict)
	}
	draft, err := service.ReadWorkflowBuilderVersion(ctx, scope, opt.DraftID, opt.Revision)
	if err != nil {
		return BuilderScheduleDryRun{}, err
	}
	if draft.Review.Digest != opt.DraftDigest {
		return BuilderScheduleDryRun{}, workflow.ErrConflict
	}
	graph, err := workflow.DryRunBuilderDraft(draft.Review.Draft, fixture)
	if err != nil {
		return BuilderScheduleDryRun{}, err
	}
	return BuilderScheduleDryRun{Window: view, Graph: graph}, nil
}
