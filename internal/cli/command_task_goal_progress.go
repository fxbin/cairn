// [INPUT]: 显式本地目标、已审计划清单和可选上次预览。
// [OUTPUT]: 有序逐项进度、阻塞原因、未核验项、可供续读的检查点和人工下一步提示。
// [POS]: 复用下一项预览的只读核验，不调度、不启动、不批准。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package cli

import (
	"context"
	"fmt"

	"github.com/fxbin/cairn/internal/app"
)

// taskGoalProgress 展示已核验前缀、当前待复核或阻塞项及尚未核验的后续项。
func (command Command) taskGoalProgress(ctx context.Context, arguments []string) int {
	const label = "task goal-progress"
	flags := command.appFlags(label, "<goal-task-id> <ordered.json> --task-revision <n> --workspace <path> --state-dir <path> [--resume-from <previous-preview.json>]")
	revision := flags.Uint64("task-revision", 0, "exact current goal task revision")
	var previousPath string
	flags.Func("resume-from", "recheck a saved next-preview JSON checkpoint (or the preview object from goal-progress)", func(path string) error {
		if path == "" || previousPath != "" {
			return fmt.Errorf("one nonempty previous preview path is required")
		}
		previousPath = path
		return nil
	})
	if !flags.parse(arguments, 2) {
		return ExitUsage
	}
	if *revision == 0 || flags.workspace == "" || flags.stateDir == "" {
		flags.Usage()
		return ExitUsage
	}
	raw, err := readTaskPlannerCandidate(flags.Arg(1))
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return ExitUsage
	}
	var previous []byte
	if previousPath != "" {
		previous, err = readTaskPlannerCandidate(previousPath)
		if err != nil {
			fmt.Fprintln(command.Stderr, label+" failed:", err)
			return ExitUsage
		}
		if len(previous) == 0 {
			fmt.Fprintln(command.Stderr, label+" failed: a nonempty previous preview is required")
			return ExitUsage
		}
	}
	scope, err := command.taskScope(flags)
	if err != nil {
		fmt.Fprintln(command.Stderr, "configuration error:", err)
		return ExitUsage
	}
	result, err := command.Service.ReadGoalProgress(ctx, scope, app.TaskID(flags.Arg(0)), *revision, raw, previous)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	return command.renderGoalProgress(label, result, flags.jsonOutput)
}

// renderGoalProgress 统一直接清单和交接文件的只读进度展示。
func (command Command) renderGoalProgress(label string, result app.GoalProgressView, jsonOutput bool) int {
	if jsonOutput {
		return command.writeJSONOutput(label, result)
	}
	preview := result.Preview
	fmt.Fprintf(command.Stdout, "Review only; goal %s rev %d: %s\n", preview.GoalTaskID, preview.GoalRevision, preview.Status)
	fmt.Fprintf(command.Stdout, "Sequence: %s; accepted prefix: %d/%d\n", preview.SequenceDigest, preview.AcceptedPrefix, preview.Total)
	for _, item := range result.Items {
		fmt.Fprintf(command.Stdout, "%d. [%s] %s (goal criterion: %s)\n", item.Position, item.Status, item.TaskID, item.CriterionID)
		if item.Blocker != nil {
			fmt.Fprintf(command.Stdout, "   Blocker: %s (task state: %s)\n", item.Blocker.Reason, item.Blocker.TaskState)
			if item.Blocker.WorkflowID != "" {
				fmt.Fprintf(command.Stdout, "   Workflow to inspect: %s\n", item.Blocker.WorkflowID)
			}
		}
	}
	fmt.Fprintln(command.Stdout, "Next:", goalProgressOperatorHint(result))
	return ExitOK
}

// goalProgressOperatorHint 只解释已读取的状态；不区分未证实的运行、待审批或恢复情形。
func goalProgressOperatorHint(result app.GoalProgressView) string {
	switch result.Preview.Status {
	case "listed_tasks_accepted":
		return "All listed tasks are accepted. Check goal criteria for any requirements missing from this list."
	case "review_required":
		return "Review the listed task and its plan before deciding whether to prepare it. This check did not authorize a start."
	case "blocked":
		for _, item := range result.Items {
			if item.Blocker == nil {
				continue
			}
			switch item.Blocker.Reason {
			case "workflow_not_attached":
				return "Check the existing workflow binding before retrying. Do not create a replacement."
			case "workflow_requires_follow_up":
				return "Inspect the existing workflow before starting anything. Workflow approval alone does not accept the task."
			case "existing_run_assignment":
				return "Inspect the task's existing run assignment before retrying."
			case "completion_not_verified_for_reviewed_plan":
				return "Reconcile the completion evidence against the reviewed plan. Do not advance to the next task."
			case "external_issue_task":
				return "Follow the linked issue's review path; this local goal check cannot advance it."
			case "task_not_active":
				return "Inspect the task state and resolve it explicitly before advancing."
			}
			break
		}
	}
	return "Inspect the current task and recorded evidence before taking action."
}
