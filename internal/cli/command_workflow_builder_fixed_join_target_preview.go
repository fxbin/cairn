// [INPUT]: 精确本机启动与原固定响应文件、目标草案修订和声明为空的文本根绑定。
// [OUTPUT]: 原汇合到指定根槽的只读出处核对；不回显文本、绑定或可执行摘要。
// [POS]: 只能读既有状态及显式文件；不是导入或执行命令。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/fxbin/cairn/internal/app"
)

// workflowBuilderFixedJoinTargetPreview 仅核对精确来源与单个冻结目标根槽。
func (command Command) workflowBuilderFixedJoinTargetPreview(ctx context.Context, args []string) int {
	const label = "workflow builder-agent-join-target-preview"
	flags := command.appFlags(label, "<target-draft-id> <bindings.json> --launch-id <id> --fixtures <file> --revision <n> --draft-digest <sha256:...> --target-node <id> --workspace <path> --state-dir <path>")
	var options app.BuilderDataOptions
	launch := flags.String("launch-id", "", "recorded local fixed-response launch ID")
	fixtures := flags.String("fixtures", "", "original explicit fixed-response fixture file")
	target := flags.String("target-node", "", "exact empty normalize_text root in the frozen target draft")
	flags.Uint64Var(&options.Revision, "revision", 0, "exact target draft revision")
	flags.StringVar(&options.DraftDigest, "draft-digest", "", "exact frozen target draft digest")
	if !flags.parse(args, 2) {
		return ExitUsage
	}
	if strings.TrimSpace(flags.workspace) == "" || strings.TrimSpace(flags.stateDir) == "" || flags.configPath != "" ||
		*launch == "" || *fixtures == "" || *target == "" || options.Revision == 0 || options.DraftDigest == "" {
		flags.Usage()
		return ExitUsage
	}
	body, err := readBoundedCandidate(*fixtures, app.BuilderFixedPairInputLimit)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+": fixture:", err)
		return ExitUsage
	}
	options.DraftID = flags.Arg(0)
	options.Bindings, err = readTaskPlannerCandidate(flags.Arg(1))
	if err != nil {
		fmt.Fprintln(command.Stderr, label+": target bindings:", err)
		return ExitUsage
	}
	scope := app.WorkflowScope{Workspace: flags.workspace, StateDir: flags.stateDir}
	view, err := command.Service.PreviewBuilderFixedJoinTarget(ctx, scope, *launch, body, *target, options)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+":", err)
		return exitFor(err)
	}
	if flags.jsonOutput {
		return command.writeJSONOutput(label, view)
	}
	fmt.Fprintln(command.Stdout, "Read-only provenance preview. Nothing imported, executed, or approved.")
	fmt.Fprintf(command.Stdout, "Source: %s · %s · %s revision %d (%s)\n",
		view.Source.Mode, view.Source.LaunchID, view.Source.DraftID, view.Source.Revision, view.Source.DraftDigest)
	for _, root := range view.Source.Roots {
		fmt.Fprintf(command.Stdout, "Root: %s (%s)\n", root.NodeID, root.OutputDigest)
	}
	fmt.Fprintf(command.Stdout, "Join: %s (%s)\nTarget: %s revision %d (%s) · %s [%s] · input %s\n",
		view.Source.JoinNode, view.Source.JoinDigest, view.Target.DraftID, view.Target.Revision, view.Target.DraftDigest,
		view.Target.NodeID, view.Target.Operation, view.Target.InputDigest)
	return ExitOK
}
