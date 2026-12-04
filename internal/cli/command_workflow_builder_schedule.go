// [INPUT]: 操作员指定的精确草案版本、真实规则或模拟时刻。
// [OUTPUT]: 有界时隙预览或模拟观察，不注册任何运行条件。
// [POS]: 只读命令，不使用候选建议自动调度。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package cli

import (
	"context"
	"fmt"
	"time"

	"github.com/fxbin/cairn/internal/app"
)

// workflowBuilderSchedule 预览定时规则或对其进行假定时间观察。
func (command Command) workflowBuilderSchedule(ctx context.Context, action string, args []string) int {
	label := "workflow " + action
	simulation := action == "builder-schedule-simulate"
	signature := "<draft-id> --revision <n> --draft-digest <sha256:...> --first-at <RFC3339> --interval <duration> --window <duration> --count <n>"
	if simulation {
		signature += " --preview-digest <sha256:...> --observe-at <RFC3339>"
	}
	flags := command.appFlags(label, signature)
	var opt app.BuilderScheduleOptions
	var first, at, expected string
	flags.Uint64Var(&opt.Revision, "revision", 0, "exact reviewed workflow draft revision")
	flags.StringVar(&opt.DraftDigest, "draft-digest", "", "exact digest of that version")
	flags.StringVar(&first, "first-at", "", "explicit first UTC time (RFC3339)")
	flags.DurationVar(&opt.Interval, "interval", 0, "explicit interval between slots")
	flags.DurationVar(&opt.Window, "window", 0, "explicit exclusive window")
	flags.IntVar(&opt.Count, "count", 0, "maximum number of slots")
	if simulation {
		flags.StringVar(&expected, "preview-digest", "", "exact schedule preview digest, not authority")
		flags.StringVar(&at, "observe-at", "", "hypothetical observation time (RFC3339)")
	}
	if !flags.parse(args, 1) {
		return ExitUsage
	}
	var err error
	opt.FirstAt, err = time.Parse(time.RFC3339, first)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" requires --first-at in RFC3339 format")
		return ExitUsage
	}
	opt.DraftID = flags.Arg(0)
	scope, err := command.taskScope(flags)
	if err != nil {
		fmt.Fprintln(command.Stderr, "configuration error:", err)
		return ExitUsage
	}
	if simulation {
		observed, err := time.Parse(time.RFC3339, at)
		if err != nil || expected == "" {
			flags.Usage()
			return ExitUsage
		}
		view, err := command.Service.SimulateBuilderSchedule(ctx, app.WorkflowScope(scope), opt, expected, observed)
		if err != nil {
			fmt.Fprintln(command.Stderr, label+" failed:", err)
			return exitFor(err)
		}
		if flags.jsonOutput {
			return command.writeJSONOutput(label, view)
		}
		if view.Next.Slot == nil {
			fmt.Fprintln(command.Stdout, "Simulation: no eligible future slot (nothing ran)")
		} else {
			fmt.Fprintf(command.Stdout, "Simulation: slot %d %s at %s (nothing ran)\n", view.Next.Slot.Index, view.Next.State, view.Next.Slot.At.Format(time.RFC3339Nano))
		}
		return ExitOK
	}
	view, err := command.Service.PreviewBuilderSchedule(ctx, app.WorkflowScope(scope), opt)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	if flags.jsonOutput {
		return command.writeJSONOutput(label, view)
	}
	fmt.Fprintf(command.Stdout, "%s revision %d (review only; not enabled or scheduled)\n", view.DraftID, view.Revision)
	for _, slot := range view.Slots {
		fmt.Fprintf(command.Stdout, "Slot %d: %s to %s (exclusive)\n", slot.Index, slot.At.Format(time.RFC3339Nano), slot.ExpiresAt.Format(time.RFC3339Nano))
	}
	fmt.Fprintf(command.Stdout, "Preview digest: %s\n", view.Digest)
	return ExitOK
}
