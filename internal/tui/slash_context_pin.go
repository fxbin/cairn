// [INPUT]: 显式上下文指令和界面当前主 Run。
// [OUTPUT]: Pin 的写入、只读查询和撤销回执，不回显正文。
// [POS]: 独立命令与界面消息，不替换主任务、旁路或审批状态。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 终端的运行级文字固定。
// Author: fxbin
package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/domain"
)

// contextPinResult 记录明确目标，防止后台回执被误读为新 Run 的状态。
type contextPinResult struct {
	runID domain.RunID
	lines []string
	err   error
}

// contextPinCommand 识别 /pin、/pins 和 /unpin，与普通输入队列隔离。
func (console *RunConsole) contextPinCommand(text string) (bool, tea.Cmd) {
	name, parameter, _ := strings.Cut(strings.TrimSpace(text), " ")
	parameter = strings.TrimSpace(parameter)
	switch name {
	case "/pin", "/pins", "/unpin":
	default:
		return false, nil
	}
	if (name == "/pins") != (parameter == "") {
		console.appendLine(warnStyle.Render("用法: /pin <文字> · /pins · /unpin <Pin ID>"))
		return true, nil
	}
	if name != "/pins" && console.mode != consoleRunning && console.mode != consoleApproval {
		console.appendLine(warnStyle.Render("只可固定或撤销当前运行的主任务"))
		return true, nil
	}
	runID := console.sideCurrentSource()
	if runID == "" {
		console.appendLine(warnStyle.Render("当前还没有可定位的主 Run"))
		return true, nil
	}
	if console.pinBusy {
		console.appendLine(warnStyle.Render("请等待上一条 Pin 操作完成"))
		return true, nil
	}
	console.pinBusy = true
	scope := app.SideSessionScope{Workspace: console.input.Workspace, StateDir: console.input.StateDir, Config: console.input.Config}
	options := app.ContextPinOptions{Scope: scope, RunID: runID}
	service, ctx := console.input.Service, console.rootCtx
	return true, func() tea.Msg {
		result := contextPinResult{runID: runID}
		switch name {
		case "/pin":
			pin, err := service.AddContextPin(ctx, options, parameter)
			result.err = err
			if err == nil {
				result.lines = []string{fmt.Sprintf("已保存 Pin %s（后续模型请求生效）", pin.PinID)}
			}
		case "/pins":
			items, err := service.ListContextPins(ctx, options)
			result.err = err
			for _, pin := range items {
				result.lines = append(result.lines, fmt.Sprintf("%s · 来源事件 %d · %d 字节", pin.PinID, pin.SourceSeq, pin.ContentRef.Bytes))
			}
			if err == nil && len(items) == 0 {
				result.lines = []string{"没有活动 Pin"}
			}
		case "/unpin":
			result.err = service.RemoveContextPin(ctx, options, parameter)
			if result.err == nil {
				result.lines = []string{fmt.Sprintf("已撤销 Pin %s", parameter)}
			}
		}
		return result
	}
}

// showContextPinResult 展示独立操作回执，不改变当前输入或审批。
func (console *RunConsole) showContextPinResult(result contextPinResult) {
	console.pinBusy = false
	if result.err != nil {
		console.appendLine(warnStyle.Render(fmt.Sprintf("Run %s 的 Pin 操作失败：%v", result.runID, result.err)))
		return
	}
	for _, line := range result.lines {
		console.appendLine(dimStyle.Render(fmt.Sprintf("Run %s · %s", result.runID, line)))
	}
}
