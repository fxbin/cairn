// [INPUT]: 明确的目标身份及修订、已审有序清单和本地作用域。
// [OUTPUT]: 按目标原顺序展示标准覆盖和子任务验收事实，以及未覆盖标准。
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
	if flags.jsonOutput {
		return command.writeJSONOutput(label, report)
	}
	fmt.Fprintf(command.Stdout, "Review only; goal %s rev %d, %d/%d criteria unlisted; child counts do not certify goal acceptance\n",
		report.GoalTaskID, report.GoalRevision, report.UncoveredCriteria, len(report.Criteria))
	for _, row := range report.Criteria {
		fmt.Fprintf(command.Stdout, "%s %q: ", row.CriterionID, row.Statement)
		if row.Uncovered {
			fmt.Fprintln(command.Stdout, "not mapped to any listed task")
			continue
		}
		fmt.Fprintf(command.Stdout, "%d listed, %d verified accepted, %d pending in view (%d review, %d blocked, %d not evaluated)\n",
			row.Listed, row.Accepted, row.Pending, row.ReviewNeeded, row.Blocked, row.NotEvaluated)
	}
	return ExitOK
}
