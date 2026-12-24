// [INPUT]: 已冻结草案、命名 Provider 和有限的明确时隙。
// [OUTPUT]: 前台审阅、实际时隙的 Workflow/Run，及已核验领取标识与退出后只读查看入口。
// [POS]: 不安装后台任务、不补跑、不通过人工验收。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package cli

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/fxbin/cairn/internal/app"
)

func (command Command) workflowBuilderAgentSeries(ctx context.Context, action string, args []string) int {
	label := "workflow " + action
	flags := command.appFlags(label, "<series-id> <draft-id> --revision <n> --preset <name> --first-at <RFC3339> --interval <duration> --window <duration> --count <n> [--confirm-digest <sha256:...>]")
	var opts app.BuilderAgentSeriesOptions
	var at, expected string
	flags.Uint64Var(&opts.Revision, "revision", 0, "exact frozen draft revision")
	flags.StringVar(&opts.Preset, "preset", "", "current admitted named provider")
	flags.StringVar(&at, "first-at", "", "first future slot (RFC3339)")
	flags.DurationVar(&opts.Interval, "interval", 0, "time between slots")
	flags.DurationVar(&opts.Window, "window", 0, "maximum duration of each slot")
	flags.IntVar(&opts.Count, "count", 0, "finite slot count")
	flags.StringVar(&expected, "confirm-digest", "", "exact independent series review digest")
	run := action == "builder-agent-series-run"
	if !flags.parse(args, 2) || opts.Revision == 0 || opts.Preset == "" || run != (expected != "") {
		flags.Usage()
		return ExitUsage
	}
	var err error
	opts.FirstAt, err = time.Parse(time.RFC3339, at)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" requires --first-at in RFC3339 format")
		return ExitUsage
	}
	opts.ID, opts.DraftID = flags.Arg(0), flags.Arg(1)
	load := func() (app.WorkflowScope, error) { return command.workflowScope(flags) }
	if run {
		result, runErr := command.Service.RunBuilderAgentSeries(ctx, load, opts, expected)
		if result.Digest != "" {
			if flags.jsonOutput {
				if code := command.writeJSONOutput(label, result); code != ExitOK {
					return code
				}
			} else {
				for _, item := range result.Items {
					fmt.Fprintf(command.Stdout, "Slot %d: workflow %s, runs %s, waiting for human: %t\n", item.Index, item.WorkflowID, strings.Join(item.RunIDs, ", "), item.WaitingForHuman)
				}
				if len(result.Skipped) > 0 {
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
		return ExitUsage
	}
	review, err := command.Service.PreviewBuilderAgentSeries(ctx, scope, opts)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	if flags.jsonOutput {
		return command.writeJSONOutput(label, review)
	}
	fmt.Fprintf(command.Stdout, "Workspace: %s\nProvider: %s (%s)\n%s\n", review.Agent.Workspace, review.Agent.Model, review.Agent.Destination, review.Agent.DataScope)
	for _, node := range review.Agent.Nodes {
		fmt.Fprintf(command.Stdout, "%s [%s] %s\n", node.ID, node.Kind, node.Prompt)
	}
	for _, slot := range review.Slots {
		fmt.Fprintf(command.Stdout, "Slot %d: %s to %s\n", slot.Index, slot.At.Format(time.RFC3339), slot.ExpiresAt.Format(time.RFC3339))
	}
	fmt.Fprintf(command.Stdout, "Series confirmation digest: %s\n", review.Digest)
	return ExitOK
}

// workflowBuilderAgentSeriesStatus 冷读退出回执和时隙归属；不给出启动或确认命令。
func (command Command) workflowBuilderAgentSeriesStatus(ctx context.Context, args []string) int {
	const label = "workflow builder-agent-series-status"
	flags := command.appFlags(label, "<series-id>")
	if !flags.parse(args, 1) || flags.configPath != "" {
		return ExitUsage
	}
	view, err := command.Service.ReadBuilderAgentSeries(ctx, app.WorkflowScope{Workspace: flags.workspace, StateDir: flags.stateDir}, flags.Arg(0))
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	if flags.jsonOutput {
		return command.writeJSONOutput(label, view)
	}
	fmt.Fprintf(command.Stdout, "Agent series %s (persisted evidence only)\n", view.ID)
	if view.Exit == nil {
		fmt.Fprintln(command.Stdout, "Foreground exit: not recorded")
	} else {
		fmt.Fprintf(command.Stdout, "Foreground exit: %s at %s (not workflow acceptance)\n", view.Exit.Outcome, view.Exit.At.Format(time.RFC3339))
	}
	for _, slot := range view.Slots {
		fmt.Fprintf(command.Stdout, "Slot %d: %s to %s · %s", slot.Index, slot.At.Format(time.RFC3339), slot.ExpiresAt.Format(time.RFC3339), slot.State)
		if slot.WorkflowID != "" {
			fmt.Fprintf(command.Stdout, " · workflow %s (%s)", slot.WorkflowID, slot.WorkflowPhase)
		} else if slot.ClaimedLaunchID != "" {
			fmt.Fprintf(command.Stdout, " · reserved launch ID %s (claim only; workflow unconfirmed)", slot.ClaimedLaunchID)
		}
		if len(slot.RunIDs) > 0 {
			fmt.Fprintf(command.Stdout, " · runs %s", strings.Join(slot.RunIDs, ", "))
		}
		fmt.Fprintln(command.Stdout)
		if slot.PostExitReview == "" {
			continue
		}
		if slot.WorkflowID == "" {
			fmt.Fprintln(command.Stdout, "  Claim recorded; workflow not confirmed. Reconcile the claim; do not retry dispatch.")
			if slot.ClaimedLaunchID != "" {
				fmt.Fprintf(command.Stdout, "  Inspect: cairn workflow builder-agent-status %s (use the same workspace and state directory)\n", slot.ClaimedLaunchID)
			}
		} else {
			fmt.Fprintf(command.Stdout, "  Inspect: cairn workflow status %s (use the same workspace and state directory)\n", slot.WorkflowID)
		}
	}
	return ExitOK
}
