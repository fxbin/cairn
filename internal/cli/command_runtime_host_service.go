// [INPUT]: 一次已准备任务的首启锚点；独立停止命令仅接受同工作区、状态根与宿主标识。
// [OUTPUT]: 本地取消请求或原任务结果，控制标记不证明 Run 已经叫停。
// [POS]: 只作为操作者手动启动的进程运行，不安装、自启动、杀 PID、派发队列或接管。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 本文件为独立手动进程提供窄取消通道，不改变工作流授权。
// Author: fxbin
package cli

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/config"
)

// hostControlPoll 是已启动进程检查自己的取消标记的间隔。
const hostControlPoll = 250 * time.Millisecond

// runtimeHostService 不管理系统服务，只允许独立进程运行一项任务或请求取消。
func (command Command) runtimeHostService(ctx context.Context, args []string) int {
	if len(args) != 0 {
		switch args[0] {
		case "run":
			return command.runtimeHostRun(ctx, args[1:], true)
		case "supervise":
			return command.runtimeHostSupervise(ctx, args[1:])
		case "status":
			return command.runtimeHostServiceStatus(ctx, args[1:])
		case "stop":
			return command.runtimeHostServiceStop(ctx, args[1:])
		}
	}
	fmt.Fprintln(command.Stderr, "Usage: cairn runtime-host service {run|supervise|stop|status} ...")
	return ExitUsage
}

// watchHostControl 只观察本次控制目录，发现请求或身份漂移时请求原上下文取消。
func watchHostControl(ctx context.Context, cancel context.CancelFunc, scope app.RuntimeHostControlScope, root *os.Root, id string, info os.FileInfo) {
	ticker := time.NewTicker(hostControlPoll)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			base, err := scope.OpenRuntimeHostControlBase(false)
			if err != nil {
				cancel()
				return
			}
			current, err := base.Lstat(id)
			_ = base.Close()
			requested, requestErr := app.ReadRuntimeHostMarker(root, app.RuntimeHostCancelMarker)
			if err != nil || !os.SameFile(info, current) || !scope.RuntimeHostWorkspaceUnchanged() || requestErr != nil || requested {
				cancel()
				return
			}
		}
	}
}

// runtimeHostControlledRun 将一次原首启连接到窄取消入口，不让控制文件参与执行许可。
func (command Command) runtimeHostControlledRun(ctx context.Context, label string, scope app.TaskScope, id app.TaskID, options app.PreparedTaskFirstStartOptions) int {
	return command.withRuntimeHostControl(ctx, label, scope, nil, func(runCtx context.Context, scope app.TaskScope, _ *os.Root) int {
		view, err := command.Service.StartManualHostPreparedTask(runCtx, scope, id, options)
		return command.reportTaskExecution(label, false, view, err)
	})
}

// withRuntimeHostControl 保有单进程的私有取消通道；可选准备只登记本地审阅范围。
func (command Command) withRuntimeHostControl(ctx context.Context, label string, scope app.TaskScope, prepare func(*os.Root) error,
	run func(context.Context, app.TaskScope, *os.Root) int) int {
	if ctx.Err() != nil {
		return ExitCancelled
	}
	if scope.Config.Provider.Admission != config.ProviderAdmissionRequired {
		fmt.Fprintln(command.Stderr, label+": required provider admission is needed")
		return ExitDenied
	}
	control, err := app.ResolveRuntimeHostControlScope(scope.Workspace, scope.StateDir)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+":", err)
		return ExitUsage
	}
	scope.Workspace, scope.StateDir = control.Workspace, control.StateDir
	base, err := control.OpenRuntimeHostControlBase(true)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+":", err)
		return ExitFailed
	}
	defer base.Close()
	var token [app.RuntimeHostControlIDBytes]byte
	if _, err := rand.Read(token[:]); err != nil {
		return ExitFailed
	}
	hostID := hex.EncodeToString(token[:])
	if err := base.Mkdir(hostID, 0700); err != nil {
		return ExitFailed
	}
	root, info, err := app.OpenRuntimeHostPrivateDirectory(base, hostID)
	if err != nil {
		return ExitFailed
	}
	defer root.Close()
	defer app.WriteRuntimeHostMarker(root, app.RuntimeHostClosedMarker)
	if prepare != nil {
		if err := prepare(root); err != nil {
			fmt.Fprintln(command.Stderr, label+": control setup unavailable")
			return ExitFailed
		}
	}
	if _, err := fmt.Fprintln(command.Stdout, "host control:", hostID); err != nil {
		return ExitFailed
	}
	runCtx, cancel := context.WithCancel(ctx)
	watcherDone := make(chan struct{})
	go func() {
		defer close(watcherDone)
		watchHostControl(runCtx, cancel, control, root, hostID, info)
	}()
	defer func() {
		cancel()
		<-watcherDone
	}()
	return run(runCtx, scope, root)
}

// runtimeHostServiceStop 仅请求停止一项准确选择的本机进程，不报告它已取消。
func (command Command) runtimeHostServiceStop(ctx context.Context, args []string) int {
	const label = "runtime-host service stop"
	flags := command.appFlags(label, "<host-id> --workspace <path> --state-dir <path>")
	if !flags.parse(args, 1) {
		return ExitUsage
	}
	id := flags.Arg(0)
	if flags.workspace == "" || flags.stateDir == "" || flags.configPath != "" || flags.jsonOutput ||
		!app.ValidRuntimeHostControlID(id) {
		flags.Usage()
		return ExitUsage
	}
	scope, err := app.ResolveRuntimeHostControlScope(flags.workspace, flags.stateDir)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+":", err)
		return ExitUsage
	}
	base, err := scope.OpenRuntimeHostControlBase(false)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+": control scope not found")
		return ExitFailed
	}
	defer base.Close()
	root, _, err := app.OpenRuntimeHostPrivateDirectory(base, id)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+": host control not found")
		return ExitFailed
	}
	defer root.Close()
	release, err := app.AcquireHostControlDispatchGate(ctx, root, false)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+": host control is unavailable")
		return ExitFailed
	}
	defer release()
	closed, err := app.ReadRuntimeHostMarker(root, app.RuntimeHostClosedMarker)
	if err != nil || closed {
		fmt.Fprintln(command.Stderr, label+": host control closed or unavailable")
		return ExitFailed
	}
	if ctx.Err() != nil {
		return ExitCancelled
	}
	if err := app.WriteRuntimeHostMarker(root, app.RuntimeHostCancelMarker); err != nil {
		requested, checkErr := app.ReadRuntimeHostMarker(root, app.RuntimeHostCancelMarker)
		if !errors.Is(err, os.ErrExist) || checkErr != nil || !requested {
			fmt.Fprintln(command.Stderr, label+": cancellation request could not be recorded")
			return ExitFailed
		}
	}
	fmt.Fprintln(command.Stdout, "Cancellation requested; inspect the original task and runs to verify the outcome.")
	return ExitOK
}
