// [INPUT]: 精确目标交接、准备绑定、工作区和状态目录。
// [OUTPUT]: 本机单任务宿主选择，以及既有目标首启的任务结果。
// [POS]: 显式手动首启，沿用原控制、准入和审批；拒绝已有挂接，不接管或自动续跑。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package cli

import (
	"context"
	"fmt"
	"os"

	"github.com/fxbin/cairn/internal/app"
)

const runtimeHostGoalUsage = runtimeHostRunUsage + " --goal-handoff <file> --sequence-digest <digest>"

// runtimeHostGoalRun 先定位原当前目标及有限准备绑定；控制回执不作为任务授权。
func (command Command) runtimeHostGoalRun(ctx context.Context, args []string) int {
	const label = "runtime-host service run-goal"
	flags := command.appFlags(label, runtimeHostGoalUsage)
	var goal taskGoalScopeFlags
	goal.register(flags)
	revision := flags.Uint64("revision", 0, "exact prepared task revision")
	workflowID := flags.String("workflow-id", "", "exact prepared workflow ID")
	definitionRevision := flags.Uint64("definition-revision", 0, "exact prepared definition revision")
	if !flags.parse(args, 1) {
		return ExitUsage
	}
	selected, valid := goal.selected(flags)
	if !selected || !valid || *revision == 0 || *workflowID == "" || *definitionRevision == 0 || flags.jsonOutput {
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
		fmt.Fprintln(command.Stderr, label+" configuration error:", err)
		return ExitUsage
	}
	id := app.TaskID(flags.Arg(0))
	loc, err := command.Service.LocatePreparedGoalNext(ctx, scope, raw)
	if err != nil {
		return command.reportTaskExecution(label, false, app.TaskView{}, err)
	}
	if loc.AttachedBeforeDispatch || loc.TaskID != id || loc.TaskRevision != *revision ||
		loc.WorkflowID != *workflowID || loc.Plan.DefinitionRevision != *definitionRevision ||
		loc.SequenceDigest != goal.digest {
		return command.reportTaskExecution(label, false, app.TaskView{}, app.ErrTaskConflict)
	}
	anchor := app.RuntimeHostSupervisedAnchor{Task: id, Revision: *revision, Workflow: *workflowID, DefinitionRevision: *definitionRevision}
	if _, err := command.Service.PreviewManualHostPreparedTask(ctx, scope, anchor); err != nil {
		return command.reportTaskExecution(label, false, app.TaskView{}, err)
	}
	options := app.PreparedTaskFirstStartOptions{Revision: *revision, WorkflowID: app.WorkflowID(*workflowID), DefinitionRevision: *definitionRevision}
	selection := app.RuntimeHostSelectedTask{Task: id, Revision: *revision, Workflow: *workflowID, DefinitionRevision: *definitionRevision}
	var launchID string
	return command.withRuntimeHostControl(ctx, label, scope, hostControlSingleTask, func(root *os.Root, hostID string) error {
		launchID = hostID
		return app.WriteRuntimeHostSelection(root, hostID, selection)
	}, func(runCtx context.Context, scope app.TaskScope, _ *os.Root) int {
		view, err := command.Service.StartManualHostPreparedGoalTaskWithLaunchRecord(runCtx, scope, id, options, raw, goal.digest, launchID)
		return command.reportTaskExecution(label, false, view, err)
	})
}
