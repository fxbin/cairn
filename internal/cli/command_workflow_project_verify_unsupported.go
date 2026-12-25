//go:build !darwin && !linux

// [INPUT]: 显式离线双检查命令。
// [OUTPUT]: 当前平台不支持的明确拒绝。
// [POS]: 不读 stdin、不创建任何计划、领取或执行结果。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package cli

import (
	"context"
	"fmt"
)

// workflowProjectVerify 在未支持的平台失败关闭，不经过普通工作流或凭据入口。
func (command Command) workflowProjectVerify(_ context.Context, _ []string) int {
	fmt.Fprintln(command.Stderr, "workflow project-verify is unavailable on this platform")
	return ExitDenied
}
