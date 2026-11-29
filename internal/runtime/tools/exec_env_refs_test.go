//go:build darwin || linux

// exec_env_refs_test.go 锁定 env_refs 的解析合同：命令可以只带 env_refs 而不带 env，
// 引用的取值进入命令环境；引用缺失、名称不合规或没有解析器时按参数错误拒绝。
// Author: fxbin
package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// commandArgumentsForTest 把命令参数编码成 exec_command 的入参，补齐必填的时限与输出上限。
func commandArgumentsForTest(t *testing.T, arguments ExecArguments) json.RawMessage {
	t.Helper()
	arguments.TimeoutMS = 10_000
	arguments.MaxOutputBytes = 4096
	raw, err := json.Marshal(arguments)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// fixedCredentials 构造只认给定条目的凭证解析器，用来驱动 env_refs 的取值。
func fixedCredentials(values map[string]string) func(string) (string, bool) {
	return func(name string) (string, bool) {
		value, ok := values[name]
		return value, ok
	}
}

// TestExecCommandEnvRefsWithoutEnv 锁定回归：命令只带 env_refs、不带 env 时照常执行，
// 引用的取值进入命令环境。此前这条路径向尚未创建的映射赋值，进程直接崩溃。
func TestExecCommandEnvRefsWithoutEnv(t *testing.T) {
	workspace, err := NewWorkspace(t.TempDir(), nil, 1024, 100, 4096)
	if err != nil {
		t.Fatal(err)
	}
	tool := ExecCommand{Workspace: workspace, EnvResolver: fixedCredentials(map[string]string{"build_token_credential": "referenced-value"})}
	arguments := commandArgumentsForTest(t, ExecArguments{
		Argv:    []string{"/bin/sh", "-c", `printf '%s' "$BUILD_TOKEN"`},
		EnvRefs: map[string]string{"BUILD_TOKEN": "build_token_credential"},
	})
	result := tool.Execute(context.Background(), arguments)
	var data struct {
		Stdout string `json:"stdout"`
	}
	if err := json.Unmarshal(result.Data, &data); err != nil {
		t.Fatalf("命令失败: %#v", result)
	}
	if !result.OK || result.Code != "ok" || data.Stdout != "referenced-value" {
		t.Fatalf("env_refs 的取值应进入命令环境: ok=%t code=%s stdout=%q", result.OK, result.Code, data.Stdout)
	}
}

// TestExecCommandRejectsUnresolvableEnvRefs 验证 env_refs 解析不了时按参数错误拒绝，
// 不启动命令。
func TestExecCommandRejectsUnresolvableEnvRefs(t *testing.T) {
	workspace, err := NewWorkspace(t.TempDir(), nil, 1024, 100, 4096)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name     string
		resolver func(string) (string, bool)
		refs     map[string]string
		want     string
	}{
		{name: "没有解析器", refs: map[string]string{"BUILD_TOKEN": "build_token_credential"}, want: "credential resolver"},
		{name: "引用缺失", resolver: fixedCredentials(map[string]string{}), refs: map[string]string{"BUILD_TOKEN": "build_token_credential"}, want: "credential not found"},
		{name: "名称不合规", resolver: fixedCredentials(map[string]string{"plain": "value"}), refs: map[string]string{"BUILD_TOKEN": "plain"}, want: "not allowed"},
		{name: "条目为空", resolver: fixedCredentials(map[string]string{"build_token_credential": "value"}), refs: map[string]string{"BUILD_TOKEN": " "}, want: "non-empty"},
	} {
		t.Run(test.name, func(t *testing.T) {
			tool := ExecCommand{Workspace: workspace, EnvResolver: test.resolver}
			result := tool.Execute(context.Background(), commandArgumentsForTest(t, ExecArguments{Argv: []string{"/bin/sh", "-c", "echo started"}, EnvRefs: test.refs}))
			if result.OK || result.Code != "invalid" || !strings.Contains(result.Preview, test.want) {
				t.Fatalf("应按参数错误拒绝: ok=%t code=%s preview=%q", result.OK, result.Code, result.Preview)
			}
		})
	}
}
