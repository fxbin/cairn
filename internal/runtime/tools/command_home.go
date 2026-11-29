// command_home.go 为宿主与原生沙箱后端的命令子进程提供 Cairn 拥有的受控 HOME。
// 环境白名单不继承宿主 HOME，子进程此前完全没有 HOME：依赖主目录的工具行为因此不
// 确定，go 的模块索引还会在这种环境下沿用主模块的旧文件清单，让新增的测试文件被静默
// 忽略。受控目录落在沙箱始终可写的临时根下，不需要新增任何规则。
//
// [INPUT]: 当前进程的临时目录、平台的固定临时根与沙箱自建根、工作区根。
// [OUTPUT]: 受控 HOME 目录与环境条目，或失败关闭的错误。
// [POS]: 只选择位置、创建和删除自己拥有的临时目录；不读取、不继承宿主 HOME。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package tools

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// commandHomeEnv 是主目录环境变量的名字。本合同只覆盖类 Unix 平台；Windows 以
// USERPROFILE 为主目录，不在范围内。
const commandHomeEnv = "HOME"

// commandHomePrefix 是受控 HOME 目录名的前缀。
const commandHomePrefix = "cairn-home-"

// CommandHome 是一次装配为命令子进程拥有的受控主目录：空的私有目录，在第一条命令
// 启动时创建，随装配释放。从不启动命令的装配不会在文件系统上留下任何东西。
type CommandHome struct {
	mu       sync.Mutex
	base     string
	dir      string
	released bool
}

// NewCommandHome 为指定工作区的命令准备受控 HOME：只选择位置，不创建目录。本平台
// 没有可用的位置时返回 nil，命令保持没有 HOME 的行为。
func NewCommandHome(workspaceRoot string) *CommandHome {
	base := commandHomeBase(os.TempDir(), workspaceRoot)
	if base == "" {
		return nil
	}
	return &CommandHome{base: base}
}

// Ensure 返回受控 HOME 的绝对路径，首次调用时创建目录。目录被外部删除，或装配已经
// 释放后再使用，都返回错误：这属于装配生命周期的误用，失败关闭而不是让命令悄悄退回
// 没有主目录。
func (home *CommandHome) Ensure() (string, error) {
	if home == nil {
		return "", nil
	}
	home.mu.Lock()
	defer home.mu.Unlock()
	if home.released {
		return "", errors.New("command home was already released")
	}
	if home.dir != "" {
		if info, err := os.Stat(home.dir); err == nil && info.IsDir() {
			return home.dir, nil
		}
		return "", fmt.Errorf("command home %q is no longer available", home.dir)
	}
	dir, err := os.MkdirTemp(home.base, commandHomePrefix)
	if err != nil {
		return "", fmt.Errorf("create command home: %w", err)
	}
	home.dir = dir
	return dir, nil
}

// Release 删除受控 HOME；目录不存在或尚未创建时视为成功。释放后 Ensure 返回错误。
func (home *CommandHome) Release() error {
	if home == nil {
		return nil
	}
	home.mu.Lock()
	defer home.mu.Unlock()
	home.released = true
	if home.dir == "" {
		return nil
	}
	dir := home.dir
	home.dir = ""
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("release command home: %w", err)
	}
	return nil
}

// processCommandHomeState 保存本进程惰性创建的回退受控 HOME。整个进程只建一个目录，
// 各工作区共用，由互斥量保护读、建、写与释放。
var processCommandHomeState struct {
	mu  sync.Mutex
	dir string
}

// processCommandHome 返回本进程惰性创建的受控 HOME。它是装配没有挂
// CommandHome 时的回退，保证任何宿主或原生沙箱命令都不会没有 HOME。目录在进程内
// 复用，被外部删除后重新创建；位置按第一次调用时的工作区选定，由系统临时目录的
// 清理策略回收。
func processCommandHome(workspaceRoot string) (string, error) {
	processCommandHomeState.mu.Lock()
	defer processCommandHomeState.mu.Unlock()
	if processCommandHomeState.dir != "" {
		if info, err := os.Stat(processCommandHomeState.dir); err == nil && info.IsDir() {
			return processCommandHomeState.dir, nil
		}
		processCommandHomeState.dir = ""
	}
	base := commandHomeBase(os.TempDir(), workspaceRoot)
	if base == "" {
		return "", nil
	}
	dir, err := os.MkdirTemp(base, commandHomePrefix)
	if err != nil {
		return "", fmt.Errorf("create command home: %w", err)
	}
	processCommandHomeState.dir = dir
	return dir, nil
}

// releaseCommandHomes 删除本进程经回退创建的受控 HOME，并清空登记。仍在使用这个目录
// 的命令会失去主目录，只应在进程不再启动命令时调用；删除失败被忽略。
func releaseCommandHomes() {
	processCommandHomeState.mu.Lock()
	defer processCommandHomeState.mu.Unlock()
	if processCommandHomeState.dir != "" {
		_ = os.RemoveAll(processCommandHomeState.dir)
	}
	processCommandHomeState.dir = ""
}

// commandHomeBase 为受控 HOME 选择父目录：当前进程的临时目录可用就用它；它不是绝对
// 路径、落在工作区之内，或落在沙箱自建、看不到宿主同名路径的位置时，退回到第一个固定
// 临时根。两者都没有时返回空串，表示本平台不提供受控 HOME。
func commandHomeBase(tempDir, workspaceRoot string) string {
	fixed, provided := sandboxTempLayout()
	return commandHomeBaseFor(tempDir, workspaceRoot, fixed, provided, resolveSandboxDir)
}

// commandHomeBaseFor 是 commandHomeBase 的可注入实现：resolve 把路径规范成不含符号
// 链接的真实路径，解析失败时按原样比较。工作区根在比较前同样取真实路径。
func commandHomeBaseFor(tempDir, workspaceRoot string, fixed, provided []string, resolve func(string) (string, error)) string {
	if tempDir != "" && filepath.IsAbs(tempDir) {
		candidate := filepath.Clean(tempDir)
		canonical, err := resolve(candidate)
		if err != nil {
			canonical = candidate
		}
		insideWorkspace := false
		if strings.TrimSpace(workspaceRoot) != "" {
			canonicalWorkspace, err := resolve(filepath.Clean(workspaceRoot))
			if err != nil {
				canonicalWorkspace = filepath.Clean(workspaceRoot)
			}
			insideWorkspace = pathWithin(canonical, canonicalWorkspace)
		}
		if !insideWorkspace && !pathWithinAny(canonical, provided) {
			return candidate
		}
	}
	if len(fixed) == 0 {
		return ""
	}
	return fixed[0]
}
