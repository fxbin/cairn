// [INPUT]: 调度登记、用户指定截止时刻及显式审阅摘要。
// [OUTPUT]: 续推审阅、确认、撤销及分开的显式续推入口。
// [POS]: CLI 与首步授权入口分开。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package cli

import (
	"context"
	"fmt"
	"time"

	"github.com/fxbin/cairn/internal/app"
)

// workflowScheduleContinuation 展示或管理首步后另行审阅的回执。
func (command Command) workflowScheduleContinuation(ctx context.Context, action string, args []string) int {
	label := "workflow " + action
	hasExpiry := action == "schedule-continuation-preview" || action == "schedule-continuation-confirm"
	hasDigest := action == "schedule-continuation-confirm" || action == "schedule-continuation-revoke" || action == "schedule-continuation-run"
	signature := "<schedule-id>"
	if hasExpiry {
		signature += " --expires-at <RFC3339>"
	}
	if hasDigest {
		signature += " --confirm-digest <sha256:...>"
	}
	flags := command.appFlags(label, signature)
	var expiry, digest string
	if hasExpiry {
		flags.StringVar(&expiry, "expires-at", "", "exclusive expiry of the continuation proposal")
	}
	if hasDigest {
		flags.StringVar(&digest, "confirm-digest", "", "exact independently reviewed continuation digest")
	}
	if !flags.parse(args, 1) {
		return ExitUsage
	}
	var deadline time.Time
	if hasExpiry {
		var err error
		deadline, err = time.Parse(time.RFC3339, expiry)
		if err != nil {
			flags.Usage()
			return ExitUsage
		}
	}
	if hasDigest && digest == "" {
		flags.Usage()
		return ExitUsage
	}
	scope, err := command.taskScope(flags)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	id := flags.Arg(0)
	if action == "schedule-continuation-preview" {
		view, err := command.Service.PreviewWorkflowScheduleContinuation(ctx, scope, id, deadline)
		if err != nil {
			fmt.Fprintln(command.Stderr, label+" failed:", err)
			return exitFor(err)
		}
		if flags.jsonOutput {
			return command.writeJSONOutput(label, view)
		}
		fmt.Fprintf(command.Stdout, "%s: program and review preview only (not authorized)\nProposal digest: %s\n", id, view.ProposalDigest)
		return ExitOK
	}
	if action == "schedule-continuation-run" {
		outcome, err := command.Service.DispatchWorkflowScheduleContinuation(ctx, scope, id, digest, nil)
		return command.reportWorkflowOutcome(label, outcome, err, flags.jsonOutput)
	}
	var view app.WorkflowScheduleContinuationConsentView
	switch action {
	case "schedule-continuation-confirm":
		view, err = command.Service.ConfirmWorkflowScheduleContinuation(ctx, scope, id, digest, deadline)
	case "schedule-continuation-status":
		view, err = command.Service.ReadWorkflowScheduleContinuationConsent(ctx, scope, id)
	case "schedule-continuation-revoke":
		view, err = command.Service.RevokeWorkflowScheduleContinuation(ctx, scope, id, digest)
	}
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	if flags.jsonOutput {
		return command.writeJSONOutput(label, view)
	}
	fmt.Fprintf(command.Stdout, "%s: %s (no execution)\nConfirmation digest: %s\n", id, view.State, view.ProposalDigest)
	return ExitOK
}
