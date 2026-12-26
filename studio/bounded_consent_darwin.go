//go:build darwin && cgo && !server

// [INPUT]: 原生 Studio 实际已审阅的清单文本与当前窗口；不接受前端认证值。
// [OUTPUT]: 系统本机认证成功或有界失败，仅供进程内受信 App 发行者调用。
// [POS]: 不创建持久授权、密钥、Host 或业务状态；没有系统成功回调一律拒绝。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package main

/*
#cgo CFLAGS: -mmacosx-version-min=12.0 -x objective-c -fobjc-arc -fblocks
#cgo LDFLAGS: -framework Cocoa -framework LocalAuthentication -framework SystemConfiguration
#include <stdint.h>
#include <stdlib.h>
#include <stddef.h>

int cairnBoundedNativeBegin(void* window, const char* detail, size_t detailLength, const char* reason, size_t reasonLength, uint64_t token, int revoke);
void cairnBoundedNativeCancel(uint64_t token);
*/
import "C"

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"
	"unicode/utf8"
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/application"
)

const boundedNativeAuthWait = 2 * time.Minute

var boundedNativeAuthSessions boundedNativeSessions

// authenticateBoundedNativeWindow 在原生 Cocoa 中显示 App 冻结的精确清单，只等真实本机认证。
func authenticateBoundedNativeWindow(ctx context.Context, window *application.WebviewWindow, detail, reason string, revoke bool) error {
	if window == nil || ctx == nil || ctx.Err() != nil || len(detail) == 0 || len(detail) > 16<<10 ||
		len(reason) == 0 || len(reason) > 512 || !utf8.ValidString(detail) || !utf8.ValidString(reason) ||
		strings.ContainsRune(detail, 0) || strings.ContainsRune(reason, 0) || os.Getuid() <= 0 || os.Getuid() != os.Geteuid() {
		return errors.New("native bounded consent is unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, boundedNativeAuthWait)
	defer cancel()
	token, result, ok := boundedNativeAuthSessions.begin()
	if !ok {
		return errors.New("native bounded consent is already awaiting a decision")
	}
	defer boundedNativeAuthSessions.retire(token)
	cancelNative := func() {
		application.InvokeAsync(func() { C.cairnBoundedNativeCancel(C.uint64_t(token)) })
	}
	// 在受信 AppKit 主线程显示清单，不使用 WebView。
	application.InvokeAsync(func() {
		if ctx.Err() != nil {
			boundedNativeAuthSessions.deliver(token, boundedNativeResult{outcome: 4})
			return
		}
		handle := window.NativeWindow()
		if handle == nil {
			boundedNativeAuthSessions.deliver(token, boundedNativeResult{outcome: 3})
			return
		}
		a, b := C.CString(detail), C.CString(reason)
		defer C.free(unsafe.Pointer(a))
		defer C.free(unsafe.Pointer(b))
		var revoking C.int
		if revoke {
			revoking = 1
		}
		started := C.cairnBoundedNativeBegin(handle, a, C.size_t(len(detail)), b, C.size_t(len(reason)), C.uint64_t(token), revoking)
		if started != 1 {
			boundedNativeAuthSessions.deliver(token, boundedNativeResult{outcome: 3})
		}
	})
	select {
	case <-ctx.Done():
		cancelNative()
		return errors.New("native bounded consent cancelled or unavailable")
	case actual := <-result:
		if ctx.Err() != nil {
			cancelNative()
			return errors.New("native bounded consent expired before confirmation")
		}
		if actual.outcome != 1 || actual.uid != uint32(os.Getuid()) || os.Getuid() != os.Geteuid() {
			return errors.New("native bounded consent declined or unconfirmed")
		}
		return nil
	}
}

//export cairnBoundedConsentFinished
func cairnBoundedConsentFinished(token C.uint64_t, outcome C.int, uid C.uint32_t) {
	// 只有原生桥调用该符号，不注册为 Wails 方法。
	boundedNativeAuthSessions.deliver(uint64(token), boundedNativeResult{outcome: int(outcome), uid: uint32(uid)})
}
