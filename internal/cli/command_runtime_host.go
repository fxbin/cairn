// [INPUT]: 操作者明确选定的本机工作区、状态目录和已准备的任务锚点。
// [OUTPUT]: 单一任务的既有执行结果、人工门或错误。
// [POS]: 独立 CLI 进程，沿用进程信号上下文；不接收任意命令，不安装服务，不自动续跑。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package cli

import (
	"context"
	"fmt"

	"github.com/fxbin/cairn/internal/app"
)

// runtimeHostCommand 只接受显式首启的一个已准备任务，App 再核对修订、工作流与预算。
func (command Command) runtimeHostCommand(ctx context.Context, args []string) int {
	const label = "runtime-host run"
	const usage = "<task-id> --revision <n> --workflow-id <id> --definition-revision <n> --workspace <path> --state-dir <path>"
	if len(args) != 0 && (args[0] == "--help" || args[0] == "-h" || args[0] == "help") {
		fmt.Fprintf(command.Stdout, "Usage: cairn %s %s [--config <path>] [--json]\n", label, usage)
		return ExitOK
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
