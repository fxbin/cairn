// [INPUT]: 显式周期启动命令、冻结周期确认和工作区。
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
func (command Command) workflowRecurringForegroundRun(ctx context.Context, arguments []string) int {
	const label = "workflow recurring-run"
	flags := command.appFlags(label, "<series-id> --confirm-digest <sha256:...>")
	digest := flags.String("confirm-digest", "", "exact independently confirmed recurring plan")
	if !flags.parse(arguments, 1) {
		return ExitUsage
	}
	if *digest == "" {
		flags.Usage()
		return ExitUsage
	}
	result, err := command.Service.RunRecurringForeground(ctx, func() (app.TaskScope, error) { return command.taskScope(flags) }, flags.Arg(0), *digest, nil)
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
