// [INPUT]: 目标交接、已审阅的清单摘要和下一任务、计划、配置、可选的前驱记忆摘要及显式本地作用域。
// [OUTPUT]: 单项已准备的绑定；不展示任务正文或工作区内容。
// [POS]: 显式准备与执行分离；不接受自动选择或批量启动。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package cli

import (
	"context"
	"fmt"

	"github.com/fxbin/cairn/internal/app"
)

// taskPrepareGoalNext 只持久化操作者逐项确认的一次绑定，实际执行须从既有入口另行发起。
func (command Command) taskPrepareGoalNext(ctx context.Context, args []string) int {
	const label = "task prepare-goal-next"
	flags := command.appFlags(label, "<handoff.json> --task-id <id> --sequence-digest <digest> --plan-digest <digest> --config-fingerprint <fingerprint> --workspace <path> --state-dir <path> [--expect-memory-review <sha256:...>]")
	id := flags.String("task-id", "", "exact task from the revalidated next preview")
	sequence := flags.String("sequence-digest", "", "exact reviewed goal sequence")
	plan := flags.String("plan-digest", "", "exact reviewed task plan")
	config := flags.String("config-fingerprint", "", "exact configuration from plan-admission")
	memoryReview := flags.String("expect-memory-review", "", "require exact revalidation of the reviewed predecessor memory before preparing")
	if !flags.parse(args, 1) {
		return ExitUsage
	}
	if flags.workspace == "" || flags.stateDir == "" || *id == "" || *sequence == "" || *plan == "" || *config == "" {
		flags.Usage()
		return ExitUsage
	}
	raw, err := readBoundedCandidate(flags.Arg(0), app.GoalHandoffMaxBytes)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return ExitUsage
	}
	scope, err := command.taskScope(flags)
	if err != nil {
		fmt.Fprintln(command.Stderr, "configuration error:", err)
		return ExitUsage
	}
	view, err := command.Service.PrepareGoalNextTask(ctx, scope, raw, app.GoalNextPreparation{
		TaskID: app.TaskID(*id), SequenceDigest: *sequence, PlanDigest: *plan, ConfigFingerprint: *config, MemoryReviewDigest: *memoryReview,
	})
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	if flags.jsonOutput {
		return command.writeJSONOutput(label, view.WorkflowBinding)
	}
	fmt.Fprintf(command.Stdout, "已准备任务 %s 的工作流 %s；尚未执行。\n", view.ID, view.WorkflowBinding.WorkflowID)
	return ExitOK
}
