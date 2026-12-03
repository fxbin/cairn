// [INPUT]: 用户显式发起的检索词、当前主 Run 和工作区。
// [OUTPUT]: 只读的脱敏命中及来源位置。
// [POS]: 界面结果不会写到 Journal 或发送给 Provider。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 当前运行历史的终端查找。
// Author: fxbin
package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/fxbin/cairn/internal/app"
)

// contextRecallResult 只供界面渲染指定 Run 的一页历史。
type contextRecallResult struct {
	page app.ContextRecallPage
	err  error
}

// contextRecallCommand 在输入、执行与审批时拦截只读检索命令，不送入任务队列。
func (console *RunConsole) contextRecallCommand(text string) (bool, tea.Cmd) {
	name, query, _ := strings.Cut(strings.TrimSpace(text), " ")
	if name != "/recall" {
		return false, nil
	}
	query = strings.TrimSpace(query)
	runID := console.sideCurrentSource()
	if query == "" || runID == "" {
		console.appendLine(warnStyle.Render("用法: /recall <关键词>。需要已知的主 Run。"))
		return true, nil
	}
	options := app.ContextRecallOptions{Scope: app.SideSessionScope{
		Workspace: console.input.Workspace, StateDir: console.input.StateDir, Config: console.input.Config,
	}, RunID: runID, Query: query, Limit: app.DefaultContextRecallLimit}
	service, ctx := console.input.Service, console.rootCtx
	return true, func() tea.Msg {
		page, err := service.RecallContext(ctx, options)
		return contextRecallResult{page: page, err: err}
	}
}

// showContextRecallResult 明确标注可复核来源，不改变当前输入与审批。
func (console *RunConsole) showContextRecallResult(result contextRecallResult) {
	if result.err != nil {
		console.appendLine(warnStyle.Render("历史检索失败：" + result.err.Error()))
		return
	}
	console.appendLine(dimStyle.Render(fmt.Sprintf("Run %s · 历史检索 · %d 项", result.page.RunID, len(result.page.Hits))))
	for _, hit := range result.page.Hits {
		console.appendLine(dimStyle.Render(fmt.Sprintf("事件 %d · %s · %s", hit.Seq, hit.Source, hit.Excerpt)))
	}
	if result.page.NextBeforeSeq > 0 {
		console.appendLine(dimStyle.Render(fmt.Sprintf("继续查看可在命令行用 session recall --before-seq %d", result.page.NextBeforeSeq)))
	}
}
