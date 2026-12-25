//go:build darwin || linux

// [INPUT]: 既有私有证据锁及回执文件身份。
// [OUTPUT]: 仅复用本机严格已存在锁，拒绝非私有/硬链接证据句柄。
// [POS]: 独立 V2 关闭证据；不创建锁、不授权执行。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
package app

import (
	"github.com/fxbin/cairn/internal/runtime/lock"
	"os"
	"syscall"
)

func acquireRuntimeHostV2EvidenceExistingLock(path string) (*lock.Lock, error) {
	return lock.AcquireExisting(path)
}
func validRuntimeHostV2EvidenceFile(info os.FileInfo) bool {
	if info == nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		return false
	}
	owner, ok := info.Sys().(*syscall.Stat_t)
	return ok && uint32(owner.Uid) == uint32(os.Geteuid()) && owner.Nlink == 1
}
