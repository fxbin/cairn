// [INPUT]: 接收任务 ID、预期模板修订、可选单次请求上限及显式审阅摘要。
// [OUTPUT]: 输出离线计划或已保存的模板修订，不启动工作流。
// [POS]: 将计划行为委托给 App，JSON 输出为 NDJSON。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 本文件提供任务计划的预览和显式保存入口。
// Author: fxbin
package cli

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/fxbin/cairn/internal/app"
)

// taskPlan 展示标准化计划或提交审阅过的版本。两个动作都不启动执行。
func (command Command) taskPlan(ctx context.Context, subcommand string, arguments []string) int {
	save := subcommand == "save-plan"
	label := "task " + subcommand
	signature := "<task-id> [--expected-revision <n>] [--max-model-requests <n>]"
	if save {
		signature += " --task-revision <n> --plan-digest <sha256:...>"
	}
	flags := command.appFlags(label, signature)
	limit := modelRequestLimit(flags, "max-model-requests", "repeat the same positive decimal limit at plan and save-plan; shared by Worker and Reviewer, not HTTP retries, tokens or fees; disables delegation")
	expected := flags.Uint64("expected-revision", 0, "expected workflow definition revision (0 creates)")
	var revision uint64
	var digest string
	if save {
		flags.Uint64Var(&revision, "task-revision", 0, "observed task revision")
		flags.StringVar(&digest, "plan-digest", "", "reviewed plan digest from cairn task plan")
	}
	if !flags.parse(arguments, 1) {
		return ExitUsage
	}
	if save && (revision == 0 || digest == "") {
		flags.Usage()
		return ExitUsage
	}
	scope, err := command.taskScope(flags)
	if err != nil {
		fmt.Fprintln(command.Stderr, "configuration error:", err)
		return ExitUsage
	}
	id := app.TaskID(flags.Arg(0))
	if save {
		definition, err := command.Service.SaveTaskPlanWithLimit(ctx, scope, id, revision, *expected, digest, *limit)
		if err != nil {
			fmt.Fprintln(command.Stderr, label+" failed:", err)
			return exitFor(err)
		}
		if flags.jsonOutput {
			return command.writeJSONOutput(label, definition)
		}
		command.printReviewedTaskLimit(definition.MaxModelRequests)
		fmt.Fprintf(command.Stdout, "definition: %s\nrevision: %d\nNo workflow or run started.\n", definition.ID, definition.Revision)
		return ExitOK
	}
	plan, err := command.Service.PreviewTaskPlanWithLimit(ctx, scope, id, *expected, *limit)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	if flags.jsonOutput {
		return command.writeJSONOutput(label, plan)
	}
	encoder := json.NewEncoder(command.Stdout)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(plan); err != nil {
		fmt.Fprintln(command.Stderr, label+" output failed:", err)
		return ExitFailed
	}
	return ExitOK
}

// printReviewedTaskLimit 只展示已冻结的单次限额，未启用时保留原有输出。
func (command Command) printReviewedTaskLimit(limit uint64) {
	if limit != 0 {
		fmt.Fprintf(command.Stdout, "本任务模型请求上限：%d 次（Worker 与独立审查共用，禁用委派）。\n", limit)
	}
}

// taskPlanReady 核对用户提供的精确审阅锚点；只读，不启动工作流。
func (command Command) taskPlanReady(ctx context.Context, arguments []string) int {
	const label = "task plan-ready"
	flags := command.appFlags(label, "<task-id> --task-revision <n> --definition-revision <n> --plan-digest <sha256:...>")
	taskRevision := flags.Uint64("task-revision", 0, "observed task revision")
	definitionRevision := flags.Uint64("definition-revision", 0, "saved definition revision")
	digest := flags.String("plan-digest", "", "reviewed plan digest")
	if !flags.parse(arguments, 1) {
		return ExitUsage
	}
	if *taskRevision == 0 || *definitionRevision == 0 || *digest == "" {
		flags.Usage()
		return ExitUsage
	}
	scope, err := command.taskScope(flags)
	if err != nil {
		fmt.Fprintln(command.Stderr, "configuration error:", err)
		return ExitUsage
	}
	view, err := command.Service.CheckTaskPlanReadiness(ctx, scope, app.TaskID(flags.Arg(0)), app.TaskPlanReviewAnchor{
		TaskRevision: *taskRevision, DefinitionRevision: *definitionRevision, Digest: *digest,
	})
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	if flags.jsonOutput {
		return command.writeJSONOutput(label, view)
	}
	command.printReviewedTaskLimit(view.MaxModelRequests)
	fmt.Fprintf(command.Stdout, "审阅锚点与已保存模板一致：%s · rev %d\n仅核对，没有绑定工作流或启动运行。\n",
		view.Definition.ID, view.Definition.Revision)
	return ExitOK
}
