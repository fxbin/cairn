// [INPUT]: 显式任务、修订、标准与可选的精确捕获确认。
// [OUTPUT]: 只读审阅，或既有本地候选的身份和状态。
// [POS]: 不保存标准正文；捕获不等于晋升或注入。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package cli

import (
	"context"
	"fmt"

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
