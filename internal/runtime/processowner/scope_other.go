//go:build !darwin && !linux

// [INPUT]: 未提供可核对 PID 范围与进程缺席证据的平台。
// [OUTPUT]: 返回空范围和不可确证的缺席结果。
// [POS]: 保守降级为未知。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package processowner

// scopeSource 在当前平台保留未知范围。
func scopeSource() string { return "" }

// Absent 在当前平台没有确定的进程缺席证据。
func Absent(int) bool { return false }
