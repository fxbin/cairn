// [INPUT]: 有限时窗、明确的已冻结草案/绑定和独立周期摘要。
// [OUTPUT]: 未来时隙或实际每槽的最小回执。
// [POS]: 仅运行调用方持有的前台进程，不安装自动化、不启动 Agent。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package cli

import (
	"context"
	"fmt"
	"time"

	"github.com/fxbin/cairn/internal/app"
)

// workflowBuilderDataSeries 预览精确数据周期或明确启动一次有限前台等待。
func (command Command) workflowBuilderDataSeries(ctx context.Context, action string, args []string) int {
	label := "workflow " + action
	run := action == "builder-data-series-run"
	syntax := "<series-id> <draft-id> <bindings.json> --revision <n> --draft-digest <sha256:...> --first-at <RFC3339> --interval <duration> --window <duration> --count <n>"
	if run {
		syntax += " --confirm-digest <sha256:...>"
	}
	flags := command.appFlags(label, syntax)
	var options app.BuilderDataSeriesOptions
	var at, expected string
	flags.Uint64Var(&options.Data.Revision, "revision", 0, "exact frozen workflow revision")
	flags.StringVar(&options.Data.DraftDigest, "draft-digest", "", "exact frozen draft digest")
	flags.StringVar(&at, "first-at", "", "first explicit future slot (RFC3339)")
	flags.DurationVar(&options.Interval, "interval", 0, "time between the bounded slots")
	flags.DurationVar(&options.Window, "window", 0, "exclusive duration of each slot")
	flags.IntVar(&options.Count, "count", 0, "finite slot count")
	if run {
		flags.StringVar(&expected, "confirm-digest", "", "separately reviewed exact data series digest")
	}
	if !flags.parse(args, 3) || options.Data.Revision == 0 || options.Data.DraftDigest == "" || (run && expected == "") {
		flags.Usage()
		return ExitUsage
	}
	var err error
	options.FirstAt, err = time.Parse(time.RFC3339, at)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" requires --first-at in RFC3339 format")
		return ExitUsage
	}
	options.ID, options.Data.DraftID = flags.Arg(0), flags.Arg(1)
	options.Data.Bindings, err = readTaskPlannerCandidate(flags.Arg(2))
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return ExitUsage
	}
	load := func() (app.WorkflowScope, error) {
		scope, err := command.taskScope(flags)
		return app.WorkflowScope(scope), err
	}
	if run {
		result, runErr := command.Service.RunBuilderDataSeries(ctx, load, options, expected)
		if result.Digest != "" {
			if flags.jsonOutput {
				if code := command.writeJSONOutput(label, result); code != ExitOK {
					return code
				}
			} else {
				for _, item := range result.Items {
					fmt.Fprintf(command.Stdout, "Slot %d: %s\n", item.Index, item.ReceiptDigest)
				}
				if len(result.Skipped) != 0 {
					fmt.Fprintf(command.Stdout, "Skipped: %v\n", result.Skipped)
				}
			}
		}
		if runErr != nil {
			fmt.Fprintln(command.Stderr, label+" failed:", runErr)
			return exitFor(runErr)
		}
		return ExitOK
	}
	scope, err := load()
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return ExitUsage
	}
	preview, err := command.Service.PreviewBuilderDataSeries(ctx, scope, options)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	if flags.jsonOutput {
		return command.writeJSONOutput(label, preview)
	}
	fmt.Fprintf(command.Stdout, "%s: %s revision %d; data plan %s; preview only\n", options.ID, preview.Review.DraftID, preview.Review.Revision, preview.Review.Digest)
	for _, slot := range preview.Slots {
		fmt.Fprintf(command.Stdout, "Slot %d: %s through %s (exclusive)\n", slot.Index, slot.At.Format(time.RFC3339Nano), slot.ExpiresAt.Format(time.RFC3339Nano))
	}
	fmt.Fprintf(command.Stdout, "Series digest: %s\n", preview.Digest)
	return ExitOK
}

// workflowBuilderDataSeriesStatus 冷读系列的持久事实，不接受启动凭据或数据正文。
func (command Command) workflowBuilderDataSeriesStatus(ctx context.Context, args []string) int {
	const label = "workflow builder-data-series-status"
	flags := command.appFlags(label, "<series-id>")
	if !flags.parse(args, 1) {
		return ExitUsage
	}
	scope, err := command.taskScope(flags)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return ExitUsage
	}
	view, err := command.Service.ReadBuilderDataSeries(ctx, app.WorkflowScope(scope), flags.Arg(0))
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	if flags.jsonOutput {
		return command.writeJSONOutput(label, view)
	}
	fmt.Fprintf(command.Stdout, "%s: %s\n", view.ID, view.State)
	for _, slot := range view.Slots {
		fmt.Fprintf(command.Stdout, "Slot %d: %s", slot.Slot.Index, slot.State)
		if slot.ReceiptDigest != "" {
			fmt.Fprintf(command.Stdout, " (%s)", slot.ReceiptDigest)
		}
		fmt.Fprintln(command.Stdout)
	}
	return ExitOK
}
