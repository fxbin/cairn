//go:build darwin || linux

// [INPUT]: 宿主控制用例提供本机身份核验。本机固定响应排练的已存在状态目录。
// [OUTPUT]: 规范路径与冻结目录身份的摘要，不保存路径。
// [POS]: 仅用于核对本机前台证据，不提供运行许可。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"syscall"

	hostctrl "github.com/fxbin/cairn/internal/app/internal/host"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

// builderFixedPairStateIdentity 绑定规范路径和实际目录的设备与 inode。
func builderFixedPairStateIdentity(path string) (string, string, error) {
	canonical, info, err := hostctrl.ResolveDirectory(path)
	if err != nil {
		return "", "", err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Ino == 0 {
		return "", "", workflow.ErrConflict
	}
	digest, _, err := builderFixedPairDigest("state", struct {
		Path          string
		Device, Inode uint64
	}{canonical, uint64(stat.Dev), stat.Ino})
	return canonical, digest, err
}
