//go:build darwin || linux

// Package lock 提供 Cairn 单工作区运行保障的进程级一半；逻辑上的非终态运行由 Journal 另行检查。
package lock

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// ErrHeld 表示已有进程持有同一工作区锁。
var ErrHeld = errors.New("workspace lock is already held")

// Lock 保存当前进程持有的 Unix 文件锁。
type Lock struct{ file *os.File }

// Acquire 创建并以非阻塞独占方式获取给定路径的工作区锁。
func Acquire(path string) (*Lock, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("create lock directory: %w", err)
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open workspace lock: %w", err)
	}
	return tryExclusive(file)
}

// AcquireExisting 锁住现有的私有 Unix 工作区文件。预览路径不创建文件或父目录，
// 不跟随末级符号链接，并确认实际锁住的文件仍是该路径指向的同一个文件。
func AcquireExisting(path string) (*Lock, error) {
	return acquireExistingMatching(path, nil)
}

// AcquireExistingPinned 锁住调用者已观察的同一私有文件身份。路径前后恢复到原对象也不能将锁在别处的描述符视为成功。
func AcquireExistingPinned(path string, expected os.FileInfo) (*Lock, error) {
	if expected == nil || !validExistingLock(expected) {
		return nil, errors.New("existing private workspace lock identity required")
	}
	return acquireExistingMatching(path, expected)
}

// acquireExistingMatching 保留原预览锁语义；指定身份时同时核对持锁描述符与路径。
func acquireExistingMatching(path string, expected os.FileInfo) (*Lock, error) {
	invalid := errors.New("existing private workspace lock required")
	before, err := os.Lstat(path)
	if err != nil || !validExistingLock(before) || (expected != nil && !os.SameFile(expected, before)) {
		return nil, invalid
	}
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, invalid
	}
	opened, err := file.Stat()
	if err != nil || !validExistingLock(opened) || !os.SameFile(before, opened) || (expected != nil && !os.SameFile(expected, opened)) {
		_ = file.Close()
		return nil, invalid
	}
	lease, err := tryExclusive(file)
	if err != nil {
		return nil, err
	}
	// 只有实际持锁的描述符与外部观察一致，才接受当前路径的最终核对。
	if expected != nil {
		locked, lockedErr := file.Stat()
		if lockedErr != nil || !validExistingLock(locked) || !os.SameFile(expected, locked) || !os.SameFile(opened, locked) {
			_ = lease.Release()
			return nil, invalid
		}
	}
	after, err := os.Lstat(path)
	if err != nil || !validExistingLock(after) || !os.SameFile(opened, after) || (expected != nil && !os.SameFile(expected, after)) {
		_ = lease.Release()
		return nil, invalid
	}
	return lease, nil
}

// validExistingLock 拒绝非常规文件、他人拥有或非私有的工作区锁。
func validExistingLock(info os.FileInfo) bool {
	owner, ok := info.Sys().(*syscall.Stat_t)
	return ok && uint32(owner.Uid) == uint32(os.Geteuid()) && owner.Nlink == 1 &&
		info.Mode().IsRegular() && info.Mode().Perm() == 0600
}

// tryExclusive 获取与常规运行相同的非阻塞锁；失败即关闭传入的句柄。
func tryExclusive(file *os.File) (*Lock, error) {
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		file.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			return nil, ErrHeld
		}
		return nil, fmt.Errorf("acquire workspace lock: %w", err)
	}
	return &Lock{file: file}, nil
}

// Release 释放文件锁并关闭底层文件；对空锁调用是安全的。
func (lock *Lock) Release() error {
	if lock == nil || lock.file == nil {
		return nil
	}
	err := syscall.Flock(int(lock.file.Fd()), syscall.LOCK_UN)
	closeErr := lock.file.Close()
	lock.file = nil
	if err != nil {
		return err
	}
	return closeErr
}
