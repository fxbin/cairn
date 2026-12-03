// [INPUT]: 当前主 Run 和明确的 /compact 或 /compact --preview 意图。
// [OUTPUT]: 只读预览或排队回执，不回显模型正文。
// [POS]: 独立于主 Run 的输入及审批；由 Core 在安全点真正压缩。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 手动压缩的终端入口。
// Author: fxbin
package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/domain"
)

// manualCompactResult 表示 UI 操作结果，排队不冒充运行检查点。
type manualCompactResult struct {
	runID domain.RunID
	line  string
	err   error
}

// manualCompactCommand 区分运行时真正触发、只读预览和空闲态历史用量。
func (console *RunConsole) manualCompactCommand(text string) (bool, tea.Cmd) {
	name, arg, _ := strings.Cut(strings.TrimSpace(text), " ")
	if name != "/compact" {
		return false, nil
	}
	arg = strings.TrimSpace(arg)
	if arg != "" && arg != "--preview" {
		console.appendLine(warnStyle.Render("用法: 运行中 /compact · 只读 /compact --preview"))
		return true, nil
	}
	if arg == "" && console.mode != consoleRunning && console.mode != consoleApproval {
		console.appendCompactStatus()
		return true, nil
	}
	runID := console.sideCurrentSource()
	if runID == "" {
		console.appendLine(warnStyle.Render("当前还没有可定位的主 Run"))
		return true, nil
	}
	options := app.ManualCompactionOptions{Scope: app.SideSessionScope{
		Workspace: console.input.Workspace, StateDir: console.input.StateDir, Config: console.input.Config,
	}, RunID: runID}
	service, ctx := console.input.Service, console.rootCtx
	return true, func() tea.Msg {
		result := manualCompactResult{runID: runID}
		if arg == "--preview" {
			view, err := service.PreviewManualCompaction(ctx, options)
			result.err = err
			if err == nil {
				result.line = fmt.Sprintf("只读预览 · 安全点 %d · 新关闭轮次 %d · 活动 Pin %d · 已排队请求 %d",
					view.ThroughSeq, view.NewClosedTurns, view.ActivePins, view.PendingRequestSeq)
			}
			return result
		}
		seq, err := service.RequestManualCompaction(ctx, options)
		result.err = err
		if err == nil {
			result.line = fmt.Sprintf("手动压缩已排队 · 请求事件 %d · 等待下一安全点", seq)
		}
		return result
	}
}
