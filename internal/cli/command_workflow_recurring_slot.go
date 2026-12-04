// [INPUT]: 已确认周期、精确时隙编号及显式准备摘要。
// [OUTPUT]: 冷读领取或准备独立 Task；无执行入口。
// [POS]: 拒绝时窗外及重复领取；任务状态以 App 核验为准。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package cli

import (
	"context"
	"fmt"

	"github.com/fxbin/cairn/internal/app"
)

// workflowRecurringSlot 区分只读检查与显式准备；失败时保留已有持久领取提示。
func (command Command) workflowRecurringSlot(ctx context.Context, action string, args []string) int {
	label := "workflow " + action
	prepare := action == "recurring-slot-prepare"
	usage := "<series-id> --index <n>"
	if prepare {
		usage += " --confirm-digest <sha256:...>"
	}
	flags := command.appFlags(label, usage)
	index := flags.Int("index", 0, "exact reviewed slot index (starting at 1)")
	var digest string
	if prepare {
		flags.StringVar(&digest, "confirm-digest", "", "exact recurring confirmation digest")
	}
	if !flags.parse(args, 1) {
		return ExitUsage
	}
	if *index <= 0 || prepare && digest == "" {
		flags.Usage()
		return ExitUsage
	}
	scope, err := command.taskScope(flags)
	if err != nil {
		fmt.Fprintln(command.Stderr, "configuration error:", err)
		return ExitUsage
	}
	var result app.RecurringSlotPreparation
	if prepare {
		result, err = command.Service.PrepareRecurringSlot(ctx, scope, flags.Arg(0), *index, digest)
	} else {
		result, err = command.Service.ReadRecurringSlotPreparation(ctx, scope, flags.Arg(0), *index)
	}
	if result.State != "" {
		if flags.jsonOutput {
			if code := command.writeJSONOutput(label, result); code != ExitOK {
				return code
			}
		} else {
			fmt.Fprintf(command.Stdout, "%s slot %d: %s; task %s\n", result.Claim.SeriesID, result.Claim.Slot.Index, result.State, result.Claim.TaskID)
			if result.WorkflowID != "" {
				fmt.Fprintf(command.Stdout, "Workflow: %s (%s)\n", result.WorkflowID, result.WorkflowPhase)
			}
		}
	}
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	return ExitOK
}
