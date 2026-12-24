// [INPUT]: 显式本地作用域、目标清单或上次导出的交接文件。
// [OUTPUT]: 可重定向到新文件的初始或刷新交接 JSON，或当前已重核的只读续查结果、逐项进度、单项只读准入及按需前驱记忆对照、单项差异、经摘要重核的复验清单及显式完整旧前缀来源核验、可显式设门的标准覆盖、绑定位置、显式首启参数清单或后续计划锚点观察。
// [POS]: 不写文件、不创建绑定或运行，拒绝缺少显式作用域或空记忆选择、空重核锚点的调用。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package cli

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strconv"

	"github.com/fxbin/cairn/internal/app"
)

// taskGoalHandoff 适配交接导出和重核入口；留存文件由操作者自行选择。
func (command Command) taskGoalHandoff(ctx context.Context, subcommand string, arguments []string) int {
	label := "task " + subcommand
	const scopeFlags = " --workspace <path> --state-dir <path>"
	export := subcommand == "export-goal-handoff"
	review := subcommand == "review-goal-next"
	signature := "<handoff.json> [--locate-prepared | --start-arguments | --progress | --criteria [--require-covered] | --check-remaining | --refresh-checkpoint]" + scopeFlags
	positions := 1
	if export {
		signature = "<goal-task-id> <ordered.json> --task-revision <n>" + scopeFlags
		positions = 2
	} else if review {
		signature = "<handoff.json> [--evaluate-predecessor-memory [--expect-memory-review <sha256:...>] | --show-memory-guidance --expect-memory-review <sha256:...>] [--memory-criterion <id>] [--predecessor-handoff <previous.json>]" + scopeFlags
	}
	flags := command.appFlags(label, signature)
	var revision uint64
	var locatePrepared, startArguments, progress, criteria, requireCovered, checkRemaining, refreshCheckpoint, evaluateMemory, showGuidance bool
	var memoryReview, memoryCriterion string
	var predecessorPath string
	if export {
		flags.Uint64Var(&revision, "task-revision", 0, "exact current goal task revision")
	} else if review {
		flags.BoolVar(&evaluateMemory, "evaluate-predecessor-memory", false, "compare current local evidence from the last accepted item against this plan, read-only")
		flags.StringVar(&memoryReview, "expect-memory-review", "", "recheck the exact previous memory review digest")
		flags.BoolVar(&showGuidance, "show-memory-guidance", false, "show exact matched historical criterion and check IDs after revalidating --expect-memory-review")
		flags.StringVar(&memoryCriterion, "memory-criterion", "", "inspect why a specific next-plan criterion matches or differs, and limit any shown guidance to that criterion")
		flags.Func("predecessor-handoff", "revalidate an exact fully accepted previous batch for read-only memory guidance", func(value string) error {
			if value == "" || predecessorPath != "" {
				return fmt.Errorf("one nonempty predecessor handoff path is required")
			}
			predecessorPath = value
			return nil
		})
	} else {
		flags.BoolVar(&locatePrepared, "locate-prepared", false, "locate the current reviewed first-start binding, including an attached instance before dispatch; never start it")
		flags.BoolVar(&startArguments, "start-arguments", false, "print a read-only JSON argument vector for the separately invoked first start; never execute it")
		flags.BoolVar(&requireCovered, "require-covered", false, goalRequireCoveredHelp)
		flags.BoolVar(&criteria, "criteria", false, "show coverage for every goal criterion, including criteria missing from this handoff")
		flags.BoolVar(&checkRemaining, "check-remaining", false, "show current progress and check only the later frozen plan anchors; never authorize or start them")
		flags.BoolVar(&refreshCheckpoint, "refresh-checkpoint", false, "write a refreshed handoff JSON to stdout using the revalidated progress; redirect to a NEW file, not the input")
		flags.BoolVar(&progress, "progress", false, "show the verified per-task progress and the first blocker from this handoff")
	}
	if !flags.parse(arguments, positions) {
		return ExitUsage
	}
	var emptyMemoryGuard bool
	if review {
		flags.Visit(func(option *flag.Flag) {
			if (option.Name == "expect-memory-review" || option.Name == "memory-criterion") && option.Value.String() == "" {
				emptyMemoryGuard = true
			}
		})
	}
	outputModes := 0
	for _, enabled := range []bool{locatePrepared, startArguments, progress, criteria, checkRemaining, refreshCheckpoint} {
		if enabled {
			outputModes++
		}
	}
	if emptyMemoryGuard || flags.workspace == "" || flags.stateDir == "" || (export && revision == 0) || outputModes > 1 || (requireCovered && !criteria) || (memoryReview != "" && !evaluateMemory && !showGuidance) || (showGuidance && memoryReview == "") || (memoryCriterion != "" && !evaluateMemory && !showGuidance) || (predecessorPath != "" && !evaluateMemory && !showGuidance) {
		flags.Usage()
		return ExitUsage
	}
	limit := int64(app.GoalHandoffMaxBytes)
	if export {
		limit = app.TaskPlannerCandidateMaxBytes
	}
	raw, err := readBoundedCandidate(flags.Arg(positions-1), limit)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return ExitUsage
	}
	scope, err := command.taskScope(flags)
	if err != nil {
		fmt.Fprintln(command.Stderr, "configuration error:", err)
		return ExitUsage
	}
	if export {
		handoff, err := command.Service.ExportGoalHandoff(ctx, scope, app.TaskID(flags.Arg(0)), revision, raw)
		if err != nil {
			fmt.Fprintln(command.Stderr, label+" failed:", err)
			return exitFor(err)
		}
		return command.writeJSONOutput(label, handoff)
	}
	if refreshCheckpoint {
		handoff, err := command.Service.RefreshGoalHandoff(ctx, scope, raw)
		if err != nil {
			fmt.Fprintln(command.Stderr, label+" failed:", err)
			return exitFor(err)
		}
		return command.writeJSONOutput(label, handoff)
	}
	if criteria {
		result, err := command.Service.ReadGoalHandoffCriteria(ctx, scope, raw)
		if err != nil {
			fmt.Fprintln(command.Stderr, label+" failed:", err)
			return exitFor(err)
		}
		return command.renderGoalCriteria(label, result, flags.jsonOutput, requireCovered)
	}
	if review {
		var result app.GoalNextAdmission
		if predecessorPath != "" {
			previous, readErr := readBoundedCandidate(predecessorPath, app.GoalHandoffMaxBytes)
			if readErr != nil {
				fmt.Fprintln(command.Stderr, label+" failed:", readErr)
				return ExitUsage
			}
			result, err = command.Service.ReviewGoalNextMemoryFromHandoff(ctx, scope, raw, previous, memoryReview, memoryCriterion, showGuidance)
		} else if memoryCriterion != "" {
			result, err = command.Service.ReviewGoalNextMemoryCriterion(ctx, scope, raw, memoryReview, memoryCriterion, showGuidance)
		} else if showGuidance {
			result, err = command.Service.ReadGoalNextMemoryGuidance(ctx, scope, raw, memoryReview)
		} else if evaluateMemory {
			result, err = command.Service.ReviewGoalNextAdmissionWithMemory(ctx, scope, raw, memoryReview)
		} else {
			result, err = command.Service.ReviewGoalNextAdmission(ctx, scope, raw)
		}
		if err != nil {
			fmt.Fprintln(command.Stderr, label+" failed:", err)
			return exitFor(err)
		}
		if flags.jsonOutput {
			return command.writeJSONOutput(label, result)
		}
		p, a := result.Preview, result.Admission
		fmt.Fprintf(command.Stdout, "目标 %s：第 %d/%d 项，任务 %s，标准 %s。\n", p.GoalTaskID, p.AcceptedPrefix+1, p.Total, a.TaskID, p.CriterionID)
		fmt.Fprintf(command.Stdout, "清单摘要：%s\n任务修订：%d；定义修订：%d\n计划摘要：%s\n配置指纹：%s\n", p.SequenceDigest, a.Anchor.TaskRevision, a.Anchor.DefinitionRevision, a.Anchor.Digest, a.ConfigFingerprint)
		command.printReviewedTaskLimit(a.MaxModelRequests)
		if evaluation := result.MemoryEvaluation; evaluation != nil {
			fmt.Fprintf(command.Stdout, "前驱记忆评估：%s\n", evaluation.Status)
			if lineage := evaluation.Lineage; lineage != nil {
				fmt.Fprintf(command.Stdout, "已重验上一批完整前缀：%d 项；旧清单 %s；当前清单 %s。仅供只读复验，不是准备授权。\n", lineage.AcceptedPrefix, lineage.PreviousSequenceDigest, lineage.CurrentSequenceDigest)
			}
			for _, source := range evaluation.MatchedSources {
				fmt.Fprintf(command.Stdout, "参考标准 %q：来自任务 %q 审查 Run %q，验收证据 %s\n", source.CriterionID, source.TaskID, source.ReviewRunID, source.EvidenceSHA256)
			}
			if evaluation.Digest != "" {
				fmt.Fprintf(command.Stdout, "记忆审阅摘要：%s；到期：%s。仅供参考，未发送给模型。\n", evaluation.Digest, evaluation.ExpiresAt)
			}
		}
		if selected := result.MemoryCriterion; selected != nil {
			fmt.Fprintf(command.Stdout, "所选标准 %q：%s\n", selected.CriterionID, selected.Status)
			if len(selected.Differences) != 0 {
				fmt.Fprintf(command.Stdout, "差异：%q\n", selected.Differences)
			}
		}
		if len(result.MemoryGuidance) != 0 {
			fmt.Fprintln(command.Stdout, "下一项复验清单（须在新任务重新执行，不沿用历史通过结果）：")
			for _, item := range result.MemoryGuidance {
				fmt.Fprintf(command.Stdout, "- 标准 %q：%q；检查标识：%q；必需：%t\n", item.CriterionID, item.Statement, item.CheckIDs, item.Required)
			}
		}
		fmt.Fprintln(command.Stdout, "这只是当前运行条件的核对；没有准备、启动或批准任务。")
		return ExitOK
	}
	if checkRemaining {
		result, err := command.Service.CheckGoalHandoffRemaining(ctx, scope, raw)
		if err != nil {
			fmt.Fprintln(command.Stderr, label+" failed:", err)
			return exitFor(err)
		}
		if flags.jsonOutput {
			return command.writeJSONOutput(label, result)
		}
		command.renderGoalProgress(label, result.Progress, false)
		fmt.Fprintln(command.Stdout, "Later plan checks (read-only; a match is not admission):")
		if len(result.Remaining) == 0 {
			fmt.Fprintln(command.Stdout, "  No later plans.")
		}
		for _, item := range result.Remaining {
			fmt.Fprintf(command.Stdout, "  %d. %s (goal criterion: %s): %s\n", item.Position, item.TaskID, item.CriterionID, item.Observation)
		}
		return ExitOK
	}
	if progress {
		result, err := command.Service.ReadGoalHandoffProgress(ctx, scope, raw)
		if err != nil {
			fmt.Fprintln(command.Stderr, label+" failed:", err)
			return exitFor(err)
		}
		return command.renderGoalProgress(label, result, flags.jsonOutput)
	}
	if locatePrepared || startArguments {
		loc, err := command.Service.LocatePreparedGoalNext(ctx, scope, raw)
		if err != nil {
			fmt.Fprintln(command.Stderr, label+" failed:", err)
			return exitFor(err)
		}
		if startArguments {
			return command.printGoalStartArguments(label, flags, loc)
		}
		if flags.jsonOutput {
			return command.writeJSONOutput(label, loc)
		}
		if loc.AttachedBeforeDispatch {
			fmt.Fprintf(command.Stdout, "已定位任务 %s 的工作流 %s：已挂接，尚未派发。可用原交接文件重发首启；本次没有启动或批准任务。\n", loc.TaskID, loc.WorkflowID)
		} else {
			fmt.Fprintf(command.Stdout, "已定位任务 %s 的待挂接工作流 %s。本次只读，没有启动或批准任务。\n", loc.TaskID, loc.WorkflowID)
		}
		fmt.Fprintf(command.Stdout, "清单摘要：%s；首启所用任务修订：%d；定义修订：%d\n", loc.SequenceDigest, loc.TaskRevision, loc.Plan.DefinitionRevision)
		return ExitOK
	}
	preview, err := command.Service.ResumeGoalHandoff(ctx, scope, raw)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	if flags.jsonOutput {
		return command.writeJSONOutput(label, preview)
	}
	fmt.Fprintf(command.Stdout, "Review only; goal %s rev %d: %s\n", preview.GoalTaskID, preview.GoalRevision, preview.Status)
	fmt.Fprintf(command.Stdout, "Sequence: %s; accepted prefix: %d/%d\n", preview.SequenceDigest, preview.AcceptedPrefix, preview.Total)
	if preview.TaskID != "" {
		fmt.Fprintf(command.Stdout, "Task: %s; goal criterion: %s\n", preview.TaskID, preview.CriterionID)
	}
	return ExitOK
}

// printGoalStartArguments 从已核验绑定生成逐参数清单，不生成 shell 程序，不替操作者发起首次派发。
func (command Command) printGoalStartArguments(label string, flags *appCommandFlags, loc app.PreparedGoalTaskLocation) int {
	cwd, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed: working directory unavailable")
		return ExitFailed
	}
	argv := []string{"cairn", "task", "start-goal-next", "--goal-handoff", flags.Arg(0),
		"--sequence-digest", loc.SequenceDigest, "--revision", strconv.FormatUint(loc.TaskRevision, 10),
		"--workflow-id", loc.WorkflowID, "--definition-revision", strconv.FormatUint(loc.Plan.DefinitionRevision, 10),
		"--workspace", flags.workspace, "--state-dir", flags.stateDir}
	if flags.configPath != "" {
		argv = append(argv, "--config", flags.configPath)
	}
	argv = append(argv, "--", string(loc.TaskID))
	return command.writeJSONOutput(label, struct {
		ReviewOnly       bool     `json:"review_only"`
		WorkingDirectory string   `json:"working_directory"`
		Argv             []string `json:"argv"`
	}{true, cwd, argv})
}
