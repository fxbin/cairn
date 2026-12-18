// [INPUT]: 显式工作区与状态目录、目标任务修订和操作者给定顺序的本地清单与可选上一次预览。
// [OUTPUT]: 待人工复核的下一任务、阻塞位置，或清单验收状态。
// [POS]: 仅读取清单和应用层投影，不执行计划。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package cli

import (
	"context"
	"fmt"

	"github.com/fxbin/cairn/internal/app"
)

// taskNextPreview 在显式本地作用域内读取给定清单；不保存或运行计划。
func (command Command) taskNextPreview(ctx context.Context, arguments []string) int {
	const label = "task next-preview"
	flags := command.appFlags(label, "<goal-task-id> <ordered.json> --task-revision <n> --workspace <path> --state-dir <path> [--resume-from <previous-preview.json>]")
	revision := flags.Uint64("task-revision", 0, "exact current goal task revision")
	var previousPath string
	flags.Func("resume-from", "recheck a saved --json preview against this exact ordered sequence", func(path string) error {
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
	scope, err := command.taskScope(flags)
	if err != nil {
		fmt.Fprintln(command.Stderr, "configuration error:", err)
		return ExitUsage
	}
	var result app.GoalNextTaskPreview
	if previousPath == "" {
		result, err = command.Service.PreviewGoalNextTask(ctx, scope, app.TaskID(flags.Arg(0)), *revision, raw)
	} else {
		previous, readErr := readTaskPlannerCandidate(previousPath)
		if readErr != nil {
			fmt.Fprintln(command.Stderr, label+" failed:", readErr)
			return ExitUsage
		}
		result, err = command.Service.ResumeGoalNextTask(ctx, scope, app.TaskID(flags.Arg(0)), *revision, raw, previous)
	}
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	if flags.jsonOutput {
		return command.writeJSONOutput(label, result)
	}
	fmt.Fprintf(command.Stdout, "Review only; goal %s rev %d: %s\n", result.GoalTaskID, result.GoalRevision, result.Status)
	fmt.Fprintf(command.Stdout, "Sequence: %s; accepted prefix: %d/%d\n", result.SequenceDigest, result.AcceptedPrefix, result.Total)
	if result.TaskID != "" {
		fmt.Fprintf(command.Stdout, "Task: %s; goal criterion: %s\n", result.TaskID, result.CriterionID)
	}
	return ExitOK
}
