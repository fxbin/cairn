//go:build darwin

// [INPUT]: Darwin kern.proc.pid 的真实开始时间。
// [OUTPUT]: PID 相同且时间有效时提供内部出生材料。
// [POS]: 不使用命令或用户资料，查询失败保留未知。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package processowner

import (
	"fmt"
	"golang.org/x/sys/unix"
)

// processBirthMaterial 查询指定进程的内核出生时间；零值或错误均不作为证据。
func processBirthMaterial(pid int) (string, bool) {
	info, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || info == nil || int(info.Proc.P_pid) != pid {
		return "", false
	}
	t := info.Proc.P_starttime
	if t.Sec <= 0 || t.Usec < 0 || t.Usec >= 1000000 {
		return "", false
	}
	return fmt.Sprintf("%d:%d", t.Sec, t.Usec), true
}

// absentBirthSupported 限定允许出生身份缺席判断的平台。
func absentBirthSupported() bool { return true }
