// [INPUT]: 显式本地目标、已审计划清单和可选上次预览。
// [OUTPUT]: 有序逐项进度、限额配置冲突提示、阻塞原因、当前人工复查入口（含已核对的未挂接绑定）、未核验项、可供续读的检查点和人工下一步提示。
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
			if review := item.Blocker.NextReview; review != nil {
				if review.StepID != "" {
					fmt.Fprintf(command.Stdout, "   Step to inspect: %s\n", review.StepID)
				}
				if review.RunID != "" {
					fmt.Fprintf(command.Stdout, "   Run to inspect: %s\n", review.RunID)
				}
			}
		}
	}
	fmt.Fprintln(command.Stdout, "Next:", goalProgressOperatorHint(result))
	return ExitOK
}

// goalProgressOperatorHint 只解释已读取的状态，不建议启动、重试或自动批准。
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
			if next := item.Blocker.NextReview; next != nil {
				if hint := goalWorkflowReviewHint(next.Kind); hint != "" {
					return hint
				}
			}
			switch item.Blocker.Reason {
			case "request_budget_requires_no_async_delegation":
				return "This task has a frozen request limit. Review a configuration without asynchronous delegation before preparing it."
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

// goalWorkflowReviewHint 展示绑定记录指向的人工操作；没有匹配事实时由调用者回退通用提示。
func goalWorkflowReviewHint(kind string) string {
	switch kind {
	case "inspect_task_acceptance":
		return "The workflow finished. Review its recorded verification for separate task acceptance; do not advance yet."
	case "inspect_workflow_result":
		return "Inspect the recorded workflow result. It does not establish task acceptance."
	case "inspect_pending_reconcile":
		return "Inspect the existing operation for reconciliation. Do not start or retry the task."
	case "inspect_workflow_pause":
		return "Inspect the existing workflow's recorded pause before deciding how to proceed."
	case "inspect_pending_tool_approval":
		return "Review the existing run's pending tool approval. It is not workflow or task acceptance."
	case "inspect_workflow_acceptance":
		return "Review the evidence at the workflow's human acceptance step. Task acceptance is separate."
	case "inspect_failed_step":
		return "Inspect the failed step and its recorded evidence before considering any recovery."
	case "locate_prepared_start":
		return "The recorded workflow has not dispatched its first step. Use the original handoff with --locate-prepared to inspect it; do not create a replacement."
	default:
		return ""
	}
}
