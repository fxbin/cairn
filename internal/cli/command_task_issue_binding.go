// [INPUT]: 单独提供的 Issue 身份、修订、任务修订、计划摘要和可选的既有候选摘要。
// [OUTPUT]: 严格只读交付观察上的独立绑定候选，不改变原回执。
// [POS]: 不接收 Issue 正文、URL、凭据或外部交付回执。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 本文件提供交付核对的可选 Issue 元数据参数。
// Author: fxbin
package cli

import (
	"context"
	"fmt"
	"strconv"

	"github.com/fxbin/cairn/internal/app"
)

// taskIssueFlags 跟踪显式参数，防止空值、重复值或部分输入回退到普通核对。
type taskIssueFlags struct {
	anchor           app.TaskIssueAnchor
	expected         string
	enabled, invalid bool
}

// register 注册单值锚点。参数值可能误含敏感内容，错误时不回显原文。
func (f *taskIssueFlags) register(flags *appCommandFlags) {
	text := func(name, help string, target *string) {
		flags.Func(name, help, func(value string) error {
			f.enabled = true
			if *target != "" || value == "" {
				f.invalid = true
			}
			*target = value
			return nil
		})
	}
	number := func(name, help string, target *uint64) {
		flags.Func(name, help, func(value string) error {
			f.enabled = true
			n, err := strconv.ParseUint(value, 10, 64)
			if *target != 0 || err != nil || n == 0 || strconv.FormatUint(n, 10) != value {
				f.invalid = true
			}
			*target = n
			return nil
		})
	}
	text("issue-repository", "exact repository for an offline binding candidate (fxbin/cairn)", &f.anchor.Repository)
	number("issue", "positive issue number", &f.anchor.Issue)
	text("issue-revision", "independently selected Issue revision (sha256:...)", &f.anchor.IssueRevision)
	number("task-revision", "current task revision at human review", &f.anchor.TaskRevision)
	text("plan-digest", "exact reviewed plan digest (sha256:...)", &f.anchor.ReviewedPlanDigest)
	text("expect-binding", "optional previously retained candidate digest (sha256:...)", &f.expected)
}

// complete 仅允许整组输入，不能与投影范围混用。
func (f taskIssueFlags) complete() bool {
	return !f.invalid && f.anchor.Repository != "" && f.anchor.Issue != 0 && f.anchor.IssueRevision != "" && f.anchor.TaskRevision != 0 && f.anchor.ReviewedPlanDigest != ""
}

// reportIssueBinding 单独展示待人工核对的元数据，不将其当成既有任务事实。
func (command Command) reportIssueBinding(ctx context.Context, scope app.TaskScope, flags *appCommandFlags, head string, seq uint64, issue taskIssueFlags) int {
	const label = "task delivery-check"
	view, err := command.Service.CheckTaskIssueBinding(ctx, scope, app.TaskID(flags.Arg(0)), head, seq, issue.anchor, issue.expected)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	if flags.jsonOutput {
		return command.writeJSONOutput(label, view)
	}
	fmt.Fprintf(command.Stdout, "%s #%d task=%s revision=%d\nissue_revision=%s plan=%s\nhead=%s seq=%d task_digest=%s\nbinding_digest=%s\n%s (not proof of historical linkage or authorization)\n", view.Repository, view.Issue, view.TaskID, view.TaskRevision, view.IssueRevision, view.ReviewedPlanDigest, view.Head, view.Sequence, view.TaskDigest, view.BindingDigest, view.Status)
	return ExitOK
}
