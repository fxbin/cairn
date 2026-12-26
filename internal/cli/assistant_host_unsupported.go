//go:build !darwin && !linux

// [INPUT]: 不支持独立会话的平台。
// [OUTPUT]: 后台启动拒绝。
// [POS]: 前台 watch 仍可显式使用。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package cli

import (
	"context"
	"errors"
	"github.com/fxbin/cairn/internal/app"
)

// startMandateHost 明确拒绝，不回退到其他方式启动进程。
func startMandateHost(context.Context, app.MandateCommand) (app.MandateHost, error) {
	return app.MandateHost{}, errors.New("后台值守只支持 macOS 和 Linux")
}
