// [INPUT]: 指定冻结草案、显式绑定文本文件和运行所需的同一审阅摘要。
// [OUTPUT]: 仅构造的绑定，或有限计划、节点结果、回执及人审阻塞归因；人审就绪不表示通过。
// [POS]: 串行及有界并行均仅在明确要求时保存工作区内的最小回执，不接工具、模型或周期。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package cli

import (
	"context"
	"flag"
	"fmt"
	"strings"

	"github.com/fxbin/cairn/internal/app"
)

const builderDataReviewReadyHelp = "exit nonzero unless the terminal gate is waiting for human review; does not accept or dispatch"

// workflowConstructBuilderDataBindings 只向 stdout 输出可另行预览的绑定 JSON。
func (command Command) workflowConstructBuilderDataBindings(ctx context.Context, args []string) int {
	const label = "workflow builder-data-bindings"
	flags := command.appFlags(label, "<draft-id> <root-inputs.json> --revision <n> --draft-digest <sha256:...> --workspace <path> --state-dir <path> [--config <path>] --json")
	var revision uint64
	var digest string
	flags.Uint64Var(&revision, "revision", 0, "exact frozen revision")
	flags.StringVar(&digest, "draft-digest", "", "exact frozen draft digest")
	if !flags.parse(args, 2) {
		return ExitUsage
	}
	if flags.workspace == "" || flags.stateDir == "" || !flags.jsonOutput || revision == 0 || digest == "" {
		flags.Usage()
		return ExitUsage
	}
	scope, err := command.workflowScope(flags)
	if err != nil {
		return ExitUsage
	}
	roots, err := readTaskPlannerCandidate(flags.Arg(1))
	if err != nil {
		fmt.Fprintln(command.Stderr, label+":", err)
		return ExitUsage
	}
	body, err := command.Service.ConstructBuilderDataBindings(ctx, scope, flags.Arg(0), revision, digest, roots)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+":", err)
		return exitFor(err)
	}
	// 生成的一整行必须重新通过原有预览/运行文件上限，含 stdout 的换行。
	if len(body) >= app.TaskPlannerCandidateMaxBytes {
		fmt.Fprintln(command.Stderr, label+": generated bindings must fit the existing 8 KiB CLI file limit")
		return ExitUsage
	}
	return command.writeJSONOutput(label, body)
}

// workflowBuilderData 预览或执行同步固定文本运算；无需发送素材或启动 Agent。
func (command Command) workflowBuilderData(ctx context.Context, action string, args []string) int {
	label := "workflow " + action
	run := action == "builder-data-run"
	syntax := "<draft-id> <bindings.json> --revision <n> --draft-digest <sha256:...> [--max-parallel <1–6>]"
	if run {
		syntax += " --confirm-digest <sha256:...> [--record-receipt] [--require-review-ready]"
	}
	flags := command.appFlags(label, syntax)
	var options app.BuilderDataOptions
	var expected string
	var record, requireReady bool
	limit := flags.Int("max-parallel", 0, "opt in to an exact bound of 1–6 local text nodes; does not start model Workers")
	flags.Uint64Var(&options.Revision, "revision", 0, "exact frozen workflow revision")
	flags.StringVar(&options.DraftDigest, "draft-digest", "", "exact frozen draft digest")
	if run {
		flags.BoolVar(&requireReady, "require-review-ready", false, builderDataReviewReadyHelp)
		flags.BoolVar(&record, "record-receipt", false, "persist metadata only; no input or output text")
		flags.StringVar(&expected, "confirm-digest", "", "exact reviewed data plan digest; no scheduler or agent authority")
	}
	if !flags.parse(args, 2) {
		return ExitUsage
	}
	var parallel bool
	flags.Visit(func(option *flag.Flag) {
		if option.Name == "max-parallel" {
			parallel = true
		}
	})
	if options.Revision == 0 || options.DraftDigest == "" || (run && expected == "") ||
		(parallel && (*limit < 1 || *limit > app.BuilderDataParallelLimit)) {
		flags.Usage()
		return ExitUsage
	}
	scope, err := command.taskScope(flags)
	if err != nil {
		fmt.Fprintln(command.Stderr, "configuration error:", err)
		return ExitUsage
	}
	options.DraftID = flags.Arg(0)
	options.Bindings, err = readTaskPlannerCandidate(flags.Arg(1))
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return ExitUsage
	}
	if run {
		var view app.BuilderDataExecution
		if parallel && record {
			view, err = command.Service.RecordBuilderDataWaves(ctx, app.WorkflowScope(scope), options, *limit, expected)
		} else if parallel {
			view, err = command.Service.ExecuteBuilderDataWaves(ctx, app.WorkflowScope(scope), options, *limit, expected)
		} else if record {
			view, err = command.Service.RecordBuilderDataExecution(ctx, app.WorkflowScope(scope), options, expected)
		} else {
			view, err = command.Service.ExecuteBuilderData(ctx, app.WorkflowScope(scope), options, expected)
		}
		if err != nil {
			fmt.Fprintln(command.Stderr, label+" failed:", err)
			return exitFor(err)
		}
		if flags.jsonOutput {
			if code := command.writeJSONOutput(label, view); code != ExitOK {
				return code
			}
		} else {
			for _, result := range view.Results {
				fmt.Fprintf(command.Stdout, "%s: %s", result.NodeID, result.State)
				if result.Digest != "" {
					fmt.Fprintf(command.Stdout, " (%s)", result.Digest)
				}
				if result.Reason != "" {
					fmt.Fprintf(command.Stdout, " (%s)", result.Reason)
				}
				fmt.Fprintln(command.Stdout)
			}
			if view.ReceiptDigest != "" {
				fmt.Fprintf(command.Stdout, "Receipt digest: %s\n", view.ReceiptDigest)
			}
		}
		return command.builderDataReviewGate(label, requireReady, len(view.Results) > 0 && view.Results[len(view.Results)-1].State == "waiting_human")
	}
	var review app.BuilderDataReview
	if parallel {
		review, err = command.Service.PreviewBuilderDataWaves(ctx, app.WorkflowScope(scope), options, *limit)
	} else {
		review, err = command.Service.PreviewBuilderData(ctx, app.WorkflowScope(scope), options)
	}
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	if flags.jsonOutput {
		return command.writeJSONOutput(label, review)
	}
	fmt.Fprintf(command.Stdout, "%s revision %d: built-in data operations only (no schedule or Agent run)\n", review.DraftID, review.Revision)
	if review.MaxParallel > 0 {
		fmt.Fprintf(command.Stdout, "Maximum concurrent local nodes: %d\n", review.MaxParallel)
	}
	for _, step := range review.Steps {
		operation := step.Operation
		if operation == "" {
			operation = "human_gate"
		}
		fmt.Fprintf(command.Stdout, "%s: %s; depends on %v", step.NodeID, operation, step.DependsOn)
		if step.InputBytes != nil {
			fmt.Fprintf(command.Stdout, "; %d bytes, %s", *step.InputBytes, step.InputDigest)
		}
		fmt.Fprintln(command.Stdout)
	}
	fmt.Fprintf(command.Stdout, "Review digest: %s\n", review.Digest)
	return ExitOK
}

// builderDataReviewGate 只校验冻结图唯一末端人工门的观测状态；不触发复跑、派发或验收。
func (command Command) builderDataReviewGate(label string, required, ready bool) int {
	if required && !ready {
		fmt.Fprintln(command.Stderr, label+": terminal gate not ready for human review")
		return ExitFailed
	}
	return ExitOK
}

// workflowBuilderDataReceipt 冷读明确指定的工作区回执，不运行节点。
func (command Command) workflowBuilderDataReceipt(ctx context.Context, args []string) int {
	const label = "workflow builder-data-receipt"
	flags := command.appFlags(label, "<sha256:...> [--explain-node <id> | --blocked-by <id> | --review-blockers] [--require-review-ready]")
	requireReady := flags.Bool("require-review-ready", false, builderDataReviewReadyHelp)
	reviewBlockers := flags.Bool("review-blockers", false, "group recorded failures and nodes blocked on the terminal gate path; historical only")
	var selected, query string
	selectNode := func(mode string) func(string) error {
		return func(id string) error {
			if selected != "" || strings.TrimSpace(id) == "" {
				return fmt.Errorf("select exactly one nonempty node ID and one query mode")
			}
			selected, query = id, mode
			return nil
		}
	}
	flags.Func("explain-node", "trace this node and only its recorded blockers", selectNode("trace"))
	flags.Func("blocked-by", "list descendants recorded as directly or indirectly blocked by this node", selectNode("impact"))
	if !flags.parse(args, 1) {
		return ExitUsage
	}
	if (*requireReady || *reviewBlockers) && selected != "" {
		flags.Usage()
		return ExitUsage
	}
	scope, err := command.taskScope(flags)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return ExitUsage
	}
	view, err := command.Service.ReadBuilderDataReceipt(ctx, app.WorkflowScope(scope), flags.Arg(0))
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	if *reviewBlockers {
		return command.reportBuilderDataReviewBlockers(label, flags.Arg(0), view.ReviewBlockers(), flags.jsonOutput, *requireReady)
	}
	nodes := view.Nodes
	if query == "impact" {
		var found bool
		nodes, found = view.BlockedDescendants(selected)
		if !found {
			fmt.Fprintln(command.Stderr, label+": node not found in this receipt")
			return ExitUsage
		}
		if flags.jsonOutput {
			return command.writeJSONOutput(label, struct {
				ReceiptDigest string                       `json:"receipt_digest"`
				SelectedNode  string                       `json:"selected_node"`
				BlockedNodes  []app.BuilderDataReceiptNode `json:"blocked_nodes"`
			}{flags.Arg(0), selected, nodes})
		}
		fmt.Fprintf(command.Stdout, "Recorded blocked descendants of %s: %d (historical only)\n", selected, len(nodes))
	} else if selected != "" {
		nodes = view.BlockingTrace(selected)
		if len(nodes) == 0 {
			fmt.Fprintln(command.Stderr, label+": node not found in this receipt")
			return ExitUsage
		}
		if flags.jsonOutput {
			return command.writeJSONOutput(label, struct {
				ReceiptDigest string                       `json:"receipt_digest"`
				SelectedNode  string                       `json:"selected_node"`
				Trace         []app.BuilderDataReceiptNode `json:"trace"`
			}{flags.Arg(0), selected, nodes})
		}
	} else if flags.jsonOutput {
		if code := command.writeJSONOutput(label, view); code != ExitOK {
			return code
		}
		return command.builderDataReviewGate(label, *requireReady, len(nodes) > 0 && nodes[len(nodes)-1].State == "waiting_human")
	}
	fmt.Fprintf(command.Stdout, "Historical data result: %s revision %d\n", view.DraftID, view.Revision)
	for _, n := range nodes {
		fmt.Fprintf(command.Stdout, "%s: %s", n.NodeID, n.State)
		if n.OutputDigest != "" {
			fmt.Fprintf(command.Stdout, " %s", n.OutputDigest)
		}
		if n.Reason != "" {
			fmt.Fprintf(command.Stdout, "; reason: %s", n.Reason)
		}
		if len(n.BlockedBy) > 0 {
			fmt.Fprintf(command.Stdout, "; blocked by: %s", strings.Join(n.BlockedBy, ", "))
		}
		fmt.Fprintln(command.Stdout)
	}
	return command.builderDataReviewGate(label, *requireReady, len(nodes) > 0 && nodes[len(nodes)-1].State == "waiting_human")
}

// reportBuilderDataReviewBlockers 先输出完整历史归因，再沿用显式要求人审就绪的退出码。
func (command Command) reportBuilderDataReviewBlockers(label, digest string, view app.BuilderDataReviewBlockers, asJSON, requireReady bool) int {
	if asJSON {
		if code := command.writeJSONOutput(label, struct {
			ReceiptDigest string `json:"receipt_digest"`
			app.BuilderDataReviewBlockers
		}{ReceiptDigest: digest, BuilderDataReviewBlockers: view}); code != ExitOK {
			return code
		}
	} else {
		fmt.Fprintf(command.Stdout, "Recorded review gate %s: %s (historical only)\n", view.TerminalNode, view.TerminalState)
		for _, cause := range view.Failures {
			fmt.Fprintf(command.Stdout, "Failed %s: %s\n", cause.NodeID, cause.Reason)
		}
		for _, node := range view.Blocked {
			fmt.Fprintf(command.Stdout, "Blocked %s: waiting on %s; recorded failures: %s\n",
				node.NodeID, strings.Join(node.DirectBlockers, ", "), strings.Join(node.FailedAncestors, ", "))
		}
	}
	return command.builderDataReviewGate(label, requireReady, view.TerminalState == "waiting_human")
}
