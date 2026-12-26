//go:build darwin || linux

// [INPUT]: 原宿主的私有控制目录与当前调用上下文。
// [OUTPUT]: 协调原有停止请求与监督器下一项入场；旧单任务进程无新门。
// [POS]: 只复用本机私有文件锁；不提供执行权限。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package host

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/fxbin/cairn/internal/runtime/lock"
)

// HostControlDispatchLock 命名监督器下一项入场与停止请求共同使用的私有锁。
const HostControlDispatchLock = "dispatch.lock"

// AcquireHostControlDispatchGate 只在监督器事务内协调停止与入场，不在工作期间持锁。
func AcquireHostControlDispatchGate(ctx context.Context, root *os.Root, required bool) (func(), error) {
	info, err := root.Lstat(HostControlDispatchLock)
	if errors.Is(err, os.ErrNotExist) && !required {
		// #317 单次服务不创建监督器入场门。
		return func() {}, nil
	}
	if err != nil {
		return nil, err
	}
	bounded, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	for bounded.Err() == nil {
		held, err := lock.AcquireExistingPinned(filepath.Join(root.Name(), HostControlDispatchLock), info)
		if err == nil {
			current, statErr := os.Lstat(filepath.Join(root.Name(), HostControlDispatchLock))
			if statErr != nil || !os.SameFile(info, current) {
				_ = held.Release()
				return nil, errors.New("supervisor control changed")
			}
			return func() { _ = held.Release() }, nil
		}
		if !errors.Is(err, lock.ErrHeld) {
			return nil, err
		}
		select {
		case <-bounded.Done():
		case <-time.After(10 * time.Millisecond):
		}
	}
	return nil, bounded.Err()
}
