// [INPUT]: 显式指定的本地模型产出，或已保存制品、冻结数据草案及明确目标。
// [OUTPUT]: 只读来源审阅、确定性本地结果，或用户明确保存的制品引用。
// [POS]: 复用 App 校验与审阅；不派发模型、Agent、命令或周期任务。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package cli

import (
	"context"
	"fmt"

	"github.com/fxbin/cairn/internal/app"
)

// workflowBuilderArtifactSave 仅保存操作者明确提供且与已完成模型节点逐字匹配的本地文本。
func (command Command) workflowBuilderArtifactSave(ctx context.Context, args []string) int {
	const label = "workflow builder-artifact-save"
	flags := command.appFlags(label, "<attempt-id> <exact-output-file>")
	if !flags.parse(args, 2) {
		return ExitUsage
	}
	scope, err := command.taskScope(flags)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return ExitUsage
	}
	body, err := readTaskPlannerCandidate(flags.Arg(1))
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed: a readable bounded regular output file is required")
		return ExitUsage
	}
	ref, err := command.Service.SaveBuilderModelArtifact(ctx, app.WorkflowScope(scope), flags.Arg(0), string(body))
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	if flags.jsonOutput {
		return command.writeJSONOutput(label, ref)
	}
	fmt.Fprintf(command.Stdout, "Saved local artifact: %s\n", ref.Digest)
	return ExitOK
}

// workflowBuilderArtifactInput 绑定制品、字段和根节点审阅；执行只开放既有的本地确定性节点。
func (command Command) workflowBuilderArtifactInput(ctx context.Context, action string, args []string) int {
	label := "workflow " + action
	run := action == "builder-artifact-input-run"
	usage := "<draft-id> <bindings.json> --revision <n> --draft-digest <sha256> --target-node <id> (--artifact-digest <sha256> [--source-field <field>] | --from-workflow <id> --from-node <id> --from-attempt <n> --from-ref <sha256>)"
	if run {
		usage += " --confirm-digest <sha256>"
	}
	flags := command.appFlags(label, usage)
	var options app.BuilderArtifactInputOptions
	var confirmed string
	var source app.WorkflowScriptArtifactSource
	flags.Uint64Var(&options.Revision, "revision", 0, "exact frozen draft revision")
	flags.StringVar(&options.DraftDigest, "draft-digest", "", "exact frozen draft digest")
	flags.StringVar(&options.ArtifactDigest, "artifact-digest", "", "digest of a saved local model artifact, not a receipt ID")
	flags.StringVar(&options.TargetNodeID, "target-node", "", "explicit unfilled normalize_text root node")
	flags.StringVar(&options.SourceField, "source-field", "", "optional field of a structured report: summary, key_points, open_questions")
	flags.StringVar(&source.InstanceID, "from-workflow", "", "versioned workflow instance containing the fixed script")
	flags.StringVar(&source.NodeID, "from-node", "", "source fixed script node")
	flags.IntVar(&source.Attempt, "from-attempt", 0, "exact source script attempt number")
	flags.StringVar(&source.ReferenceID, "from-ref", "", "exact artifact reference ID, from workflow artifact-ref")
	if run {
		flags.StringVar(&confirmed, "confirm-digest", "", "exact reviewed handoff digest")
	}
	if !flags.parse(args, 2) || options.Revision == 0 || options.DraftDigest == "" || options.TargetNodeID == "" || (run && confirmed == "") {
		flags.Usage()
		return ExitUsage
	}
	scope, err := command.taskScope(flags)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return ExitUsage
	}
	if source != (app.WorkflowScriptArtifactSource{}) {
		if options.ArtifactDigest != "" || options.SourceField != "" || source.InstanceID == "" || source.NodeID == "" || source.Attempt < 1 || source.ReferenceID == "" {
			flags.Usage()
			return ExitUsage
		}
		options.WorkflowSource = &source
	} else if options.ArtifactDigest == "" {
		flags.Usage()
		return ExitUsage
	}
	options.DraftID = flags.Arg(0)
	options.Bindings, err = readTaskPlannerCandidate(flags.Arg(1))
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return ExitUsage
	}
	if run {
		result, err := command.Service.ExecuteBuilderArtifactInput(ctx, app.WorkflowScope(scope), options, confirmed)
		if err != nil {
			fmt.Fprintln(command.Stderr, label+" failed:", err)
			return exitFor(err)
		}
		if flags.jsonOutput {
			return command.writeJSONOutput(label, result)
		}
		for _, node := range result.Results {
			fmt.Fprintf(command.Stdout, "%s: %s\n", node.NodeID, node.State)
		}
		return ExitOK
	}
	review, err := command.Service.PreviewBuilderArtifactInput(ctx, app.WorkflowScope(scope), options)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	if flags.jsonOutput {
		return command.writeJSONOutput(label, review)
	}
	if ref := review.WorkflowArtifact; ref != nil {
		fmt.Fprintf(command.Stdout, "Artifact: %s\nSource: %s / %s / attempt %d / %s\nTarget: %s / revision %d / %s\nReview digest: %s\n", ref.ID, ref.SourceID, ref.NodeID, ref.Attempt, ref.RunID, review.Data.DraftID, review.Data.Revision, review.TargetNode, review.Digest)
		return ExitOK
	}
	fmt.Fprintf(command.Stdout, "Artifact: %s\nSource: %s / revision %d / %s / attempt %s\nTarget: %s / revision %d / %s\n", review.ArtifactDigest, review.SourceDraft, review.SourceRevision, review.SourceNode, review.SourceAttempt, review.Data.DraftID, review.Data.Revision, review.TargetNode)
	if review.SourceField != "" {
		fmt.Fprintf(command.Stdout, "Field: %s (%s)\n", review.SourceField, review.ProjectedInput)
	}
	fmt.Fprintf(command.Stdout, "Review digest: %s\n", review.Digest)
	return ExitOK
}
