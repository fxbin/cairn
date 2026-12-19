// [INPUT]: 操作者明确给出的精确需求和本地候选。
// [OUTPUT]: 只读流程图提示或经确认冻结的草案版本，周期建议不代表授权。
// [POS]: 只读审阅或保存草案版本，不调用模型、不保存可执行定义或运行。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package cli

import (
	"bytes"
	"context"
	"encoding/json"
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
		usage += " <proposal.json> --intent <text> --expected-revision <n> --confirm-digest <sha256:...> [--from-agent-candidate]"
		required = 2
	}
	flags := command.appFlags(label, usage)
	var revision uint64
	var intent, digest string
	var fromAgent bool
	if save {
		flags.Uint64Var(&revision, "expected-revision", 0, "compare latest saved draft revision; 0 only for first save")
		flags.StringVar(&intent, "intent", "", "same exact intent used for preview")
		flags.StringVar(&digest, "confirm-digest", "", "reviewed proposal digest, not the digest for sending intent to the provider")
		flags.BoolVar(&fromAgent, "from-agent-candidate", false, "read the unchanged candidate from builder-agent-template or builder-agent-draft-generate")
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
		var body []byte
		var readErr error
		if fromAgent {
			body, readErr = readBuilderAgentProposal(flags.Arg(1), digest)
		} else {
			body, readErr = readTaskPlannerCandidate(flags.Arg(1))
		}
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

// readBuilderAgentProposal 提取原始生成记录内已审阅的候选，不把文件内容当成保存授权。
func readBuilderAgentProposal(path, confirmed string) ([]byte, error) {
	raw, err := readBoundedCandidate(path, app.BuilderAgentCandidateMaxBytes)
	if err != nil {
		return nil, err
	}
	invalid := fmt.Errorf("expected unmodified builder Agent candidate JSON with the separately confirmed proposal digest")
	var candidate app.BuilderAgentDraftCandidate
	line := bytes.TrimSpace(raw)
	if err := json.Unmarshal(line, &candidate); err != nil ||
		!candidate.Review.ReviewOnly || candidate.Review.Digest != confirmed ||
		len(candidate.Proposal) == 0 {
		return nil, invalid
	}
	// 只接收生成命令的原格式，拒绝附加字段、重复键或多条记录。
	record, err := json.Marshal(candidate)
	if err != nil || !bytes.Equal(line, record) {
		return nil, invalid
	}
	draft, err := json.Marshal(candidate.Review.Draft)
	if err != nil || !bytes.Equal(draft, candidate.Proposal) {
		return nil, invalid
	}
	return candidate.Proposal, nil
}
