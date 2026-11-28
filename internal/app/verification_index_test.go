// 本文件用真实的 go 工具链回归验证命令路径上的受控 HOME：命令环境没有 HOME 时 go 会沿用
// 首次索引的主模块文件清单，工作区里新增的测试文件从未执行，验证却报通过。
// Author: fxbin
package app

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/ports"
)

// TestVerificationSeesGoTestFileAddedAfterFirstRun 验证两次运行共用构建缓存时，第二次
// 运行里新增的失败测试必须被验证看到，并让验证不通过。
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
	// verified 运行一次并报告验证是否通过；运行本身报错不算通过。
	verified := func() bool {
		result, err := service.Run(context.Background(), RunOptions{Task: "verify module", Workspace: workspace, StateDir: stateDir, Config: configuration})
		if err != nil {
			return false
		}
		inspected, err := service.Inspect(context.Background(), workspace, stateDir, configuration, result.ID, false)
		if err != nil {
			t.Fatalf("inspect: %v", err)
		}
		return inspected.Projection.VerificationSucceeded
	}
	if !verified() {
		t.Fatal("首次运行的验证没有通过")
	}
	added := "package m\n\nimport \"testing\"\n\nfunc TestAdded(t *testing.T) { t.Fatal(\"ADDED_TEST_WAS_EXECUTED\") }\n"
	if err := os.WriteFile(filepath.Join(workspace, "added_test.go"), []byte(added), 0o600); err != nil {
		t.Fatal(err)
	}
	if verified() {
		t.Fatal("新增的失败测试没有被执行，第二次运行的验证仍然通过")
	}
}
