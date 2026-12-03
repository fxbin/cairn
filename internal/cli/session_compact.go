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
	"strconv"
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
	before := flags.Uint64("before-seq", 0, "preview prefix strictly before this close sequence")
	keep := flags.Int("keep-last", 0, "preview with this many recent closed turns kept verbatim")
	rangeArg := flags.String("range", "", "select inclusive first:last closed-event sequences")
	firstHash := flags.String("first-hash", "", "confirm the first close-event hash from range preview")
	lastHash := flags.String("last-hash", "", "confirm the last close-event hash from range preview")
	through := flags.Uint64("through-seq", 0, "confirm the exact sequence from a selective preview")
	hash := flags.String("event-hash", "", "confirm the matching event hash from a selective preview")
	jsonOutput := flags.Bool("json", false, "write NDJSON to stdout")
	if err := flags.Parse(normalizeFlagsThenPositionals(args, map[string]struct{}{
		"--workspace": {}, "--state-dir": {}, "--config": {}, "--before-seq": {}, "--keep-last": {}, "--through-seq": {}, "--event-hash": {}, "--range": {}, "--first-hash": {}, "--last-hash": {},
	})); err != nil {
		return ExitUsage
	}
	if flags.NArg() != 1 || strings.TrimSpace(flags.Arg(0)) == "" {
		fmt.Fprintln(command.Stderr, label+" requires a run ID")
		return ExitUsage
	}
	var selection app.CompactionPrefixSelection
	var beforeSet, keepSet, throughSet, hashSet, rangeSet, firstHashSet, lastHashSet bool
	flags.Visit(func(option *flag.Flag) {
		beforeSet = beforeSet || option.Name == "before-seq"
		keepSet = keepSet || option.Name == "keep-last"
		throughSet = throughSet || option.Name == "through-seq"
		hashSet = hashSet || option.Name == "event-hash"
		rangeSet = rangeSet || option.Name == "range"
		firstHashSet = firstHashSet || option.Name == "first-hash"
		lastHashSet = lastHashSet || option.Name == "last-hash"
	})
	if throughSet != hashSet || (throughSet && (*preview || *through == 0 || strings.TrimSpace(*hash) == "")) {
		fmt.Fprintln(command.Stderr, "selective compaction requires paired --through-seq and --event-hash from preview")
		return ExitUsage
	}
	if (beforeSet || keepSet) && !*preview || (beforeSet && (*before == 0 || keepSet)) {
		fmt.Fprintln(command.Stderr, "choose --preview with one of --before-seq (positive) or --keep-last")
		return ExitUsage
	}
	if beforeSet {
		selection.BeforeSeq = *before
	}
	if keepSet {
		if *keep < 0 || *keep > app.MaxCompactionKeepLast {
			fmt.Fprintf(command.Stderr, "--keep-last must be between 0 and %d\n", app.MaxCompactionKeepLast)
			return ExitUsage
		}
		selection.KeepLast = keep
	}
	var interval app.CompactionRangeSelection
	if !rangeSet && (firstHashSet || lastHashSet) {
		fmt.Fprintln(command.Stderr, "range hashes require --range")
		return ExitUsage
	}
	if rangeSet {
		if beforeSet || keepSet || throughSet || (*preview && (firstHashSet || lastHashSet)) ||
			(!*preview && (!firstHashSet || !lastHashSet || *firstHash == "" || *lastHash == "")) {
			fmt.Fprintln(command.Stderr, "--range requires either --preview or paired --first-hash and --last-hash")
			return ExitUsage
		}
		start, end, ok := strings.Cut(*rangeArg, ":")
		first, firstErr := strconv.ParseUint(start, 10, 64)
		last, lastErr := strconv.ParseUint(end, 10, 64)
		if !ok || firstErr != nil || lastErr != nil || first == 0 || first > last {
			fmt.Fprintln(command.Stderr, "--range requires first:last successful turn close sequences")
			return ExitUsage
		}
		interval = app.CompactionRangeSelection{FirstCloseSeq: first, LastCloseSeq: last}
	}
	configuration, err := command.loadConfig(*workspace, *configPath, config.Overrides{})
	if err != nil {
		fmt.Fprintln(command.Stderr, "configuration error:", err)
		return ExitUsage
	}
	options := app.ManualCompactionOptions{Selection: selection, Scope: app.SideSessionScope{Workspace: *workspace, StateDir: *stateDir, Config: configuration}, RunID: domain.RunID(flags.Arg(0))}
	if rangeSet && *preview {
		view, err := command.Service.PreviewManualCompactionRange(ctx, options, interval)
		if err != nil {
			fmt.Fprintln(command.Stderr, label+" range preview failed:", err)
			return exitFor(err)
		}
		if *jsonOutput {
			return command.writeJSONOutput(label+" range preview", view)
		}
		fmt.Fprintln(command.Stdout, "只读区间预览；不执行压缩")
		fmt.Fprintf(command.Stdout, "首尾关闭序号 %d:%d · 区间内 %d 轮 · 区间外 %d 轮\n首锚点 %s\n尾锚点 %s\n",
			view.First.ClosedSeq, view.Last.ClosedSeq, view.Inside, view.Outside, view.First.ClosedEventHash, view.Last.ClosedEventHash)
		if !view.CanRequest {
			fmt.Fprintln(command.Stdout, "当前运行不能排队执行此区间")
		}
		return ExitOK
	}
	if *preview {
		view, err := command.Service.PreviewManualCompaction(ctx, options)
		if err != nil {
			fmt.Fprintln(command.Stderr, label+" preview failed:", err)
			return exitFor(err)
		}
		if *jsonOutput {
			return command.writeJSONOutput(label+" preview", view)
		}
		if view.Selective {
			fmt.Fprintf(command.Stdout, "选择性预览（不执行）· 关闭序号 %d · 锚点 %s · 候选轮次 %d · 保留尾部 %d\n",
				view.ThroughSeq, view.ThroughEventHash, view.NewClosedTurns, view.RetainedClosedTurns)
			return ExitOK
		}
		fmt.Fprintf(command.Stdout, "只读预览 · 安全点 %d · 新关闭轮次 %d · 活动 Pin %d · 已排队请求 %d\n",
			view.ThroughSeq, view.NewClosedTurns, view.ActivePins, view.PendingRequestSeq)
		return ExitOK
	}
	if throughSet {
		options.ConfirmedAnchor = &domain.ContextCompactionAnchor{ThroughSeq: *through, ThroughEventHash: *hash}
	}
	var seq uint64
	if rangeSet {
		seq, err = command.Service.RequestManualCompactionRange(ctx, options, domain.ContextCompactionRange{
			First: domain.ContextRangeAnchor{CloseSeq: interval.FirstCloseSeq, EventHash: *firstHash},
			Last:  domain.ContextRangeAnchor{CloseSeq: interval.LastCloseSeq, EventHash: *lastHash},
		})
	} else {
		seq, err = command.Service.RequestManualCompaction(ctx, options)
	}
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
