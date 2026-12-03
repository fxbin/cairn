// [INPUT]: CLI 的显式时间、时长及模拟条件。
// [OUTPUT]: 文本或单行 NDJSON 调度预览。
// [POS]: App 纯计算的 CLI 入口，不读取配置、不启动工作流。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 命令只演练调度规则，不验证真实运行的状态或权限。
// Author: fxbin
package cli

import (
	"flag"
	"fmt"
	"time"

	"github.com/fxbin/cairn/internal/app"
)

// workflowSchedulePreview 解析显式输入并展示一次只读模拟。
func (command Command) workflowSchedulePreview(arguments []string) int {
	flags := flag.NewFlagSet("workflow schedule-preview", flag.ContinueOnError)
	flags.SetOutput(command.Stderr)
	at := flags.String("at", "", "hypothetical observation time (RFC3339)")
	due := flags.String("due", "", "hypothetical scheduled time (RFC3339)")
	interval := flags.Duration("interval", 0, "trigger interval, e.g. 1h")
	miss := flags.String("miss", "skip", "missed trigger policy: skip, run_once, fail")
	paused := flags.Bool("paused", false, "simulate a paused schedule")
	hasRuntime := flags.Bool("assume-runtime", false, "assume runtime support; not a real capability check")
	hasOwner := flags.Bool("assume-owner", false, "assume owner authorization; not a real permission check")
	jsonOutput := flags.Bool("json", false, "write one NDJSON simulation result")
	if err := flags.Parse(arguments); err != nil {
		return ExitUsage
	}
	if flags.NArg() != 0 {
		fmt.Fprintln(command.Stderr, "workflow schedule-preview does not take positional arguments")
		return ExitUsage
	}
	observed, err := time.Parse(time.RFC3339, *at)
	if err != nil {
		fmt.Fprintln(command.Stderr, "workflow schedule-preview requires --at in RFC3339 format")
		return ExitUsage
	}
	scheduled, err := time.Parse(time.RFC3339, *due)
	if err != nil {
		fmt.Fprintln(command.Stderr, "workflow schedule-preview requires --due in RFC3339 format")
		return ExitUsage
	}
	view, err := app.PreviewWorkflowSchedule(app.WorkflowScheduleScenario{
		At: observed, DueAt: scheduled, Interval: *interval, MissPolicy: *miss,
		Paused: *paused, AssumeRuntime: *hasRuntime, AssumeOwner: *hasOwner,
	})
	if err != nil {
		fmt.Fprintln(command.Stderr, "workflow schedule-preview failed:", err)
		return ExitUsage
	}
	if *jsonOutput {
		return command.writeJSONOutput("workflow schedule-preview", view)
	}
	fmt.Fprintf(command.Stdout, "Simulation only (no schedule saved or triggered): %s\n", view.Decision)
	fmt.Fprintf(command.Stdout, "Observed: %s, due: %s\n", view.ObservedAt.Format(time.RFC3339Nano), view.DueAt.Format(time.RFC3339Nano))
	if view.Reason != "" {
		fmt.Fprintln(command.Stdout, "Reason:", view.Reason)
	}
	if view.CatchUp {
		fmt.Fprintln(command.Stdout, "Missed-trigger policy: catch up once if eligible")
	}
	return ExitOK
}
