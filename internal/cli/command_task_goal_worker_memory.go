// [INPUT]: 明确准备后的当前目标交接、原上一批或重排前交接和一个历史标准；首启另要求原任务、实例、修订和精确参考摘要。
// [OUTPUT]: 非授权参考审阅元数据，或原目标首启的执行视图和退出码。
// [POS]: 与普通目标首启、准备及人工审批分开；不读取历史正文、不自动选择或启动。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package cli

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/contract"
)

// goalWorkerMemoryFlags 只收集本次明确选择的单一历史来源和标准，首启还要求正好一个精确参考摘要。
type goalWorkerMemoryFlags struct {
	predecessor, criterion, expected string
	replanned                        bool
}

// register 关闭空值、重复选择及混用只读/启动模式的入口。
func (memory *goalWorkerMemoryFlags) register(flags *appCommandFlags, start bool) {
	flags.Func("predecessor-handoff", "exact fully accepted previous batch handoff", func(value string) error {
		if strings.TrimSpace(value) == "" || memory.predecessor != "" {
			return fmt.Errorf("one nonempty predecessor handoff is required")
		}
		memory.predecessor = value
		return nil
	})
	flags.Func("replanned-from", "original handoff with one unstarted last item replaced", func(value string) error {
		if strings.TrimSpace(value) == "" || memory.predecessor != "" {
			return fmt.Errorf("select exactly one historical handoff")
		}
		memory.predecessor = value
		memory.replanned = true
		return nil
	})
	flags.Func("memory-criterion", "exact one historical criterion to reverify", func(value string) error {
		if !contract.ValidAcceptanceIdentifier(value) || memory.criterion != "" {
			return fmt.Errorf("one valid historical criterion is required")
		}
		memory.criterion = value
		return nil
	})
	if start {
		flags.Func("expect-memory-reference", "exact prepared Worker memory reference review digest; not authorization", func(value string) error {
			if !validCheckoutWorkflowDigest(value) || memory.expected != "" {
				return fmt.Errorf("one canonical nonzero reference digest is required")
			}
			memory.expected = value
			return nil
		})
	}
}

// valid 要求显式来源、标准、原工作区与状态根；启动还必须提供单独的参考审阅摘要。
func (memory goalWorkerMemoryFlags) valid(flags *appCommandFlags, start bool) bool {
	return memory.predecessor != "" && memory.criterion != "" && strings.TrimSpace(flags.workspace) != "" && strings.TrimSpace(flags.stateDir) != "" && (!start || memory.expected != "")
}

// readGoalWorkerMemoryHandoffs 用既有有界文件读取分别核对两个显式输入，不能从清单推导其他来源。
func readGoalWorkerMemoryHandoffs(current, predecessor string) ([]byte, []byte, error) {
	raw, err := readBoundedCandidate(current, app.GoalHandoffMaxBytes)
	if err != nil {
		return nil, nil, err
	}
	prior, err := readBoundedCandidate(predecessor, app.GoalHandoffMaxBytes)
	if err != nil {
		return nil, nil, err
	}
	return raw, prior, nil
}

// taskReviewPreparedGoalWorkerMemory 只读取已核准备实例的参考元数据，参考和材料摘要不授予首启权。
func (command Command) taskReviewPreparedGoalWorkerMemory(ctx context.Context, args []string) int {
	const label = "task review-prepared-goal-worker-memory"
	flags := command.appFlags(label, "<handoff.json> (--predecessor-handoff <file> | --replanned-from <file>) --memory-criterion <id> --workspace <path> --state-dir <path>")
	var memory goalWorkerMemoryFlags
	memory.register(flags, false)
	if !flags.parse(args, 1) {
		return ExitUsage
	}
	if !memory.valid(flags, false) {
		flags.Usage()
		return ExitUsage
	}
	raw, prior, err := readGoalWorkerMemoryHandoffs(flags.Arg(0), memory.predecessor)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return ExitUsage
	}
	scope, err := command.taskScope(flags)
	if err != nil {
		fmt.Fprintln(command.Stderr, "configuration error:", err)
		return ExitUsage
	}
	reviewSource := command.Service.ReviewPreparedGoalWorkerMemory
	if memory.replanned {
		reviewSource = command.Service.ReviewReplannedGoalWorkerMemory
	}
	review, err := reviewSource(ctx, scope, raw, prior, memory.criterion)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	if flags.jsonOutput {
		return command.writeJSONOutput(label, review)
	}
	r := review.Reference
	fmt.Fprintf(command.Stdout, "已准备任务 %s 修订 %d，工作流 %s，定义修订 %d。\n", r.TargetTaskID, r.TargetPreparedRevision, r.TargetWorkflowID, r.TargetPlan.DefinitionRevision)
	fmt.Fprintf(command.Stdout, "当前清单摘要：%s；上一批：%s\n计划摘要：%s；配置指纹：%s\n", r.Lineage.CurrentSequenceDigest, r.Lineage.PreviousSequenceDigest, r.TargetPlan.Digest, r.TargetConfigFingerprint)
	fmt.Fprintf(command.Stdout, "历史标准 %q：已验收任务 %s 修订 %d，审查 Run %s 事件 %d/%s\n", r.CriterionID, r.Source.TaskID, r.Source.TaskRevision, r.Source.ReviewRunID, r.Source.ReviewSequence, r.Source.ReviewEventHash)
	fmt.Fprintf(command.Stdout, "候选 %s；到期 %s\n标准摘要：%s\n参考审阅摘要（--expect-memory-reference）：%s\n材料摘要：%s\n", r.CandidateID, r.ExpiresAt.Format(time.RFC3339Nano), r.StatementSHA256, r.Digest, review.MaterialSHA256)
	fmt.Fprintln(command.Stdout, "仅只读审阅。没有准备、启动、发送正文或批准任务；历史参考不代表当前验收。")
	return ExitOK
}

// taskStartGoalNextWithMemory 只在原明确目标准备和首启参数及新的精确参考摘要都存在时进入应用层原门。
func (command Command) taskStartGoalNextWithMemory(ctx context.Context, args []string) int {
	const label = "task start-goal-next-with-memory"
	flags := command.appFlags(label, "<task-id> --goal-handoff <file> --sequence-digest <sha256:...> --revision <n> --workflow-id <id> --definition-revision <n> (--predecessor-handoff <file> | --replanned-from <file>) --memory-criterion <id> --expect-memory-reference <sha256:...> --workspace <path> --state-dir <path>")
	var goal taskGoalScopeFlags
	goal.register(flags)
	var memory goalWorkerMemoryFlags
	memory.register(flags, true)
	revision := flags.Uint64("revision", 0, "current prepared task revision")
	workflowID := flags.String("workflow-id", "", "exact prepared workflow ID")
	definitionRevision := flags.Uint64("definition-revision", 0, "exact prepared definition revision")
	if !flags.parse(args, 1) {
		return ExitUsage
	}
	selected, valid := goal.selected(flags)
	if !selected || !valid || !validCheckoutWorkflowDigest(goal.digest) || !memory.valid(flags, true) || *revision == 0 || strings.TrimSpace(*workflowID) == "" || *definitionRevision == 0 {
		flags.Usage()
		return ExitUsage
	}
	raw, prior, err := readGoalWorkerMemoryHandoffs(goal.path, memory.predecessor)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return ExitUsage
	}
	scope, err := command.taskScope(flags)
	if err != nil {
		fmt.Fprintln(command.Stderr, "configuration error:", err)
		return ExitUsage
	}
	start := command.Service.StartGoalNextTaskWorkflowWithMemoryReference
	if memory.replanned {
		start = command.Service.StartReplannedGoalWorkerWithMemory
	}
	view, err := start(ctx, scope, app.TaskID(flags.Arg(0)), app.PreparedTaskFirstStartOptions{
		Revision: *revision, WorkflowID: app.WorkflowID(*workflowID), DefinitionRevision: *definitionRevision,
	}, raw, prior, goal.digest, memory.criterion, memory.expected)
	return command.reportTaskExecution(label, flags.jsonOutput, view, err)
}
