// [INPUT]: 显式周期启动命令、冻结周期确认、可选的仅首槽限制和工作区。
// [OUTPUT]: 实际执行的独立任务状态与停止点。
// [POS]: 只占用当前前台进程生命周期，不安装服务或补跑。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package cli

import (
	"context"
	"fmt"

	"github.com/fxbin/cairn/internal/app"
)

// workflowRecurringForegroundRun 仅在明确启动的前台运行有限周期，保留人工验收。
func (command Command) workflowRecurringForegroundRun(ctx context.Context, action string, arguments []string) int {
	label := "workflow " + action
	usage := "<series-id> --confirm-digest <sha256:...>"
	continuing := action == "recurring-continue"
	if continuing {
		usage += " --slot <n>"
	} else {
		usage += " [--first-only]"
	}
	flags := command.appFlags(label, usage)
	digest := flags.String("confirm-digest", "", "exact independently confirmed recurring plan")
	var slot int
	var firstOnly bool
	if continuing {
		flags.IntVar(&slot, "slot", 0, "exact next future slot, after all predecessors were accepted")
	} else {
		flags.BoolVar(&firstOnly, "first-only", false, "run only slot 1 of a sequential series and return; later slots require explicit continuation")
	}
	if !flags.parse(arguments, 1) {
		return ExitUsage
	}
	if *digest == "" || (continuing && slot < 2) {
		flags.Usage()
		return ExitUsage
	}
	load := func() (app.TaskScope, error) { return command.taskScope(flags) }
	var result app.RecurringForegroundResult
	var err error
	if continuing {
		result, err = command.Service.ContinueRecurringForeground(ctx, load, flags.Arg(0), *digest, slot, nil)
	} else if firstOnly {
		result, err = command.Service.RunFirstRecurringForeground(ctx, load, flags.Arg(0), *digest, nil)
	} else {
		result, err = command.Service.RunRecurringForeground(ctx, load, flags.Arg(0), *digest, nil)
	}
	if flags.jsonOutput && (err == nil || len(result.Items) != 0 || result.Reason != "") {
		if code := command.writeJSONOutput(label, result); code != ExitOK {
			return code
		}
	} else if !flags.jsonOutput {
		for _, item := range result.Items {
			fmt.Fprintf(command.Stdout, "Slot %d: task %s; workflow %s (%s)\n", item.Claim.Slot.Index, item.Claim.TaskID, item.Outcome.View.WorkflowID, item.Outcome.View.Phase)
		}
		if result.Reason != "" {
			fmt.Fprintf(command.Stdout, "Stop: %s (slot %d)\n", result.Reason, result.StoppedIndex)
		}
	}
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	return ExitOK
}
