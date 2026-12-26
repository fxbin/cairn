//go:build darwin

// [INPUT]: 手动选择的已准备任务、固定配置和工作区；父子进程继承私有管道与已打开目录句柄。
// [OUTPUT]: 独立宿主控制标识及实际确认；未知握手停止，不杀死、重派或伪造运行效果。
// [POS]: Darwin 一次性居留入口；调用原手动首启及取消控制，不安装服务或接管。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package cli

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/config"
	"golang.org/x/sys/unix"
)

const (
	residentHandshakeLimit = 20 * time.Second
	residentFrameMax       = 16384
	residentStartUsage     = runtimeHostRunUsage + " --config <path>"
)

// residentStartRequest 是私有启动管道上的确切原选择，不包含密钥或授权声明。
type residentStartRequest struct {
	Attempt        app.ResidentHostLaunchAttempt `json:"attempt"`
	Nonce          string                        `json:"nonce"`
	Workspace      string                        `json:"workspace"`
	StateDir       string                        `json:"state_dir"`
	ConfigPath     string                        `json:"config_path"`
	CredentialFile string                        `json:"credential_file,omitempty"`
}

// residentMessage 以原 nonce 和意图摘要绑定三段式启动确认。
type residentMessage struct {
	Phase  string `json:"phase"`
	Nonce  string `json:"nonce"`
	Digest string `json:"digest"`
}

// residentRandomID 生成外部不可预测的固定长度启动或握手标识。
func residentRandomID(size int) (string, error) {
	raw := make([]byte, size)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw), nil
}

// residentNonceValid 拒绝畸形和非规范的握手标识。
func residentNonceValid(value string) bool {
	raw, err := hex.DecodeString(value)
	return err == nil && len(raw) == 32 && hex.EncodeToString(raw) == value
}

// residentWriteFrame 写一条严格有界的规范 JSON 帧，不写入任何日志。
func residentWriteFrame(file *os.File, value any) error {
	body, err := json.Marshal(value)
	if err != nil || len(body) >= residentFrameMax {
		return errors.New("invalid resident frame")
	}
	n, err := file.Write(append(body, '\n'))
	if err == nil && n != len(body)+1 {
		return io.ErrShortWrite
	}
	return err
}

// residentReadFrame 从原管道逐字节读至单一帧边界，拒绝超限、变形和截断。
func residentReadFrame(file *os.File, value any) error {
	var raw []byte
	var one [1]byte
	for len(raw) < residentFrameMax {
		if _, err := io.ReadFull(file, one[:]); err != nil {
			return err
		}
		if one[0] == '\n' {
			if err := json.Unmarshal(raw, value); err != nil {
				return err
			}
			canonical, err := json.Marshal(value)
			if err != nil || !bytes.Equal(canonical, raw) {
				return errors.New("noncanonical resident frame")
			}
			return nil
		}
		raw = append(raw, one[0])
	}
	return errors.New("resident frame exceeds boundary")
}

// residentHandshakeDeadline 将每端读写约束于同一短窗口，超时不重试。
func residentHandshakeDeadline(ctx context.Context, read, write *os.File) error {
	deadline := time.Now().Add(residentHandshakeLimit)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	return errors.Join(read.SetReadDeadline(deadline), write.SetWriteDeadline(deadline))
}

// residentMessageMatches 只识别完整原 nonce、原意图及预期阶段。
func residentMessageMatches(value residentMessage, phase, nonce, digest string) bool {
	return value == (residentMessage{Phase: phase, Nonce: nonce, Digest: digest})
}

// residentChildEnvironment 不把父进程显式凭据或模型配置环境转交子进程。
func residentChildEnvironment() []string {
	var values []string
	for _, key := range []string{"HOME", "PATH", "TMPDIR", "LANG", "LC_ALL"} {
		if value, ok := os.LookupEnv(key); ok {
			values = append(values, key+"="+value)
		}
	}
	return values
}

// residentChildExecEnvironment 增加内部 FD 约定版本，避免独立误调用触碰进程内部描述符；不是授权。
func residentChildExecEnvironment() []string {
	return append(residentChildEnvironment(), "CAIRN_RESIDENT_CHILD_FDS_V1=1")
}

// residentOpenedDirectory 用父进程实际打开的目录固定物理对象，子进程必须核对同一对象。
func residentOpenedDirectory(path string) (*os.File, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	if !residentSameDirectory(f, path) {
		_ = f.Close()
		return nil, errors.New("resident directory changed")
	}
	return f, nil
}

// residentSameDirectory 再核物理目录与原句柄；不以路径字符串代替身份。
func residentSameDirectory(file *os.File, path string) bool {
	original, err := file.Stat()
	current, currentErr := os.Stat(path)
	return err == nil && currentErr == nil && original.IsDir() && current.IsDir() && os.SameFile(original, current)
}

// residentConfigPath 只接受显式存在的实际普通配置文件，不把默认分辨规则跨进程传递。
func residentConfigPath(path string) (string, error) {
	if path == "" {
		return "", errors.New("explicit configuration required")
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	actual, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(actual)
	if err != nil || !info.Mode().IsRegular() {
		return "", errors.New("resident configuration unavailable")
	}
	return actual, nil
}

// runtimeHostResidentStart 先完成只读预检，再通过固定自身程序的私有管道一次启动。
func (command Command) runtimeHostResidentStart(ctx context.Context, args []string) int {
	return command.runtimeHostResidentStartSelected(ctx, args, false)
}

func (command Command) runtimeHostResidentStartSelected(ctx context.Context, args []string, pilot bool) int {
	label := "runtime-host service start"
	if pilot {
		label = "runtime-host service minimax-start"
	}
	flags := command.appFlags(label, residentStartUsage)
	revision := flags.Uint64("revision", 0, "exact prepared task revision")
	workflowID := flags.String("workflow-id", "", "exact prepared workflow ID")
	definitionRevision := flags.Uint64("definition-revision", 0, "exact prepared definition revision")
	var credentialFile, digest string
	if pilot {
		flags.StringVar(&credentialFile, "credential-file", "", "explicit private tested credential file")
		flags.StringVar(&digest, "pilot-digest", "", "exact reserved pilot digest")
	}
	if !flags.parse(args, 1) || flags.jsonOutput {
		return ExitUsage
	}
	control, err := app.ResolveRuntimeHostControlScope(flags.workspace, flags.stateDir)
	if err != nil {
		return ExitUsage
	}
	configPath, err := residentConfigPath(flags.configPath)
	if err != nil {
		return ExitUsage
	}
	flags.workspace, flags.stateDir, flags.configPath = control.Workspace, control.StateDir, configPath
	scope, err := command.taskScope(flags)
	if err != nil {
		return ExitUsage
	}
	id, err := residentRandomID(app.RuntimeHostControlIDBytes)
	if err != nil {
		return ExitFailed
	}
	selection := app.RuntimeHostSelectedTask{Task: app.TaskID(flags.Arg(0)), Revision: *revision, Workflow: *workflowID, DefinitionRevision: *definitionRevision}
	var attempt app.ResidentHostLaunchAttempt
	if pilot {
		attempt, err = command.Service.PreviewResidentMiniMaxPilotLaunchV1(ctx, scope, control, id, selection, digest, credentialFile)
	} else {
		attempt, err = command.Service.PreviewResidentHostLaunch(ctx, scope, control, id, selection)
	}
	if err != nil {
		fmt.Fprintln(command.Stderr, label+": prepared task or admission unavailable")
		return ExitDenied
	}
	nonce, err := residentRandomID(32)
	if err != nil {
		return ExitFailed
	}
	request := residentStartRequest{Attempt: attempt, Nonce: nonce, Workspace: control.Workspace, StateDir: control.StateDir, ConfigPath: configPath, CredentialFile: credentialFile}
	return command.launchResidentChild(ctx, request, control)
}

// launchResidentChild 只运行当前 Cairn 本体，独立会话、封闭标准流，父进程退出不取消子进程。
func (command Command) launchResidentChild(ctx context.Context, request residentStartRequest, control app.RuntimeHostControlScope) int {
	digest, err := app.ResidentHostLaunchDigest(request.Attempt)
	if err != nil {
		return ExitDenied
	}
	if ctx.Err() != nil {
		return ExitCancelled
	}
	programPath, err := os.Executable()
	if err != nil {
		return ExitFailed
	}
	programPath, err = filepath.EvalSymlinks(programPath)
	if err != nil {
		return ExitFailed
	}
	workspace, err := residentOpenedDirectory(request.Workspace)
	if err != nil {
		return ExitFailed
	}
	defer workspace.Close()
	state, err := residentOpenedDirectory(request.StateDir)
	if err != nil {
		return ExitFailed
	}
	defer state.Close()
	if !control.ResidentHostOriginalDirectories(workspace, state) {
		return ExitDenied
	}
	input, parentWrite, err := os.Pipe()
	if err != nil {
		return ExitFailed
	}
	defer input.Close()
	defer parentWrite.Close()
	parentRead, output, err := os.Pipe()
	if err != nil {
		return ExitFailed
	}
	defer parentRead.Close()
	defer output.Close()
	if err := residentHandshakeDeadline(ctx, parentRead, parentWrite); err != nil {
		return ExitFailed
	}
	child := exec.Command(programPath, "runtime-host", "service", "resident-child-v1")
	child.Dir = request.Workspace
	child.Env = residentChildExecEnvironment()
	child.ExtraFiles = []*os.File{input, output, workspace, state}
	child.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := child.Start(); err != nil {
		return ExitFailed
	}
	defer child.Process.Release()
	_ = input.Close()
	_ = output.Close()
	return command.residentParentHandshake(ctx, request, digest, parentRead, parentWrite)
}

// residentParentHandshake 仅在 READY 已确认、宿主 ID 已成功公布且根上下文有效时发送 GO。
func (command Command) residentParentHandshake(ctx context.Context, request residentStartRequest, digest string, read, write *os.File) int {
	if err := residentWriteFrame(write, request); err != nil {
		return ExitFailed
	}
	var reply residentMessage
	if err := residentReadFrame(read, &reply); err != nil {
		fmt.Fprintln(command.Stderr, "resident host not ready; no GO sent")
		return ExitFailed
	}
	if residentMessageMatches(reply, "RECONCILE", request.Nonce, digest) {
		fmt.Fprintln(command.Stderr, "resident original selection claimed or unknown; inspect original host; no GO sent")
		return ExitReconcile
	}
	if !residentMessageMatches(reply, "READY", request.Nonce, digest) {
		fmt.Fprintln(command.Stderr, "resident host not ready; no GO sent")
		return ExitFailed
	}
	if ctx.Err() != nil {
		return ExitCancelled
	}
	if _, err := fmt.Fprintln(command.Stdout, "host control:", request.Attempt.HostID); err != nil {
		return ExitFailed
	}
	if ctx.Err() != nil {
		return ExitCancelled
	}
	goFrame := residentMessage{Phase: "GO", Nonce: request.Nonce, Digest: digest}
	if err := residentWriteFrame(write, goFrame); err != nil {
		fmt.Fprintln(command.Stderr, "resident GO outcome unknown; inspect original host; do not retry")
		return ExitReconcile
	}
	_ = write.Close()
	reply = residentMessage{}
	if err := residentReadFrame(read, &reply); err != nil || !residentMessageMatches(reply, "ACK", request.Nonce, digest) {
		fmt.Fprintln(command.Stderr, "resident ACK unknown; inspect original host; do not retry")
		return ExitReconcile
	}
	fmt.Fprintln(command.Stdout, "Resident launch accepted; inspect the original Task and Runs for execution outcome.")
	return ExitOK
}

// residentInheritedPipe 拒绝普通文件、终端或无继承管道的内部调用。
func residentInheritedPipe(fd uintptr, direction int) (*os.File, error) {
	// exec 为继承的描述符取 Fd 时可能恢复阻塞模式；先核类型，再显式恢复可轮询状态。
	var info syscall.Stat_t
	if err := syscall.Fstat(int(fd), &info); err != nil || info.Mode&syscall.S_IFMT != syscall.S_IFIFO || info.Nlink != 0 {
		return nil, errors.New("resident private pipe required")
	}
	flags, err := unix.FcntlInt(fd, unix.F_GETFL, 0)
	if err != nil || flags&unix.O_ACCMODE != direction {
		return nil, errors.New("resident private pipe direction mismatch")
	}
	if err := syscall.SetNonblock(int(fd), true); err != nil {
		return nil, err
	}
	return os.NewFile(fd, "resident-pipe"), nil
}

// runtimeHostResidentChild 仅从两个私有管道和两个原目录句柄取得启动范围，不读命令行载荷。
func (command Command) runtimeHostResidentChild(ctx context.Context, args []string) int {
	if len(args) != 0 {
		return ExitUsage
	}
	if os.Getenv("CAIRN_RESIDENT_CHILD_FDS_V1") != "1" {
		return ExitDenied
	}
	input, err := residentInheritedPipe(3, unix.O_RDONLY)
	if err != nil {
		return ExitDenied
	}
	defer input.Close()
	output, err := residentInheritedPipe(4, unix.O_WRONLY)
	if err != nil {
		return ExitDenied
	}
	defer output.Close()
	workspace := os.NewFile(5, "resident-workspace")
	state := os.NewFile(6, "resident-state")
	defer workspace.Close()
	defer state.Close()
	if err := residentHandshakeDeadline(ctx, input, output); err != nil {
		return ExitDenied
	}
	var request residentStartRequest
	if err := residentReadFrame(input, &request); err != nil || !residentNonceValid(request.Nonce) {
		return ExitDenied
	}
	if !residentSameDirectory(workspace, request.Workspace) || !residentSameDirectory(state, request.StateDir) {
		return ExitDenied
	}
	control, err := app.ResolveRuntimeHostControlScope(request.Workspace, request.StateDir)
	if err != nil || control.Workspace != request.Workspace || control.StateDir != request.StateDir || !control.ResidentHostOriginalDirectories(workspace, state) {
		return ExitDenied
	}
	configPath, err := residentConfigPath(request.ConfigPath)
	if err != nil || configPath != request.ConfigPath {
		return ExitDenied
	}
	cfg, err := command.loadConfig(control.Workspace, configPath, config.Overrides{})
	if err != nil {
		return ExitDenied
	}
	scope := app.TaskScope{Workspace: control.Workspace, StateDir: control.StateDir, Config: cfg}
	return command.runResidentChild(ctx, input, output, workspace, state, request, scope, control)
}

// runResidentChild 保有独立物理 lease，重核原预检、登记启动事实并在确切 GO 后进入原首启。
func (command Command) runResidentChild(ctx context.Context, input, output, workspace, state *os.File, request residentStartRequest, scope app.TaskScope, control app.RuntimeHostControlScope) (code int) {
	current, err := command.previewResidentSelected(ctx, scope, control, request)
	if err != nil || current != request.Attempt {
		return ExitDenied
	}
	lease, err := app.AcquireResidentHostLease(control)
	if err != nil {
		return ExitDenied
	}
	defer func() {
		if err := lease.Close(); err != nil && code == ExitOK {
			code = ExitFailed
		}
	}()
	base, err := control.OpenRuntimeHostControlBase(true)
	if err != nil {
		return ExitFailed
	}
	defer base.Close()
	hostID := request.Attempt.HostID
	if err := app.RequireResidentHostUnclaimed(base, current.Selection); err != nil {
		digest, digestErr := app.ResidentHostLaunchDigest(current)
		if digestErr == nil {
			_ = residentWriteFrame(output, residentMessage{Phase: "RECONCILE", Nonce: request.Nonce, Digest: digest})
		}
		return ExitReconcile
	}
	if err := base.Mkdir(hostID, 0700); err != nil {
		return ExitDenied
	}
	root, info, err := app.OpenRuntimeHostPrivateDirectory(base, hostID)
	if err != nil {
		return ExitFailed
	}
	defer root.Close()
	defer func() {
		if err := app.WriteRuntimeHostMarker(root, app.RuntimeHostClosedMarker); err != nil && code == ExitOK {
			code = ExitFailed
		}
	}()
	if err := app.WriteRuntimeHostSelection(root, hostID, current.Selection); err != nil {
		return ExitFailed
	}
	digest, err := app.WriteResidentHostLaunchAttempt(root, current)
	if err != nil {
		return ExitFailed
	}
	if err := lease.RecordOwner(hostID, current.Selection, digest); err != nil {
		return ExitFailed
	}
	if lease.ValidateOwner(hostID, current.Selection, digest) != nil || !hostControlStillBound(control, hostID, info) || !residentSameDirectory(workspace, request.Workspace) || !residentSameDirectory(state, request.StateDir) || ctx.Err() != nil {
		return ExitDenied
	}
	if err := residentWriteFrame(output, residentMessage{Phase: "READY", Nonce: request.Nonce, Digest: digest}); err != nil {
		return ExitFailed
	}
	var goFrame residentMessage
	if err := residentReadFrame(input, &goFrame); err != nil || !residentMessageMatches(goFrame, "GO", request.Nonce, digest) {
		return ExitDenied
	}
	if !residentSameDirectory(workspace, request.Workspace) || !residentSameDirectory(state, request.StateDir) || command.checkSingleHostFirstStart(ctx, "resident-host", control, root, hostID, info) != ExitOK {
		return ExitDenied
	}
	// 在 GO 后、派发标记前，重读审阅配置与原任务；不能把 READY 后的漂移视为已批准。
	cfg, err := command.loadConfig(scope.Workspace, request.ConfigPath, config.Overrides{})
	if err != nil {
		return ExitDenied
	}
	scope.Config = cfg
	current, err = command.previewResidentSelected(ctx, scope, control, request)
	if err != nil || current != request.Attempt {
		return ExitDenied
	}
	if err := lease.ValidateOwner(hostID, current.Selection, digest); err != nil {
		return ExitDenied
	}
	if err := app.RecordResidentHostDispatch(base, root, current, digest); err != nil {
		return ExitReconcile
	}
	if err := residentWriteFrame(output, residentMessage{Phase: "ACK", Nonce: request.Nonce, Digest: digest}); err != nil {
		return ExitReconcile
	}
	_ = output.Close()
	_ = input.Close()
	_ = workspace.Close()
	_ = state.Close()
	// 原准入与身份全部确认后才加载本机凭据；不接受前端或父进程携带的授权句柄。
	if current.PilotDigest == "" {
		app.LoadLocalCredentials()
	}
	runCtx, cancel := context.WithCancel(ctx)
	watcherDone := make(chan struct{})
	go func() {
		defer close(watcherDone)
		watchHostControl(runCtx, cancel, control, root, hostID, info)
	}()
	defer func() { cancel(); <-watcherDone }()
	if lease.ValidateOwner(hostID, current.Selection, digest) != nil || app.VerifyResidentHostDispatch(base, root, current, digest) != nil {
		return ExitReconcile
	}
	if command.checkSingleHostFirstStart(runCtx, "resident-host", control, root, hostID, info) != ExitOK {
		return ExitCancelled
	}
	selection := current.Selection
	var view app.TaskView
	var runErr error
	if current.PilotDigest != "" {
		view, runErr = command.Service.StartResidentMiniMaxPilotWorkerV1(runCtx, scope, control, lease, base, root, current, digest, request.CredentialFile)
	} else {
		view, runErr = command.Service.StartManualHostPreparedTaskWithLaunchRecord(runCtx, scope, selection.Task,
			app.PreparedTaskFirstStartOptions{Revision: selection.Revision, WorkflowID: app.WorkflowID(selection.Workflow), DefinitionRevision: selection.DefinitionRevision}, hostID)
	}

	code = command.reportTaskExecution("resident-host", false, view, runErr)
	if err := app.WriteResidentHostResult(base, root, current, digest, code); err != nil && code == ExitOK {
		return ExitFailed
	}
	return code
}

func (command Command) previewResidentSelected(ctx context.Context, scope app.TaskScope, control app.RuntimeHostControlScope, r residentStartRequest) (app.ResidentHostLaunchAttempt, error) {
	if r.Attempt.PilotDigest != "" {
		return command.Service.PreviewResidentMiniMaxPilotLaunchV1(ctx, scope, control, r.Attempt.HostID, r.Attempt.Selection, r.Attempt.PilotDigest, r.CredentialFile)
	}
	if r.CredentialFile != "" {
		return app.ResidentHostLaunchAttempt{}, app.ErrTaskConflict
	}
	return command.Service.PreviewResidentHostLaunch(ctx, scope, control, r.Attempt.HostID, r.Attempt.Selection)
}

func (command Command) runtimeHostResidentMiniMaxCommand(ctx context.Context, kind string, args []string) int {
	if kind == "minimax-start" {
		return command.runtimeHostResidentStartSelected(ctx, args, true)
	}
	flags := command.appFlags("runtime-host service "+kind, "Usage: cairn runtime-host service "+kind+" [flags] [task]")
	probe := kind == "minimax-probe" || kind == "minimax-probe-review"
	var credential, digest string
	var rev, defRev *uint64
	var wid *string
	if kind == "minimax-probe" {
		flags.StringVar(&digest, "provider-review-digest", "", "exact provider review digest")
	}
	if !probe {
		flags.StringVar(&credential, "credential-file", "", "explicit private credential file")
		rev = flags.Uint64("revision", 0, "task revision")
		wid = flags.String("workflow-id", "", "workflow ID")
		defRev = flags.Uint64("definition-revision", 0, "definition revision")
	}
	if kind == "minimax-reserve" {
		flags.StringVar(&digest, "pilot-digest", "", "exact pilot review digest")
	}
	argc := 1
	if probe {
		argc = 0
	}
	if !flags.parse(args, argc) {
		return ExitUsage
	}
	control, err := app.ResolveRuntimeHostControlScope(flags.workspace, flags.stateDir)
	if err != nil {
		return ExitUsage
	}
	conf, err := residentConfigPath(flags.configPath)
	if err != nil {
		return ExitUsage
	}
	flags.workspace, flags.stateDir, flags.configPath = control.Workspace, control.StateDir, conf
	scope, err := command.taskScope(flags)
	if err != nil {
		return ExitUsage
	}
	var value any
	if probe {
		if kind == "minimax-probe-review" {
			value, err = app.ReviewResidentMiniMaxProviderV1(scope)
		} else {
			value, err = command.Service.ProbeResidentMiniMaxProviderV1(ctx, scope, digest)
		}
	} else {
		selection := app.RuntimeHostSelectedTask{Task: app.TaskID(flags.Arg(0)), Revision: *rev, Workflow: *wid, DefinitionRevision: *defRev}
		if kind == "minimax-review" {
			value, err = command.Service.ReviewResidentMiniMaxPilotV1(ctx, scope, selection, credential)
		} else {
			value, err = command.Service.ReserveResidentMiniMaxPilotV1(ctx, scope, selection, credential, digest)
		}
	}
	if err != nil {
		fmt.Fprintln(command.Stderr, "resident MiniMax pilot refused or unconfirmed")
		return ExitDenied
	}
	if json.NewEncoder(command.Stdout).Encode(value) != nil {
		return ExitFailed
	}
	return ExitOK
}
