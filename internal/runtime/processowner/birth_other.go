//go:build !darwin

// [INPUT]: 未提供本版本居民宿主出生身份契约的平台。
// [OUTPUT]: 保守返回未知。
// [POS]: 不扩展现有 PID 查询为本版本接管证据。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package processowner

// processBirthMaterial 当前平台不提供本版本所需的出生时间。
func processBirthMaterial(int) (string, bool) { return "", false }

// absentBirthSupported 不将其他平台的 PID 缺席作为居民宿主接管证据。
func absentBirthSupported() bool { return false }
