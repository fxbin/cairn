// [INPUT]: 明确的周期 ID、本地工作区、状态目录及一个或多个准确时隙编号。
// [OUTPUT]: 一行可留存和复核的历史验收 JSON；任何时隙无足够证据则不输出。
// [POS]: 仅适配本地证据查询，不启动、重试、批准或保存文件。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package cli

import (
	"context"
	"fmt"
	"strconv"
)

// workflowRecurringCycleExport 只允许操作者逐一选择时隙；输出既不泄露批准材料，也不授予权限。
func (command Command) workflowRecurringCycleExport(ctx context.Context, args []string) int {
	const label = "workflow recurring-cycle-export"
	flags := command.appFlags(label, "<series-id> --slot <n> [--slot <n> ...] --workspace <path> --state-dir <path> [--config <path>] [--expect-digest <sha256:...>]")
	var slots []int
	flags.Func("slot", "exact slot index; repeat to export multiple accepted slots", func(raw string) error {
		index, err := strconv.Atoi(raw)
		if err != nil || index < 1 || strconv.Itoa(index) != raw {
			return fmt.Errorf("use a positive decimal slot index")
		}
		slots = append(slots, index)
		return nil
	})
	var expected string
	flags.Func("expect-digest", "optional previously retained export digest", func(raw string) error {
		if raw == "" || expected != "" {
			return fmt.Errorf("provide one nonempty export digest")
		}
		expected = raw
		return nil
	})
	if !flags.parse(args, 1) {
		return ExitUsage
	}
	if flags.workspace == "" || flags.stateDir == "" || len(slots) == 0 {
		flags.Usage()
		return ExitUsage
	}
	scope, err := command.taskScope(flags)
	if err != nil {
		fmt.Fprintln(command.Stderr, "configuration error:", err)
		return ExitUsage
	}
	report, err := command.Service.ExportRecurringCycles(ctx, scope, flags.Arg(0), slots, expected)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	return command.writeJSONOutput(label, report)
}
