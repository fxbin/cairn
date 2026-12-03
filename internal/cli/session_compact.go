// [INPUT]: 主 Run ID、工作区和是否只读预览。
// [OUTPUT]: 下一安全点的排队回执或当前安全点预览。
// [POS]: CLI 不自行写检查点，不提前宣称压缩成功。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 手动上下文压缩的命令行入口。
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

// sessionCompact 将手动压缩或只读预览交给 App 的目标归属校验。
func (command Command) sessionCompact(ctx context.Context, args []string) int {
	const label = "session compact"
	flags := flag.NewFlagSet(label, flag.ContinueOnError)
	flags.SetOutput(command.Stderr)
	workspace := flags.String("workspace", "", "workspace path")
	stateDir := flags.String("state-dir", "", "state directory")
	configPath := flags.String("config", "", "configuration path")
	preview := flags.Bool("preview", false, "show current safe prefix without requesting compaction")
	jsonOutput := flags.Bool("json", false, "write NDJSON to stdout")
	if err := flags.Parse(normalizeFlagsThenPositionals(args, map[string]struct{}{
		"--workspace": {}, "--state-dir": {}, "--config": {},
	})); err != nil {
		return ExitUsage
	}
	if flags.NArg() != 1 || strings.TrimSpace(flags.Arg(0)) == "" {
		fmt.Fprintln(command.Stderr, label+" requires a run ID")
		return ExitUsage
	}
	configuration, err := command.loadConfig(*workspace, *configPath, config.Overrides{})
	if err != nil {
		fmt.Fprintln(command.Stderr, "configuration error:", err)
		return ExitUsage
	}
	options := app.ManualCompactionOptions{Scope: app.SideSessionScope{Workspace: *workspace, StateDir: *stateDir, Config: configuration}, RunID: domain.RunID(flags.Arg(0))}
	if *preview {
		view, err := command.Service.PreviewManualCompaction(ctx, options)
		if err != nil {
			fmt.Fprintln(command.Stderr, label+" preview failed:", err)
			return exitFor(err)
		}
		if *jsonOutput {
			return command.writeJSONOutput(label+" preview", view)
		}
		fmt.Fprintf(command.Stdout, "只读预览 · 安全点 %d · 新关闭轮次 %d · 活动 Pin %d · 已排队请求 %d\n",
			view.ThroughSeq, view.NewClosedTurns, view.ActivePins, view.PendingRequestSeq)
		return ExitOK
	}
	seq, err := command.Service.RequestManualCompaction(ctx, options)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	if *jsonOutput {
		return command.writeJSONOutput(label, struct {
			RequestSeq uint64 `json:"request_seq"`
			Status     string `json:"status"`
		}{RequestSeq: seq, Status: "queued"})
	}
	fmt.Fprintf(command.Stdout, "手动压缩已排队 · 请求事件 %d · 等待下一安全点\n", seq)
	return ExitOK
}
