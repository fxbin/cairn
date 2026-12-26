//go:build darwin || linux

// [INPUT]: 既有私有宿主锁。
// [OUTPUT]: 是否有进程占用此锁。
// [POS]: 状态查询不创建文件，不对进程发信号。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"errors"
	"github.com/fxbin/cairn/internal/runtime/lock"
)

// mandateHeld 瞬时探测后立即释放。未知错误不解释为中断。
func mandateHeld(path string) (bool, error) {
	lease, err := lock.AcquireExisting(path)
	if errors.Is(err, lock.ErrHeld) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return false, lease.Release()
}
