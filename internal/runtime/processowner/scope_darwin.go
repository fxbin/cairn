// [INPUT]: Darwin 内核提供的 boot session UUID。
// [OUTPUT]: 提供当前系统启动实例的范围材料。
// [POS]: macOS 在同一系统启动内使用统一 PID 范围。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package processowner

import (
	"strings"

	"golang.org/x/sys/unix"
)

// scopeSource 读取真实的系统启动 UUID，读取失败时给出空范围。
func scopeSource() string {
	value, err := unix.Sysctl("kern.bootsessionuuid")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(value)
}
