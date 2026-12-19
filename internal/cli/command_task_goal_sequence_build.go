// [INPUT]: 显式目标/子任务修订、顺序及本地作用域。
// [OUTPUT]: stdout 单个可传给 next-preview 的 JSON 清单；失败无部分输出。
// [POS]: 只读 CLI 适配，不写文件、不绑定或运行计划。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package cli

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/fxbin/cairn/internal/app"
)

// taskBuildGoalSequence 向 stdout 输出既有已保存计划的有序版本锚点。
func (command Command) taskBuildGoalSequence(ctx context.Context, arguments []string) int {
	const label = "task build-goal-sequence"
	flags := command.appFlags(label, "<goal-task-id> --task-revision <n> --item <criterion-id>:<task-id>:<task-revision>:<definition-revision> [--item ...] --workspace <path> --state-dir <path>")
	revision := flags.Uint64("task-revision", 0, "exact current goal task revision")
	var items []app.GoalSequenceItem
	flags.Func("item", "ordered child plan criterion-id:task-id:task-revision:definition-revision (repeatable)", func(value string) error {
		item, err := parseGoalSequenceItem(value)
		if err != nil {
			return err
		}
		items = append(items, item)
		return nil
	})
	if !flags.parse(arguments, 1) {
		return ExitUsage
	}
	if *revision == 0 || len(items) == 0 || flags.workspace == "" || flags.stateDir == "" {
		flags.Usage()
		return ExitUsage
	}
	scope, err := command.taskScope(flags)
	if err != nil {
		fmt.Fprintln(command.Stderr, "configuration error:", err)
		return ExitUsage
	}
	manifest, err := command.Service.BuildGoalSequence(ctx, scope, app.TaskID(flags.Arg(0)), *revision, items)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	return command.writeJSONOutput(label, manifest)
}

// parseGoalSequenceItem 解析用户显式给定的两级正整数修订，不接受缺失或模糊版本。
func parseGoalSequenceItem(raw string) (app.GoalSequenceItem, error) {
	fields := strings.Split(raw, ":")
	invalid := fmt.Errorf("expected criterion-id:task-id:task-revision:definition-revision")
	if len(fields) != 4 || fields[0] == "" || fields[1] == "" {
		return app.GoalSequenceItem{}, invalid
	}
	plan, err := parseGoalPlanRef(fields[1:])
	if err != nil {
		return app.GoalSequenceItem{}, invalid
	}
	plan.CriterionID = fields[0]
	return plan, nil
}

// parseGoalPlanRef 只读显式任务标识和两级正整数修订，交由业务层核对已保存版本。
func parseGoalPlanRef(fields []string) (app.GoalSequenceItem, error) {
	invalid := fmt.Errorf("expected task-id:task-revision:definition-revision")
	if len(fields) != 3 || fields[0] == "" {
		return app.GoalSequenceItem{}, invalid
	}
	taskRevision, taskErr := strconv.ParseUint(fields[1], 10, 64)
	definitionRevision, defErr := strconv.ParseUint(fields[2], 10, 64)
	if taskErr != nil || defErr != nil || taskRevision == 0 || definitionRevision == 0 {
		return app.GoalSequenceItem{}, invalid
	}
	return app.GoalSequenceItem{TaskID: app.TaskID(fields[0]), TaskRevision: taskRevision, DefinitionRevision: definitionRevision}, nil
}
