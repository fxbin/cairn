//go:build darwin || linux

// command_home_test.go 锁定命令子进程拿到的是 Cairn 拥有的受控 HOME，而不是没有 HOME。
// 没有 HOME 时部分工具链会给出不完整的结果（go 会沿用主模块的旧文件清单），依赖主目录
// 的工具行为也不确定；受控 HOME 必须是临时根下的私有目录、在原生沙箱里可写，并且不
// 覆盖用户显式设置的 HOME。
// Author: fxbin
package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestMain 在包内全部用例结束后回收经回退创建的受控 HOME，不给系统临时目录留垃圾。
func TestMain(m *testing.M) {
	code := m.Run()
	ReleaseCommandHomes()
	os.Exit(code)
}

// homeProbeArgumentsForTest 是一条只打印 HOME 的探测命令的参数。
func homeProbeArgumentsForTest(t *testing.T, env map[string]string) json.RawMessage {
	t.Helper()
	arguments, err := json.Marshal(ExecArguments{Argv: []string{"/bin/sh", "-c", `printf %s "$HOME"`}, TimeoutMS: 10_000, MaxOutputBytes: 4096, Env: env})
	if err != nil {
		t.Fatal(err)
	}
	return arguments
}

// homeSeenByForTest 执行探测命令并返回命令看到的主目录。
func homeSeenByForTest(t *testing.T, tool ExecCommand, env map[string]string) string {
	t.Helper()
	result := tool.Execute(context.Background(), homeProbeArgumentsForTest(t, env))
	if !result.OK || result.Code != "ok" {
		t.Fatalf("探测 HOME 的命令失败: %#v", result)
	}
	var data struct {
		Stdout string `json:"stdout"`
	}
	if err := json.Unmarshal(result.Data, &data); err != nil {
		t.Fatal(err)
	}
	return data.Stdout
}

// TestExecCommandProvidesControlledHome 验证命令子进程拿到的是 Cairn 拥有的受控 HOME：
// 它是当前进程临时目录下的私有目录，不是宿主 HOME；用户放进白名单或在命令里设置的
// HOME 原样生效，不会被覆盖。
func TestExecCommandProvidesControlledHome(t *testing.T) {
	hostHome := t.TempDir()
	t.Setenv("HOME", hostHome)
	workspace, err := NewWorkspace(t.TempDir(), nil, 1024, 100, 4096)
	if err != nil {
		t.Fatal(err)
	}
	tool := ExecCommand{Workspace: workspace, EnvAllow: map[string]struct{}{}}
	home := homeSeenByForTest(t, tool, nil)
	if home == "" || home == hostHome {
		t.Fatalf("命令没有拿到受控 HOME: %q", home)
	}
	if directory := filepath.Dir(filepath.Clean(home)); directory != filepath.Clean(os.TempDir()) {
		t.Fatalf("受控 HOME %q 不在当前进程的临时目录 %q 下", home, os.TempDir())
	}
	info, err := os.Stat(home)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
		t.Fatalf("受控 HOME 不是 0700 的目录: info=%v err=%v", info, err)
	}
	if again := homeSeenByForTest(t, tool, nil); again != home {
		t.Fatalf("同一工具实例的受控 HOME 不稳定: %q 与 %q", home, again)
	}
	otherWorkspace, err := NewWorkspace(t.TempDir(), nil, 1024, 100, 4096)
	if err != nil {
		t.Fatal(err)
	}
	other := ExecCommand{Workspace: otherWorkspace, EnvAllow: map[string]struct{}{}}
	if otherHome := homeSeenByForTest(t, other, nil); otherHome == home {
		t.Fatalf("不同工作区共用了受控 HOME %q", home)
	}
	// 进程环境里根本没有 HOME 时同样提供。
	previous, existed := os.LookupEnv("HOME")
	if err := os.Unsetenv("HOME"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if existed {
			os.Setenv("HOME", previous)
		}
	})
	if absent := homeSeenByForTest(t, tool, nil); absent != home {
		t.Fatalf("进程没有 HOME 时受控 HOME 发生变化: %q 与 %q", home, absent)
	}
	// 显式优先：白名单允许 HOME 时，命令里设置的值与从进程继承的值都原样生效。
	if err := os.Setenv("HOME", hostHome); err != nil {
		t.Fatal(err)
	}
	explicit := ExecCommand{Workspace: workspace, EnvAllow: map[string]struct{}{"HOME": {}}}
	if got := homeSeenByForTest(t, explicit, map[string]string{"HOME": hostHome}); got != hostHome {
		t.Fatalf("命令里设置的 HOME 被覆盖: %q", got)
	}
	if got := homeSeenByForTest(t, explicit, nil); got != hostHome {
		t.Fatalf("白名单继承的 HOME 被覆盖: %q", got)
	}
}

// TestExecCommandControlledHomeIsWritableInSandbox 验证原生沙箱下受控 HOME 可写：它
// 位于始终可写的临时根，只读档也不例外；否则依赖主目录的工具会在沙箱里失败。
func TestExecCommandControlledHomeIsWritableInSandbox(t *testing.T) {
	if !OSSandboxAvailable() {
		t.Skip("当前平台没有 OS 沙箱")
	}
	workspace, err := NewWorkspace(t.TempDir(), nil, 1024, 100, 4096)
	if err != nil {
		t.Fatal(err)
	}
	// 只读档下，覆盖工作区的临时目录按设计在启动前失败关闭。把 TMPDIR 指到一个与工作区
	// 并列的专用目录：受控 HOME 落在独立的可写临时根下，用例的前提在两种临时目录模式下
	// 都成立。
	t.Setenv("TMPDIR", t.TempDir())
	tool := ExecCommand{Workspace: workspace, HostConfined: true}
	arguments, err := json.Marshal(ExecArguments{Argv: []string{"/bin/sh", "-c", `printf sandbox-ok > "$HOME/probe.txt" && cat "$HOME/probe.txt"`}, TimeoutMS: 10_000, MaxOutputBytes: 4096})
	if err != nil {
		t.Fatal(err)
	}
	result := tool.Execute(context.Background(), arguments)
	if !result.OK || result.Code != "ok" || !strings.Contains(result.Preview, "sandbox-ok") {
		t.Fatalf("只读档下受控 HOME 不可写: %#v", result)
	}
}
