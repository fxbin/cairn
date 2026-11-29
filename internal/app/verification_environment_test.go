// 本文件回归固定验证命令的环境核对端口在应用装配的包装里被显式选中：默认装配与
// 最小预设的收窄视图都不能让这项核对在到达 Loop 之前丢失，否则验证会悄悄退回到
// 没有 HOME 的环境里执行。MCP 目录组合的转发在它自己的包里回归。
// Author: fxbin
package app

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/core/agent"
	"github.com/fxbin/cairn/internal/ports"
	"github.com/fxbin/cairn/internal/runtime/policy"
	"github.com/fxbin/cairn/internal/runtime/tools"
)

// verificationArgumentsForTest 是一条最简验证命令的参数。
func verificationArgumentsForTest() json.RawMessage {
	return json.RawMessage(`{"argv":["/bin/true"],"timeout_ms":10000,"max_output_bytes":4096}`)
}

// TestConfiguredLoopExposesVerificationEnvironmentGuard 验证交给 Loop 的工具注册表在
// 默认装配与最小预设下都实现环境核对端口，且核对的结论原样到达：受控 HOME 可用时放行，
// 已释放时保留错误类型。
func TestConfiguredLoopExposesVerificationEnvironmentGuard(t *testing.T) {
	workspace, err := tools.NewWorkspace(t.TempDir(), nil, 1024, 100, 4096)
	if err != nil {
		t.Fatal(err)
	}
	available, err := tools.NewRegistry(tools.ExecCommand{Workspace: workspace})
	if err != nil {
		t.Fatal(err)
	}
	released := tools.NewCommandHome(t.TempDir())
	if err := released.Release(); err != nil {
		t.Fatal(err)
	}
	unavailable, err := tools.NewRegistry(tools.ExecCommand{Workspace: workspace, Home: released})
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name        string
		preset      string
		registry    assembledToolRegistry
		unavailable bool
	}{
		{name: "默认装配", registry: available},
		{name: "最小预设", preset: config.PresetMinimal, registry: available},
		{name: "默认装配，受控 HOME 已释放", registry: unavailable, unavailable: true},
		{name: "最小预设，受控 HOME 已释放", preset: config.PresetMinimal, registry: unavailable, unavailable: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			configuration := withTestProvider(config.Defaults())
			configuration.Preset = test.preset
			loop := configuredLoop(nil, nil, test.registry, &policy.Gate{}, nil, nil, configuration, nil, workspace, nil)
			guard, ok := loop.Tools.(agent.VerificationEnvironmentGuard)
			if !ok {
				t.Fatalf("交给 Loop 的注册表没有实现环境核对端口: %T", loop.Tools)
			}
			err := guard.VerificationEnvironmentReady(context.Background(), "exec_command", verificationArgumentsForTest())
			if !test.unavailable {
				if err != nil {
					t.Fatalf("受控 HOME 可用时核对不应失败: %v", err)
				}
				return
			}
			var environment *ports.VerificationEnvironmentError
			if !errors.As(err, &environment) {
				t.Fatalf("受控 HOME 已释放时核对应失败并保留错误类型: %v", err)
			}
		})
	}
}
