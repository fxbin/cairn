// [INPUT]: Run ID、工作区、有界分页参数及可选显式配置。
// [OUTPUT]: 已关闭模型轮次的元数据和分页上界。
// [POS]: CLI 不读模型正文或写 pin，复用 App 只读目录。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 会话轮次目录的命令行入口。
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

// sessionContextTurns 展示选择上下文时可引用的关闭事件，不改变运行。
func (command Command) sessionContextTurns(ctx context.Context, arguments []string) int {
	flags := flag.NewFlagSet("session context-turns", flag.ContinueOnError)
	flags.SetOutput(command.Stderr)
	workspace := flags.String("workspace", "", "workspace path (default: current directory)")
	stateDir := flags.String("state-dir", "", "state directory")
	configPath := flags.String("config", "", "optional explicit configuration path (default: read journal without loading config)")
	before := flags.Uint64("before-seq", 0, "exclusive close sequence from the previous page")
	limit := flags.Int("limit", app.DefaultContextTurnPageSize, "maximum number of turns")
	jsonOutput := flags.Bool("json", false, "write NDJSON to stdout")
	if err := flags.Parse(normalizeFlagsThenPositionals(arguments, map[string]struct{}{
		"--workspace": {}, "--state-dir": {}, "--config": {}, "--before-seq": {}, "--limit": {},
	})); err != nil {
		return ExitUsage
	}
	if flags.NArg() != 1 || strings.TrimSpace(flags.Arg(0)) == "" || *limit < 1 || *limit > app.MaxContextTurnPageSize {
		fmt.Fprintf(command.Stderr, "session context-turns requires a run ID and --limit between 1 and %d\n", app.MaxContextTurnPageSize)
		return ExitUsage
	}
	var configuration config.Config
	if *configPath != "" {
		explicit, err := command.loadConfig(*workspace, *configPath, config.Overrides{})
		if err != nil {
			fmt.Fprintln(command.Stderr, "configuration error:", err)
			return ExitUsage
		}
		configuration = explicit
	}
	page, err := command.Service.ListContextTurns(ctx, app.ContextSnapshotOptions{
		Workspace: *workspace, StateDir: *stateDir, Config: configuration, RunID: domain.RunID(flags.Arg(0)),
	}, *before, *limit)
	if err != nil {
		fmt.Fprintln(command.Stderr, "session context-turns failed:", err)
		return exitFor(err)
	}
	if *jsonOutput {
		return command.writeJSONOutput("session context-turns", page)
	}
	for _, turn := range page.Turns {
		fmt.Fprintf(command.Stdout, "%s · %s · 关闭序号 %d · %s\n", turn.TurnID, turn.Outcome, turn.ClosedSeq, turn.ClosedEventHash)
	}
	if page.NextBeforeSeq != 0 {
		fmt.Fprintf(command.Stdout, "下一页: --before-seq %d\n", page.NextBeforeSeq)
	}
	return ExitOK
}
