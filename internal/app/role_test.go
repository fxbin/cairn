// [INPUT]: 生产装配函数、编码工作台默认角色和显式角色。
// [OUTPUT]: 校验 Run 和 Resume 共用的角色、旁路能力及资源隔离。
// [POS]: App 维护历史产品行为，不给 Core 增加业务依赖。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package app

import (
	"testing"

	"github.com/fxbin/cairn/internal/capabilities/workbench/coding"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/ports"
	"github.com/fxbin/cairn/internal/runtime/tools"
)

func TestConfiguredLoopRole(t *testing.T) {
	for _, tc := range []struct{ input, want string }{{"", coding.SystemPrompt("")}, {"  ", coding.SystemPrompt("")}, {" 自定义角色 ", " 自定义角色 "}} {
		cfg := withTestProvider(config.Defaults())
		cfg.Prompt.Resolved = tc.input
		loop := configuredLoop(nil, nil, nil, nil, nil, nil, cfg, nil, tools.Workspace{}, nil)
		if loop.SystemPrompt != tc.want {
			t.Fatal("unexpected product role")
		}
	}
}

// TestSideSessionEnvironment 核对真实 Boot、角色、观察以及无工具资源所有权。
func TestSideSessionEnvironment(t *testing.T) {
	cfg, err := sideSessionConfig(withTestProvider(config.Defaults()))
	if err != nil {
		t.Fatal(err)
	}
	service := Service{NewProvider: func(config.Config) (ports.Provider, error) { return &finalProvider{}, nil }}
	boot, err := service.assembleBoot(t.TempDir(), t.TempDir(), cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer boot.Close()
	if boot.Gate != nil || boot.ExecTool.Home != nil || boot.ExecTool.EnvResolver != nil || boot.Loop.ProcessOwner.PID != 0 || len(boot.Loop.Tools.Specs()) != 0 || len(boot.Registry.Names()) != 0 {
		t.Fatal("side session acquired coding resources")
	}
	if boot.Loop.SystemPrompt != cfg.Prompt.Resolved || boot.Loop.ContextCheckpointPrefix != "" || boot.Loop.MaxOutputTokens != cfg.Budget.MaxOutputTokens || boot.Loop.ConfigFingerprint != cfg.Fingerprint() || !boot.Loop.NoReplayOnInterrupt {
		t.Fatal("text environment drift")
	}
	got, err := boot.Loop.VerificationWorkspace.Observation()
	expected, _ := (sideSessionObservation{}).Observation()
	if err != nil || got != expected {
		t.Fatal("observation drift")
	}
	if err := boot.Close(); err != nil {
		t.Fatal(err)
	}
}
