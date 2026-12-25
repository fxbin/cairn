//go:build server || !darwin

// [INPUT]: 原生 macOS 或其他编译模式。
// [OUTPUT]: 原生专属团队验收桥可用性。
// [POS]: 不改变 App 的验收、执行或审批边界。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package desktop

const nativeDecisionAcceptanceEnabled = false
