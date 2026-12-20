//go:build server

// [INPUT]: Studio 的原生或 HTTP 编译模式。
// [OUTPUT]: 仅原生的手动验收后提示开关。
// [POS]: 不改变现有 Task 控制或许可。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package desktop

const nativeTaskRecurringReviewEnabled = false
