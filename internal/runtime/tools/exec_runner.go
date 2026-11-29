// exec_runner.go 定义执行边界策略（Strategy）：host、seatbelt、docker
// 三种 Runner 共享同一 exec_command 合同；ExecCommand 只负责解析与选择。
// 宿主与原生沙箱后端为命令补上 Cairn 拥有的受控 HOME，显式 HOME 优先。
// [INPUT]: 已解析 argv、工作区、白名单、HOME 与诊断运行要求。
// [OUTPUT]: 受控启动和回收。可按工具合同投影已结束的进程输出。
// [POS]: 普通命令、测试与语言诊断共享进程边界。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package tools

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/fxbin/cairn/internal/contract"
)

// ExecRunRequest 是 Runner 的统一执行输入。
type ExecRunRequest struct {
	Arguments        ExecArguments
	WorkingDirectory string
	RelativeCWD      string
	Workspace        Workspace
	EnvAllow         map[string]struct{}
	// HostWrite 供 seatbelt 写档使用。
	HostWrite bool
	// Grace 是取消后的终止宽限。
	Grace time.Duration
	// Home 是装配为命令拥有的受控主目录；为 nil 时宿主与原生沙箱后端按工作区回退创建。
	Home    *CommandHome
	options execRunOptions
}

// execRunOptions 携带内部调用方的环境、挂载权限和结果投影要求。
type execRunOptions struct {
	requireHome       bool
	workspaceReadOnly bool
	format            processOutputFormatter
}

// processOutputFormatter 将已终止的进程事实和合并输出投影为工具结果。
type processOutputFormatter func(execCommandOutput, string, int64) contract.ToolResult

// sandboxTermination 描述 OS 沙箱包装层的取消投递方案。
//
// Linux bubblewrap 不转发信号，自身收到 SIGTERM 会立即退出，并由
// --die-with-parent 的 PR_SET_PDEATHSIG 连带 SIGKILL 内部 workload；若取消仍
// 按进程组投递，TerminateGrace 将没有可等待对象。支持子进程 PID 上报的包装
// 层因此把优雅取消直接作用于内部 workload，包装进程保持存活，直到内部进程
// 退出或宽限期结束后的进程组 SIGKILL 兜底。零值表示该平台沿用进程组语义。
type sandboxTermination struct {
	// childPIDFd 是包装层上报内部 workload PID 的描述符编号。
	childPIDFd int
	// extraFiles 是启动命令时要继承的上报描述符（ExtraFiles 从 fd 3 开始）。
	extraFiles []*os.File
	// afterStart 在进程启动后关闭父进程副本并异步解析上报的 PID。
	afterStart func()
	// graceful 向内部 workload 投递 SIGTERM；返回是否已成功投递。
	graceful func() bool
	// close 释放父进程持有的描述符，用于启动或包装失败路径。
	close func()
}

// ExecRunner 是执行边界策略：准备命令、返回 Result、可选清理。
type ExecRunner interface {
	// ID 返回写入 Journal 的后端标识。
	ID() ExecBackend
	// Run 在已解析工作目录内执行；失败关闭，不跨后端降级。
	Run(ctx context.Context, request ExecRunRequest) contract.ToolResult
}

// HostRunner 直接在宿主机工作区启动 argv（无 OS 沙箱）。
type HostRunner struct{}

// ID 返回 host 后端名。
func (HostRunner) ID() ExecBackend { return ExecBackendHost }

// Run 启动宿主机进程。
func (HostRunner) Run(ctx context.Context, request ExecRunRequest) contract.ToolResult {
	environment, err := commandEnvironment(request)
	if err != nil {
		return contract.ToolFailure("command_home_unavailable", err.Error())
	}
	command := exec.Command(request.Arguments.Argv[0], request.Arguments.Argv[1:]...)
	command.Dir = request.WorkingDirectory
	command.Env = environment
	return runProcess(ctx, request, ExecBackendHost, command, nil, nil)
}

// commandEnvironment 构造宿主与原生沙箱后端的子进程环境：白名单继承与显式覆盖按
// mergedEnvironment 合并；两者都没有给出 HOME 时补上 Cairn 拥有的受控 HOME。用户放进
// 白名单或在命令里设置的 HOME 原样生效，不会被覆盖。
func commandEnvironment(request ExecRunRequest) ([]string, error) {
	environment := mergedEnvironment(request.EnvAllow, request.Arguments.Env)
	requireHome := request.options.requireHome && runtime.GOOS != "windows"
	for _, entry := range environment {
		if value, ok := strings.CutPrefix(entry, commandHomeEnv+"="); ok {
			if requireHome && value == "" {
				return nil, errors.New("diagnostic command requires a non-empty HOME")
			}
			return environment, nil
		}
	}
	dir, err := request.commandHomeDir()
	if err != nil {
		return nil, err
	}
	if dir == "" {
		if requireHome {
			return nil, errors.New("no controlled HOME is available for diagnostic command")
		}
		return environment, nil
	}
	environment = append(environment, commandHomeEnv+"="+dir)
	sort.Strings(environment)
	return environment, nil
}

// commandHomeDir 返回本次命令应使用的受控 HOME，必要时创建目录。没有挂装配目录时走
// 进程级回退；本平台提供不了位置时返回空串、命令保持没有 HOME 的行为。挂有的目录被
// 释放或被外部删除后再使用属于装配生命周期的误用，失败关闭而不是让命令悄悄退回没有
// 主目录。
func (request ExecRunRequest) commandHomeDir() (string, error) {
	if request.Home == nil {
		return processCommandHome(request.Workspace.Root)
	}
	return request.Home.Ensure()
}

// SeatbeltRunner 在宿主机执行并套 OS 约束（macOS Seatbelt / Linux bubblewrap）。
type SeatbeltRunner struct{}

// ID 返回 host+os-sandbox。
func (SeatbeltRunner) ID() ExecBackend { return ExecBackendSeatbeltHost }

// Run 包装 argv 后执行；缺少 OS 沙箱时失败关闭。
func (SeatbeltRunner) Run(ctx context.Context, request ExecRunRequest) contract.ToolResult {
	writeMode := SeatbeltWriteWorkspace
	if !request.HostWrite || request.options.workspaceReadOnly {
		writeMode = SeatbeltWriteNone
	}
	termination, terminationErr := newSandboxTermination()
	if terminationErr != nil {
		return contract.ToolFailure("sandbox_unavailable", terminationErr.Error())
	}
	options := SeatbeltOptions{
		WorkspaceRoot:     request.Workspace.Root,
		WriteMode:         writeMode,
		AllowNetwork:      false,
		WorkspaceReadOnly: request.options.workspaceReadOnly,
	}
	if request.options.format != nil {
		options.RelativeCWD = request.RelativeCWD
	}
	if termination != nil {
		options.ChildPIDFd = termination.childPIDFd
	}
	wrapped, cleanup, err := ConfineArgv(options, request.Arguments.Argv)
	if err != nil {
		if termination != nil {
			termination.close()
		}
		return contract.ToolFailure("sandbox_unavailable", err.Error())
	}
	// 受控 HOME 拿不到时不启动命令：临时 profile 与终止句柄在返回前回收。只有 macOS 的
	// 包装会返回清理函数，bubblewrap 不需要临时文件、返回 nil。
	environment, homeErr := commandEnvironment(request)
	if homeErr != nil {
		if cleanup != nil {
			if cleanupErr := cleanup(); cleanupErr != nil {
				homeErr = fmt.Errorf("%w; %v", homeErr, cleanupErr)
			}
		}
		if termination != nil {
			termination.close()
		}
		return contract.ToolFailure("command_home_unavailable", homeErr.Error())
	}
	command := exec.Command(wrapped[0], wrapped[1:]...)
	command.Dir = request.WorkingDirectory
	command.Env = environment
	if termination != nil {
		command.ExtraFiles = termination.extraFiles
	}
	if cleanup != nil {
		defer func() { _ = cleanup() }()
	}
	return runProcess(ctx, request, ExecBackendSeatbeltHost, command, nil, termination)
}

const (
	dockerRunFailedExit       = 125
	dockerCommandDeniedExit   = 126
	dockerCommandNotFoundExit = 127
)

// isDockerLaunchExit 识别 Docker 自身报告的启动失败退出码。
func isDockerLaunchExit(exit int) bool {
	return exit == dockerRunFailedExit || exit == dockerCommandDeniedExit || exit == dockerCommandNotFoundExit
}

// incompleteCommandPreview 只从已经脱敏的输出提取失败原因。
func incompleteCommandPreview(exit int, redacted string) string {
	preview := fmt.Sprintf("command did not produce a reliable result (exit %d)", exit)
	if output := tailText(redacted, 1024); output != "" {
		preview += ": " + output
	}
	return preview
}

// DockerRunner 在显式镜像容器内执行（无网络、只读根）。
type DockerRunner struct {
	Image       string
	MaxPIDs     int
	Workspace   Workspace
	ContainerID func() string
}

// ID 返回 docker 后端名。
func (DockerRunner) ID() ExecBackend { return ExecBackendDocker }

// Run 构造并启动 docker run；不可用时失败关闭。
func (runner DockerRunner) Run(ctx context.Context, request ExecRunRequest) contract.ToolResult {
	if err := validateDockerImageAndPIDs(runner.Image, runner.MaxPIDs); err != nil {
		return contract.ToolFailure("invalid_backend", err.Error())
	}
	if strings.Contains(runner.Workspace.Root, ",") {
		return contract.ToolFailure("invalid_path", "docker sandbox does not support a workspace path containing a comma")
	}
	dockerBinary, err := exec.LookPath("docker")
	if err != nil {
		return contract.ToolFailure("sandbox_unavailable", fmt.Sprintf("docker sandbox is unavailable: %v", err))
	}
	name := dockerContainerName()
	if runner.ContainerID != nil {
		name = runner.ContainerID()
	}
	command := dockerRunCommand(dockerBinary, runner.Workspace, runner.Image, runner.MaxPIDs, request.Arguments, request.RelativeCWD, name, request.options.workspaceReadOnly)
	return runProcess(ctx, request, ExecBackendDocker, command, func() error {
		return removeDockerContainerByID(dockerBinary, name)
	}, nil)
}

// runnerFor 按后端与是否收紧 host 选择策略；未知后端失败关闭。
func runnerFor(backend ExecBackend, workspace Workspace, hostConfined, hostWrite bool, dockerImage string, dockerMaxPIDs int) (ExecRunner, error) {
	switch backend {
	case ExecBackendHost, ExecBackendSeatbeltHost:
		if hostConfined {
			return SeatbeltRunner{}, nil
		}
		return HostRunner{}, nil
	case ExecBackendDocker:
		return DockerRunner{
			Image:     dockerImage,
			MaxPIDs:   dockerMaxPIDs,
			Workspace: workspace,
			ContainerID: func() string {
				return dockerContainerName()
			},
		}, nil
	default:
		return nil, fmt.Errorf("exec sandbox backend must be host or docker")
	}
}

// runProcess 是 Runner 共享的进程生命周期实现（超时、进程组、清理）。
func runProcess(ctx context.Context, request ExecRunRequest, backend ExecBackend, command *exec.Cmd, cleanup func() error, termination *sandboxTermination) contract.ToolResult {
	return runCommandShared(ctx, request.Arguments, backend, command, cleanup, request.Grace, termination, request.options.format)
}
