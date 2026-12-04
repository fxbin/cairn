// [INPUT]: 操作者明确给出的精确需求和本地候选。
// [OUTPUT]: 只读流程图提示，周期建议不代表授权。
// [POS]: 不调用模型、不保存定义或运行。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/fxbin/cairn/internal/app"
)

// workflowBuilderPreview 校验离线生成物，不接受或重新解释为开始命令。
func (command Command) workflowBuilderPreview(ctx context.Context, args []string) int {
	const label = "workflow builder-preview"
	flags := command.appFlags(label, "<proposal.json> --intent <text>")
	intent := flags.String("intent", "", "exact natural-language request for this candidate")
	if !flags.parse(args, 1) {
		return ExitUsage
	}
	if *intent == "" {
		flags.Usage()
		return ExitUsage
	}
	raw, err := readTaskPlannerCandidate(flags.Arg(0))
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return ExitUsage
	}
	scope, err := command.taskScope(flags)
	if err != nil {
		fmt.Fprintln(command.Stderr, "configuration error:", err)
		return ExitUsage
	}
	view, err := command.Service.PreviewWorkflowBuilder(ctx, app.WorkflowScope(scope), *intent, raw)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	if flags.jsonOutput {
		return command.writeJSONOutput(label, view)
	}
	fmt.Fprintf(command.Stdout, "%s (review only; not saved, scheduled or executable)\n", view.Draft.Name)
	for _, node := range view.Draft.Nodes {
		fmt.Fprintf(command.Stdout, "%s [%s] %s", node.ID, node.Kind, node.Goal)
		if len(node.DependsOn) > 0 {
			fmt.Fprintf(command.Stdout, " (depends on %s)", strings.Join(node.DependsOn, ", "))
		}
		fmt.Fprintln(command.Stdout)
	}
	if view.Draft.SuggestedIntervalMinutes > 0 {
		fmt.Fprintf(command.Stdout, "Suggested interval: %d min (does not authorize scheduling)\n", view.Draft.SuggestedIntervalMinutes)
	}
	fmt.Fprintf(command.Stdout, "Draft digest: %s\n", view.Digest)
	return ExitOK
}
