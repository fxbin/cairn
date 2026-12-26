//go:build darwin || linux

// [INPUT]: 宿主控制用例提供本机身份核验。当前原物理控制目录。
// [OUTPUT]: 不透明的目录实体摘要。
// [POS]: 仅审阅本机身份，不授予权限。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"syscall"

	hostctrl "github.com/fxbin/cairn/internal/app/internal/host"
	"github.com/fxbin/cairn/internal/canonicaljson"
)

// goalContinuationPhysicalScopeV1 锚定规范路径和两个目录实际 inode，不跟随新的状态根或工作区。
func goalContinuationPhysicalScopeV1(control RuntimeHostControlScope) (string, error) {
	w, wok := hostctrl.WorkspaceIdentity(control).Sys().(*syscall.Stat_t)
	s, sok := hostctrl.StateIdentity(control).Sys().(*syscall.Stat_t)
	if !wok || !sok || w.Ino == 0 || s.Ino == 0 {
		return "", ErrTaskConflict
	}
	return canonicaljson.Fingerprint("cairn.goal-continuation.scope.v1", struct {
		Workspace, State                                   string
		WorkspaceDev, WorkspaceInode, StateDev, StateInode uint64
	}{control.Workspace, control.StateDir, uint64(w.Dev), uint64(w.Ino), uint64(s.Dev), uint64(s.Ino)})
}
