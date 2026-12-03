// [INPUT]: 用户的检查命令、当前主 Run 与已装配工作区。
// [OUTPUT]: 有来源的用量和覆盖摘要，未记录值保持未知。
// [POS]: 屏幕输出不发给模型，不进入输入队列或审批。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 终端中的只读上下文检查。
// Author: fxbin
package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/fxbin/cairn/internal/app"
)

// contextInspectResult 只携带检查投影，不含消息正文。
type contextInspectResult struct {
	view app.ContextInspection
	err  error
}

// contextInspectCommand 在用户提示和执行过程中都拦截只读命令。
func (console *RunConsole) contextInspectCommand(text string) (bool, tea.Cmd) {
	name, extra, _ := strings.Cut(strings.TrimSpace(text), " ")
	if name != "/context-inspect" {
		return false, nil
	}
	runID := console.sideCurrentSource()
	if strings.TrimSpace(extra) != "" || runID == "" {
		console.appendLine(warnStyle.Render("用法: /context-inspect。需要已知的主 Run。"))
		return true, nil
	}
	options := app.ManualCompactionOptions{RunID: runID, Scope: app.SideSessionScope{
		Workspace: console.input.Workspace, StateDir: console.input.StateDir, Config: console.input.Config,
	}}
	service, ctx := console.input.Service, console.rootCtx
	return true, func() tea.Msg {
		view, err := service.InspectContext(ctx, options)
		return contextInspectResult{view: view, err: err}
	}
}

// showContextInspectResult 显示可核验的已记录数据，不预测下一模型请求。
func (console *RunConsole) showContextInspectResult(result contextInspectResult) {
	if result.err != nil {
		console.appendLine(warnStyle.Render("上下文检查失败：" + result.err.Error()))
		return
	}
	view := result.view
	console.appendLine(dimStyle.Render(fmt.Sprintf("Run %s · 观察截至事件 %d · 活动 Pin %d", view.RunID, view.ObservedAt.Seq, view.ActivePins)))
	render := func(label string, data *app.ContextPromptMeasurement) {
		if data == nil {
			console.appendLine(dimStyle.Render(label + "：未记录"))
			return
		}
		console.appendLine(dimStyle.Render(fmt.Sprintf("%s：%d 输入 token · 事件 %d", label, data.Tokens, data.Seq)))
	}
	render("最近 Provider 实际回报", view.LastProvider)
	render("最近运行时估算", view.LastEstimated)
	if view.Prefix != nil {
		console.appendLine(dimStyle.Render(fmt.Sprintf("前缀检查点：至事件 %d", view.Prefix.LastSeq)))
	}
	if view.Range != nil {
		console.appendLine(dimStyle.Render(fmt.Sprintf("区间检查点：事件 %d–%d", view.Range.FirstSeq, view.Range.LastSeq)))
	}
	if view.PendingCompactionSeq != 0 {
		console.appendLine(dimStyle.Render(fmt.Sprintf("压缩排队：事件 %d", view.PendingCompactionSeq)))
	}
}
