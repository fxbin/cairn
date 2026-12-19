// [INPUT]: 本机工作区、状态目录、原宿主控制标识及显式等待时限。
// [OUTPUT]: 人读或单行 JSON 等待结果，仅在同一私有目录观察到关闭回执时成功；不推断原进程、任务或工作流结果。
// [POS]: 独立前台观察，不打开配置、不等待或启动 Worker、不请求停止。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package cli

import (
	"context"
	"fmt"
	"time"

	"github.com/fxbin/cairn/internal/app"
)

// hostCloseWaitResult 只描述本次等待的观察结果，不推断宿主、任务或工作流的状态。
type hostCloseWaitResult struct {
	HostID      string `json:"host_id"`
	Observation string `json:"observation"`
}

// runtimeHostServiceWait 在明确时限内观察单一宿主关闭回执，不将超时当作进程存活。
func (command Command) runtimeHostServiceWait(ctx context.Context, args []string) int {
	const label = "runtime-host service wait"
	flags := command.appFlags(label, "<host-id> --workspace <path> --state-dir <path> --timeout <duration> [--json]")
	timeout := flags.Duration("timeout", 0, "maximum foreground wait for the original local close receipt (up to 2h)")
	if !flags.parse(args, 1) {
		return ExitUsage
	}
	id := flags.Arg(0)
	if flags.workspace == "" || flags.stateDir == "" || flags.configPath != "" || !app.ValidRuntimeHostControlID(id) || *timeout <= 0 || *timeout > hostSuperviseMax {
		flags.Usage()
		return ExitUsage
	}
	waitCtx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()
	scope, err := app.ResolveRuntimeHostControlScope(flags.workspace, flags.stateDir)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+": invalid control scope")
		return ExitUsage
	}
	base, err := scope.OpenRuntimeHostControlBase(false)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+": control scope unavailable")
		return ExitFailed
	}
	defer base.Close()
	root, identity, err := app.OpenRuntimeHostPrivateDirectory(base, id)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+": host control unavailable")
		return ExitFailed
	}
	defer root.Close()
	ticker := time.NewTicker(hostControlPoll)
	defer ticker.Stop()
	for {
		closed, err := app.ReadRuntimeHostMarker(root, app.RuntimeHostClosedMarker)
		if err != nil || !hostControlStillBound(scope, id, identity) {
			fmt.Fprintln(command.Stderr, label+": invalid receipt or changed control scope")
			return ExitFailed
		}
		if ctx.Err() != nil {
			return ExitCancelled
		}
		if waitCtx.Err() != nil {
			fmt.Fprintln(command.Stderr, label+": timed out without confirming the local close receipt")
			if flags.jsonOutput {
				command.writeJSONOutput(label, hostCloseWaitResult{HostID: id, Observation: "deadline_without_confirmation"})
			}
			return ExitFailed
		}
		if closed {
			if flags.jsonOutput {
				return command.writeJSONOutput(label, hostCloseWaitResult{HostID: id, Observation: "close_receipt_observed"})
			}
			fmt.Fprintln(command.Stdout, "Local close receipt observed; task outcome and process exit are not verified.")
			return ExitOK
		}
		select {
		case <-waitCtx.Done():
			// 统一在循环中按父上下文与本次截止时间区分取消和超时。
		case <-ticker.C:
		}
	}
}
