// [INPUT]: 明确的目标身份、修订及本地清单；共享文本渲染也供交接入口使用。
// [OUTPUT]: 按目标原顺序展示标准覆盖和子任务验收事实，以及必需和可选的未覆盖标准；可显式要求全部必需项已列入。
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
	flags := command.appFlags(label, "<goal-task-id> <ordered.json> --task-revision <n> [--require-covered] --workspace <path> --state-dir <path> [--config <path>] [--json]")
	requireCovered := flags.Bool("require-covered", false, goalRequireCoveredHelp)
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
	return command.renderGoalCriteria(label, report, flags.jsonOutput, *requireCovered)
}

const goalRequireCoveredHelp = "exit nonzero if any required goal criterion is unlisted; listing is not verification, admission or acceptance"

// renderGoalCriteria 输出同一份只读诊断，显式门槛只判定已列入而非已经核验或通过。
func (command Command) renderGoalCriteria(label string, report app.GoalCriteriaView, jsonOutput, requireCovered bool) int {
	if jsonOutput {
		if status := command.writeJSONOutput(label, report); status != ExitOK {
			return status
		}
	} else {
		command.printGoalCriteria(report)
	}
	if requireCovered && report.UncoveredRequiredCriteria != 0 {
		fmt.Fprintf(command.Stderr, "%s: unlisted required goal criteria: %d; coverage check failed\n", label, report.UncoveredRequiredCriteria)
		return ExitFailed
	}
	return ExitOK
}

// printGoalCriteria 区分必需与可选缺项；子任务覆盖不代表整个目标通过。
func (command Command) printGoalCriteria(report app.GoalCriteriaView) {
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
}
