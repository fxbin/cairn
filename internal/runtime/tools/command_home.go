// command_home.go 为宿主与原生沙箱后端的命令子进程提供 Cairn 拥有的受控 HOME。
// 环境白名单不继承宿主 HOME，子进程此前完全没有 HOME：依赖主目录的工具行为因此不
// 确定，go 的模块索引还会在这种环境下沿用主模块的旧文件清单，让新增的测试文件被静默
// 忽略。受控目录落在当前进程的临时目录下，属于沙箱始终可写的临时根，不需要新增规则。
//
// [INPUT]: 当前进程的临时目录、工作区根。
// [OUTPUT]: 受控 HOME 目录与环境条目，或失败关闭的错误。
// [POS]: 只创建和删除自己拥有的临时目录；不读取、不继承宿主 HOME。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package tools

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// commandHomeEnv 是主目录环境变量的名字。本合同只覆盖类 Unix 平台；Windows 以
// USERPROFILE 为主目录，不在范围内。
const commandHomeEnv = "HOME"

// CommandHome 是一次装配为命令子进程拥有的受控主目录：空的私有目录，随装配释放。
type CommandHome struct {
	dir string
}

// NewCommandHome 在当前进程的临时目录下创建空的受控 HOME，供指定工作区的命令使用。
// 临时目录落在工作区之内时不提供，返回 nil 且无错误，命令保持没有 HOME 的行为。
func NewCommandHome(workspaceRoot string) (*CommandHome, error) {
	if !commandHomeUsable(workspaceRoot) {
		return nil, nil
	}
	dir, err := os.MkdirTemp("", "cairn-home-")
	if err != nil {
		return nil, fmt.Errorf("create command home: %w", err)
	}
	return &CommandHome{dir: dir}, nil
}

// Dir 返回受控 HOME 的绝对路径；未提供或已释放时返回空串。
func (home *CommandHome) Dir() string {
	if home == nil {
		return ""
	}
	return home.dir
}

// Release 删除受控 HOME；目录已不存在视为成功。释放后 Dir 返回空串。
func (home *CommandHome) Release() error {
	if home == nil || home.dir == "" {
		return nil
	}
	dir := home.dir
	home.dir = ""
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("release command home: %w", err)
	}
	return nil
}

// processCommandHomes 保存本进程经回退创建的受控 HOME，按工作区根区分。
var (
	processCommandHomesMu sync.Mutex
	processCommandHomes   = map[string]string{}
)

// processCommandHome 返回本进程为工作区惰性创建的受控 HOME。它是装配没有挂
// CommandHome 时的回退，保证任何宿主或原生沙箱命令都不会没有 HOME。目录在进程内按
// 工作区复用，被外部删除后重新创建；由系统临时目录的清理策略回收。
func processCommandHome(workspaceRoot string) (string, error) {
	if !commandHomeUsable(workspaceRoot) {
		return "", nil
	}
	processCommandHomesMu.Lock()
	defer processCommandHomesMu.Unlock()
	if dir, exists := processCommandHomes[workspaceRoot]; exists {
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			return dir, nil
		}
	}
	dir, err := os.MkdirTemp("", "cairn-home-")
	if err != nil {
		return "", fmt.Errorf("create command home: %w", err)
	}
	processCommandHomes[workspaceRoot] = dir
	return dir, nil
}

// ReleaseCommandHomes 删除本进程经回退创建的全部受控 HOME，并清空登记。仍在使用这些
// 目录的命令会失去主目录，只应在进程不再启动命令时调用；删除失败被忽略。
func ReleaseCommandHomes() {
	processCommandHomesMu.Lock()
	defer processCommandHomesMu.Unlock()
	for workspaceRoot, dir := range processCommandHomes {
		_ = os.RemoveAll(dir)
		delete(processCommandHomes, workspaceRoot)
	}
}

// commandHomeUsable 报告能否为工作区提供受控 HOME。当前进程的临时目录落在工作区之内
// 时不提供：受控目录会成为工作区内容，进入漂移观察与验证视野，此时保持没有 HOME 的
// 行为。取不到绝对临时目录时同样不提供。
func commandHomeUsable(workspaceRoot string) bool {
	tempDir := os.TempDir()
	if tempDir == "" || !filepath.IsAbs(tempDir) {
		return false
	}
	if strings.TrimSpace(workspaceRoot) == "" {
		return true
	}
	return !pathWithin(filepath.Clean(tempDir), filepath.Clean(workspaceRoot))
}
