//go:build server || !darwin || !cgo

// [INPUT]: 非受支持原生平台或服务构建。
// [OUTPUT]: 明确拒绝本机身份认证，不存在模拟或无头回退。
// [POS]: 不访问路径、窗口、密钥或任何实际授权。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package main

import (
	"context"
	"errors"

	"github.com/wailsapp/wails/v3/pkg/application"
)

func authenticateBoundedNativeWindow(_ context.Context, _ *application.WebviewWindow, _, _ string, _ bool) error {
	return errors.New("native bounded consent requires native macOS with cgo")
}
