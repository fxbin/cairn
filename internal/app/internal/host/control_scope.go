// [INPUT]: 操作者显式提供的工作区、状态目录和私有宿主标识。
// [OUTPUT]: 固定控制根、相同目录身份及窄控制标记；不授予或接管任务。
// [POS]: 读写双方共用本机路径、权限和文件类型边界。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 本文件检查本机手动宿主控制文件的位置与形状。
// Author: fxbin
package host

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
)

const (
	// RuntimeHostControlIDBytes 是一次性的本地宿主控制定位长度，不授予权限。
	RuntimeHostControlIDBytes = 16
	// RuntimeHostCancelMarker 与 RuntimeHostClosedMarker 是两个独立观测，不代表工作流终态。
	RuntimeHostCancelMarker = "cancel-requested"
	RuntimeHostClosedMarker = "closed"
)

// ValidRuntimeHostControlID 只接生成的单一小写十六进制标识，拒绝路径词元。
func ValidRuntimeHostControlID(id string) bool {
	raw, err := hex.DecodeString(id)
	return err == nil && len(raw) == RuntimeHostControlIDBytes && hex.EncodeToString(raw) == id
}

// RuntimeHostControlScope 锚定已有本机目录并派生该工作区唯一的私有控制目录。
type RuntimeHostControlScope struct {
	Workspace     string
	StateDir      string
	workspaceInfo os.FileInfo
	stateInfo     os.FileInfo
	dir           string
}

// ResolveRuntimeHostControlScope 只接本机支持的系统和独立状态目录，不创建用户工作区。
func ResolveRuntimeHostControlScope(workspace, state string) (RuntimeHostControlScope, error) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		return RuntimeHostControlScope{}, fmt.Errorf("manual service is supported on macOS and Linux")
	}
	w, wi, err := ResolveDirectory(workspace)
	if err != nil {
		return RuntimeHostControlScope{}, err
	}
	s, si, err := ResolveDirectory(state)
	if err != nil {
		return RuntimeHostControlScope{}, err
	}
	if PathWithin(w, s) || PathWithin(s, w) {
		return RuntimeHostControlScope{}, fmt.Errorf("manual service requires a separate state directory")
	}
	digest := sha256.Sum256([]byte(w))
	return RuntimeHostControlScope{Workspace: w, StateDir: s, workspaceInfo: wi, stateInfo: si, dir: fmt.Sprintf("runtime-host-%x", digest)}, nil
}

// PathWithin 核对两个规范实际目录是否重叠。
func PathWithin(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	return err == nil && filepath.IsLocal(rel)
}

// OpenRuntimeHostPrivateDirectory 校验私有普通目录及打开对象的身份，禁止跟随末级链接。
func OpenRuntimeHostPrivateDirectory(parent *os.Root, name string) (*os.Root, os.FileInfo, error) {
	info, err := parent.Lstat(name)
	if err != nil {
		return nil, nil, err
	}
	if !info.IsDir() || info.Mode().Perm() != 0700 {
		return nil, nil, fmt.Errorf("private host control directory required")
	}
	dir, err := parent.OpenRoot(name)
	if err != nil {
		return nil, nil, err
	}
	opened, err := dir.Stat(".")
	if err != nil || !os.SameFile(info, opened) {
		_ = dir.Close()
		return nil, nil, fmt.Errorf("host control directory changed")
	}
	return dir, info, nil
}

// OpenRuntimeHostControlBase 只在显式启动时创建该工作区私有控制目录，停止命令不创建它。
func (scope RuntimeHostControlScope) OpenRuntimeHostControlBase(create bool) (*os.Root, error) {
	state, err := os.OpenRoot(scope.StateDir)
	if err != nil {
		return nil, err
	}
	defer state.Close()
	info, err := state.Stat(".")
	if err != nil || !os.SameFile(scope.stateInfo, info) {
		return nil, fmt.Errorf("host state directory changed")
	}
	if create {
		if err := state.Mkdir(scope.dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return nil, err
		}
	}
	result, _, err := OpenRuntimeHostPrivateDirectory(state, scope.dir)
	return result, err
}

// WriteRuntimeHostMarker 以独占创建写空标记，不覆盖文件、软链接或既有请求。
func WriteRuntimeHostMarker(root *os.Root, name string) error {
	file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	return file.Close()
}

// ReadRuntimeHostMarker 仅识别私有普通空文件；控制目录只有原宿主和同账号操作者使用。
func ReadRuntimeHostMarker(root *os.Root, name string) (bool, error) {
	info, err := root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() != 0 {
		return false, fmt.Errorf("invalid host control marker")
	}
	return true, nil
}

// ResolveDirectory 不使用默认路径，固定已存在的真实目录与其底层身份。
func ResolveDirectory(path string) (string, os.FileInfo, error) {
	if path == "" {
		return "", nil, errors.New("explicit host control directories required")
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return "", nil, err
	}
	actual, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", nil, err
	}
	info, err := os.Stat(actual)
	if err != nil {
		return "", nil, err
	}
	if !info.IsDir() {
		return "", nil, errors.New("host control path must be a directory")
	}
	return actual, info, nil
}

// RuntimeHostWorkspaceUnchanged 再核对工作区的底层身份，不宣称任何进程活性。
func (scope RuntimeHostControlScope) RuntimeHostWorkspaceUnchanged() bool {
	path, info, err := ResolveDirectory(scope.Workspace)
	return err == nil && path == scope.Workspace && os.SameFile(scope.workspaceInfo, info)
}

// WorkspaceIdentity 提供启动时固定的对象，供领取和对账核对同一目录。
func WorkspaceIdentity(scope RuntimeHostControlScope) os.FileInfo { return scope.workspaceInfo }

// StateIdentity 供持久回执与首次解析的状态目录做同一性核对。
func StateIdentity(scope RuntimeHostControlScope) os.FileInfo { return scope.stateInfo }

// ControlPath 只计算控制目录的预期位置，不能替代打开后的身份核验。
func ControlPath(scope RuntimeHostControlScope, id string) string {
	return filepath.Join(scope.StateDir, scope.dir, id)
}

// ResidentHostOriginalDirectories 复核父进程打开的两个目录确为当前审阅捕获的实体。
func (scope RuntimeHostControlScope) ResidentHostOriginalDirectories(workspace, state *os.File) bool {
	if workspace == nil || state == nil || scope.workspaceInfo == nil || scope.stateInfo == nil {
		return false
	}
	w, we := workspace.Stat()
	s, se := state.Stat()
	actual, current, err := ResolveDirectory(scope.StateDir)
	return we == nil && se == nil && w.IsDir() && s.IsDir() && os.SameFile(scope.workspaceInfo, w) && os.SameFile(scope.stateInfo, s) &&
		err == nil && actual == scope.StateDir && os.SameFile(scope.stateInfo, current) && scope.RuntimeHostWorkspaceUnchanged()
}
