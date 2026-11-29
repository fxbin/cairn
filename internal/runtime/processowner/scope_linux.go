// [INPUT]: Linux 内核发布的系统启动 ID 与当前 PID 命名空间。
// [OUTPUT]: 提供当前系统启动和命名空间的组合材料。
// [POS]: 获取失败时保留未知，不读取工作区或用户配置。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package processowner

import (
	"os"
	"strings"
)

// scopeSource 组合 boot ID 与当前进程实际所属的 PID 命名空间。
func scopeSource() string {
	boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil || strings.TrimSpace(string(boot)) == "" {
		return ""
	}
	namespace, err := os.Readlink("/proc/self/ns/pid")
	if err != nil || !strings.HasPrefix(namespace, "pid:[") || !strings.HasSuffix(namespace, "]") {
		return ""
	}
	return strings.TrimSpace(string(boot)) + "\x00" + namespace
}
