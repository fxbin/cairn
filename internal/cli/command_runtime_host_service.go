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
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/config"
)

const (
	// hostControlIDBytes 是一次性本机控制定位的标识大小，不授予工作流权限。
	hostControlIDBytes = 16
	// hostControlPoll 是已启动进程检查自己的取消标记的间隔。
	hostControlPoll = 250 * time.Millisecond
	// hostControlCancel 与 hostControlClosed 只对应单个宿主进程，不是 Run 状态。
	hostControlCancel = "cancel-requested"
	hostControlClosed = "closed"
)

// runtimeHostService 不管理系统服务，只允许独立进程运行一项任务或请求取消。
func (command Command) runtimeHostService(ctx context.Context, args []string) int {
	if len(args) != 0 {
		switch args[0] {
		case "run":
			return command.runtimeHostRun(ctx, args[1:], true)
		case "supervise":
			return command.runtimeHostSupervise(ctx, args[1:])
		case "stop":
			return command.runtimeHostServiceStop(ctx, args[1:])
		}
	}
	fmt.Fprintln(command.Stderr, "Usage: cairn runtime-host service {run|supervise|stop} ...")
	return ExitUsage
}

// hostControlScope 锚定已有本机目录并派生该工作区唯一的私有控制目录。
type hostControlScope struct {
	workspace runtimeHostAttendPath
	state     runtimeHostAttendPath
	dir       string
}

// resolveHostControlScope 只接本机支持的系统和独立状态目录，不创建用户工作区。
func resolveHostControlScope(workspace, state string) (hostControlScope, error) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		return hostControlScope{}, fmt.Errorf("manual service is supported on macOS and Linux")
	}
	w, err := hostAttendResolvedPath(workspace, true)
	if err != nil {
		return hostControlScope{}, err
	}
	s, err := hostAttendResolvedPath(state, true)
	if err != nil {
		return hostControlScope{}, err
	}
	if pathWithin(w.path, s.path) || pathWithin(s.path, w.path) {
		return hostControlScope{}, fmt.Errorf("manual service requires a separate state directory")
	}
	digest := sha256.Sum256([]byte(w.path))
	return hostControlScope{workspace: w, state: s, dir: fmt.Sprintf("runtime-host-%x", digest)}, nil
}

// pathWithin 核对两个规范实际目录是否重叠。
func pathWithin(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	return err == nil && filepath.IsLocal(rel)
}

// openHostControlDirectory 校验私有普通目录及打开对象的身份，禁止跟随末级链接。
func openHostControlDirectory(parent *os.Root, name string) (*os.Root, os.FileInfo, error) {
	info, err := parent.Lstat(name)
	if err != nil {
		return nil, nil, err
	}
	if !info.IsDir() || info.Mode().Perm() != 0700 {
		return nil, nil, fmt.Errorf("private host control directory required")
	}
	dir, err := parent.OpenRoot(name)
	if err != nil {
		return nil, nil, err
	}
	opened, err := dir.Stat(".")
	if err != nil || !os.SameFile(info, opened) {
		_ = dir.Close()
		return nil, nil, fmt.Errorf("host control directory changed")
	}
	return dir, info, nil
}

// openBase 只在显式启动时创建该工作区私有控制目录，停止命令不创建它。
func (scope hostControlScope) openBase(create bool) (*os.Root, error) {
	state, err := os.OpenRoot(scope.state.path)
	if err != nil {
		return nil, err
	}
	defer state.Close()
	info, err := state.Stat(".")
	if err != nil || !os.SameFile(scope.state.info, info) {
		return nil, fmt.Errorf("host state directory changed")
	}
	if create {
		if err := state.Mkdir(scope.dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return nil, err
		}
	}
	result, _, err := openHostControlDirectory(state, scope.dir)
	return result, err
}

// writeHostControlMarker 以独占创建写空标记，不覆盖文件、软链接或既有请求。
func writeHostControlMarker(root *os.Root, name string) error {
	file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	return file.Close()
}

// hostControlMarker 仅识别私有普通空文件；控制目录只有原宿主和同账号操作者使用。
func hostControlMarker(root *os.Root, name string) (bool, error) {
	info, err := root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() != 0 {
		return false, fmt.Errorf("invalid host control marker")
	}
	return true, nil
}

// watchHostControl 只观察本次控制目录，发现请求或身份漂移时请求原上下文取消。
func watchHostControl(ctx context.Context, cancel context.CancelFunc, scope hostControlScope, root *os.Root, id string, info os.FileInfo) {
	ticker := time.NewTicker(hostControlPoll)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			base, err := scope.openBase(false)
			if err != nil {
				cancel()
				return
			}
			current, err := base.Lstat(id)
			_ = base.Close()
			now, dirErr := hostAttendResolvedPath(scope.workspace.path, true)
			requested, requestErr := hostControlMarker(root, hostControlCancel)
			if err != nil || !os.SameFile(info, current) || dirErr != nil || !scope.workspace.matches(now) || requestErr != nil || requested {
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
	control, err := resolveHostControlScope(scope.Workspace, scope.StateDir)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+":", err)
		return ExitUsage
	}
	scope.Workspace, scope.StateDir = control.workspace.path, control.state.path
	base, err := control.openBase(true)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+":", err)
		return ExitFailed
	}
	defer base.Close()
	var token [hostControlIDBytes]byte
	if _, err := rand.Read(token[:]); err != nil {
		return ExitFailed
	}
	hostID := hex.EncodeToString(token[:])
	if err := base.Mkdir(hostID, 0700); err != nil {
		return ExitFailed
	}
	root, info, err := openHostControlDirectory(base, hostID)
	if err != nil {
		return ExitFailed
	}
	defer root.Close()
	defer writeHostControlMarker(root, hostControlClosed)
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
	raw, err := hex.DecodeString(id)
	if flags.workspace == "" || flags.stateDir == "" || flags.configPath != "" || flags.jsonOutput ||
		err != nil || len(raw) != hostControlIDBytes || hex.EncodeToString(raw) != id {
		flags.Usage()
		return ExitUsage
	}
	scope, err := resolveHostControlScope(flags.workspace, flags.stateDir)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+":", err)
		return ExitUsage
	}
	base, err := scope.openBase(false)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+": control scope not found")
		return ExitFailed
	}
	defer base.Close()
	root, _, err := openHostControlDirectory(base, id)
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
	closed, err := hostControlMarker(root, hostControlClosed)
	if err != nil || closed {
		fmt.Fprintln(command.Stderr, label+": host control closed or unavailable")
		return ExitFailed
	}
	if ctx.Err() != nil {
		return ExitCancelled
	}
	if err := writeHostControlMarker(root, hostControlCancel); err != nil {
		requested, checkErr := hostControlMarker(root, hostControlCancel)
		if !errors.Is(err, os.ErrExist) || checkErr != nil || !requested {
			fmt.Fprintln(command.Stderr, label+": cancellation request could not be recorded")
			return ExitFailed
		}
	}
	fmt.Fprintln(command.Stdout, "Cancellation requested; inspect the original task and runs to verify the outcome.")
	return ExitOK
}
