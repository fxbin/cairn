// [INPUT]: 用户选择的本地交接、显式工作区与状态目录、新草案预算和上限。
// [OUTPUT]: 只读续批简报；列出未配置的检查，不生成执行或批准命令。
// [POS]: 只读数据模板，不调用模型或保存任务。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package cli

import (
	"context"
	"fmt"

	"github.com/fxbin/cairn/internal/app"
)

func (command Command) taskDraftGoalNextBatch(ctx context.Context, args []string) int {
	const label = "task draft-goal-next-batch"
	flags := command.appFlags(label, "<accepted-handoff.json> --max-model-requests <n> [--limit <1..8>] --workspace <path> --state-dir <path>")
	limit := flags.Int("limit", 1, "maximum suggested child tasks; default 1")
	requests := modelRequestLimit(flags, "max-model-requests", "fresh proposed limit for each child; does not authorize any request")
	if !flags.parse(args, 1) {
		return ExitUsage
	}
	if flags.workspace == "" || flags.stateDir == "" || *limit < 1 || *limit > 8 || *requests == 0 {
		flags.Usage()
		return ExitUsage
	}
	raw, err := readBoundedCandidate(flags.Arg(0), app.GoalHandoffMaxBytes)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return ExitUsage
	}
	scope, err := command.taskScope(flags)
	if err != nil {
		fmt.Fprintln(command.Stderr, "configuration error:", err)
		return ExitUsage
	}
	view, err := command.Service.DraftGoalNextBatch(ctx, scope, raw, *limit, *requests)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	if flags.jsonOutput {
		return command.writeJSONOutput(label, view)
	}
	fmt.Fprintf(command.Stdout, "续批草案（仅供复核）· 目标 %s 修订 %d；已验收 %d 项；未覆盖的必需标准 %d 条。\n",
		view.GoalTaskID, view.GoalRevision, view.AcceptedPrefix, view.RemainingRequired)
	for _, item := range view.Items {
		fmt.Fprintf(command.Stdout, "标准 %s：%q\n任务：%s\n交付：%s\n停止条件：%s\n建议独立请求上限：%d\n",
			item.Criterion.ID, item.Criterion.Statement, item.Goal, item.Deliverable, item.StopCondition, item.ProposedMaxModelRequests)
		if len(item.MissingChecks) != 0 {
			fmt.Fprintf(command.Stdout, "未配置检查：%q；先核对配置，再制作任务计划。\n", item.MissingChecks)
		}
	}
	fmt.Fprintln(command.Stdout, "未创建任务、授予预算或启动执行。")
	return ExitOK
}
