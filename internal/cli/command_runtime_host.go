// [INPUT]: 操作者明确选定的本机工作区、状态目录和已准备的任务或目标锚点。
// [OUTPUT]: 单任务或由本机终端连续显式授权的任务结果。
// [POS]: 独立 CLI 进程，沿用进程信号上下文；不接收任意命令，不安装服务，不自动续跑。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package cli

import (
	"context"
	"fmt"

	"github.com/fxbin/cairn/internal/app"
)

// runtimeHostCommand 区分单任务前台执行与本机有人值守的连续首启，App 负责逐条授权核验。
func (command Command) runtimeHostCommand(ctx context.Context, args []string) int {
	if len(args) != 0 && (args[0] == "--help" || args[0] == "-h" || args[0] == "help") {
		fmt.Fprintf(command.Stdout, "Usage: cairn %s %s [--config <path>] [--json]\n", "runtime-host run", runtimeHostRunUsage)
		fmt.Fprintf(command.Stdout, "       cairn runtime-host service start %s --config <path> (macOS)\n", runtimeHostRunUsage)
		fmt.Fprintf(command.Stdout, "       cairn runtime-host service run %s [--record-launch] [--config <path>]\n", runtimeHostRunUsage)
		fmt.Fprintf(command.Stdout, "       cairn runtime-host service run-goal %s [--config <path>]\n", runtimeHostGoalUsage)
		fmt.Fprintln(command.Stdout, "       cairn runtime-host service supervise --workspace <path> --state-dir <path> --task <id:rev:workflow:def-rev> ... [--config <path>] [--timeout <duration>] [--check-only]")
		fmt.Fprintln(command.Stdout, "       cairn runtime-host service status <host-id> --workspace <path> --state-dir <path> [--expect-slot <n> | --readback-slot <n> [--config <original-path>]] [--json]")
		fmt.Fprintln(command.Stdout, "       cairn runtime-host service wait <host-id> --workspace <path> --state-dir <path> --timeout <duration> [--json]")
		fmt.Fprintln(command.Stdout, "       cairn runtime-host service stop <host-id> --workspace <path> --state-dir <path> [--expect-slot <n>]")
		fmt.Fprintf(command.Stdout, "       cairn runtime-host recovery status %s [--json]\n", runtimeHostRecoveryStatusUsage)
		fmt.Fprintf(command.Stdout, "       cairn runtime-host recovery inspect %s [--json]\n", runtimeHostRecoveryInspectUsage)
		fmt.Fprintln(command.Stdout, "       cairn runtime-host attend --workspace <path> --state-dir <path> [--config <path>]")
		return ExitOK
	}
	if len(args) != 0 && args[0] == "service" {
		return command.runtimeHostService(ctx, args[1:])
	}
	if len(args) != 0 && args[0] == "recovery" {
		return command.runtimeHostRecovery(ctx, args[1:])
	}
	if len(args) != 0 && args[0] == "attend" {
		return command.runtimeHostAttend(ctx, args[1:])
	}
	if len(args) == 0 || args[0] != "run" {
		fmt.Fprintf(command.Stderr, "Usage: cairn %s %s [--config <path>] [--json]\n", "runtime-host run", runtimeHostRunUsage)
		return ExitUsage
	}
	return command.runtimeHostRun(ctx, args[1:], false)
}

// runtimeHostRunUsage 保证普通入口和服务接线使用同一首启锚点。
const runtimeHostRunUsage = "<task-id> --revision <n> --workflow-id <id> --definition-revision <n> --workspace <path> --state-dir <path>"

// runtimeHostRun 使用同一个首启执行器，服务模式只增加独立的停止请求入口。
func (command Command) runtimeHostRun(ctx context.Context, args []string, controlled bool) int {
	label := "runtime-host run"
	if controlled {
		label = "runtime-host service run"
	}
	flags := command.appFlags(label, runtimeHostRunUsage)
	revision := flags.Uint64("revision", 0, "exact prepared task revision")
	workflowID := flags.String("workflow-id", "", "exact prepared workflow ID")
	definitionRevision := flags.Uint64("definition-revision", 0, "exact prepared definition revision")
	var recordLaunch bool
	if controlled {
		flags.BoolVar(&recordLaunch, "record-launch", false, "record this foreground launch digest and prepared revision on new workflow creation only")
	}
	if !flags.parse(args, 1) {
		return ExitUsage
	}
	if flags.workspace == "" || flags.stateDir == "" || *revision == 0 || *workflowID == "" || *definitionRevision == 0 || controlled && flags.jsonOutput {
		flags.Usage()
		return ExitUsage
	}
	scope, err := command.taskScope(flags)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" configuration error:", err)
		return ExitUsage
	}
	id := app.TaskID(flags.Arg(0))
	options := app.PreparedTaskFirstStartOptions{
		Revision: *revision, WorkflowID: app.WorkflowID(*workflowID), DefinitionRevision: *definitionRevision,
	}
	if controlled {
		return command.runtimeHostControlledRun(ctx, label, scope, id, options, recordLaunch)
	}
	view, err := command.Service.StartManualHostPreparedTask(ctx, scope, id, options)
	return command.reportTaskExecution(label, flags.jsonOutput, view, err)
}
