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

// workflowBuilderVersion 只读或明确保存已审阅候选版本，不将其注册到普通执行器。
func (command Command) workflowBuilderVersion(ctx context.Context, action string, args []string) int {
	label := "workflow " + action
	save := action == "builder-save"
	usage := "<draft-id>"
	required := 1
	if save {
		usage += " <proposal.json> --intent <text> --expected-revision <n> --confirm-digest <sha256:...>"
		required = 2
	}
	flags := command.appFlags(label, usage)
	var revision uint64
	var intent, digest string
	if save {
		flags.Uint64Var(&revision, "expected-revision", 0, "compare latest saved draft revision; 0 only for first save")
		flags.StringVar(&intent, "intent", "", "same exact intent used for preview")
		flags.StringVar(&digest, "confirm-digest", "", "same exact digest used for preview")
	} else {
		flags.Uint64Var(&revision, "revision", 0, "read exact revision; 0 is latest")
	}
	if !flags.parse(args, required) {
		return ExitUsage
	}
	if save && (intent == "" || digest == "") {
		flags.Usage()
		return ExitUsage
	}
	scope, err := command.taskScope(flags)
	if err != nil {
		fmt.Fprintln(command.Stderr, "configuration error:", err)
		return ExitUsage
	}
	var view app.WorkflowBuilderVersion
	if save {
		body, readErr := readTaskPlannerCandidate(flags.Arg(1))
		if readErr != nil {
			fmt.Fprintln(command.Stderr, label+" failed:", readErr)
			return ExitUsage
		}
		view, err = command.Service.SaveWorkflowBuilderVersion(ctx, app.WorkflowScope(scope), flags.Arg(0), revision, intent, body, digest)
	} else {
		view, err = command.Service.ReadWorkflowBuilderVersion(ctx, app.WorkflowScope(scope), flags.Arg(0), revision)
	}
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	if flags.jsonOutput {
		return command.writeJSONOutput(label, view)
	}
	fmt.Fprintf(command.Stdout, "%s revision %d: %s (review only; no execution or schedule)\n", view.ID, view.Revision, view.Review.Draft.Name)
	fmt.Fprintf(command.Stdout, "Draft digest: %s\n", view.Review.Digest)
	return ExitOK
}
