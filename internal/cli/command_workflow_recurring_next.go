// [INPUT]: 操作者明确选择的现有周期 ID、工作区与状态目录。
// [OUTPUT]: 首个未验收时隙和同作用域的只读检查建议，或整段已验收事实。
// [POS]: 只读状态展示，不打印确认摘要，不派发任务或推断运行许可。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package cli

import (
	"context"
	"fmt"
	"time"

	"github.com/fxbin/cairn/internal/app"
)

// workflowRecurringNext 帮助操作者冷启动后定位前序的人工处理点，不附带启动操作。
func (command Command) workflowRecurringNext(ctx context.Context, args []string) int {
	const label = "workflow recurring-next"
	flags := command.appFlags(label, "<series-id> --workspace <path> --state-dir <path> [--config <path>] [--for-continue] [--json]")
	forContinue := flags.Bool("for-continue", false, "show verified predecessor evidence and the recorded slot budget; read only")
	if !flags.parse(args, 1) {
		return ExitUsage
	}
	if flags.workspace == "" || flags.stateDir == "" {
		flags.Usage()
		return ExitUsage
	}
	scope, err := command.taskScope(flags)
	if err != nil {
		fmt.Fprintln(command.Stderr, "configuration error:", err)
		return ExitUsage
	}
	read := command.Service.ReadRecurringNext
	if *forContinue {
		read = command.Service.ReadRecurringNextForContinue
	}
	view, err := read(ctx, scope, flags.Arg(0))
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	if flags.jsonOutput {
		return command.writeJSONOutput(label, view)
	}
	fmt.Fprintf(command.Stdout, "%s: %s (%s); verified accepted prefix %d; review only\n", view.SeriesID, view.Reason, view.SeriesState, view.AcceptedPrefix)
	if slot := view.Slot; slot != nil {
		fmt.Fprintf(command.Stdout, "Slot %d: %s [%s, %s)\n", slot.Index, slot.State, slot.At.Format(time.RFC3339Nano), slot.ExpiresAt.Format(time.RFC3339Nano))
	}
	if review := view.ContinueReview; review != nil {
		fmt.Fprintln(command.Stdout, "Continuation review only; no permission to start or claim any slot.")
		if review.MaxModelRequestsPerSlot == 0 {
			fmt.Fprintln(command.Stdout, "Recorded request limit: no fixed per-slot limit; not a capped continuation candidate.")
		} else {
			fmt.Fprintf(command.Stdout, "Recorded request limit: %d per slot; previous usage is not transferred.\n", review.MaxModelRequestsPerSlot)
		}
		for _, item := range review.Accepted {
			fmt.Fprintf(command.Stdout, "Accepted slot %d: task %s rev %d; workflow %s seq %d; run %s event %d (%s)\n",
				item.Index, item.TaskID, item.TaskRevision, item.WorkflowID, item.WorkflowSequence, item.RunID, item.Sequence, item.EventHash)
		}
		if review.FutureSlotIndex != 0 {
			fmt.Fprintf(command.Stdout, "Future continuation candidate: slot %d.\n", review.FutureSlotIndex)
		}
	}
	fmt.Fprintln(command.Stdout, recurringNextInspection(view)+" [same scope flags]")
	return ExitOK
}

// recurringNextInspection 只渲染已有的查询命令，保留状态目录和配置仍需显式复用的提示。
func recurringNextInspection(view app.RecurringNextView) string {
	if slot := view.Slot; slot != nil {
		switch view.Inspect {
		case app.RecurringInspectWorkflow:
			return fmt.Sprintf("Inspect: cairn workflow status %s", slot.WorkflowID)
		case app.RecurringInspectTask:
			return fmt.Sprintf("Inspect: cairn task get %s", slot.TaskID)
		case app.RecurringInspectSlot:
			return fmt.Sprintf("Inspect: cairn workflow recurring-slot-status %s --index %d", view.SeriesID, slot.Index)
		}
	}
	return fmt.Sprintf("Inspect: cairn workflow recurring-status %s --results", view.SeriesID)
}
