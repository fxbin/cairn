// [INPUT]: 显式登记 ID、首启前的续跑截止时间和需确认的精确摘要。
// [OUTPUT]: 只显示或管理独立前置授权回执。
// [POS]: 调用 App 审阅和回执接口，不启动等待器、运行或任务。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package cli

import (
	"context"
	"fmt"
	"time"

	"github.com/fxbin/cairn/internal/app"
)

// workflowScheduleTailOptIn 提供显式预览、确认、查询及撤销，不复用原首启摘要。
func (command Command) workflowScheduleTailOptIn(ctx context.Context, action string, arguments []string) int {
	label := "workflow " + action
	needsTime := action == "schedule-tail-opt-in-preview" || action == "schedule-tail-opt-in-confirm"
	needsDigest := action == "schedule-tail-opt-in-confirm" || action == "schedule-tail-opt-in-revoke"
	signature := "<schedule-id>"
	if needsTime {
		signature += " --expires-at <RFC3339>"
	}
	if needsDigest {
		signature += " --confirm-digest <sha256:...>"
	}
	flags := command.appFlags(label, signature)
	var raw, digest string
	if needsTime {
		flags.StringVar(&raw, "expires-at", "", "exclusive tail deadline (RFC3339)")
	}
	if needsDigest {
		flags.StringVar(&digest, "confirm-digest", "", "exact pre-start tail opt-in proposal digest")
	}
	if !flags.parse(arguments, 1) {
		return ExitUsage
	}
	if needsDigest && digest == "" {
		fmt.Fprintln(command.Stderr, label+" requires --confirm-digest")
		return ExitUsage
	}
	var cutoff time.Time
	if needsTime {
		var err error
		cutoff, err = time.Parse(time.RFC3339, raw)
		if err != nil {
			fmt.Fprintln(command.Stderr, label+" requires --expires-at in RFC3339 format")
			return ExitUsage
		}
	}
	scope, err := command.taskScope(flags)
	if err != nil {
		fmt.Fprintln(command.Stderr, "configuration error:", err)
		return ExitUsage
	}
	id := flags.Arg(0)
	var view app.WorkflowScheduleTailOptInView
	switch action {
	case "schedule-tail-opt-in-preview":
		view, err = command.Service.PreviewWorkflowScheduleTailOptIn(ctx, scope, id, cutoff)
	case "schedule-tail-opt-in-confirm":
		view, err = command.Service.ConfirmWorkflowScheduleTailOptIn(ctx, scope, id, digest, cutoff)
	case "schedule-tail-opt-in-status":
		view, err = command.Service.ReadWorkflowScheduleTailOptIn(ctx, scope, id)
	case "schedule-tail-opt-in-revoke":
		view, err = command.Service.RevokeWorkflowScheduleTailOptIn(ctx, scope, id, digest)
	}
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	if flags.jsonOutput {
		return command.writeJSONOutput(label, view)
	}
	terms := view.Terms
	fmt.Fprintf(command.Stdout, "%s: pre-start tail opt-in %s (does not start or enable a dispatcher)\n", id, view.State)
	fmt.Fprintf(command.Stdout, "Task: %s rev %d; slot: %s; tail expires before: %s\n", terms.Original.Registration.TaskID, terms.Original.Registration.TaskRevision, terms.Original.Slot.Format(time.RFC3339Nano), terms.ExpiresAt.Format(time.RFC3339Nano))
	fmt.Fprintln(command.Stdout, "Scope: program check and independent review only; human acceptance remains separate")
	fmt.Fprintf(command.Stdout, "Proposal digest: %s\n", view.ProposalDigest)
	return ExitOK
}
