// [INPUT]: 已确认登记 ID、确切摘要和显式工作区参数。
// [OUTPUT]: 前台等待并尝试一次调度首步，JSON 只输出工作流结果。
// [POS]: CLI 可取消的一次性入口；不安装守护进程。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 授权或查询不会启动此命令。
// Author: fxbin
package cli

import (
	"context"
	"fmt"
	"time"

	"github.com/fxbin/cairn/internal/app"
)

// workflowScheduleAwait 显式等待已确认的一次性时隙；重新读取到期时的配置。
func (command Command) workflowScheduleAwait(ctx context.Context, arguments []string) int {
	const label = "workflow schedule-await"
	flags := command.appFlags(label, "<schedule-id> --confirm-digest <sha256:...>")
	digest := flags.String("confirm-digest", "", "exact confirmed one-shot terms; keep this process running until the slot")
	if !flags.parse(arguments, 1) {
		return ExitUsage
	}
	if *digest == "" {
		flags.Usage()
		return ExitUsage
	}
	outcome, err := command.Service.AwaitWorkflowSchedule(ctx, func() (app.TaskScope, error) {
		return command.taskScope(flags)
	}, flags.Arg(0), *digest, nil)
	return command.reportWorkflowOutcome(label, outcome, err, flags.jsonOutput)
}

// workflowScheduleAwaitWithTail 在明确提供两个确认时组合一次前台运行，保留人工验收。
func (command Command) workflowScheduleAwaitWithTail(ctx context.Context, arguments []string) int {
	const label = "workflow schedule-await-with-tail"
	flags := command.appFlags(label, "<schedule-id> --confirm-digest <sha256:...> --tail-digest <sha256:...>")
	first := flags.String("confirm-digest", "", "exact confirmed one-shot start digest")
	tail := flags.String("tail-digest", "", "separately confirmed pre-start continuation digest")
	if !flags.parse(arguments, 1) {
		return ExitUsage
	}
	if *first == "" || *tail == "" {
		flags.Usage()
		return ExitUsage
	}
	outcome, err := command.Service.AwaitWorkflowScheduleWithTail(ctx, func() (app.TaskScope, error) {
		return command.taskScope(flags)
	}, flags.Arg(0), *first, *tail, nil)
	return command.reportWorkflowOutcome(label, outcome, err, flags.jsonOutput)
}

// workflowScheduleWakeStatus 读取单条调度的时窗和领取事实，不准备或触发工作流。
func (command Command) workflowScheduleWakeStatus(ctx context.Context, arguments []string) int {
	const label = "workflow schedule-wake-status"
	flags := command.appFlags(label, "<schedule-id>")
	if !flags.parse(arguments, 1) {
		return ExitUsage
	}
	scope, err := command.taskScope(flags)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	view, err := command.Service.InspectWorkflowScheduleWake(ctx, scope, flags.Arg(0), time.Now())
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	return command.reportScheduleWakeStatus(label, view, flags.jsonOutput)
}

// workflowScheduleWatch 只在显式前台进程观察调度事实，超时或取消均不派发。
func (command Command) workflowScheduleWatch(ctx context.Context, arguments []string) int {
	const label = "workflow schedule-watch"
	flags := command.appFlags(label, "<schedule-id> --workspace <path> --state-dir <path> --timeout <duration>")
	timeout := flags.Duration("timeout", 0, "maximum read-only wait (up to one hour)")
	if !flags.parse(arguments, 1) {
		return ExitUsage
	}
	if flags.workspace == "" || flags.stateDir == "" || *timeout <= 0 {
		flags.Usage()
		return ExitUsage
	}
	view, err := command.Service.WatchWorkflowScheduleWake(ctx, func() (app.TaskScope, error) {
		return command.taskScope(flags)
	}, flags.Arg(0), *timeout)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	return command.reportScheduleWakeStatus(label, view, flags.jsonOutput)
}

// reportScheduleWakeStatus 在两个只读入口保持一致，不把时窗诊断称作执行结果。
func (command Command) reportScheduleWakeStatus(label string, view app.WorkflowScheduleWakeStatus, jsonOutput bool) int {
	if jsonOutput {
		return command.writeJSONOutput(label, view)
	}
	fmt.Fprintf(command.Stdout, "%s: %s (slot %s; read-only)\n", view.ScheduleID, view.State, view.Slot.Format(time.RFC3339Nano))
	return ExitOK
}

// workflowScheduleDispatchStatus 冷读领取与运行锚点，单独于启动或等待命令。
func (command Command) workflowScheduleDispatchStatus(ctx context.Context, arguments []string) int {
	const label = "workflow schedule-dispatch-status"
	flags := command.appFlags(label, "<schedule-id>")
	if !flags.parse(arguments, 1) {
		return ExitUsage
	}
	scope, err := command.taskScope(flags)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	view, err := command.Service.ReconcileWorkflowScheduleDispatch(ctx, scope, flags.Arg(0))
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	if flags.jsonOutput {
		return command.writeJSONOutput(label, view)
	}
	fmt.Fprintf(command.Stdout, "%s: %s\n", view.Dispatch.ScheduleID, view.State)
	if view.Reason != "" {
		fmt.Fprintf(command.Stdout, "Reason: %s\n", view.Reason)
	}
	if view.WorkflowID != "" {
		fmt.Fprintf(command.Stdout, "Workflow: %s (%s)\n", view.WorkflowID, view.WorkflowPhase)
	}
	if view.CurrentRunID != "" {
		fmt.Fprintf(command.Stdout, "Run: %s (%s)\n", view.CurrentRunID, view.CurrentRunPhase)
	}
	return ExitOK
}
