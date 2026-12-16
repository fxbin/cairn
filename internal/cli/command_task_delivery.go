// [INPUT]: 依赖任务作用域、用户指定的精确 HEAD、工作流序号和可选 Issue 锚点。
// [OUTPUT]: 只读候选一致性、独立 Issue 绑定候选或显式选用的公开 Issue 元数据复核。
// [POS]: 不执行 Git 写入，不提交验收，不重新运行任务。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 本文件提供交付前核对入口。
// Author: fxbin
package cli

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/fxbin/cairn/internal/app"
)

// taskDeliveryCheck 不接受隐式 HEAD、最新序号或重复的锚点参数。
func (command Command) taskDeliveryCheck(ctx context.Context, arguments []string) int {
	flags := command.appFlags("task delivery-check", "<task-id> --head <full-sha1> --expect-seq <n>")
	var issue taskIssueFlags
	issue.register(flags)
	var head, projectedBase string
	flags.Func("projected-base", "opt in to an isolated checkout without protected files; requires exact parent", func(value string) error {
		if projectedBase != "" || !validDeliveryOID(value) {
			return errors.New("one exact lowercase Git SHA-1 projected base is required")
		}
		projectedBase = value
		return nil
	})
	var seq uint64
	flags.Func("head", "exact lowercase 40-digit local commit", func(value string) error {
		if head != "" || !validDeliveryOID(value) {
			return errors.New("one exact lowercase Git SHA-1 commit is required")
		}
		head = value
		return nil
	})
	flags.Func("expect-seq", "reviewed workflow sequence", func(value string) error {
		n, err := strconv.ParseUint(value, 10, 64)
		if err != nil || n == 0 || seq != 0 || strconv.FormatUint(n, 10) != value {
			return errors.New("one positive decimal sequence is required")
		}
		seq = n
		return nil
	})
	if !flags.parse(arguments, 1) {
		return ExitUsage
	}
	if head == "" || seq == 0 {
		fmt.Fprintln(command.Stderr, "task delivery-check requires --head and --expect-seq")
		return ExitUsage
	}
	if issue.live && (projectedBase != "" || !issue.complete() || issue.repositoryID == 0 || issue.issueID == 0 || issue.expected == "") {
		fmt.Fprintln(command.Stderr, "GitHub Issue recheck requires the full offline binding flags plus one each of --issue-repository-id, --issue-id and --expect-binding, without --projected-base")
		return ExitUsage
	}
	if issue.enabled && (projectedBase != "" || !issue.complete()) {
		fmt.Fprintln(command.Stderr, "offline binding requires one each of --issue-repository, --issue, --issue-revision, --task-revision and --plan-digest, without --projected-base")
		return ExitUsage
	}
	scope, err := command.taskScope(flags)
	if err != nil {
		fmt.Fprintln(command.Stderr, "configuration error:", err)
		return ExitUsage
	}
	if issue.enabled {
		return command.reportIssueBinding(ctx, scope, flags, head, seq, issue)
	}
	var view app.TaskDeliveryCheck
	if projectedBase == "" {
		view, err = command.Service.CheckTaskDelivery(ctx, scope, app.TaskID(flags.Arg(0)), head, seq)
	} else {
		view, err = command.Service.CheckProjectedTaskDelivery(ctx, scope, app.TaskID(flags.Arg(0)), head, projectedBase, seq)
	}
	if err != nil {
		fmt.Fprintln(command.Stderr, "task delivery-check failed:", err)
		return exitFor(err)
	}
	if flags.jsonOutput {
		return command.writeJSONOutput("task delivery-check", view)
	}
	if view.Projection != "" {
		fmt.Fprintf(command.Stdout, "Projection: %d unchanged tracked files are absent from the checkout; their bodies were not read.\n", view.Omitted)
	}
	fmt.Fprintf(command.Stdout, "task=%s workflow=%s seq=%d phase=%s\nhead=%s tree=%s parent=%s\nobservation=%s verification=%s\nLocal candidate matches; human acceptance still required.\n", view.TaskID, view.WorkflowID, view.Sequence, view.Phase, view.Head, view.Tree, view.Parent, view.Observation, view.VerificationDigest)
	return ExitOK
}

func validDeliveryOID(value string) bool {
	if len(value) != 40 {
		return false
	}
	for _, c := range value {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}
