// [INPUT]: 旁路会话应用门面与会话命令作用域。
// [OUTPUT]: 提供启动、续问、恢复、中止及历史查询。
// [POS]: 持久化创建事件出现后立即输出身份，供跨进程恢复。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 旁路会话命令保持普通会话入口的输出合同。
// Author: fxbin
package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"strings"

	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/domain"
)

// sideSessionOutput 包含已持久化的旁路身份，以及允许展示的结果。
type sideSessionOutput struct {
	Type      string               `json:"type"`
	SessionID string               `json:"session_id"`
	RunID     domain.RunID         `json:"run_id"`
	Phase     string               `json:"phase,omitempty"`
	Response  string               `json:"response,omitempty"`
	Source    *app.ContextSnapshot `json:"source,omitempty"`
}

// sessionSide 分派独立无工具旁路。只读子命令沿用相同的工作区作用域。
func (command Command) sessionSide(ctx context.Context, arguments []string) int {
	usage := "session side requires start <source-run> <question>, ask <side-id> <prior-run> <question>, resume|show <side-id> <run>, abort <side-id> <run> <reason>, history <side-id>, or list"
	if len(arguments) == 0 {
		fmt.Fprintln(command.Stderr, usage)
		return ExitUsage
	}
	action, values := arguments[0], arguments[1:]
	arity, valid := map[string]int{"start": 2, "ask": 3, "resume": 2, "abort": 3, "show": 2, "history": 1, "list": 0}[action]
	if !valid {
		fmt.Fprintln(command.Stderr, usage)
		return ExitUsage
	}
	label := "session side " + action
	flags := flag.NewFlagSet(label, flag.ContinueOnError)
	flags.SetOutput(command.Stderr)
	workspace := flags.String("workspace", "", "workspace path (default: current directory)")
	stateDir := flags.String("state-dir", "", "state directory")
	configPath := flags.String("config", "", "configuration path")
	jsonOutput := flags.Bool("json", false, "write NDJSON to stdout")
	valueFlags := map[string]struct{}{"--workspace": {}, "--state-dir": {}, "--config": {}}
	var sequence uint64
	var hash string
	if action == "start" {
		flags.Uint64Var(&sequence, "at", 0, "source event sequence")
		flags.StringVar(&hash, "event-hash", "", "source event hash paired with --at")
		valueFlags["--at"], valueFlags["--event-hash"] = struct{}{}, struct{}{}
	}
	if err := flags.Parse(normalizeFlagsThenPositionals(values, valueFlags)); err != nil {
		return ExitUsage
	}
	var atSet, hashSet bool
	flags.Visit(func(option *flag.Flag) {
		atSet = atSet || option.Name == "at"
		hashSet = hashSet || option.Name == "event-hash"
	})
	if flags.NArg() != arity || atSet != hashSet || (atSet && (sequence == 0 || hash == "")) {
		fmt.Fprintln(command.Stderr, usage)
		return ExitUsage
	}
	for _, positional := range flags.Args() {
		if strings.TrimSpace(positional) == "" {
			fmt.Fprintln(command.Stderr, usage)
			return ExitUsage
		}
	}
	configuration, err := command.loadConfig(*workspace, *configPath, config.Overrides{})
	if err != nil {
		fmt.Fprintln(command.Stderr, "configuration error:", err)
		return ExitUsage
	}
	scope := app.SideSessionScope{Workspace: *workspace, StateDir: *stateDir, Config: configuration}
	id, runID := flags.Arg(0), domain.RunID(flags.Arg(1))
	switch action {
	case "list", "history", "show":
		return command.sideSessionRead(ctx, label, action, scope, id, runID, *jsonOutput)
	}
	var outputErr error
	onEvent := func(event domain.Event) {
		if event.Type != domain.EventRunCreated || outputErr != nil {
			return
		}
		var created domain.RunCreatedPayload
		if err := json.Unmarshal(event.Payload, &created); err != nil {
			outputErr = err
			return
		}
		if *jsonOutput {
			outputErr = writeJSONChecked(command.Stdout, sideSessionOutput{Type: "created", SessionID: created.SessionID, RunID: event.RunID})
			return
		}
		_, outputErr = fmt.Fprintf(command.Stdout, "旁路 %s · Run %s\n", created.SessionID, event.RunID)
	}
	var result app.SideSessionResult
	switch action {
	case "start":
		result, err = command.Service.StartSideSession(ctx, app.ContextSnapshotOptions{
			Workspace: scope.Workspace, StateDir: scope.StateDir, Config: scope.Config,
			RunID: domain.RunID(id), LastSeq: sequence, LastEventHash: hash,
		}, flags.Arg(1), onEvent)
	case "ask":
		result, err = command.Service.ContinueSideSession(ctx, scope, id, runID, flags.Arg(2), onEvent)
	case "resume":
		result, err = command.Service.ResumeSideSession(ctx, scope, id, runID, onEvent)
	case "abort":
		result, err = command.Service.AbortSideSession(ctx, scope, id, runID, flags.Arg(2))
	}
	if outputErr != nil {
		markOutputErrorReported(command.Stdout)
		fmt.Fprintf(command.Stderr, "%s output failed: %v\n", label, outputErr)
		return ExitFailed
	}
	if err != nil {
		fmt.Fprintf(command.Stderr, "%s failed: %v\n", label, err)
		return exitFor(err)
	}
	output := sideSessionOutput{Type: "result", SessionID: result.SessionID, RunID: result.Run.ID, Response: result.Run.Response, Source: result.Source}
	if result.Run.Result != nil {
		output.Phase = result.Run.Result.State
	}
	return command.renderSideSession(label, output, *jsonOutput)
}

// sideSessionRead 展示旁路列表、链上 Run 或持久化回复。
func (command Command) sideSessionRead(ctx context.Context, label, action string, scope app.SideSessionScope, sessionID string, runID domain.RunID, jsonOutput bool) int {
	var err error
	switch action {
	case "list":
		var ids []string
		ids, err = command.Service.ListSideSessions(ctx, scope)
		if err == nil {
			if jsonOutput {
				return command.writeJSONOutput(label, ids)
			}
			for _, id := range ids {
				fmt.Fprintln(command.Stdout, id)
			}
		}
	case "history":
		var runs []app.RunHistoryItem
		runs, err = command.Service.SideSessionHistory(ctx, scope, sessionID)
		if err == nil {
			if jsonOutput {
				return command.writeJSONOutput(label, runs)
			}
			for _, run := range runs {
				fmt.Fprintf(command.Stdout, "%s · %s · %s\n", run.ID, run.Phase, run.Task)
			}
		}
	case "show":
		var info app.InspectResult
		info, err = command.Service.InspectSideSession(ctx, scope, sessionID, runID)
		if err == nil {
			return command.renderSideSession(label, sideSessionOutput{
				Type: "run", SessionID: sessionID, RunID: runID, Phase: info.Projection.Phase(),
				Response: info.Projection.LastAssistantMessage,
			}, jsonOutput)
		}
	}
	if err != nil {
		fmt.Fprintf(command.Stderr, "%s failed: %v\n", label, err)
		return exitFor(err)
	}
	return ExitOK
}

// renderSideSession 输出单条旁路结果。来源锚点始终使用应用层返回值。
func (command Command) renderSideSession(label string, result sideSessionOutput, jsonOutput bool) int {
	if jsonOutput {
		return command.writeJSONOutput(label, result)
	}
	if result.Source != nil {
		source := result.Source.Source
		fmt.Fprintf(command.Stdout, "来源 %s · 事件 %d · %s\n", source.RunID, source.LastSeq, source.LastEventHash)
	}
	if result.Phase != "" {
		fmt.Fprintf(command.Stdout, "旁路 %s · Run %s · %s\n", result.SessionID, result.RunID, result.Phase)
	}
	if result.Response != "" {
		fmt.Fprintln(command.Stdout, result.Response)
	}
	return ExitOK
}
