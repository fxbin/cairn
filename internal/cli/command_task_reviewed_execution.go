// [INPUT]: 用户提供的任务修订、定义修订、审阅摘要和经核对的配置。
// [OUTPUT]: 只读准入结果、已持久准备的绑定或显式推进结果；只回显原审阅上限。
// [POS]: 保存或预检不会启动执行；只有明确 run 命令才推进。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 已审阅任务的显式执行入口。
// Author: fxbin
package cli

import (
	"context"
	"fmt"

	"github.com/fxbin/cairn/internal/app"
)

// taskReviewedExecution 分开核对、准备与实际启动。
func (command Command) taskReviewedExecution(ctx context.Context, action string, args []string) int {
	label := "task " + action
	preflight := action == "plan-admission"
	arguments := "<task-id> --task-revision <n> --definition-revision <n> --plan-digest <sha256:...>"
	if !preflight {
		arguments += " --config-fingerprint <sha256:...>"
	}
	flags := command.appFlags(label, arguments)
	taskRevision := flags.Uint64("task-revision", 0, "exact reviewed task revision")
	definitionRevision := flags.Uint64("definition-revision", 0, "exact saved plan revision")
	digest := flags.String("plan-digest", "", "exact reviewed plan digest")
	var fingerprint string
	if !preflight {
		flags.StringVar(&fingerprint, "config-fingerprint", "", "configuration fingerprint from plan-admission")
	}
	if !flags.parse(args, 1) {
		return ExitUsage
	}
	if *taskRevision == 0 || *definitionRevision == 0 || *digest == "" || (!preflight && fingerprint == "") {
		flags.Usage()
		return ExitUsage
	}
	scope, err := command.taskScope(flags)
	if err != nil {
		fmt.Fprintln(command.Stderr, "configuration error:", err)
		return ExitUsage
	}
	id := app.TaskID(flags.Arg(0))
	anchor := app.TaskPlanReviewAnchor{TaskRevision: *taskRevision, DefinitionRevision: *definitionRevision, Digest: *digest}
	if preflight {
		view, err := command.Service.CheckSingleTaskPlanAdmission(ctx, scope, id, anchor)
		if err != nil {
			fmt.Fprintln(command.Stderr, label+" failed:", err)
			return exitFor(err)
		}
		if flags.jsonOutput {
			return command.writeJSONOutput(label, view)
		}
		command.printReviewedTaskLimit(view.MaxModelRequests)
		fmt.Fprintf(command.Stdout, "配置指纹：%s\n已核对当前运行条件，没有创建工作流或模型请求。\n", view.ConfigFingerprint)
		return ExitOK
	}
	view, err := command.Service.PrepareReviewedTaskWorkflow(ctx, scope, id, anchor, fingerprint)
	if err == nil && action == "run-reviewed-plan" {
		limit := view.WorkflowBinding.MaxModelRequests
		view, err = command.Service.ContinueTaskWorkflow(ctx, scope, id, nil)
		// 仅新限额计划复用执行退出码；保留待审批及耗尽时的机器输出，不改变无上限计划的返回约定。
		if limit != 0 {
			if !flags.jsonOutput {
				command.printReviewedTaskLimit(limit)
			}
			return command.reportTaskExecution(label, flags.jsonOutput, view, err)
		}
	}
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	if flags.jsonOutput {
		return command.writeJSONOutput(label, view)
	}
	command.printReviewedTaskLimit(view.WorkflowBinding.MaxModelRequests)
	if action == "prepare-reviewed-plan" {
		fmt.Fprintf(command.Stdout, "已保存审阅绑定：%s\n本命令没有推进工作流。\n", view.WorkflowBinding.WorkflowID)
		return ExitOK
	}
	fmt.Fprintf(command.Stdout, "工作流 %s · %s\n", view.WorkflowBinding.WorkflowID, view.Workflow.Phase)
	return ExitOK
}
