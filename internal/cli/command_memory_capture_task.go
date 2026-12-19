// [INPUT]: 显式任务、修订、标准与可选的精确捕获确认。
// [OUTPUT]: 只读审阅、按任务查询候选与复核一条历史标准，或显式捕获来源回执。
// [POS]: 不保存标准正文；捕获不等于晋升或注入。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package cli

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/fxbin/cairn/internal/app"
)

// memoryCaptureTask 在无确认时仅预览；精确确认后复用已验收任务关联的审查 Run。
func (command Command) memoryCaptureTask(ctx context.Context, args []string) int {
	const label = "memory capture-task"
	flags := command.appFlags(label, "<task-id> --task-revision <n> --criterion-id <id> --workspace <path> --state-dir <path> [--ttl <duration>] [--confirm-digest <sha256:...>] [--json]")
	rev := flags.Uint64("task-revision", 0, "exact completed task revision")
	criterion := flags.String("criterion-id", "", "exact passed criterion")
	ttl := flags.Duration("ttl", 0, "retention from review Run completion (default 30 days)")
	digest := flags.String("confirm-digest", "", "confirm the exact reviewed selection and destination")
	if !flags.parse(args, 1) || *rev == 0 || *criterion == "" || flags.workspace == "" || flags.stateDir == "" {
		flags.Usage()
		return ExitUsage
	}
	scope, err := command.taskScope(flags)
	if err != nil {
		fmt.Fprintln(command.Stderr, "configuration error:", err)
		return ExitUsage
	}
	selection := app.TaskMemorySelection{TaskID: app.TaskID(flags.Arg(0)), Revision: *rev, CriterionID: *criterion, TTL: *ttl}
	if *digest != "" {
		result, err := command.Service.CaptureTaskMemory(ctx, scope, selection, *digest)
		if err != nil {
			fmt.Fprintln(command.Stderr, label+" failed:", err)
			return exitFor(err)
		}
		if flags.jsonOutput {
			return command.writeJSONOutput(label, result)
		}
		fmt.Fprintf(command.Stdout, "Review Run memory candidate: %s (%s); inspect: cairn memory inspect <id> with the same workspace and state directory. No automatic injection or promotion.\n", result.ID, result.Status)
		return ExitOK
	}
	view, err := command.Service.PreviewTaskMemory(ctx, scope, selection)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	if flags.jsonOutput {
		return command.writeJSONOutput(label, view)
	}
	fmt.Fprintf(command.Stdout, "Read-only: task %q revision %d criterion %q → review Run %q event %d/%s\nAcceptance evidence: %s\nCandidate: %s (Run metadata only); expires %s\nConfirmation digest: %s\n", view.Source.TaskID, view.Source.TaskRevision, view.Source.CriterionID, view.Source.ReviewRunID, view.Source.ReviewSequence, view.Source.ReviewEventHash, view.Source.EvidenceSHA256, view.CandidateID, view.ExpiresAt, view.Digest)
	return ExitOK
}

// taskMemoryStatus 只在 task get 显式要求时投影已存记忆，避免默认查询接触记忆库。
func (command Command) taskMemoryStatus(ctx context.Context, scope app.TaskScope, id app.TaskID, jsonOutput bool) int {
	const label = "task get --memory-status"
	view, err := command.Service.ReadTaskMemoryStatus(ctx, scope, id)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	if jsonOutput {
		return command.writeJSONOutput(label, view)
	}
	fmt.Fprintf(command.Stdout, "任务 %s r%d：记忆状态 %s\n", view.TaskID, view.TaskRevision, view.Status)
	if view.ReviewRunID != "" {
		fmt.Fprintf(command.Stdout, "独立审查 Run：%s\n已通过标准：%s\n", view.ReviewRunID, strings.Join(view.PassedCriterionIDs, ", "))
	}
	if view.ExpiresAt != nil {
		fmt.Fprintf(command.Stdout, "候选 %s；到期 %s\n", view.CandidateID, view.ExpiresAt.Format(time.RFC3339Nano))
	}
	if view.Status == app.TaskMemoryUncaptured {
		fmt.Fprintf(command.Stdout, "可先预览：cairn memory capture-task %q --task-revision %d --criterion-id %q --workspace <目录> --state-dir <目录>。仅确认审阅摘要才写入。\n", view.TaskID, view.TaskRevision, view.PassedCriterionIDs[0])
	}
	if view.Status == "active" && len(view.PassedCriterionIDs) > 0 {
		fmt.Fprintf(command.Stdout, "仅作历史参考：cairn memory review-task %q --task-revision %d --criterion-id %q --workspace <目录> --state-dir <目录>。\n", view.TaskID, view.TaskRevision, view.PassedCriterionIDs[0])
	}
	return ExitOK
}

// memoryReviewTask 显式选一项已验收的标准；两次冷读之间用摘要固定来源，不写入或发送内容。
func (command Command) memoryReviewTask(ctx context.Context, args []string) int {
	const label = "memory review-task"
	flags := command.appFlags(label, "<task-id> --task-revision <n> --criterion-id <id> --workspace <path> --state-dir <path> [--check-digest <sha256:...> | --show-digest <sha256:...>] [--json]")
	rev := flags.Uint64("task-revision", 0, "exact accepted task revision")
	criterion := flags.String("criterion-id", "", "exact passed criterion")
	var expected string
	var show bool
	selectDigest := func(value string, disclose bool) error {
		if value == "" || expected != "" {
			return fmt.Errorf("select a single, nonempty review digest")
		}
		expected, show = value, disclose
		return nil
	}
	flags.Func("check-digest", "verify the saved digest without displaying criterion text", func(v string) error { return selectDigest(v, false) })
	flags.Func("show-digest", "verify the saved digest and show this historical criterion", func(v string) error { return selectDigest(v, true) })
	if !flags.parse(args, 1) || *rev == 0 || *criterion == "" || flags.workspace == "" || flags.stateDir == "" {
		flags.Usage()
		return ExitUsage
	}
	scope, err := command.taskScope(flags)
	if err != nil {
		fmt.Fprintln(command.Stderr, "configuration error:", err)
		return ExitUsage
	}
	view, err := command.Service.ReviewTaskMemoryReference(ctx, scope, app.TaskID(flags.Arg(0)), *rev, *criterion, expected, show)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	if flags.jsonOutput {
		return command.writeJSONOutput(label, view)
	}
	fmt.Fprintf(command.Stdout, "历史参考（不用于当前验收，不发送给模型）：任务 %s r%d，标准 %q；来源 Run %s，候选 %s，到期 %s。\n", view.Source.TaskID, view.Source.TaskRevision, view.Source.CriterionID, view.Source.ReviewRunID, view.CandidateID, view.ExpiresAt.Format(time.RFC3339Nano))
	if expected != "" && !show {
		fmt.Fprintln(command.Stdout, "摘要核对一致；未展示历史标准正文。")
	} else if view.Guidance == nil {
		fmt.Fprintf(command.Stdout, "只核对来源加 --check-digest；查看单条历史标准：在相同命令后加 --show-digest %s。\n", view.Digest)
	} else {
		fmt.Fprintf(command.Stdout, "原标准：%q；原检查：%q；原任务中必需：%t。\n", view.Guidance.Statement, view.Guidance.CheckIDs, view.Guidance.Required)
	}
	return ExitOK
}
