//go:build darwin || linux

// [INPUT]: 已核验的私有目录、普通证据文件元数据。
// [OUTPUT]: 本机所有者、权限和单链接核对。
// [POS]: 仅专用 detached V2 读取，不授权执行或跨目录访问。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"os"
	"syscall"
)

func detachedTaskParallelObservationPlatform() bool { return true }

func detachedObservationDirectoryInfo(info os.FileInfo) bool {
	if info == nil || !info.IsDir() || info.Mode().Perm() != 0700 {
		return false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && uint32(st.Uid) == uint32(os.Geteuid())
}

func detachedObservationFileInfo(info os.FileInfo) bool {
	if info == nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		return false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && uint32(st.Uid) == uint32(os.Geteuid()) && uint64(st.Nlink) == 1
}
