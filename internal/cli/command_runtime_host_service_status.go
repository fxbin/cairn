// [INPUT]: 精确宿主标识、显式工作区和状态目录。
// [OUTPUT]: 一行 JSON 或本地控制回执，不替代进程与 Journal 的状态。
// [POS]: CLI 只解析参数和展示，不读配置、模型或任务。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package cli

import (
	"context"
	"fmt"
)

// runtimeHostServiceStatus 读一个私有控制身份，不把空标记当成存活证据。
func (command Command) runtimeHostServiceStatus(ctx context.Context, args []string) int {
	const label = "runtime-host service status"
	flags := command.appFlags(label, "<host-id> --workspace <path> --state-dir <path> [--json]")
	if !flags.parse(args, 1) {
		return ExitUsage
	}
	if flags.workspace == "" || flags.stateDir == "" || flags.configPath != "" {
		flags.Usage()
		return ExitUsage
	}
	view, err := command.Service.InspectRuntimeHostService(ctx, flags.workspace, flags.stateDir, flags.Arg(0))
	if err != nil {
		fmt.Fprintf(command.Stderr, "%s: %q\n", label, err)
		return exitFor(err)
	}
	if flags.jsonOutput {
		return command.writeJSONOutput(label, view)
	}
	fmt.Fprintf(command.Stdout, "host: %s\nstop requested: %t; close recorded: %t\n", view.HostID, view.StopRequestRecorded, view.CloseRecorded)
	if view.ScopeRecorded {
		fmt.Fprintf(command.Stdout, "conditional slot stop supported: %t\n", view.SlotStopSupported)
	}
	for _, slot := range view.Slots {
		outcome := slot.Outcome
		if outcome == "" {
			outcome = "not recorded"
		}
		fmt.Fprintf(command.Stdout, "slot %d: task %s workflow %s; attempt recorded: %t; outcome: %s\n",
			slot.Index, slot.Task, slot.Workflow, slot.AttemptRecorded, outcome)
	}
	if view.SupervisorExitCode != nil {
		fmt.Fprintf(command.Stdout, "supervisor exit recorded: %d\n", *view.SupervisorExitCode)
	}
	fmt.Fprintln(command.Stdout, "Local receipts only; process liveness and workflow state are not inferred.")
	return ExitOK
}
