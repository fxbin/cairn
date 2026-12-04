//go:build !server

// [INPUT]: 操作员通过原生启动环境选择的明确命名预设。
// [OUTPUT]: 默认关闭的草案来源入口。
// [POS]: 不在启动时解析凭据或请求模型。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package main

import (
	"os"

	desktop "github.com/fxbin/cairn/studio/backend"
)

// newStudioService 仅允许原生模式显式启用指定的候选预设。
func newStudioService(api *desktop.API) *desktop.Service {
	return desktop.NewServiceWithNamedWorkflowDraftSource(api, os.Getenv("CAIRN_STUDIO_DRAFT_PROVIDER"))
}
