// [INPUT]: 已提交的 Run、模型尝试编号和剩余输出额度。
// [OUTPUT]: 本次 HTTP 传输的关联信息及协议输出上限。
// [POS]: Core 到适配器的进程内合同。它不携带权限或模型正文。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package ports

import (
	"context"

	"github.com/fxbin/cairn/internal/domain"
)

// ModelAttempt 描述 Journal 或独立准入探测的一次请求，剩余额度为零表示未设置上限。
type ModelAttempt struct {
	RunID           domain.RunID
	ID              domain.AttemptID
	RemainingOutput int
}

// modelAttemptKey 将请求事实限制在单次调用栈内。
type modelAttemptKey struct{}

// WithModelAttempt 在启动事件提交后调用。独立探测没有 Run 编号。
func WithModelAttempt(ctx context.Context, a ModelAttempt) context.Context {
	return context.WithValue(ctx, modelAttemptKey{}, a)
}

// CurrentModelAttempt 区分 Run 内请求和独立探测。
func CurrentModelAttempt(ctx context.Context) (ModelAttempt, bool) {
	a, ok := ctx.Value(modelAttemptKey{}).(ModelAttempt)
	return a, ok
}

// BoundModelOutput 收紧已配置的单次输出，不增加任一已声明的上限。
func BoundModelOutput(ctx context.Context, configured int) int {
	a, ok := CurrentModelAttempt(ctx)
	if ok && a.RemainingOutput > 0 && (configured == 0 || a.RemainingOutput < configured) {
		return a.RemainingOutput
	}
	return configured
}
