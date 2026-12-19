// [INPUT]: 可重核的旧交接及明确给定的后缀项或按合同匹配的候选项、替换或验收后追加模式、作用域和精确修订。
// [OUTPUT]: stdout 单个新的交接文件，不在任何状态库登记。
// [POS]: 只读 CLI，留存文件由操作者选择，不更新原交接。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/fxbin/cairn/internal/app"
)

// taskReplanGoalSequence 默认替换未完成后缀；显式追加模式只用于全批验收后补充原目标缺项。
func (command Command) taskReplanGoalSequence(ctx context.Context, arguments []string) int {
	const label = "task replan-goal-sequence"
	flags := command.appFlags(label, "<previous-handoff.json> [--extend-accepted] (--item <criterion:task:task-revision:definition-revision> ... | --match-plan <task:task-revision:definition-revision> ...) --workspace <path> --state-dir <path>")
	extend := flags.Bool("extend-accepted", false, "append plans for uncovered criteria only after every listed task has been accepted")
	var items []app.GoalSequenceItem
	flags.Func("item", "ordered new suffix (not the accepted prefix); repeat for all wanted rows", func(value string) error {
		item, err := parseGoalSequenceItem(value)
		if err != nil {
			return err
		}
		items = append(items, item)
		return nil
	})
	var plans []app.GoalSequenceItem
	flags.Func("match-plan", "for --extend-accepted: derive one exact parent criterion per pinned child from the frozen contracts (repeatable, exclusive with --item)", func(value string) error {
		plan, err := parseGoalPlanRef(strings.Split(value, ":"))
		if err != nil {
			return err
		}
		plans = append(plans, plan)
		return nil
	})
	if !flags.parse(arguments, 1) {
		return ExitUsage
	}
	if (len(items) == 0) == (len(plans) == 0) || (len(plans) > 0 && !*extend) || flags.workspace == "" || flags.stateDir == "" {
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
	revise := command.Service.ReplanGoalSequence
	if len(plans) > 0 {
		revise = command.Service.ExtendMatchingGoalPlans
		items = plans
	} else if *extend {
		revise = command.Service.ExtendAcceptedGoalSequence
	}
	replacement, err := revise(ctx, scope, raw, items)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	return command.writeJSONOutput(label, replacement)
}
