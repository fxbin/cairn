// [INPUT]: 显式给出的调度登记 ID 与截止时刻。
// [OUTPUT]: 一次性调度授权预览或错误，不会确认授权。
// [POS]: CLI 只读呈现审阅合同。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 本文件没有启用调度或触发执行的入口。
// Author: fxbin
package cli

import (
	"context"
	"fmt"
	"time"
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
