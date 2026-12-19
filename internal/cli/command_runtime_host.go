// [INPUT]: 操作者明确选定的本机工作区、状态目录和已准备的任务锚点。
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
	const label = "runtime-host run"
	const usage = "<task-id> --revision <n> --workflow-id <id> --definition-revision <n> --workspace <path> --state-dir <path>"
	if len(args) != 0 && (args[0] == "--help" || args[0] == "-h" || args[0] == "help") {
		fmt.Fprintf(command.Stdout, "Usage: cairn %s %s [--config <path>] [--json]\n", label, usage)
		fmt.Fprintln(command.Stdout, "       cairn runtime-host attend --workspace <path> --state-dir <path> [--config <path>]")
		return ExitOK
	}
	if len(args) != 0 && args[0] == "attend" {
		return command.runtimeHostAttend(ctx, args[1:])
	}
	if len(args) == 0 || args[0] != "run" {
		fmt.Fprintf(command.Stderr, "Usage: cairn %s %s [--config <path>] [--json]\n", label, usage)
		return ExitUsage
	}
	flags := command.appFlags(label, usage)
	revision := flags.Uint64("revision", 0, "exact prepared task revision")
	workflowID := flags.String("workflow-id", "", "exact prepared workflow ID")
	definitionRevision := flags.Uint64("definition-revision", 0, "exact prepared definition revision")
	if !flags.parse(args[1:], 1) {
		return ExitUsage
	}
	if flags.workspace == "" || flags.stateDir == "" || *revision == 0 || *workflowID == "" || *definitionRevision == 0 {
		flags.Usage()
		return ExitUsage
	}
	scope, err := command.taskScope(flags)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" configuration error:", err)
		return ExitUsage
	}
	view, err := command.Service.StartManualHostPreparedTask(ctx, scope, app.TaskID(flags.Arg(0)), app.PreparedTaskFirstStartOptions{
		Revision: *revision, WorkflowID: app.WorkflowID(*workflowID), DefinitionRevision: *definitionRevision,
	})
	return command.reportTaskExecution(label, flags.jsonOutput, view, err)
}
