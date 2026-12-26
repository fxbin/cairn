//go:build server || !darwin || !cgo

// [INPUT]: 服务构建或非受支持平台。
// [OUTPUT]: 本机限定同意入口明确关闭。
// [POS]: 不接受无头或模拟认证回退。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package desktop

const nativeBoundedConsentEnabled = false
