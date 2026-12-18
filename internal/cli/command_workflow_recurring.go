// [INPUT]: 操作者选择的周期 ID、精确配方、有限时窗、可选每时隙上限与显式顺序约束。
// [OUTPUT]: 单独的周期提议及可撤销确认，或全部时隙的冷读结果。
// [POS]: 复用 App 审阅与持久状态，不运行或安装调度宿主。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package cli

import (
	"context"
	"fmt"
	"time"

	"github.com/fxbin/cairn/internal/app"
)

// workflowRecurringSchedule 以同一组审阅参数预览和确认，不复用一次性调度的权限。
func (command Command) workflowRecurringSchedule(ctx context.Context, action string, args []string) int {
	label := "workflow " + action
	reviewing := action == "recurring-preview" || action == "recurring-confirm"
	signing := action == "recurring-confirm" || action == "recurring-revoke"
	positional := 1
	usage := "<series-id>"
	if reviewing {
		positional = 2
		usage += " <recipe-task> --task-revision <n> --definition-revision <n> --plan-digest <sha256:...> --first-at <RFC3339> --interval <duration> --window <duration> --count <n> [--sequential] [--max-model-requests-per-slot <n>] [--draft-id <id> --draft-revision <n> --draft-digest <sha256:...>]"
	}
	if signing {
		usage += " --confirm-digest <sha256:...>"
	}
	if action == "recurring-status" {
		usage += " [--results]"
	}
	flags := command.appFlags(label, usage)
	var results bool
	if action == "recurring-status" {
		flags.BoolVar(&results, "results", false, "show durable results for all reviewed slots")
	}
	var opt app.RecurringScheduleOptions
	var first, digest string
	var perSlot *uint64
	if reviewing {
		flags.StringVar(&opt.Draft.DraftID, "draft-id", "", "optional immutable workflow draft ID; only the separate reviewed fixed recipe runs")
		flags.Uint64Var(&opt.Draft.Revision, "draft-revision", 0, "exact draft revision")
		flags.StringVar(&opt.Draft.Digest, "draft-digest", "", "exact frozen draft digest, not authority")
		flags.Uint64Var(&opt.Anchor.TaskRevision, "task-revision", 0, "reviewed source task revision")
		flags.Uint64Var(&opt.Anchor.DefinitionRevision, "definition-revision", 0, "reviewed saved plan revision")
		flags.StringVar(&opt.Anchor.Digest, "plan-digest", "", "source plan review digest")
		flags.StringVar(&first, "first-at", "", "first possible trigger (RFC3339)")
		flags.DurationVar(&opt.Interval, "interval", 0, "duration between slots")
		flags.DurationVar(&opt.Window, "window", 0, "exclusive start window per slot")
		flags.IntVar(&opt.Count, "count", 0, "maximum number of slots")
		perSlot = modelRequestLimit(flags, "max-model-requests-per-slot", "positive logical request limit per slot shared by Worker and Reviewer; disables delegation; not a series, token, fee or HTTP retry limit")
		flags.BoolVar(&opt.Sequential, "sequential", false, "require confirmed completion of prior slots; a missed or unsettled slot stops the sequence")
	}
	if signing {
		flags.StringVar(&digest, "confirm-digest", "", "exact separate recurring proposal digest")
	}
	if !flags.parse(args, positional) {
		return ExitUsage
	}
	if signing && digest == "" {
		flags.Usage()
		return ExitUsage
	}
	scope, err := command.taskScope(flags)
	if err != nil {
		fmt.Fprintln(command.Stderr, "configuration error:", err)
		return ExitUsage
	}
	opt.ID = flags.Arg(0)
	if results {
		return command.workflowRecurringResults(ctx, label, scope, opt.ID, flags.jsonOutput)
	}
	if reviewing {
		opt.MaxModelRequestsPerSlot = *perSlot
		opt.TaskID = app.TaskID(flags.Arg(1))
		opt.FirstAt, err = time.Parse(time.RFC3339, first)
		if err != nil {
			fmt.Fprintln(command.Stderr, label+" requires --first-at in RFC3339 format")
			return ExitUsage
		}
	}
	var view app.RecurringScheduleView
	switch action {
	case "recurring-preview":
		view, err = command.Service.PreviewRecurringSchedule(ctx, scope, opt)
	case "recurring-confirm":
		view, err = command.Service.ConfirmRecurringSchedule(ctx, scope, opt, digest)
	case "recurring-status":
		view, err = command.Service.ReadRecurringSchedule(ctx, scope, opt.ID)
	case "recurring-revoke":
		view, err = command.Service.RevokeRecurringSchedule(ctx, scope, opt.ID, digest)
	}
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	if flags.jsonOutput {
		return command.writeJSONOutput(label, view)
	}
	fmt.Fprintf(command.Stdout, "%s: %s; source task %s rev %d; no scheduler started\n", opt.ID, view.State, view.Terms.TaskID, view.Terms.Anchor.TaskRevision)
	if limit := view.Terms.MaxModelRequestsPerSlot; limit != 0 {
		fmt.Fprintf(command.Stdout, "Per slot: at most %d logical model requests shared by Worker and Reviewer; delegation disabled. Not a series, token, fee or HTTP retry limit.\n", limit)
	}
	if view.Terms.Sequential {
		fmt.Fprintln(command.Stdout, "Sequential: later slots require all earlier workflows and owning tasks to be explicitly accepted and verified. No catch-up or automatic acceptance.")
	}
	if view.Terms.DraftID != "" {
		fmt.Fprintf(command.Stdout, "Draft %s rev %d (%s). Only the reviewed fixed recipe runs; no draft text is executed. Review semantic fit separately.\n", view.Terms.DraftID, view.Terms.DraftRevision, view.Terms.DraftDigest)
		fmt.Fprintf(command.Stdout, "Recipe definition %s rev %d; plan %s; config %s\n", view.Terms.Definition.ID, view.Terms.Definition.Revision, view.Terms.Anchor.Digest, view.Terms.Schedule.ConfigFingerprint)
	}
	for _, slot := range view.Slots {
		fmt.Fprintf(command.Stdout, "Slot %d: %s; closes before %s\n", slot.Index, slot.At.Format(time.RFC3339Nano), slot.ExpiresAt.Format(time.RFC3339Nano))
	}
	fmt.Fprintf(command.Stdout, "Proposal digest: %s\n", view.Digest)
	return ExitOK
}

// workflowRecurringResults 呈现已核验的独立时隙结果，不使用开始或恢复入口。
func (command Command) workflowRecurringResults(ctx context.Context, label string, scope app.TaskScope, id string, asJSON bool) int {
	view, err := command.Service.ReadRecurringScheduleResults(ctx, scope, id)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	if asJSON {
		return command.writeJSONOutput(label, view)
	}
	fmt.Fprintf(command.Stdout, "%s: %s; read-only slot results\n", view.SeriesID, view.State)
	for _, slot := range view.Slots {
		fmt.Fprintf(command.Stdout, "Slot %d: %s [%s, %s)", slot.Index, slot.State, slot.At.Format(time.RFC3339Nano), slot.ExpiresAt.Format(time.RFC3339Nano))
		if slot.TaskID != "" {
			fmt.Fprintf(command.Stdout, "; task %s", slot.TaskID)
		}
		if slot.WorkflowID != "" {
			fmt.Fprintf(command.Stdout, "; workflow %s (%s)", slot.WorkflowID, slot.WorkflowPhase)
		}
		if slot.AcceptedPredecessorEvidence {
			fmt.Fprint(command.Stdout, "; accepted task evidence verified")
		}
		fmt.Fprintln(command.Stdout)
	}
	return ExitOK
}
