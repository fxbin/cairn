// [INPUT]: 生产装配函数、编码工作台默认角色和显式角色。
// [OUTPUT]: 校验 Run 和 Resume 共用的角色注入入口。
// [POS]: App 维护历史产品行为，不给 Core 增加业务依赖。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package app

import (
	"testing"

	"github.com/fxbin/cairn/internal/capabilities/workbench/coding"
	"github.com/fxbin/cairn/internal/config"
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
