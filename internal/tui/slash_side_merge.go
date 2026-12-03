// [INPUT]: 旁路历史、当前主 Run 及 App 的摘录合并门面。
// [OUTPUT]: 历史选择、来源预览、显式合并和回执查询。
// [POS]: 独立于主运行的输入和事件。待审批时使用单独命令框。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 本文件连接终端旁路摘录审阅与合并回执。
// Author: fxbin
package tui

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/charmbracelet/bubbles/textarea"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/domain"
)

// sideMergeConsoleState 保留本次审阅锚点和最近回执。主任务从未直接消费这些值。
type sideMergeConsoleState struct {
	busy          bool
	preview       *app.ContextMergePreview
	receiptID     string
	receiptTarget domain.RunID
	promptOpen    bool
	commandField  textarea.Model
}

// sideMergeConsoleResult 通过旁路视图投影读取或写入结果。
type sideMergeConsoleResult struct {
	status    string
	response  string
	sessionID string
	runID     domain.RunID
	preview   *app.ContextMergePreview
	receipt   *app.ContextMergeReceipt
	target    domain.RunID
	err       error
}

// sideMergeCommand 解析只读选择、预览和状态查询，以及独立的显式合并命令。
func (console *RunConsole) sideMergeCommand(name, input string) (bool, tea.Cmd) {
	switch name {
	case "/side-select", "/side-preview", "/side-merge", "/side-merge-status":
	default:
		return false, nil
	}
	if console.side.cancel != nil || console.side.merge.busy {
		console.side.status = "请等待当前旁路操作结束"
		return true, nil
	}
	scope := app.SideSessionScope{Workspace: console.input.Workspace, StateDir: console.input.StateDir, Config: console.input.Config}
	service, ctx := console.input.Service, console.rootCtx
	switch name {
	case "/side-select":
		parts := strings.Fields(input)
		if len(parts) > 2 {
			console.side.status = "用法 /side-select [<旁路会话> [<旁路 Run>]]"
			return true, nil
		}
		console.side.merge.preview = nil
		return true, console.runSideMergeAction("正在读取旁路历史", func() sideMergeConsoleResult {
			switch len(parts) {
			case 0:
				ids, err := service.ListSideSessions(ctx, scope)
				status := "旁路会话 · /side-select <旁路会话> 查看运行"
				if len(ids) == 0 {
					status = "当前工作区没有旁路历史"
				}
				return sideMergeConsoleResult{status: status, response: strings.Join(ids, "\n"), err: err}
			case 1:
				runs, err := service.SideSessionHistory(ctx, scope, parts[0])
				lines := make([]string, 0, len(runs))
				for _, run := range runs {
					lines = append(lines, fmt.Sprintf("%s · %s", run.ID, run.Phase))
				}
				return sideMergeConsoleResult{
					status:   "旁路运行 · /side-select <旁路会话> <旁路 Run> 选择",
					response: strings.Join(lines, "\n"), err: err,
				}
			}
			runID := domain.RunID(parts[1])
			_, err := service.InspectSideSession(ctx, scope, parts[0], runID)
			return sideMergeConsoleResult{
				status:    "已选择旁路运行 · /side-preview 预览来源",
				sessionID: parts[0], runID: runID, err: err,
			}
		})
	case "/side-preview":
		if input != "" {
			page, err := strconv.Atoi(input)
			if err != nil || page < 1 {
				console.side.status = "用法 /side-preview [<页码>]"
			} else {
				console.showSideMergePage(page)
			}
			return true, nil
		}
		target := console.sideMergeTarget()
		if console.side.sessionID == "" || console.side.runID == "" || target == "" {
			console.side.status = "用法 /side-preview。请先选择旁路 Run，并打开运行中或待审批的主 Run"
			return true, nil
		}
		options := app.ContextMergeOptions{
			Scope: scope, SideSessionID: console.side.sessionID, SideRunID: console.side.runID, TargetRunID: target,
		}
		console.side.merge.preview = nil
		return true, console.runSideMergeAction("正在读取合并来源", func() sideMergeConsoleResult {
			preview, err := service.PreviewContextMerge(ctx, options)
			return sideMergeConsoleResult{preview: &preview, err: err}
		})
	case "/side-merge":
		preview := console.side.merge.preview
		if input == "" || preview == nil || preview.SourceEventHash == "" ||
			preview.SourceRunID != console.side.runID || preview.TargetRunID != console.sideMergeTarget() {
			console.side.status = "先用 /side-preview 审阅当前主 Run 的来源，再用 /side-merge <原文摘录> 提交"
			return true, nil
		}
		options := app.ContextMergeOptions{
			Scope: scope, SideSessionID: console.side.sessionID, SideRunID: preview.SourceRunID,
			TargetRunID: preview.TargetRunID, SourceEventHash: preview.SourceEventHash, Excerpts: []string{input},
		}
		console.side.merge.preview = nil
		return true, console.runSideMergeAction("正在提交审阅摘录", func() sideMergeConsoleResult {
			receipt, err := service.MergeContext(ctx, options)
			return sideMergeConsoleResult{target: options.TargetRunID, receipt: &receipt, err: err}
		})
	case "/side-merge-status":
		target, id := console.side.merge.receiptTarget, console.side.merge.receiptID
		parts := strings.Fields(input)
		if len(parts) == 2 {
			target, id = domain.RunID(parts[0]), parts[1]
		}
		if (len(parts) != 0 && len(parts) != 2) || target == "" || id == "" {
			console.side.status = "用法 /side-merge-status [<主 Run> <回执 ID>]"
			return true, nil
		}
		return true, console.runSideMergeAction("正在查询合并回执", func() sideMergeConsoleResult {
			receipt, err := service.ContextMergeStatus(ctx, scope, target, id)
			return sideMergeConsoleResult{target: target, receipt: &receipt, err: err}
		})
	}
	return false, nil
}

// sideMergeTarget 使用当前运行的真实身份。审批态取审批证据内的 Run。
func (console RunConsole) sideMergeTarget() domain.RunID {
	switch console.mode {
	case consoleRunning:
		return console.sideCurrentSource()
	case consoleApproval:
		if console.waiting != nil {
			return console.waiting.RunID
		}
	}
	return ""
}

// runSideMergeAction 将旁路查询和提交交给异步消息。它们使用控制台根取消域。
func (console *RunConsole) runSideMergeAction(status string, action func() sideMergeConsoleResult) tea.Cmd {
	console.side.merge.busy = true
	console.side.status, console.side.response = status, ""
	return func() tea.Msg { return action() }
}

// receiveSideMergeResult 只显示仍绑定当前主 Run 的预览。回执可在主 Run 收束后查询。
func (console *RunConsole) receiveSideMergeResult(result sideMergeConsoleResult) {
	console.side.merge.busy = false
	if result.err != nil {
		console.side.status = "旁路操作失败 · " + result.err.Error()
		return
	}
	if result.preview != nil {
		preview := result.preview
		if preview.TargetRunID != console.sideMergeTarget() {
			console.side.status = "主 Run 已切换，请重新预览"
			return
		}
		console.side.merge.preview = preview
		console.showSideMergePage(1)
		return
	}
	if result.receipt != nil {
		receipt := result.receipt
		console.side.merge.receiptID, console.side.merge.receiptTarget = receipt.ID, result.target
		console.side.status = fmt.Sprintf("合并回执 %s · %s · /side-merge-status 查询", receipt.ID, receipt.Status)
		console.side.response = "主 Run " + string(result.target)
		if receipt.Reason != "" {
			console.side.response += "\n原因 " + receipt.Reason
		}
		return
	}
	if result.sessionID != "" {
		console.side.sessionID, console.side.runID = result.sessionID, result.runID
	}
	console.side.status, console.side.response = result.status, result.response
}

// showSideMergePage 读取同一事件锚点中连续的原文页，不改变审阅目标。
func (console *RunConsole) showSideMergePage(page int) {
	preview := console.side.merge.preview
	if preview == nil || preview.TargetRunID != console.sideMergeTarget() {
		console.side.status, console.side.response = "请先用 /side-preview 审阅当前主 Run 的来源", ""
		return
	}
	pages := sideMergePages(sideVisibleText(preview.Response))
	if page > len(pages) {
		console.side.status = fmt.Sprintf("合并预览共有 %d 页", len(pages))
		return
	}
	console.side.status = fmt.Sprintf("合并预览 %d/%d · 主 Run %s", page, len(pages), preview.TargetRunID)
	console.side.response = "来源事件 " + preview.SourceEventHash + "\n" +
		"/side-preview <页码> 翻页 · /side-merge <原文摘录> 每次提交一段\n" + pages[page-1]
}

// sideMergePages 按字符和换行分页，避免丢掉跨行的长文本。
func sideMergePages(text string) []string {
	const maxPageRunes, maxPageBreaks = 900, 7
	var pages []string
	start, runes, breaks := 0, 0, 0
	for index, ch := range text {
		if runes == maxPageRunes || breaks == maxPageBreaks {
			pages = append(pages, text[start:index])
			start, runes, breaks = index, 0, 0
		}
		runes++
		if ch == '\n' {
			breaks++
		}
	}
	return append(pages, text[start:])
}

// updateSideApprovalPrompt 在审批暂停时单独接受旁路命令。命令框不提交审批。
func (console *RunConsole) updateSideApprovalPrompt(message tea.KeyMsg) (bool, tea.Cmd) {
	prompt := &console.side.merge
	if !prompt.promptOpen {
		if message.String() != "/" {
			return false, nil
		}
		prompt.promptOpen = true
		prompt.commandField = newTaskArea("旁路或上下文命令")
		prompt.commandField.SetValue("/")
		return true, prompt.commandField.Focus()
	}
	switch message.String() {
	case "esc", "ctrl+c":
		prompt.promptOpen = false
		return true, nil
	case "tab":
		if completed := completeCommand(strings.TrimSpace(prompt.commandField.Value())); strings.HasPrefix(completed, "/side") || completed == "/pin" || completed == "/pins" || completed == "/unpin" || completed == "/compact" || completed == "/recall" || completed == "/context-inspect" {
			prompt.commandField.SetValue(completed)
		}
		return true, nil
	case "enter":
		input := strings.TrimSpace(prompt.commandField.Value())
		if handled, cmd := console.contextInspectCommand(input); handled {
			prompt.promptOpen = false
			return true, cmd
		}
		if handled, cmd := console.contextRecallCommand(input); handled {
			prompt.promptOpen = false
			return true, cmd
		}
		if handled, cmd := console.manualCompactCommand(input); handled {
			prompt.promptOpen = false
			return true, cmd
		}
		if handled, cmd := console.contextPinCommand(input); handled {
			prompt.promptOpen = false
			return true, cmd
		}
		if handled, cmd := console.sideCommand(input); handled {
			prompt.promptOpen = false
			return true, cmd
		}
		console.side.status = "请输入旁路或上下文命令（/pin、/pins、/unpin、/compact、/recall、/context-inspect）"
		return true, nil
	default:
		var cmd tea.Cmd
		prompt.commandField, cmd = prompt.commandField.Update(message)
		return true, cmd
	}
}
