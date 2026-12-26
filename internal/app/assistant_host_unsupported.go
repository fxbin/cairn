//go:build !darwin && !linux

// [INPUT]: 非 Unix 平台的宿主锁观察请求。
// [OUTPUT]: 不支持独立宿主的明确错误。
// [POS]: 不用 PID 或陈旧回执代替进程锁。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import "errors"

// mandateHeld 不支持既有锁探测时拒绝推断。
func mandateHeld(string) (bool, error) { return false, errors.New("当前平台不支持后台值守") }
