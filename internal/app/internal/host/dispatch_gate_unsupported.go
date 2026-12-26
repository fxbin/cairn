//go:build !darwin && !linux

// [INPUT]: 未支持平台上的宿主控制请求。
// [OUTPUT]: 明确拒绝而非退化为无锁运行。
// [POS]: 不接本地工作流或侧效应。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package host

import (
	"context"
	"errors"
	"os"
)

// HostControlDispatchLock 在不支持平台上保留相同名称，避免改变调用端的合同。
const HostControlDispatchLock = "dispatch.lock"

// AcquireHostControlDispatchGate 在缺少兼容私有锁的平台上拒绝运行。
func AcquireHostControlDispatchGate(context.Context, *os.Root, bool) (func(), error) {
	return nil, errors.New("supervisor control is supported on macOS and Linux")
}
