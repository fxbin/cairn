//go:build darwin || linux

// verification_environment_test.go 锁定固定验证命令启动前的环境核对：验证命令拿不到
// 可用的主目录时不启动并返回可诊断的错误；显式 HOME 与 Docker 后端照常放行，但显式
// 设置成空值等于没有主目录；同一配置下普通命令的行为不变。
// Author: fxbin
package tools

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fxbin/cairn/internal/ports"
)

// rootWorkspaceForTest 返回以文件系统根为工作区的视图：任何位置都落在它之内，平台固定
// 的临时根也不可用，用来构造“没有任何受控位置”的极端配置。
func rootWorkspaceForTest(t *testing.T) Workspace {
	t.Helper()
	workspace, err := NewWorkspace(string(filepath.Separator), nil, 1024, 100, 4096)
	if err != nil {
		t.Skipf("当前平台不支持以文件系统根作为工作区: %v", err)
	}
	return workspace
}

// verificationEnvironmentReason 以 exec_command 做一次环境核对，失败时返回错误里的
// 原因文本，放行时返回空串。
func verificationEnvironmentReason(t *testing.T, registry *Registry, arguments json.RawMessage) string {
	t.Helper()
	err := registry.VerificationEnvironmentReady(context.Background(), "exec_command", arguments)
	if err == nil {
		return ""
	}
	var environment *ports.VerificationEnvironmentError
	if !errors.As(err, &environment) {
		t.Fatalf("核对失败必须保留环境错误的类型，实际为 %T: %v", err, err)
	}
	return environment.Reason
}

// TestRegistryVerificationEnvironmentReady 验证固定验证命令的环境核对：常规配置、
// 非空的显式 HOME、Docker 后端都放行；显式 HOME 为空值、受控 HOME 被释放或根本
// 没有任何可用位置时返回可诊断的错误。其它工具、未注册的名称与不合法的参数不做核对。
func TestRegistryVerificationEnvironmentReady(t *testing.T) {
	ctx := context.Background()
	trueArguments := commandArgumentsForTest(t, ExecArguments{Argv: []string{"/bin/true"}})
	workspace, err := NewWorkspace(t.TempDir(), nil, 1024, 100, 4096)
	if err != nil {
		t.Fatal(err)
	}
	static, err := NewRegistry(ExecCommand{Workspace: workspace}, ListFiles{Workspace: workspace})
	if err != nil {
		t.Fatal(err)
	}
	if err := static.VerificationEnvironmentReady(ctx, "exec_command", trueArguments); err != nil {
		t.Fatalf("受控 HOME 可用时核对不应失败: %v", err)
	}
	for _, name := range []string{"list_files", "unknown"} {
		if err := static.VerificationEnvironmentReady(ctx, name, trueArguments); err != nil {
			t.Fatalf("工具 %q 没有环境要求: %v", name, err)
		}
	}
	if err := static.VerificationEnvironmentReady(ctx, "exec_command", json.RawMessage(`{not json`)); err != nil {
		t.Fatalf("参数不合法应交由执行阶段报告: %v", err)
	}

	// 以文件系统根为工作区时没有任何受控位置，以下用例据此区分“显式 HOME”与“受控 HOME”。
	root := rootWorkspaceForTest(t)
	t.Run("Docker 后端不依赖宿主侧主目录", func(t *testing.T) {
		docker, err := NewRegistry(ExecCommand{Workspace: root, Backend: ExecBackendDocker, DockerImage: "alpine:3.21", DockerMaxPIDs: 37})
		if err != nil {
			t.Fatal(err)
		}
		if reason := verificationEnvironmentReason(t, docker, trueArguments); reason != "" {
			t.Fatalf("Docker 后端不应依赖受控 HOME: %s", reason)
		}
	})
	t.Run("非空的显式 HOME 原样生效", func(t *testing.T) {
		explicit, err := NewRegistry(ExecCommand{Workspace: root, EnvAllow: map[string]struct{}{"HOME": {}}, EnvResolver: fixedCredentials(map[string]string{"build_home_credential": "/home-of-build"})})
		if err != nil {
			t.Fatal(err)
		}
		t.Setenv("HOME", t.TempDir())
		for _, test := range []struct {
			name      string
			arguments json.RawMessage
		}{
			{name: "白名单继承", arguments: trueArguments},
			{name: "命令里设置", arguments: commandArgumentsForTest(t, ExecArguments{Argv: []string{"/bin/true"}, Env: map[string]string{"HOME": "/explicit-home"}})},
			{name: "凭证引用", arguments: commandArgumentsForTest(t, ExecArguments{Argv: []string{"/bin/true"}, EnvRefs: map[string]string{"HOME": "build_home_credential"}})},
		} {
			if reason := verificationEnvironmentReason(t, explicit, test.arguments); reason != "" {
				t.Fatalf("%s 提供的 HOME 应当放行: %s", test.name, reason)
			}
		}
	})
	t.Run("显式 HOME 为空值时失败关闭", func(t *testing.T) {
		explicit, err := NewRegistry(ExecCommand{Workspace: root, EnvAllow: map[string]struct{}{"HOME": {}}, EnvResolver: fixedCredentials(map[string]string{"empty_home_credential": ""})})
		if err != nil {
			t.Fatal(err)
		}
		// 进程里的 HOME 被置成空值时，白名单会把这个空值原样传给命令。
		t.Setenv("HOME", "")
		for _, test := range []struct {
			name      string
			arguments json.RawMessage
		}{
			{name: "命令里置空", arguments: commandArgumentsForTest(t, ExecArguments{Argv: []string{"/bin/true"}, Env: map[string]string{"HOME": ""}})},
			{name: "凭证引用取值为空", arguments: commandArgumentsForTest(t, ExecArguments{Argv: []string{"/bin/true"}, EnvRefs: map[string]string{"HOME": "empty_home_credential"}})},
			{name: "白名单继承到空值", arguments: trueArguments},
		} {
			reason := verificationEnvironmentReason(t, explicit, test.arguments)
			if !strings.Contains(reason, "empty value") {
				t.Fatalf("%s 让命令拿不到主目录时核对应失败并说明原因: %q", test.name, reason)
			}
		}
	})
	t.Run("凭证引用不存在时交由执行阶段报告", func(t *testing.T) {
		explicit, err := NewRegistry(ExecCommand{Workspace: root, EnvResolver: fixedCredentials(map[string]string{})})
		if err != nil {
			t.Fatal(err)
		}
		referenced := commandArgumentsForTest(t, ExecArguments{Argv: []string{"/bin/true"}, EnvRefs: map[string]string{"HOME": "missing_credential"}})
		if reason := verificationEnvironmentReason(t, explicit, referenced); reason != "" {
			t.Fatalf("参数问题应交由执行阶段报告: %s", reason)
		}
	})
	t.Run("受控 HOME 已释放", func(t *testing.T) {
		released := NewCommandHome(t.TempDir())
		if err := released.Release(); err != nil {
			t.Fatal(err)
		}
		unavailable, err := NewRegistry(ExecCommand{Workspace: workspace, Home: released})
		if err != nil {
			t.Fatal(err)
		}
		if reason := verificationEnvironmentReason(t, unavailable, trueArguments); !strings.Contains(reason, "released") {
			t.Fatalf("受控 HOME 已释放时核对应失败并说明原因: %q", reason)
		}
	})
	t.Run("没有任何可用位置", func(t *testing.T) {
		nowhere, err := NewRegistry(ExecCommand{Workspace: root})
		if err != nil {
			t.Fatal(err)
		}
		if reason := verificationEnvironmentReason(t, nowhere, trueArguments); !strings.Contains(reason, "no controlled HOME") {
			t.Fatalf("没有任何可用位置时核对应失败并说明原因: %q", reason)
		}
	})
}

// TestOrdinaryCommandKeepsRunningWithoutControlledHome 锁定失败关闭只作用于固定验证
// 命令：同一配置下普通命令照常执行，拿不到主目录时就和此前一样没有 HOME，显式置空的
// HOME 也原样传给命令。
func TestOrdinaryCommandKeepsRunningWithoutControlledHome(t *testing.T) {
	root := rootWorkspaceForTest(t)
	// 输出 unset 表示 HOME 未设置，set: 表示 HOME 已设置但为空。
	argv := []string{"/bin/sh", "-c", `if [ -z "${HOME+set}" ]; then echo unset; else echo "set:${HOME}"; fi`}
	for _, test := range []struct {
		name     string
		tool     ExecCommand
		env      map[string]string
		expected string
	}{
		{name: "未提供 HOME", tool: ExecCommand{Workspace: root}, expected: "unset"},
		{name: "显式置空 HOME", tool: ExecCommand{Workspace: root, EnvAllow: map[string]struct{}{"HOME": {}}}, env: map[string]string{"HOME": ""}, expected: "set:"},
	} {
		t.Run(test.name, func(t *testing.T) {
			result := test.tool.Execute(context.Background(), commandArgumentsForTest(t, ExecArguments{Argv: argv, Env: test.env}))
			var data struct {
				Stdout string `json:"stdout"`
			}
			if err := json.Unmarshal(result.Data, &data); err != nil {
				t.Fatalf("普通命令失败: %#v", result)
			}
			if !result.OK || result.Code != "ok" || strings.TrimSpace(data.Stdout) != test.expected {
				t.Fatalf("普通命令的环境应保持不变: ok=%t code=%s stdout=%q", result.OK, result.Code, data.Stdout)
			}
		})
	}
}
