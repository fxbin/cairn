// 本文件用真实的 go 工具链回归验证命令路径上的受控 HOME：命令环境没有 HOME 时 go 会沿用
// 首次索引的主模块文件清单，工作区里新增的测试文件从未执行，验证却报通过。
// Author: fxbin
package app

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/ports"
)

// addedGoTestMarker 是新增测试必然失败时输出的标记：运行的事件里出现它，说明这个测试
// 文件真的被验证命令发现并执行了。
const addedGoTestMarker = "ADDED_TEST_WAS_EXECUTED"

// TestVerificationSeesGoTestFileAddedAfterFirstRun 验证两次运行共用构建缓存时，第二次
// 运行里新增的失败测试必须被验证看到并执行，验证因此不通过。判断依据是运行事件里出现
// 新增测试的标记，不是运行有没有报错：替身模型从不修复，第二次运行会以轮次预算耗尽
// 结束，这本身不能证明验证执行过新增的测试。
func TestVerificationSeesGoTestFileAddedAfterFirstRun(t *testing.T) {
	goBinary, err := exec.LookPath("go")
	if err != nil {
		t.Skip("当前环境没有 go 工具链，无法验证模块索引的失效行为")
	}
	// 宿主的 GOFLAGS 会经默认白名单进入验证命令，清空它让用例不受调用方环境影响。
	t.Setenv("GOFLAGS", "")
	workspace, stateDir, cache := t.TempDir(), t.TempDir(), t.TempDir()
	for name, body := range map[string]string{
		"go.mod":    "module example.test/verified\n\ngo 1.24\n",
		"a.go":      "package m\n\nfunc F() int { return 1 }\n",
		"a_test.go": "package m\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) { _ = F() }\n",
	} {
		if err := os.WriteFile(filepath.Join(workspace, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	configuration := withTestProvider(config.Defaults())
	configuration.Policy.Exec = "allow"
	configuration.Policy.EnvAllow = append(configuration.Policy.EnvAllow, "GOCACHE", "GOENV", "GOPROXY", "GOSUMDB", "GOTOOLCHAIN", "CGO_ENABLED")
	// 验证命令是仓库端到端夹具的同一写法：显式 GOCACHE，白名单不含 HOME。
	configuration.Verification.Commands = []config.VerificationCommand{{
		Argv: []string{goBinary, "test", "-count=1", "./..."},
		Env:  map[string]string{"GOCACHE": cache, "GOENV": "off", "GOPROXY": "off", "GOSUMDB": "off", "GOTOOLCHAIN": "local", "CGO_ENABLED": "0"},
	}}
	service := Service{NewProvider: func(config.Config) (ports.Provider, error) { return finalProvider{}, nil }}
	// 替身模型只会给出最终答复、从不修复：验证持续不通过时运行会反复验证，直到轮次预算
	// 耗尽。把上限调小，用例不必空转几十轮。
	configuration.Budget.MaxTurns = 3
	// run 执行一次真实运行，报告验证是否通过，以及运行的事件里是否出现新增测试的标记。
	// 运行报错时结果仍带运行编号；读不到事件就让用例失败，断言不能空转。
	run := func() (verified bool, markerSeen bool, runErr error) {
		t.Helper()
		result, err := service.Run(context.Background(), RunOptions{Task: "verify module", Workspace: workspace, StateDir: stateDir, Config: configuration})
		if result.ID == "" {
			t.Fatalf("运行没有返回运行编号，无法核对验证结果: %v", err)
		}
		inspected, err := service.Inspect(context.Background(), workspace, stateDir, configuration, result.ID, true)
		if err != nil {
			t.Fatalf("inspect: %v", err)
		}
		for _, event := range inspected.Events {
			if strings.Contains(string(event.Payload), addedGoTestMarker) {
				markerSeen = true
			}
		}
		return inspected.Projection.VerificationSucceeded, markerSeen, err
	}
	verified, markerSeen, runErr := run()
	if runErr != nil || !verified || markerSeen {
		t.Fatalf("首次运行没有干净地通过验证: err=%v verified=%t marker=%t", runErr, verified, markerSeen)
	}
	added := "package m\n\nimport \"testing\"\n\nfunc TestAdded(t *testing.T) { t.Fatal(\"" + addedGoTestMarker + "\") }\n"
	if err := os.WriteFile(filepath.Join(workspace, "added_test.go"), []byte(added), 0o600); err != nil {
		t.Fatal(err)
	}
	verified, markerSeen, runErr = run()
	if verified || !markerSeen {
		t.Fatalf("新增的失败测试没有被验证执行: err=%v verified=%t marker=%t", runErr, verified, markerSeen)
	}
}
