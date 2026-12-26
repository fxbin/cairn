//go:build darwin && cgo && !server

// [INPUT]: 原生 macOS cgo 桌面构建。
// [OUTPUT]: 可安装真正本机授权控制器。
// [POS]: 是否实际可用仍由原生壳注入的控制器决定。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package desktop

const nativeBoundedConsentEnabled = true
