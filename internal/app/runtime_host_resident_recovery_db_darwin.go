//go:build darwin

// [INPUT]: 已解析原宿主控制范围及固定工作区数据库目录。
// [OUTPUT]: 私有普通子目录和 SQLite 文件的前后实体观察，不打开外根链接。
// [POS]: 供恢复 inspect 使用，不改变通用 SQLite API；不能证明 SQLite 内部 fd 或防任意同账号 ABA。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package app

import (
	"errors"
	"os"
	"syscall"
)

// residentRecoveryDBIdentity 是固定三库及可见 SQLite sidecar 的只读实体观察。
type residentRecoveryDBIdentity struct {
	workspaces os.FileInfo
	workspace  os.FileInfo
	files      [12]os.FileInfo
}

// residentRecoveryDatabaseFile 接收同账号普通非硬链接数据库文件；兼容现有只允许所有者写入的模式。
func residentRecoveryDatabaseFile(info os.FileInfo) bool {
	if info == nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o022 != 0 {
		return false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && st.Uid == uint32(os.Geteuid()) && st.Nlink == 1
}

// captureResidentRecoveryDBIdentity 在打开 SQLite 前逐层拒绝静态链接，核对工作区状态实体；sidecar 缺失允许但形状不明拒绝。
func captureResidentRecoveryDBIdentity(scope RuntimeHostControlScope) (residentRecoveryDBIdentity, error) {
	var out residentRecoveryDBIdentity
	state, err := os.OpenRoot(scope.StateDir)
	if err != nil {
		return out, ErrResidentRecoveryBinding
	}
	defer state.Close()
	stateInfo, err := state.Stat(".")
	if err != nil || !os.SameFile(scope.stateInfo, stateInfo) || !scope.RuntimeHostWorkspaceUnchanged() {
		return out, ErrResidentRecoveryBinding
	}
	workspaces, wi, err := OpenRuntimeHostPrivateDirectory(state, "workspaces")
	if err != nil || !residentPrivateDir(wi) {
		if workspaces != nil {
			_ = workspaces.Close()
		}
		return out, ErrResidentRecoveryBinding
	}
	defer workspaces.Close()
	workspaceDir := safeWorkspaceDir(residentDigest([]byte(scope.Workspace)))
	workspace, ws, err := OpenRuntimeHostPrivateDirectory(workspaces, workspaceDir)
	if err != nil || !residentPrivateDir(ws) {
		if workspace != nil {
			_ = workspace.Close()
		}
		return out, ErrResidentRecoveryBinding
	}
	defer workspace.Close()
	out.workspaces, out.workspace = wi, ws
	for i, name := range []string{"tasks.db", "workflow.db", "runs.db"} {
		for j, suffix := range []string{"", "-wal", "-shm", "-journal"} {
			fileName := name + suffix
			before, err := workspace.Lstat(fileName)
			if j != 0 && errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil || !residentRecoveryDatabaseFile(before) {
				return residentRecoveryDBIdentity{}, ErrResidentRecoveryBinding
			}
			file, err := openRuntimeHostReceipt(workspace, fileName)
			if err != nil {
				return residentRecoveryDBIdentity{}, ErrResidentRecoveryBinding
			}
			opened, statErr := file.Stat()
			closeErr := file.Close()
			after, readErr := workspace.Lstat(fileName)
			if statErr != nil || closeErr != nil || readErr != nil || !residentRecoveryDatabaseFile(opened) || !residentRecoveryDatabaseFile(after) || !os.SameFile(before, opened) || !os.SameFile(before, after) {
				return residentRecoveryDBIdentity{}, ErrResidentRecoveryBinding
			}
			out.files[i*4+j] = opened
		}
	}
	afterWi, err := state.Lstat("workspaces")
	afterWs, wsErr := workspaces.Lstat(workspaceDir)
	if err != nil || wsErr != nil || !residentPrivateDir(afterWi) || !residentPrivateDir(afterWs) || !os.SameFile(wi, afterWi) || !os.SameFile(ws, afterWs) {
		return residentRecoveryDBIdentity{}, ErrResidentRecoveryBinding
	}
	return out, nil
}

// sameResidentRecoveryDBIdentity 比较两次路径实体观察；不是 SQLite 实际连接 fd 的证明。
func sameResidentRecoveryDBIdentity(a, b residentRecoveryDBIdentity) bool {
	if !os.SameFile(a.workspaces, b.workspaces) || !os.SameFile(a.workspace, b.workspace) {
		return false
	}
	for i := range a.files {
		if (a.files[i] == nil) != (b.files[i] == nil) {
			return false
		}
		if a.files[i] != nil && (!os.SameFile(a.files[i], b.files[i]) || a.files[i].Mode() != b.files[i].Mode()) {
			return false
		}
	}
	return true
}
