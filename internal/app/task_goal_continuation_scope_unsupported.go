//go:build !darwin && !linux

// [INPUT]: 不支持的本机环境。
// [OUTPUT]: 明确拒绝。
// [POS]: 不解析额外路径、不授予权限。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

// goalContinuationPhysicalScopeV1 不支持的系统不回退到仅路径标识。
func goalContinuationPhysicalScopeV1(RuntimeHostControlScope) (string, error) {
	return "", ErrTaskConflict
}
