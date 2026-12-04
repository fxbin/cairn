//go:build !server

// [INPUT]: 操作员通过原生启动环境选择的明确命名预设。
// [OUTPUT]: 默认关闭且分别启用的草案来源与模型汇总。
// [POS]: 不在启动时解析凭据或请求模型。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package main

import (
	"os"

	desktop "github.com/fxbin/cairn/studio/backend"
)

// newStudioService 只允许原生模式显式启用指定的候选与数据预设。
func newStudioService(api *desktop.API) *desktop.Service {
	return desktop.NewServiceWithNamedBuilderSources(api, os.Getenv("CAIRN_STUDIO_DRAFT_PROVIDER"), os.Getenv("CAIRN_STUDIO_MODEL_DATA_PROVIDER"))
}
