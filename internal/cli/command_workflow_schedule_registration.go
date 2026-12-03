// [INPUT]: 显式调度登记参数或待查询的登记 ID。
// [OUTPUT]: 停用的冻结调度草案；没有执行或启用入口。
// [POS]: App 调度登记的 CLI 表面。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 调度登记命令不会启动工作流。
// Author: fxbin
package cli

import (
	"context"
	"fmt"
	"time"

	"github.com/fxbin/cairn/internal/app"
)

// workflowScheduleRegister 显式传递所有审阅锚点与时间规则。
func (command Command) workflowScheduleRegister(ctx context.Context, arguments []string) int {
	const label = "workflow schedule-register"
	flags := command.appFlags(label, "<schedule-id> <task-id> --task-revision <n> --definition-revision <n> --plan-digest <sha256:...> --config-fingerprint <sha256:...> --first-at <RFC3339> --interval <duration> [--miss <policy>]")
	taskRevision := flags.Uint64("task-revision", 0, "exact reviewed task revision")
	definitionRevision := flags.Uint64("definition-revision", 0, "exact saved plan revision")
	digest := flags.String("plan-digest", "", "exact reviewed plan digest")
	fingerprint := flags.String("config-fingerprint", "", "configuration fingerprint from plan-admission")
	first := flags.String("first-at", "", "first scheduled time (RFC3339)")
	interval := flags.String("interval", "", "positive scheduling interval, e.g. 1h")
	miss := flags.String("miss", "skip", "missed trigger policy: skip, run_once, fail")
	if !flags.parse(arguments, 2) {
		return ExitUsage
	}
	firstAt, err := time.Parse(time.RFC3339, *first)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" requires --first-at in RFC3339 format")
		return ExitUsage
	}
	every, err := time.ParseDuration(*interval)
	if err != nil || every <= 0 {
		fmt.Fprintln(command.Stderr, label+" requires a positive --interval")
		return ExitUsage
	}
	if *taskRevision == 0 || *definitionRevision == 0 || *digest == "" || *fingerprint == "" {
		flags.Usage()
		return ExitUsage
	}
	scope, err := command.taskScope(flags)
	if err != nil {
		fmt.Fprintln(command.Stderr, "configuration error:", err)
		return ExitUsage
	}
	view, err := command.Service.RegisterWorkflowSchedule(ctx, scope, app.RegisterWorkflowScheduleOptions{
		ID: flags.Arg(0), TaskID: app.TaskID(flags.Arg(1)), ConfigFingerprint: *fingerprint,
		Anchor:  app.TaskPlanReviewAnchor{TaskRevision: *taskRevision, DefinitionRevision: *definitionRevision, Digest: *digest},
		FirstAt: firstAt, Interval: every, Miss: *miss,
	})
	return command.reportScheduleRegistration(label, view, err, flags.jsonOutput)
}

// workflowScheduleRegistration 只读查询本工作区的冻结登记。
func (command Command) workflowScheduleRegistration(ctx context.Context, arguments []string) int {
	const label = "workflow schedule-registration"
	flags := command.appFlags(label, "<schedule-id>")
	if !flags.parse(arguments, 1) {
		return ExitUsage
	}
	scope, err := command.taskScope(flags)
	if err != nil {
		fmt.Fprintln(command.Stderr, "configuration error:", err)
		return ExitUsage
	}
	view, err := command.Service.ReadWorkflowScheduleRegistration(ctx, scope, flags.Arg(0))
	return command.reportScheduleRegistration(label, view, err, flags.jsonOutput)
}

// reportScheduleRegistration 统一输出草案，避免将查询结果误称为已启用。
func (command Command) reportScheduleRegistration(label string, view app.WorkflowScheduleRegistrationView, err error, jsonOutput bool) int {
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	if jsonOutput {
		return command.writeJSONOutput(label, view)
	}
	fmt.Fprintf(command.Stdout, "%s: %s (draft, not enabled)\n", view.ID, view.TaskID)
	fmt.Fprintf(command.Stdout, "First slot: %s, interval: %s, missed policy: %s\n", view.FirstAt.Format(time.RFC3339Nano), view.Interval, view.Miss)
	return ExitOK
}

// workflowScheduleCheck 核对当前配置和冻结审阅锚点，不启用草案。
func (command Command) workflowScheduleCheck(ctx context.Context, arguments []string) int {
	const label = "workflow schedule-check"
	flags := command.appFlags(label, "<schedule-id>")
	if !flags.parse(arguments, 1) {
		return ExitUsage
	}
	scope, err := command.taskScope(flags)
	if err != nil {
		fmt.Fprintln(command.Stderr, "configuration error:", err)
		return ExitUsage
	}
	view, err := command.Service.CheckWorkflowScheduleRegistration(ctx, scope, flags.Arg(0))
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	if flags.jsonOutput {
		return command.writeJSONOutput(label, view)
	}
	fmt.Fprintf(command.Stdout, "%s: reviewed anchors match (draft, not enabled)\n", view.ID)
	return ExitOK
}
