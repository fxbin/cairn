// [INPUT]: Core 的固定验证命令派发与调用生命周期上下文。
// [OUTPUT]: 固定验证标记与按 Journal 启动锚点绑定的进程观测。
// [POS]: 标记只作用于本次调用。它不携带授权，不进入运行事件。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package ports

import (
	"context"

	"github.com/fxbin/cairn/internal/domain"
)

// fixedVerificationCommandKey 隔离固定验证的进程内标记。
type fixedVerificationCommandKey struct{}

// WithFixedVerificationCommand 标记已进入固定验证派发的工具调用。
func WithFixedVerificationCommand(ctx context.Context) context.Context {
	return context.WithValue(ctx, fixedVerificationCommandKey{}, true)
}

// IsFixedVerificationCommand 判断调用是否来自固定验证派发。
func IsFixedVerificationCommand(ctx context.Context) bool {
	marked, _ := ctx.Value(fixedVerificationCommandKey{}).(bool)
	return marked
}

// OperationStart 标识 Journal 中某次已授权命令的确切启动事实。
type OperationStart struct {
	WorkspaceHash string
	RunID         domain.RunID
	OperationID   domain.OperationID
	EventHash     string
}

// PendingProcessStart 从未结算的 exec_command 投影提取可观测锚点。
func PendingProcessStart(projection domain.RunProjection) (OperationStart, bool) {
	pending := projection.PendingOperation
	if projection.Terminal() || pending == nil || pending.ToolName != "exec_command" || pending.StartedEventHash == "" {
		return OperationStart{}, false
	}
	return OperationStart{
		WorkspaceHash: projection.WorkspaceHash, RunID: projection.ID,
		OperationID: pending.ID, EventHash: pending.StartedEventHash,
	}, true
}

// processStartedKey 隔离已授权命令的进程观测回调。
type processStartedKey struct{}

// WithProcessStartObserver 将观测回调绑定到单次已授权工具调用。
func WithProcessStartObserver(ctx context.Context, observe func() func()) context.Context {
	return context.WithValue(ctx, processStartedKey{}, observe)
}

// ObserveProcessStarted 仅在运行器建立进程句柄后调用，并返回释放观测的回调。
func ObserveProcessStarted(ctx context.Context) func() {
	if observe, ok := ctx.Value(processStartedKey{}).(func() func()); ok {
		return observe()
	}
	return func() {}
}
