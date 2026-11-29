// 本文件回归 MCP 目录组合对固定验证命令环境核对的转发：固定注册表实现了该端口时
// 原样转交，没有实现时不做额外核对，目录组合自身不改变固定工具的执行环境。
// Author: fxbin
package mcp_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/fxbin/cairn/internal/capabilities/mcp"
	"github.com/fxbin/cairn/internal/runtime/tools"
)

// guardedStatic 在固定注册表之上叠加环境核对端口，记录被转交的次数。
type guardedStatic struct {
	mcp.StaticRegistry
	err   error
	calls int
}

// VerificationEnvironmentReady 返回预设的核对结果，并计数。
func (static *guardedStatic) VerificationEnvironmentReady(context.Context, string, json.RawMessage) error {
	static.calls++
	return static.err
}

// bareStatic 只暴露固定注册表的基础端口，用来模拟没有实现环境核对端口的注册表。
type bareStatic struct {
	mcp.StaticRegistry
}

// TestRegistryForwardsVerificationEnvironmentReady 验证目录组合把环境核对显式转交给
// 固定注册表：固定注册表给出结论时原样返回；固定注册表没有端口时不做额外核对。
func TestRegistryForwardsVerificationEnvironmentReady(t *testing.T) {
	static, err := tools.NewRegistry(plainTool{name: "plain"})
	if err != nil {
		t.Fatal(err)
	}
	arguments := json.RawMessage(`{"argv":["verify"]}`)
	probe := errors.New("probe reason")
	guarded := &guardedStatic{StaticRegistry: static, err: probe}
	registry, err := mcp.NewRegistry(guarded, &localCatalog{})
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.VerificationEnvironmentReady(context.Background(), "exec_command", arguments); !errors.Is(err, probe) || guarded.calls != 1 {
		t.Fatalf("固定注册表的环境核对结论没有被转交: err=%v calls=%d", err, guarded.calls)
	}
	registry, err = mcp.NewRegistry(bareStatic{StaticRegistry: static}, &localCatalog{})
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.VerificationEnvironmentReady(context.Background(), "exec_command", arguments); err != nil {
		t.Fatalf("固定注册表没有端口时不应额外核对: %v", err)
	}
}
