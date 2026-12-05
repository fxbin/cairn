// [INPUT]: 显式 Run ID、查询和有界分页参数。
// [OUTPUT]: 绑定来源的可见历史片段，不动模型上下文。
// [POS]: 命令行仅映射 App 的只读检索。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 当前会话 Run 历史召回命令。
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

// sessionRecall 显示匹配片段和可核验的来源事件。
func (command Command) sessionRecall(ctx context.Context, args []string) int {
	const label = "session recall"
	flags := flag.NewFlagSet(label, flag.ContinueOnError)
	flags.SetOutput(command.Stderr)
	workspace := flags.String("workspace", "", "workspace path")
	stateDir := flags.String("state-dir", "", "state directory")
	configPath := flags.String("config", "", "optional explicit configuration path (default: read journal without loading config)")
	before := flags.Uint64("before-seq", 0, "exclusive event sequence from the previous page")
	chain := flags.Bool("chain", false, "include verified previous runs of the same session")
	cursorRun := flags.String("cursor-run", "", "resume at this run from the previous chain page")
	limit := flags.Int("limit", app.DefaultContextRecallLimit, "maximum matches")
	jsonOutput := flags.Bool("json", false, "write NDJSON to stdout")
	if err := flags.Parse(normalizeFlagsThenPositionals(args, map[string]struct{}{
		"--workspace": {}, "--state-dir": {}, "--config": {}, "--before-seq": {}, "--limit": {}, "--cursor-run": {},
	})); err != nil {
		return ExitUsage
	}
	if flags.NArg() != 2 || strings.TrimSpace(flags.Arg(1)) == "" || *limit < 1 || *limit > app.MaxContextRecallLimit {
		fmt.Fprintln(command.Stderr, label+" requires a run ID, query and valid limit")
		return ExitUsage
	}
	if (!*chain && *cursorRun != "") || (*chain && *before != 0 && *cursorRun == "") {
		fmt.Fprintln(command.Stderr, "chain pagination requires --chain and the --cursor-run from the prior page")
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
	options := app.ContextRecallOptions{
		Scope: app.SideSessionScope{Workspace: *workspace, StateDir: *stateDir, Config: configuration},
		RunID: domain.RunID(flags.Arg(0)), Query: flags.Arg(1), BeforeSeq: *before, Limit: *limit,
	}
	if *chain {
		input := app.ContextRecallChainOptions{ContextRecallOptions: options}
		input.BeforeSeq = 0
		if *cursorRun != "" {
			input.Cursor = &app.ContextRecallChainCursor{RunID: domain.RunID(*cursorRun), BeforeSeq: *before}
		}
		return command.sessionRecallChain(ctx, label, input, *jsonOutput)
	}
	page, err := command.Service.RecallContext(ctx, options)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	if *jsonOutput {
		return command.writeJSONOutput(label, page)
	}
	for _, hit := range page.Hits {
		fmt.Fprintf(command.Stdout, "事件 %d · %s · %s\n%s\n", hit.Seq, hit.Source, hit.EventHash, hit.Excerpt)
	}
	if page.NextBeforeSeq > 0 {
		fmt.Fprintf(command.Stdout, "下一页: --before-seq %d\n", page.NextBeforeSeq)
	}
	return ExitOK
}

// sessionRecallChain 显示运行标识及绑定的分页位置，不改动原有单 Run 输出。
func (command Command) sessionRecallChain(ctx context.Context, label string, options app.ContextRecallChainOptions, jsonOutput bool) int {
	page, err := command.Service.RecallContextChain(ctx, options)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	if jsonOutput {
		return command.writeJSONOutput(label, page)
	}
	for _, hit := range page.Hits {
		fmt.Fprintf(command.Stdout, "Run %s · 事件 %d · %s · %s\n%s\n", hit.RunID, hit.Seq, hit.Source, hit.EventHash, hit.Excerpt)
	}
	if page.Next != nil {
		fmt.Fprintf(command.Stdout, "下一页: --chain --cursor-run %s --before-seq %d\n", page.Next.RunID, page.Next.BeforeSeq)
	}
	if page.ChainLimited {
		fmt.Fprintf(command.Stdout, "仅检索最近 %d 次运行的会话前驱链\n", app.MaxContextRecallChainRuns)
	}
	return ExitOK
}
