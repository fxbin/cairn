// [INPUT]: 操作者给出的目标交接文件、当前任务、工作流身份与准备修订。
// [OUTPUT]: 首次启动的单项工作流视图，含既有执行退出语义。
// [POS]: 仅通过 App 的目标约束入口，不能回退到通用首次启动。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package cli

import (
	"context"
	"fmt"

	"github.com/fxbin/cairn/internal/app"
)

// taskStartGoalNext 显式启动已准备的当前目标任务，不代为批准或推进下一项。
func (command Command) taskStartGoalNext(ctx context.Context, args []string) int {
	const label = "task start-goal-next"
	flags := command.appFlags(label, "<task-id> --goal-handoff <file> --sequence-digest <digest> --revision <n> --workflow-id <id> --definition-revision <n> --workspace <path> --state-dir <path>")
	var goal taskGoalScopeFlags
	goal.register(flags)
	revision := flags.Uint64("revision", 0, "current prepared task revision")
	workflowID := flags.String("workflow-id", "", "exact prepared workflow ID")
	definitionRevision := flags.Uint64("definition-revision", 0, "exact prepared definition revision")
	if !flags.parse(args, 1) {
		return ExitUsage
	}
	selected, valid := goal.selected(flags)
	if !selected || !valid || *revision == 0 || *workflowID == "" || *definitionRevision == 0 {
		flags.Usage()
		return ExitUsage
	}
	raw, err := readBoundedCandidate(goal.path, app.GoalHandoffMaxBytes)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return ExitUsage
	}
	scope, err := command.taskScope(flags)
	if err != nil {
		fmt.Fprintln(command.Stderr, "configuration error:", err)
		return ExitUsage
	}
	view, err := command.Service.StartGoalNextTaskWorkflow(ctx, scope, app.TaskID(flags.Arg(0)), app.PreparedTaskFirstStartOptions{
		Revision: *revision, WorkflowID: app.WorkflowID(*workflowID), DefinitionRevision: *definitionRevision,
	}, raw, goal.digest)
	return command.reportTaskExecution(label, flags.jsonOutput, view, err)
}
