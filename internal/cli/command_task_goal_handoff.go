// [INPUT]: 显式本地作用域、目标清单或上次导出的交接文件。
// [OUTPUT]: 可重定向的交接 JSON，或当前已重核的只读续查结果。
// [POS]: 不写文件、不创建绑定或运行，拒绝缺少显式作用域的调用。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package cli

import (
	"context"
	"fmt"

	"github.com/fxbin/cairn/internal/app"
)

// taskGoalHandoff 适配交接导出和重核入口；留存文件由操作者自行选择。
func (command Command) taskGoalHandoff(ctx context.Context, subcommand string, arguments []string) int {
	label := "task " + subcommand
	const scopeFlags = " --workspace <path> --state-dir <path>"
	export := subcommand == "export-goal-handoff"
	signature := "<handoff.json>" + scopeFlags
	positions := 1
	if export {
		signature = "<goal-task-id> <ordered.json> --task-revision <n>" + scopeFlags
		positions = 2
	}
	flags := command.appFlags(label, signature)
	var revision uint64
	if export {
		flags.Uint64Var(&revision, "task-revision", 0, "exact current goal task revision")
	}
	if !flags.parse(arguments, positions) {
		return ExitUsage
	}
	if flags.workspace == "" || flags.stateDir == "" || (export && revision == 0) {
		flags.Usage()
		return ExitUsage
	}
	limit := int64(app.GoalHandoffMaxBytes)
	if export {
		limit = app.TaskPlannerCandidateMaxBytes
	}
	raw, err := readBoundedCandidate(flags.Arg(positions-1), limit)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return ExitUsage
	}
	scope, err := command.taskScope(flags)
	if err != nil {
		fmt.Fprintln(command.Stderr, "configuration error:", err)
		return ExitUsage
	}
	if export {
		handoff, err := command.Service.ExportGoalHandoff(ctx, scope, app.TaskID(flags.Arg(0)), revision, raw)
		if err != nil {
			fmt.Fprintln(command.Stderr, label+" failed:", err)
			return exitFor(err)
		}
		return command.writeJSONOutput(label, handoff)
	}
	preview, err := command.Service.ResumeGoalHandoff(ctx, scope, raw)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	if flags.jsonOutput {
		return command.writeJSONOutput(label, preview)
	}
	fmt.Fprintf(command.Stdout, "Review only; goal %s rev %d: %s\n", preview.GoalTaskID, preview.GoalRevision, preview.Status)
	fmt.Fprintf(command.Stdout, "Sequence: %s; accepted prefix: %d/%d\n", preview.SequenceDigest, preview.AcceptedPrefix, preview.Total)
	if preview.TaskID != "" {
		fmt.Fprintf(command.Stdout, "Task: %s; goal criterion: %s\n", preview.TaskID, preview.CriterionID)
	}
	return ExitOK
}
