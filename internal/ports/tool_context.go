// [INPUT]: Core 的固定验证命令派发与调用生命周期上下文。
// [OUTPUT]: 固定验证标记。Runtime 据此应用验证进程环境约束。
// [POS]: 标记只作用于本次调用。它不携带授权，不进入运行事件。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package ports

import "context"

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
