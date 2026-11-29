//go:build darwin || linux

// [INPUT]: 调用方已核对范围的正向 PID。
// [OUTPUT]: 仅 ESRCH 证明该范围内进程不存在。
// [POS]: 宿主只读探测。零号信号不发送实际信号。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package processowner

import (
	"errors"
	"math"

	"golang.org/x/sys/unix"
)

// Absent 只报告明确缺席。进程存在或查询权限不足均不给出缺席证据。
func Absent(pid int) bool {
	return pid > 0 && pid <= math.MaxInt32 && errors.Is(unix.Kill(pid, 0), unix.ESRCH)
}
