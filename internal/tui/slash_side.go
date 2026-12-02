// [INPUT]: 主界面已持久化事件、旁路应用门面、控制台根取消域。
// [OUTPUT]: 旁路讨论、摘录合并控制分派及独立答复和回执视图。
// [POS]: 旁路结果走专用界面消息，主运行和事件查看器只读自身事件。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 控制台旁路命令可以在主任务运行时独立执行。
// Author: fxbin
package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/domain"
)

// sideConsoleState 为当前控制台保留旁路链尾、答复与独立取消入口。
type sideConsoleState struct {
	cancel    context.CancelFunc
	request   uint64
	sessionID string
	runID     domain.RunID
	status    string
	response  string
	merge     sideMergeConsoleState
}

// sideConsoleResult 只由旁路命令投递。它不进入主运行的事件通道。
type sideConsoleResult struct {
	result  app.SideSessionResult
	err     error
	request uint64
}

// sideConsoleCreated 提前呈现已持久化身份，供意外中断后恢复。
type sideConsoleCreated struct {
	request   uint64
	sessionID string
	runID     domain.RunID
}

// sideCommand 同时处理输入态和运行态的旁路命令。
func (console *RunConsole) sideCommand(text string) (bool, tea.Cmd) {
	name, input, _ := strings.Cut(strings.TrimSpace(text), " ")
	input = strings.TrimSpace(input)
	if handled, cmd := console.sideMergeCommand(name, input); handled {
		return true, cmd
	}
	switch name {
	case "/side", "/side-ask", "/side-resume", "/side-cancel":
	default:
		return false, nil
	}
	if name == "/side-cancel" {
		switch {
		case input != "":
			console.side.status = "用法 /side-cancel"
		case console.side.cancel == nil:
			console.side.status = "当前没有可取消的旁路运行"
		default:
			console.cancelSide()
		}
		return true, nil
	}
	if console.side.merge.busy {
		console.side.status = "请等待当前旁路操作结束"
		return true, nil
	}
	if console.side.cancel != nil {
		console.side.status = "旁路正在运行，可用 /side-cancel 取消"
		return true, nil
	}
	scope := app.SideSessionScope{Workspace: console.input.Workspace, StateDir: console.input.StateDir, Config: console.input.Config}
	service := console.input.Service
	var run func(context.Context, app.EventSink) (app.SideSessionResult, error)
	switch name {
	case "/side":
		source, question, _ := strings.Cut(input, " ")
		question = strings.TrimSpace(question)
		sourceID := domain.RunID(source)
		if source == "here" {
			sourceID = console.sideCurrentSource()
		}
		if sourceID == "" || question == "" {
			console.side.status = "用法 /side <run-id|here> <问题>。here 需要已有主 Run"
			return true, nil
		}
		options := app.ContextSnapshotOptions{Workspace: scope.Workspace, StateDir: scope.StateDir, Config: scope.Config, RunID: sourceID}
		run = func(ctx context.Context, emit app.EventSink) (app.SideSessionResult, error) {
			return service.StartSideSession(ctx, options, question, emit)
		}
	case "/side-ask":
		sessionID, runID := console.side.sessionID, console.side.runID
		if input == "" || sessionID == "" || runID == "" {
			console.side.status = "用法 /side-ask <问题>。请先启动或恢复旁路"
			return true, nil
		}
		run = func(ctx context.Context, emit app.EventSink) (app.SideSessionResult, error) {
			return service.ContinueSideSession(ctx, scope, sessionID, runID, input, emit)
		}
	case "/side-resume":
		parts := strings.Fields(input)
		if len(parts) != 2 {
			console.side.status = "用法 /side-resume <side-id> <run-id>"
			return true, nil
		}
		run = func(ctx context.Context, emit app.EventSink) (app.SideSessionResult, error) {
			return service.ResumeSideSession(ctx, scope, parts[0], domain.RunID(parts[1]), emit)
		}
	}
	ctx, cancel := context.WithCancel(console.rootCtx)
	console.side.cancel = cancel
	console.side.merge.preview = nil
	console.side.status, console.side.response = "旁路运行中 · Ctrl+G 或 /side-cancel 取消", ""
	stop := context.AfterFunc(console.operationParent, cancel)
	console.side.request++
	request := console.side.request
	created := make(chan sideConsoleCreated, 1)
	return true, tea.Batch(func() tea.Msg {
		defer close(created)
		defer stop()
		defer cancel()
		var identity sideConsoleCreated
		result, err := run(ctx, func(event domain.Event) {
			if event.Type != domain.EventRunCreated {
				return
			}
			var payload domain.RunCreatedPayload
			if json.Unmarshal(event.Payload, &payload) == nil {
				identity = sideConsoleCreated{request: request, sessionID: payload.SessionID, runID: event.RunID}
				created <- identity
			}
		})
		if result.Run.ID == "" && identity.runID != "" {
			result.SessionID, result.Run.ID = identity.sessionID, identity.runID
		}
		return sideConsoleResult{result: result, err: err, request: request}
	}, func() tea.Msg {
		identity, ok := <-created
		if !ok {
			return nil
		}
		return identity
	})
}

// updateSideMessage 分派旁路控制和摘录回执。主 Run 的事件泵仍独立接收事件。
func (console *RunConsole) updateSideMessage(message tea.Msg) (bool, tea.Cmd) {
	switch message := message.(type) {
	case sideConsoleCreated:
		if console.side.cancel != nil && message.request == console.side.request {
			console.side.sessionID, console.side.runID = message.sessionID, message.runID
		}
		return true, nil
	case sideConsoleResult:
		if message.request != console.side.request {
			return true, nil
		}
		console.receiveSideResult(message)
	case sideMergeConsoleResult:
		console.receiveSideMergeResult(message)
	default:
		return false, nil
	}
	if console.shutdownRequested {
		return true, console.finishConsoleShutdown()
	}
	return true, nil
}

// cancelSide 只向当前旁路发送取消信号。
func (console *RunConsole) cancelSide() {
	if console.side.cancel != nil {
		console.side.cancel()
		console.side.status = "已请求取消旁路，等待终态持久化"
	}
}

// finishConsoleShutdown 等待主运行、配置提交和旁路完成后关闭消息泵。
func (console *RunConsole) finishConsoleShutdown() tea.Cmd {
	if console.side.cancel != nil || console.side.merge.busy || console.operationCancel != nil ||
		(console.mode == consoleModelWizard && console.wizard != nil && console.wizard.step == stepCommitting) {
		return nil
	}
	console.rootCancel()
	return tea.Quit
}

// sideCurrentSource 在主事件查看记录内定位当前 Run，等待首次持久化后才接入。
func (console RunConsole) sideCurrentSource() domain.RunID {
	for index := len(console.transcript) - 1; index >= 0; index-- {
		if id := console.transcript[index].RunID; id != "" {
			return id
		}
	}
	if console.mode != consoleRunning {
		return console.sessionPrev
	}
	return ""
}

// receiveSideResult 更新旁路状态。失败但已持久化的 Run 同样保留恢复标识。
func (console *RunConsole) receiveSideResult(message sideConsoleResult) {
	console.side.cancel = nil
	if message.result.SessionID != "" && message.result.Run.ID != "" {
		console.side.sessionID, console.side.runID = message.result.SessionID, message.result.Run.ID
	}
	if message.err != nil {
		console.side.status = "旁路结束 · " + message.err.Error()
		return
	}
	console.side.status = "旁路回复 · /side-ask 续问"
	console.side.response = message.result.Run.Response
}

// sideDiscussionLines 限制屏幕占用。完整旁路答复可通过会话命令查阅。
func (console RunConsole) sideDiscussionLines() []string {
	if console.side.status == "" {
		return nil
	}
	lines := []string{itemStyle.Render(console.side.status)}
	if console.side.sessionID != "" {
		lines = append(lines, dimStyle.Render(fmt.Sprintf("%s · %s", console.side.sessionID, console.side.runID)))
	}
	if response := strings.TrimSpace(sideVisibleText(console.side.response)); response != "" {
		const previewLimit = 1200
		const previewLines = 10
		runes := []rune(response)
		preview := strings.SplitN(string(runes[:min(len(runes), previewLimit)]), "\n", previewLines+1)
		lines = append(lines, preview[:min(len(preview), previewLines)]...)
		if len(runes) > previewLimit || len(preview) > previewLines {
			hint := "… 可用 cairn session side show 查看全文"
			if console.side.merge.preview != nil {
				hint = "… 可用 cairn session side merge-preview 查看完整来源"
			}
			lines = append(lines, dimStyle.Render(hint))
		}
	}
	return lines
}

// sideVisibleText 保留原文的换行和制表符，移除控制终端的字符。
func sideVisibleText(text string) string {
	return strings.Map(func(ch rune) rune {
		if unicode.IsControl(ch) && ch != '\n' && ch != '\t' {
			return -1
		}
		return ch
	}, text)
}
