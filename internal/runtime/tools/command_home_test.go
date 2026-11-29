//go:build darwin || linux

// command_home_test.go 锁定命令子进程拿到的是 Cairn 拥有的受控 HOME，而不是没有 HOME。
// 没有 HOME 时部分工具链会给出不完整的结果（go 会沿用主模块的旧文件清单），依赖主目录
// 的工具行为也不确定；受控 HOME 必须是临时根下的私有目录、在原生沙箱里可写、位置永远
// 在工作区之外，并且不覆盖用户显式设置的 HOME。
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
	releaseCommandHomes()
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

// assertPrivateDirectoryForTest 断言 path 是一个存在的 0700 目录。
func assertPrivateDirectoryForTest(t *testing.T, path string) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
		t.Fatalf("%q 不是 0700 的目录: info=%v err=%v", path, info, err)
	}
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
	// 回退目录按选定的位置登记并在进程内复用；先回收，让本用例看到的目录是在当前环境下新建的。
	releaseCommandHomes()
	tool := ExecCommand{Workspace: workspace, EnvAllow: map[string]struct{}{}}
	home := homeSeenByForTest(t, tool, nil)
	if home == "" || home == hostHome {
		t.Fatalf("命令没有拿到受控 HOME: %q", home)
	}
	if directory := filepath.Dir(filepath.Clean(home)); directory != filepath.Clean(os.TempDir()) {
		t.Fatalf("受控 HOME %q 不在当前进程的临时目录 %q 下", home, os.TempDir())
	}
	assertPrivateDirectoryForTest(t, home)
	if again := homeSeenByForTest(t, tool, nil); again != home {
		t.Fatalf("同一进程的受控 HOME 不稳定: %q 与 %q", home, again)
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
	// 显式优先：白名单允许 HOME 时，命令里设置的值与从进程继承的值用两个不同的目录，
	// 才能区分两者各自生效。
	inherited, overridden := t.TempDir(), t.TempDir()
	if err := os.Setenv("HOME", inherited); err != nil {
		t.Fatal(err)
	}
	explicit := ExecCommand{Workspace: workspace, EnvAllow: map[string]struct{}{"HOME": {}}}
	if got := homeSeenByForTest(t, explicit, map[string]string{"HOME": overridden}); got != overridden {
		t.Fatalf("命令里设置的 HOME 没有生效: %q", got)
	}
	if got := homeSeenByForTest(t, explicit, nil); got != inherited {
		t.Fatalf("白名单继承的 HOME 没有生效: %q", got)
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
	releaseCommandHomes()
	tool := ExecCommand{Workspace: workspace, HostConfined: true}
	arguments, err := json.Marshal(ExecArguments{Argv: []string{"/bin/sh", "-c", `printf sandbox-ok > "$HOME/probe.txt" && cat "$HOME/probe.txt"`}, TimeoutMS: 10_000, MaxOutputBytes: 4096})
	if err != nil {
		t.Fatal(err)
	}
	result := tool.Execute(context.Background(), arguments)
	var data struct {
		Backend string `json:"backend"`
		Stdout  string `json:"stdout"`
	}
	if err := json.Unmarshal(result.Data, &data); err != nil {
		t.Fatalf("只读档下受控 HOME 不可写: %#v", result)
	}
	if !result.OK || result.Code != "ok" || data.Backend != string(ExecBackendSeatbeltHost) || !strings.Contains(data.Stdout, "sandbox-ok") {
		t.Fatalf("原生沙箱的只读档下受控 HOME 不可写: ok=%t code=%s backend=%q stdout=%q", result.OK, result.Code, data.Backend, data.Stdout)
	}
}

// TestExecCommandKeepsControlledHomeOutsideWorkspace 验证进程的临时目录落在工作区之内
// 时，受控 HOME 改用平台固定的临时根：它永远不能成为工作区内容，否则会进入漂移观察
// 与验证视野。
func TestExecCommandKeepsControlledHomeOutsideWorkspace(t *testing.T) {
	fixed, _ := sandboxTempLayout()
	if len(fixed) == 0 {
		t.Skip("当前平台没有固定的可写临时根")
	}
	workspace, err := NewWorkspace(t.TempDir(), nil, 1024, 100, 4096)
	if err != nil {
		t.Fatal(err)
	}
	nested := filepath.Join(workspace.Root, "tmp")
	if err := os.Mkdir(nested, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", nested)
	releaseCommandHomes()
	home := homeSeenByForTest(t, ExecCommand{Workspace: workspace, EnvAllow: map[string]struct{}{}}, nil)
	if home == "" || pathWithin(home, workspace.Root) {
		t.Fatalf("受控 HOME %q 为空或落在工作区 %q 之内", home, workspace.Root)
	}
	if parent := filepath.Dir(filepath.Clean(home)); parent != filepath.Clean(fixed[0]) {
		t.Fatalf("受控 HOME %q 不在平台固定的临时根 %q 下", home, fixed[0])
	}
}

// TestCommandHomeBaseFor 验证受控 HOME 位置选择的每条规则，包括用符号链接拼写的临时目录
// 不能绕过“不落在工作区之内”的判断。
func TestCommandHomeBaseFor(t *testing.T) {
	root := t.TempDir()
	workspace := filepath.Join(root, "ws")
	nested := filepath.Join(workspace, "tmp")
	for _, path := range []string{workspace, nested} {
		if err := os.MkdirAll(path, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	// alias 指向工作区：经它拼出的临时目录在工作区之内，但字面上看不出来。
	alias := filepath.Join(root, "alias")
	if err := os.Symlink(workspace, alias); err != nil {
		t.Fatal(err)
	}
	// fixedAlias 同样指向工作区，用来核对固定临时根那条路径。
	fixedAlias := filepath.Join(root, "fixed-alias")
	if err := os.Symlink(workspace, fixedAlias); err != nil {
		t.Fatal(err)
	}
	fixed := []string{filepath.Join(root, "fixed-root")}
	if err := os.Mkdir(fixed[0], 0o700); err != nil {
		t.Fatal(err)
	}
	provided := []string{filepath.Join(root, "sandbox-dev")}
	for _, test := range []struct {
		name        string
		tempDir     string
		workspace   string
		fixed       []string
		provided    []string
		want        string
		description string
	}{
		{name: "临时目录可用", tempDir: root, workspace: workspace, fixed: fixed, want: root, description: "原样使用进程的临时目录"},
		{name: "临时目录为空", tempDir: "", workspace: workspace, fixed: fixed, want: fixed[0], description: "没有临时目录就退回到固定临时根"},
		{name: "临时目录解析不了且不在工作区内", tempDir: filepath.Join(root, "missing-tmp"), workspace: workspace, fixed: fixed, want: filepath.Join(root, "missing-tmp"), description: "解析失败按原样比较，不在工作区内就照常使用"},
		{name: "临时目录在工作区之内", tempDir: nested, workspace: workspace, fixed: fixed, want: fixed[0], description: "退回到第一个固定临时根"},
		{name: "经符号链接落工作区之内", tempDir: filepath.Join(alias, "tmp"), workspace: workspace, fixed: fixed, want: fixed[0], description: "按真实路径比较，符号链接拼写不能绕过"},
		{name: "临时目录在沙箱自建的路径下", tempDir: filepath.Join(provided[0], "shm"), workspace: workspace, fixed: fixed, provided: provided, want: fixed[0], description: "沙箱里看不到宿主的同名路径，不用它"},
		{name: "临时目录是相对路径", tempDir: "relative", workspace: workspace, fixed: fixed, want: fixed[0], description: "不是绝对路径就不用"},
		{name: "固定临时根在工作区之内", tempDir: filepath.Join(provided[0], "shm"), workspace: fixed[0], fixed: fixed, provided: provided, want: "", description: "退回去的位置也不能落在工作区之内"},
		{name: "固定临时根经符号链接落工作区之内", tempDir: filepath.Join(provided[0], "shm"), workspace: workspace, fixed: []string{fixedAlias}, provided: provided, want: "", description: "固定临时根同样按真实路径比较"},
		{name: "固定临时根在沙箱自建的路径下", tempDir: filepath.Join(provided[0], "shm"), workspace: workspace, fixed: []string{filepath.Join(provided[0], "root")}, provided: provided, want: "", description: "两条路径的核对口径一致"},
		{name: "固定临时根解析不了", tempDir: filepath.Join(provided[0], "shm"), workspace: workspace, fixed: []string{filepath.Join(root, "missing-fixed")}, provided: provided, want: filepath.Join(root, "missing-fixed"), description: "解析失败按原样比较，之后的创建会明确失败"},
		{name: "工作区是文件系统根", tempDir: root, workspace: "/", fixed: fixed, want: "", description: "任何位置都在工作区之内，不提供"},
		{name: "没有固定临时根", tempDir: nested, workspace: workspace, want: "", description: "本平台不提供受控 HOME"},
		{name: "没有工作区", tempDir: nested, workspace: "", fixed: fixed, want: nested, description: "没有工作区就没有落入工作区的问题"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := commandHomeBaseFor(test.tempDir, test.workspace, test.fixed, test.provided, resolveSandboxDir); got != test.want {
				t.Fatalf("%s：得到 %q，期望 %q", test.description, got, test.want)
			}
		})
	}
}

// TestProcessCommandHomeDoesNotReuseDirectoryInsideCallerWorkspace 验证进程级回退按
// 选定的位置登记目录：后来者的工作区如果包含先前建目录的位置，它拿不到那个目录，
// 而是为自己的工作区另选位置。受控 HOME 永远不能成为调用者工作区的内容。
func TestProcessCommandHomeDoesNotReuseDirectoryInsideCallerWorkspace(t *testing.T) {
	fixed, _ := sandboxTempLayout()
	if len(fixed) == 0 {
		t.Skip("当前平台没有固定的可写临时根")
	}
	releaseCommandHomes()
	// 进程的临时目录在 caller 之外：第一个调用者拿到它下面的回退目录。
	tempDir := t.TempDir()
	t.Setenv("TMPDIR", tempDir)
	first, err := processCommandHome(t.TempDir())
	if err != nil || first == "" || filepath.Dir(filepath.Clean(first)) != filepath.Clean(tempDir) {
		t.Fatalf("第一个调用者没有拿到临时目录下的回退目录: %q %v", first, err)
	}
	// 进程的临时目录落进 caller 的工作区：caller 不能复用 first，改用固定的临时根。
	caller := t.TempDir()
	nested := filepath.Join(caller, "tmp")
	if err := os.Mkdir(nested, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", nested)
	second, err := processCommandHome(caller)
	if err != nil || second == "" || second == first || pathWithin(second, caller) {
		t.Fatalf("后来的调用者复用了落在自己工作区之内的目录: %q（先前 %q），%v", second, first, err)
	}
	if parent := filepath.Dir(filepath.Clean(second)); parent != filepath.Clean(fixed[0]) {
		t.Fatalf("回退目录 %q 不在平台固定的临时根 %q 下", second, fixed[0])
	}
	// 同一个位置仍然复用，不会每次调用都新建目录。
	again, err := processCommandHome(caller)
	if err != nil || again != second {
		t.Fatalf("同一位置的回退目录不稳定: %q 与 %q，%v", second, again, err)
	}
	// 临时目录不在其工作区内的调用者，照常拿到临时目录下的位置，不受上一个调用者影响。
	otherWorkspace := t.TempDir()
	other, err := processCommandHome(otherWorkspace)
	if err != nil || other == "" || pathWithin(other, otherWorkspace) || filepath.Dir(filepath.Clean(other)) != filepath.Clean(nested) {
		t.Fatalf("其他调用者没有拿到自己工作区之外的回退目录: %q，%v", other, err)
	}
}

// TestCommandHomeIsCreatedOnFirstUseAndReleased 验证装配拥有的受控 HOME 只选定位置、
// 在第一次使用时才创建，释放后删除；被外部删除或已释放后再使用都失败关闭。
func TestCommandHomeIsCreatedOnFirstUseAndReleased(t *testing.T) {
	base := t.TempDir()
	t.Setenv("TMPDIR", base)
	home := NewCommandHome(t.TempDir())
	if home == nil {
		t.Fatal("当前平台没有提供受控 HOME 的位置")
	}
	if entries, _ := os.ReadDir(base); len(entries) != 0 {
		t.Fatalf("选定位置时就创建了目录: %v", entries)
	}
	first, err := home.Ensure()
	if err != nil || first == "" {
		t.Fatalf("首次使用没有创建目录: %q %v", first, err)
	}
	assertPrivateDirectoryForTest(t, first)
	if again, err := home.Ensure(); err != nil || again != first {
		t.Fatalf("重复使用返回了不同的目录: %q 与 %q，%v", first, again, err)
	}
	if err := os.RemoveAll(first); err != nil {
		t.Fatal(err)
	}
	if _, err := home.Ensure(); err == nil || !strings.Contains(err.Error(), "no longer available") {
		t.Fatalf("目录被外部删除后没有失败关闭: %v", err)
	}
	if err := home.Release(); err != nil {
		t.Fatalf("释放: %v", err)
	}
	if _, err := home.Ensure(); err == nil || !strings.Contains(err.Error(), "released") {
		t.Fatalf("释放后没有失败关闭: %v", err)
	}
	// 尚未创建就释放：不产生任何东西，也不报错。
	fresh := NewCommandHome(t.TempDir())
	if err := fresh.Release(); err != nil {
		t.Fatalf("释放尚未创建的目录: %v", err)
	}
	if entries, _ := os.ReadDir(base); len(entries) != 0 {
		t.Fatalf("释放后留下了目录: %v", entries)
	}
	// 没有选定位置的零值等同于不提供：不能绕过位置规则直接用系统临时目录。
	if dir, err := (&CommandHome{}).Ensure(); dir != "" || err != nil {
		t.Fatalf("零值的 CommandHome 绕过了位置规则: %q %v", dir, err)
	}
	if entries, _ := os.ReadDir(base); len(entries) != 0 {
		t.Fatalf("零值使用后留下了目录: %v", entries)
	}
}
