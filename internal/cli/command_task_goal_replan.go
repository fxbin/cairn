// [INPUT]: 可重核的旧交接及明确给定的替换项、作用域和精确修订。
// [OUTPUT]: stdout 单个新的交接文件，不在任何状态库登记。
// [POS]: 只读 CLI，留存文件由操作者选择，不更新原交接。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package cli

import (
	"context"
	"fmt"

	"github.com/fxbin/cairn/internal/app"
)

// taskReplanGoalSequence 接收完整的新后缀，旧交接供应用层重验此前验收与固定位置。
func (command Command) taskReplanGoalSequence(ctx context.Context, arguments []string) int {
	const label = "task replan-goal-sequence"
	flags := command.appFlags(label, "<previous-handoff.json> --item <criterion-id>:<task-id>:<task-revision>:<definition-revision> [--item ...] --workspace <path> --state-dir <path>")
	var items []app.GoalSequenceItem
	flags.Func("item", "ordered replacement suffix (not the accepted prefix); repeat for all wanted rows", func(value string) error {
		item, err := parseGoalSequenceItem(value)
		if err != nil {
			return err
		}
		items = append(items, item)
		return nil
	})
	if !flags.parse(arguments, 1) {
		return ExitUsage
	}
	if len(items) == 0 || flags.workspace == "" || flags.stateDir == "" {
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
	replacement, err := command.Service.ReplanGoalSequence(ctx, scope, raw, items)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	return command.writeJSONOutput(label, replacement)
}
