// [INPUT]: 一次已准备任务或其目标交接的首启锚点；独立停止命令仅接受同工作区、状态根与宿主标识。
// [OUTPUT]: 单任务原选择、显式选择的创建摘要、取消请求或原任务结果；缺少自身关闭回执不伪装成宿主成功退出。
// [POS]: 只作为操作者手动启动的进程运行，不安装、自启动、杀 PID、派发队列或接管。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 本文件为独立手动进程提供窄取消通道，不改变工作流授权。
// Author: fxbin
package cli

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/config"
)

// hostControlPoll 是已启动进程检查自己的取消标记的间隔。
const hostControlPoll = 250 * time.Millisecond

// runtimeHostControlKind 区分单任务首启与自有入场门的监督批次。
type runtimeHostControlKind uint8

const (
	hostControlSingleTask runtimeHostControlKind = iota + 1
	hostControlSupervised
)

// runtimeHostService 不管理系统服务，只允许独立进程运行一项任务或请求取消。
func (command Command) runtimeHostService(ctx context.Context, args []string) int {
	if len(args) != 0 {
		switch args[0] {
		case "minimax-probe-review", "minimax-probe", "minimax-review", "minimax-reserve", "minimax-start":
			return command.runtimeHostResidentMiniMaxCommand(ctx, args[0], args[1:])
		case "start":
			return command.runtimeHostResidentStart(ctx, args[1:])
		case "resident-child-v1":
			return command.runtimeHostResidentChild(ctx, args[1:])
		case "run":
			return command.runtimeHostRun(ctx, args[1:], true)
		case "run-goal":
			return command.runtimeHostGoalRun(ctx, args[1:])
		case "supervise":
			return command.runtimeHostSupervise(ctx, args[1:])
		case "wait":
			return command.runtimeHostServiceWait(ctx, args[1:])
		case "status":
			return command.runtimeHostServiceStatus(ctx, args[1:])
		case "stop":
			return command.runtimeHostServiceStop(ctx, args[1:])
		}
	}
	fmt.Fprintln(command.Stderr, "Usage: cairn runtime-host service {start|minimax-probe-review|minimax-probe|minimax-review|minimax-reserve|minimax-start|run|run-goal|supervise|stop|status|wait} ...")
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
			requested, requestErr := app.ReadRuntimeHostMarker(root, app.RuntimeHostCancelMarker)
			if requestErr != nil || requested || !hostControlStillBound(scope, id, info) {
				cancel()
				return
			}
		}
	}
}

// hostControlStillBound 复核原工作区、状态根和原宿主私有目录；替换同名目录不构成同一身份。
func hostControlStillBound(scope app.RuntimeHostControlScope, id string, info os.FileInfo) bool {
	base, err := scope.OpenRuntimeHostControlBase(false)
	if err != nil {
		return false
	}
	defer base.Close()
	current, err := base.Lstat(id)
	return err == nil && current.IsDir() && current.Mode().Perm() == 0700 && os.SameFile(info, current) && scope.RuntimeHostWorkspaceUnchanged()
}

// runtimeHostControlledRun 将一次原首启连接到窄取消入口，不让控制文件参与执行许可。
func (command Command) runtimeHostControlledRun(ctx context.Context, label string, scope app.TaskScope, id app.TaskID, options app.PreparedTaskFirstStartOptions, recordLaunch bool) int {
	selection := app.RuntimeHostSelectedTask{
		Task: id, Revision: options.Revision, Workflow: string(options.WorkflowID), DefinitionRevision: options.DefinitionRevision,
	}
	var launchID string
	return command.withRuntimeHostControl(ctx, label, scope, hostControlSingleTask, func(root *os.Root, hostID string) error {
		launchID = hostID
		return app.WriteRuntimeHostSelection(root, hostID, selection)
	}, func(runCtx context.Context, scope app.TaskScope, _ *os.Root) int {
		if recordLaunch {
			view, err := command.Service.StartManualHostPreparedTaskWithLaunchRecord(runCtx, scope, id, options, launchID)
			return command.reportTaskExecution(label, false, view, err)
		}
		view, err := command.Service.StartManualHostPreparedTask(runCtx, scope, id, options)
		return command.reportTaskExecution(label, false, view, err)
	})
}

// withRuntimeHostControl 保有单进程的私有取消通道；先回收观察器再记录关闭，记录失败不覆盖已有退出原因。
func (command Command) withRuntimeHostControl(ctx context.Context, label string, scope app.TaskScope, kind runtimeHostControlKind, prepare func(*os.Root, string) error,
	run func(context.Context, app.TaskScope, *os.Root) int) (code int) {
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
	defer func() {
		if err := app.WriteRuntimeHostMarker(root, app.RuntimeHostClosedMarker); err != nil {
			fmt.Fprintln(command.Stderr, label+": could not record the local close receipt; inspect the original task and runs")
			if code == ExitOK {
				code = ExitFailed
			}
		}
	}()
	if prepare != nil {
		if err := prepare(root, hostID); err != nil || !hostControlStillBound(control, hostID, info) {
			fmt.Fprintln(command.Stderr, label+": control setup unavailable")
			return ExitFailed
		}
	}
	if ctx.Err() != nil {
		return ExitCancelled
	}
	if _, err := fmt.Fprintln(command.Stdout, "host control:", hostID); err != nil {
		return ExitFailed
	}
	if kind == hostControlSingleTask {
		if code := command.checkSingleHostFirstStart(ctx, label, control, root, hostID, info); code != ExitOK {
			return code
		}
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

// checkSingleHostFirstStart 用原私有目录同步观察已写停止请求；之后到达的请求仍由观察器处理。
func (command Command) checkSingleHostFirstStart(ctx context.Context, label string,
	scope app.RuntimeHostControlScope, root *os.Root, id string, info os.FileInfo) int {
	if ctx.Err() != nil {
		return ExitCancelled
	}
	if !hostControlStillBound(scope, id, info) {
		fmt.Fprintln(command.Stderr, label+": control scope changed before first start; no task started")
		return ExitFailed
	}
	closed, err := app.ReadRuntimeHostMarker(root, app.RuntimeHostClosedMarker)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+": invalid local close receipt; no task started")
		return ExitFailed
	}
	if closed {
		fmt.Fprintln(command.Stderr, label+": local close receipt already recorded; no task started")
		return ExitFailed
	}
	stopped, err := app.ReadRuntimeHostMarker(root, app.RuntimeHostCancelMarker)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+": invalid local stop request; no task started")
		return ExitFailed
	}
	if stopped {
		fmt.Fprintln(command.Stderr, label+": stop already requested; no task started")
		return ExitCancelled
	}
	if ctx.Err() != nil {
		return ExitCancelled
	}
	return ExitOK
}

// runtimeHostServiceStop 仅请求停止一项准确选择的本机进程，不报告它已取消。
func (command Command) runtimeHostServiceStop(ctx context.Context, args []string) int {
	const label = "runtime-host service stop"
	flags := command.appFlags(label, "<host-id> --workspace <path> --state-dir <path> [--expect-slot <n>]")
	var expected int
	flags.Func("expect-slot", "only request cancellation if this supervisor slot still has an attempt without an outcome", func(raw string) error {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 1 || value > app.RuntimeHostSupervisedSlotMax || strconv.Itoa(value) != raw || expected != 0 {
			return fmt.Errorf("expected one slot index in 1..%d", app.RuntimeHostSupervisedSlotMax)
		}
		expected = value
		return nil
	})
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
	if err := app.RequestRuntimeHostStop(ctx, root, expected); err != nil {
		fmt.Fprintf(command.Stderr, "%s: %q\n", label, err)
		if ctx.Err() != nil {
			return ExitCancelled
		}
		return ExitFailed
	}
	fmt.Fprintln(command.Stdout, "Cancellation requested; inspect the original task and runs to verify the outcome.")
	return ExitOK
}
