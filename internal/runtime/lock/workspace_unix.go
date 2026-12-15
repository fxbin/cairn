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
	invalid := errors.New("existing private workspace lock required")
	before, err := os.Lstat(path)
	if err != nil || !validExistingLock(before) {
		return nil, invalid
	}
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, invalid
	}
	opened, err := file.Stat()
	if err != nil || !validExistingLock(opened) || !os.SameFile(before, opened) {
		_ = file.Close()
		return nil, invalid
	}
	lease, err := tryExclusive(file)
	if err != nil {
		return nil, err
	}
	after, err := os.Lstat(path)
	if err != nil || !validExistingLock(after) || !os.SameFile(opened, after) {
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
