//go:build !darwin && !linux

// [INPUT]: 不支持宿主控制的本机平台。
// [OUTPUT]: 明确拒绝，不降级读取文件。
// [POS]: 不接任何执行链。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"errors"
	"os"
)

// openRuntimeHostReceipt 在不支持的系统拒绝打开宿主控制文件。
func openRuntimeHostReceipt(*os.Root, string) (*os.File, error) {
	return nil, errors.New("manual service is supported on macOS and Linux")
}
