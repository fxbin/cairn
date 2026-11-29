// [INPUT]: 平台的系统启动身份、进程命名空间和 PID 存在性。
// [OUTPUT]: 提供脱敏范围摘要和确定的进程缺席证据。
// [POS]: Runtime 的宿主探测。调用方先核对持久化来源的范围。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package processowner

import (
	"crypto/sha256"
	"encoding/hex"
	"runtime"
)

// Scope 返回当前平台、系统启动和 PID 命名空间的组合摘要。
func Scope() string {
	source := scopeSource()
	if source == "" {
		return ""
	}
	digest := sha256.Sum256([]byte(runtime.GOOS + "\x00" + source))
	return "sha256:" + hex.EncodeToString(digest[:])
}
