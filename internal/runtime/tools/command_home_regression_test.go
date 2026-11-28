//go:build darwin || linux

// command_home_regression_test.go 用真实的 go 工具链锁定受控 HOME 的用途。命令环境没有
// HOME 时 go 的模块索引会把主模块当成不可变内容、只按路径缓存文件清单，首次索引之后
// 新增的测试文件被静默忽略，go test 仍报通过；共用构建缓存的验证命令因此会拿到假的
// 通过结果。
// Author: fxbin
package tools

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fxbin/cairn/internal/contract"
)

// addedFailingGoTestMarker 是新增测试必然失败时输出的标记：输出里出现它，说明这个
// 测试文件真的被 go 发现并执行了。
const addedFailingGoTestMarker = "ADDED_TEST_WAS_EXECUTED"

// addedFailingGoTestForTest 是在工作区里新增的、必然失败的测试文件。
const addedFailingGoTestForTest = `package m

import "testing"

func TestAdded(t *testing.T) { t.Fatal("` + addedFailingGoTestMarker + `") }
`

// goToolchainForTest 返回 go 二进制的路径；当前环境没有 go 时跳过用例。
func goToolchainForTest(t *testing.T) string {
	t.Helper()
	goBinary, err := exec.LookPath("go")
	if err != nil {
		t.Skip("当前环境没有 go 工具链，无法验证模块索引的失效行为")
	}
	return goBinary
}

// writeIndexedGoModuleForTest 写入一个只有一个通过测试的最小模块。
func writeIndexedGoModuleForTest(t *testing.T, root string) {
	t.Helper()
	files := map[string]string{
		"go.mod":    "module example.test/indexed\n\ngo 1.24\n",
		"a.go":      "package m\n\nfunc F() int { return 1 }\n",
		"a_test.go": "package m\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) { _ = F() }\n",
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// TestExecCommandSeesGoTestFileAddedAfterFirstVerification 验证共用构建缓存时，首次
// 验证之后新增的失败测试必须被执行。直接新增文件与删除模块目录后重建是同一条路径的
// 两种形态，都要看到新增的测试并让它失败。
func TestExecCommandSeesGoTestFileAddedAfterFirstVerification(t *testing.T) {
	goBinary := goToolchainForTest(t)
	for _, test := range []struct {
		name     string
		recreate bool
	}{
		{name: "直接新增测试文件"},
		{name: "删除模块目录后重建"},
	} {
		t.Run(test.name, func(t *testing.T) {
			workspace, err := NewWorkspace(t.TempDir(), nil, 1024, 100, 4096)
			if err != nil {
				t.Fatal(err)
			}
			module := filepath.Join(workspace.Root, "module")
			if err := os.Mkdir(module, 0o700); err != nil {
				t.Fatal(err)
			}
			writeIndexedGoModuleForTest(t, module)
			// 白名单与命令环境是仓库端到端夹具验证命令的同一写法：显式 GOCACHE，不含 HOME。
			// 超时与输出上限按应用层冻结验证命令时的取值显式给出，零值会被参数校验拒绝。
			tool := ExecCommand{Workspace: workspace, EnvAllow: map[string]struct{}{
				"PATH": {}, "GOCACHE": {}, "GOENV": {}, "GOPROXY": {}, "GOSUMDB": {}, "GOTOOLCHAIN": {}, "CGO_ENABLED": {},
			}}
			arguments, err := json.Marshal(ExecArguments{
				Argv: []string{goBinary, "test", "-count=1", "./..."}, CWD: "module", TimeoutMS: 120_000, MaxOutputBytes: 262_144,
				Env: map[string]string{
					"GOCACHE": t.TempDir(), "GOENV": "off", "GOPROXY": "off", "GOSUMDB": "off", "GOTOOLCHAIN": "local", "CGO_ENABLED": "0",
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			run := func() contract.ToolResult { return tool.Execute(context.Background(), arguments) }
			if first := run(); !first.OK || first.Code != "ok" {
				t.Fatalf("首次验证没有通过: %#v", first)
			}
			if test.recreate {
				if err := os.RemoveAll(module); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(module, 0o700); err != nil {
					t.Fatal(err)
				}
				writeIndexedGoModuleForTest(t, module)
			}
			if err := os.WriteFile(filepath.Join(module, "added_test.go"), []byte(addedFailingGoTestForTest), 0o600); err != nil {
				t.Fatal(err)
			}
			second := run()
			var data struct {
				ExitCode int    `json:"exit_code"`
				Stdout   string `json:"stdout"`
			}
			if err := json.Unmarshal(second.Data, &data); err != nil {
				t.Fatal(err)
			}
			if second.OK || second.Code != "nonzero_exit" || !strings.Contains(data.Stdout, addedFailingGoTestMarker) {
				t.Fatalf("新增的失败测试没有被执行，验证仍然通过: ok=%t code=%s exit=%d stdout=%q", second.OK, second.Code, data.ExitCode, data.Stdout)
			}
		})
	}
}
