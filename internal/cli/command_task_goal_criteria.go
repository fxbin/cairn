// [INPUT]: 明确的目标身份、修订及本地清单；共享文本渲染也供交接入口使用。
// [OUTPUT]: 按目标原顺序展示标准覆盖和子任务验收事实，以及必需和可选的未覆盖标准。
// [POS]: 使用既有只读进度投影，不批准或调度任务。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package cli

import (
	"context"
	"fmt"

	"github.com/fxbin/cairn/internal/app"
)

// taskGoalCriteria 列出操作者清单对目标标准的覆盖；通过子任务不等于验收目标。
func (command Command) taskGoalCriteria(ctx context.Context, arguments []string) int {
	const label = "task goal-criteria"
	flags := command.appFlags(label, "<goal-task-id> <ordered.json> --task-revision <n> --workspace <path> --state-dir <path> [--config <path>] [--json]")
	revision := flags.Uint64("task-revision", 0, "exact current goal task revision")
	if !flags.parse(arguments, 2) {
		return ExitUsage
	}
	if *revision == 0 || flags.workspace == "" || flags.stateDir == "" {
		flags.Usage()
		return ExitUsage
	}
	raw, err := readTaskPlannerCandidate(flags.Arg(1))
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return ExitUsage
	}
	scope, err := command.taskScope(flags)
	if err != nil {
		fmt.Fprintln(command.Stderr, "configuration error:", err)
		return ExitUsage
	}
	report, err := command.Service.ReadGoalCriteria(ctx, scope, app.TaskID(flags.Arg(0)), *revision, raw)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	return command.renderGoalCriteria(label, report, flags.jsonOutput)
}

// renderGoalCriteria 统一直接清单和交接入口的展示，不将标准覆盖当成目标验收。
func (command Command) renderGoalCriteria(label string, report app.GoalCriteriaView, jsonOutput bool) int {
	if jsonOutput {
		return command.writeJSONOutput(label, report)
	}
	fmt.Fprintf(command.Stdout, "Review only; goal %s rev %d, %d/%d criteria unlisted (%d required); child counts do not certify goal acceptance\n",
		report.GoalTaskID, report.GoalRevision, report.UncoveredCriteria, len(report.Criteria), report.UncoveredRequiredCriteria)
	for _, row := range report.Criteria {
		kind := "optional"
		if row.Required {
			kind = "required"
		}
		fmt.Fprintf(command.Stdout, "%s %q [%s]: ", row.CriterionID, row.Statement, kind)
		if row.Uncovered {
			fmt.Fprintln(command.Stdout, "not mapped to any listed task")
			continue
		}
		fmt.Fprintf(command.Stdout, "%d listed, %d verified accepted, %d pending in view (%d review, %d blocked, %d not evaluated)\n",
			row.Listed, row.Accepted, row.Pending, row.ReviewNeeded, row.Blocked, row.NotEvaluated)
	}
	return ExitOK
}
