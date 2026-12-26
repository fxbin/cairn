//go:build darwin && cgo && !server

// [INPUT]: 实际原生 Studio API、当前原生窗口。
// [OUTPUT]: 单次可信本机同意控制器；认证回调只在 App 已核验挑战后调用。
// [POS]: 不绑定认证回调到 Wails，不注册浏览器或 server 路由，不执行任务。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package main

import (
	"context"

	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/studio/backend"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// attachBoundedNativeConsent 仅在真正原生窗口建立后安装受信 App 同意发行者。
func attachBoundedNativeConsent(api *desktop.API, window *application.WebviewWindow) {
	if api == nil || window == nil {
		return
	}
	controller, err := app.NewNativeBoundedConsentControllerV2(func(ctx context.Context, review app.NativeBoundedConsentReviewV2) error {
		detail, reason, revoke, err := boundedNativeReviewText(boundedNativePresentation{Scope: review.Scope, ReviewDigest: review.ReviewDigest, ChallengeID: review.ChallengeID, HostID: review.HostID, Workspace: review.Workspace, Intent: review.Intent})
		if err != nil {
			return err
		}
		return authenticateBoundedNativeWindow(ctx, window, detail, reason, revoke)
	})
	if err == nil && controller != nil {
		api.AttachNativeBoundedConsent(controller)
	}
}
