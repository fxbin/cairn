// [INPUT]: 显式 Run ID、工作区和用户文字或撤销 ID。
// [OUTPUT]: 可审计的固定回执及不含正文的活动 Pin 清单。
// [POS]: 命令行仅映射 App 的用户级 Pin 操作。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 用户的运行级上下文固定入口。
// Author: fxbin
package cli

import (
	"context"
	"flag"
	"fmt"
	"strings"

	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/domain"
)

// sessionPins 分派固定、只读列表和撤销。不把固定正文写回输出。
func (command Command) sessionPins(ctx context.Context, action string, args []string) int {
	label := "session " + action
	flags := flag.NewFlagSet(label, flag.ContinueOnError)
	flags.SetOutput(command.Stderr)
	workspace := flags.String("workspace", "", "workspace path (default: current directory)")
	stateDir := flags.String("state-dir", "", "state directory")
	configPath := flags.String("config", "", "configuration path")
	jsonOutput := flags.Bool("json", false, "write NDJSON to stdout")
	if err := flags.Parse(normalizeFlagsThenPositionals(args, map[string]struct{}{
		"--workspace": {}, "--state-dir": {}, "--config": {},
	})); err != nil {
		return ExitUsage
	}
	want := 2
	if action == "pins" {
		want = 1
	}
	if flags.NArg() != want || strings.TrimSpace(flags.Arg(0)) == "" || (want == 2 && strings.TrimSpace(flags.Arg(1)) == "") {
		fmt.Fprintf(command.Stderr, "%s requires a run ID and the documented arguments\n", label)
		return ExitUsage
	}
	configuration, err := command.loadConfig(*workspace, *configPath, config.Overrides{})
	if err != nil {
		fmt.Fprintln(command.Stderr, "configuration error:", err)
		return ExitUsage
	}
	options := app.ContextPinOptions{Scope: app.SideSessionScope{Workspace: *workspace, StateDir: *stateDir, Config: configuration}, RunID: domain.RunID(flags.Arg(0))}
	switch action {
	case "pin":
		pin, err := command.Service.AddContextPin(ctx, options, flags.Arg(1))
		if err != nil {
			fmt.Fprintln(command.Stderr, label+" failed:", err)
			return exitFor(err)
		}
		if *jsonOutput {
			return command.writeJSONOutput(label, pin)
		}
		fmt.Fprintf(command.Stdout, "已保存 Pin %s · 来源事件 %d（后续模型请求生效）\n", pin.PinID, pin.SourceSeq)
	case "pins":
		pins, err := command.Service.ListContextPins(ctx, options)
		if err != nil {
			fmt.Fprintln(command.Stderr, label+" failed:", err)
			return exitFor(err)
		}
		if *jsonOutput {
			return command.writeJSONOutput(label, pins)
		}
		for _, pin := range pins {
			fmt.Fprintf(command.Stdout, "%s · 来源事件 %d · %d 字节\n", pin.PinID, pin.SourceSeq, pin.ContentRef.Bytes)
		}
	case "unpin":
		id := flags.Arg(1)
		if err := command.Service.RemoveContextPin(ctx, options, id); err != nil {
			fmt.Fprintln(command.Stderr, label+" failed:", err)
			return exitFor(err)
		}
		if *jsonOutput {
			return command.writeJSONOutput(label, struct {
				PinID   string `json:"pin_id"`
				Removed bool   `json:"removed"`
			}{PinID: id, Removed: true})
		}
		fmt.Fprintf(command.Stdout, "已撤销 Pin %s\n", id)
	}
	return ExitOK
}
