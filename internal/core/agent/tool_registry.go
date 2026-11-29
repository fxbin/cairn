// tool_registry.go 定义单 Agent Loop 的最小工具端口，具体工具由外部实现。
// Author: fxbin
package agent

import (
	"context"
	"encoding/json"

	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/ports"
)

// ToolRegistry 仅定义单 Agent Loop 必需的工具能力；高级能力通过可选端口接入。
type ToolRegistry interface {
	// Specs 返回模型可见的工具声明。
	Specs() []ports.ToolSpec
	// Execute 执行具名工具调用。
	Execute(ctx context.Context, name string, arguments json.RawMessage) contract.ToolResult
	// SideEffect 返回工具副作用的保守分类。
	SideEffect(name string) contract.SideEffectClass
	// ModelResult 将工具结果投影为模型可见结果。
	ModelResult(name string, result contract.ToolResult) contract.ToolResult
	// ReadonlyToolNames 返回静态工具的只读集合，供并行计划使用。
	ReadonlyToolNames() map[string]bool
	// RequiresResultObserver 标记结果包含可恢复状态的工具，不改变普通未知工具的失败行为。
	RequiresResultObserver(name string) bool
}

// VerificationEnvironmentGuard 是工具注册表的可选端口：固定验证命令启动前核对该命令
// 的执行环境是否满足验证可信的前提。返回错误时验证命令不启动，运行失败关闭，而不是
// 在已知可能给出错误结论的环境里静默执行。普通工具调用不经过这里。
type VerificationEnvironmentGuard interface {
	// VerificationEnvironmentReady 核对具名工具以这组参数执行时环境是否就绪。
	VerificationEnvironmentReady(ctx context.Context, name string, arguments json.RawMessage) error
}
