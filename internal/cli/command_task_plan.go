// [INPUT]: 接收任务 ID、预期模板修订及显式审阅摘要。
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
	signature := "<task-id> [--expected-revision <n>]"
	if save {
		signature += " --task-revision <n> --plan-digest <sha256:...>"
	}
	flags := command.appFlags(label, signature)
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
		definition, err := command.Service.SaveTaskPlan(ctx, scope, id, revision, *expected, digest)
		if err != nil {
			fmt.Fprintln(command.Stderr, label+" failed:", err)
			return exitFor(err)
		}
		if flags.jsonOutput {
			return command.writeJSONOutput(label, definition)
		}
		fmt.Fprintf(command.Stdout, "definition: %s\nrevision: %d\nNo workflow or run started.\n", definition.ID, definition.Revision)
		return ExitOK
	}
	plan, err := command.Service.PreviewTaskPlan(ctx, scope, id, *expected)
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
