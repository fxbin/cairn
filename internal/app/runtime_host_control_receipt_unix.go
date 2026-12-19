//go:build darwin || linux

// [INPUT]: 已打开的私有控制根与固定的回执文件名。
// [OUTPUT]: 只读非阻塞句柄；不跟随最后一段符号链接。
// [POS]: 防止读取时对换为链接或管道导致逃逸或挂起。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"os"
	"syscall"
)

// openRuntimeHostReceipt 只打开窄只读句柄，调用者继续核对文件身份与长度。
func openRuntimeHostReceipt(root *os.Root, name string) (*os.File, error) {
	return root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
}
