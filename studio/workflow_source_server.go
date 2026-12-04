//go:build server

// [INPUT]: HTTP 模式的 Studio 服务装配。
// [OUTPUT]: 无命名模型来源的 Studio 服务。
// [POS]: 即使存在启动变量，server 模式仍禁用候选来源。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package main

import desktop "github.com/fxbin/cairn/studio/backend"

// newStudioService 在 server 模式保留默认未启用状态。
func newStudioService(api *desktop.API) *desktop.Service {
	return desktop.NewService(api)
}
