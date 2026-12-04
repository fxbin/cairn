// [INPUT]: 显式给出的调度登记 ID 与截止时刻。
// [OUTPUT]: 一次性调度授权预览、确认、查询或撤销。
// [POS]: CLI 呈现审阅合同并承接用户显式确认。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 本文件没有启用调度或触发执行的入口。
// Author: fxbin
package cli

import (
	"context"
	"fmt"
	"time"

	"github.com/fxbin/cairn/internal/app"
)

// workflowScheduleAuthorizationPreview 展示待审阅的一次性范围，明确不执行。
func (command Command) workflowScheduleAuthorizationPreview(ctx context.Context, arguments []string) int {
	const label = "workflow schedule-authorization-preview"
	flags := command.appFlags(label, "<schedule-id> --expires-at <RFC3339>")
	expires := flags.String("expires-at", "", "exclusive expiry of the proposed first slot (RFC3339)")
	if !flags.parse(arguments, 1) {
		return ExitUsage
	}
	deadline, err := time.Parse(time.RFC3339, *expires)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" requires --expires-at in RFC3339 format")
		return ExitUsage
	}
	scope, err := command.taskScope(flags)
	if err != nil {
		fmt.Fprintln(command.Stderr, "configuration error:", err)
		return ExitUsage
	}
	view, err := command.Service.PreviewWorkflowScheduleAuthorization(ctx, scope, flags.Arg(0), deadline)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	if flags.jsonOutput {
		return command.writeJSONOutput(label, view)
	}
	terms := view.Terms
	fmt.Fprintf(command.Stdout, "%s: one-shot preview only (not authorized or enabled)\n", terms.Registration.ID)
	fmt.Fprintf(command.Stdout, "Task: %s rev %d; definition rev %d\n", terms.Registration.TaskID, terms.Registration.TaskRevision, terms.Registration.Definition.Revision)
	fmt.Fprintf(command.Stdout, "Slot: %s; expires before: %s\n", terms.Slot.Format(time.RFC3339Nano), terms.ExpiresAt.Format(time.RFC3339Nano))
	fmt.Fprintf(command.Stdout, "Proposal digest: %s\n", view.ProposalDigest)
	return ExitOK
}

// workflowScheduleConsent 保存、读取或撤销一次性确认；均不会启动运行。
func (command Command) workflowScheduleConsent(ctx context.Context, action string, arguments []string) int {
	label := "workflow " + action
	signature := "<schedule-id>"
	if action == "schedule-authorize" {
		signature += " --expires-at <RFC3339> --confirm-digest <sha256:...>"
	} else if action == "schedule-revoke" {
		signature += " --confirm-digest <sha256:...>"
	}
	flags := command.appFlags(label, signature)
	var expiry, digest string
	if action != "schedule-authorization" {
		flags.StringVar(&digest, "confirm-digest", "", "exact digest of the reviewed one-shot terms")
	}
	if action == "schedule-authorize" {
		flags.StringVar(&expiry, "expires-at", "", "same exclusive expiry used in the preview")
	}
	if !flags.parse(arguments, 1) {
		return ExitUsage
	}
	if action != "schedule-authorization" && digest == "" {
		flags.Usage()
		return ExitUsage
	}
	var deadline time.Time
	if action == "schedule-authorize" {
		var err error
		deadline, err = time.Parse(time.RFC3339, expiry)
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
	var view app.WorkflowScheduleConsentView
	id := flags.Arg(0)
	switch action {
	case "schedule-authorize":
		view, err = command.Service.AuthorizeWorkflowSchedule(ctx, scope, id, digest, deadline)
	case "schedule-authorization":
		view, err = command.Service.ReadWorkflowScheduleAuthorization(ctx, scope, id)
	case "schedule-revoke":
		view, err = command.Service.RevokeWorkflowSchedule(ctx, scope, id, digest)
	}
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	if flags.jsonOutput {
		return command.writeJSONOutput(label, view)
	}
	fmt.Fprintf(command.Stdout, "%s: %s (confirmation alone does not start a dispatcher)\n", id, view.State)
	fmt.Fprintf(command.Stdout, "Slot: %s; expires before: %s\n", view.Terms.Slot.Format(time.RFC3339Nano), view.Terms.ExpiresAt.Format(time.RFC3339Nano))
	fmt.Fprintf(command.Stdout, "Confirmation digest: %s\n", view.ProposalDigest)
	return ExitOK
}
