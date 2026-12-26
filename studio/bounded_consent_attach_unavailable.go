//go:build server || !darwin || !cgo

// [INPUT]: 非受支持原生平台或服务构建。
// [OUTPUT]: 不安装可信本机同意控制器。
// [POS]: 不提供无头模拟、HTTP 或系统认证回退。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package main

import (
	"github.com/fxbin/cairn/studio/backend"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// attachBoundedNativeConsent 在非受支持平台明确不安装认证控制器。
func attachBoundedNativeConsent(_ *desktop.API, _ *application.WebviewWindow) {}
