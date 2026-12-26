//go:build !darwin

// [INPUT]: 明确的居留宿主调用。
// [OUTPUT]: 非 Darwin 平台明确拒绝；不回退或启动后台执行。
// [POS]: 仅保持 CLI 平台入口完整。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package cli

import (
	"context"
	"fmt"
)

// runtimeHostResidentStart 在非支持平台失败关闭。
func (command Command) runtimeHostResidentStart(context.Context, []string) int {
	fmt.Fprintln(command.Stderr, "resident host is supported on macOS only")
	return ExitDenied
}

// runtimeHostResidentChild 在非支持平台不会打开继承句柄。
func (command Command) runtimeHostResidentChild(context.Context, []string) int {
	return ExitDenied
}

func (command Command) runtimeHostResidentMiniMaxCommand(context.Context, string, []string) int {
	return ExitDenied
}
