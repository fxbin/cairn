//go:build !darwin && !linux

// [INPUT]: 请求固定响应排练的目录。
// [OUTPUT]: 没有可核目录身份时拒绝。
// [POS]: 不改变其他平台的工作流。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import "errors"

// builderFixedPairStateIdentity 在尚未支持目录身份的系统失败关闭。
func builderFixedPairStateIdentity(_ string) (string, string, error) {
	return "", "", errors.New("local fixed-response dual Worker rehearsal is supported on macOS and Linux")
}
