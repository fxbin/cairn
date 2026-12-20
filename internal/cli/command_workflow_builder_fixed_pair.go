// [INPUT]: 显式草案位置、本机固定响应或原尝试标识。
// [OUTPUT]: 精确本机审阅、整波或逐根回执，以及冻结双根的只读文本汇合预览。
// [POS]: 不调用真实模型、不启动普通 Agent Run、不过人工门。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package cli

import (
	"context"
	"fmt"

	"github.com/fxbin/cairn/internal/app"
)

// workflowBuilderFixedPair 在一个入口内区分本机审阅、确认执行、只读冷查及汇合预览。
func (command Command) workflowBuilderFixedPair(ctx context.Context, args []string) int {
	const label = "workflow builder-agent-root-pair"
	flags := command.appFlags(label, "<draft-id> --fixtures <file> --revision <n> --draft-digest <sha256:...> --launch-id <id> [--confirm-digest <sha256:...>] | <launch-id> --status | <launch-id> --join-preview --fixtures <file> [--show-output]")
	var options app.BuilderFixedPairOptions
	status := flags.Bool("status", false, "read this local fixed-response attempt without any calls")
	join := flags.Bool("join-preview", false, "preview a deterministic text join of two recorded outputs; does not execute downstream")
	showOutput := flags.Bool("show-output", false, "include the bounded joined text in this review only")
	fixtures := flags.String("fixtures", "", "two explicit root inputs and their fixed local responses")
	expected := flags.String("confirm-digest", "", "confirm exact one-shot local fixed-response review")
	flags.Uint64Var(&options.Revision, "revision", 0, "exact frozen draft revision")
	flags.StringVar(&options.DraftDigest, "draft-digest", "", "exact frozen draft digest")
	flags.StringVar(&options.LaunchID, "launch-id", "", "single-use local launch identity")
	if !flags.parse(args, 1) || flags.configPath != "" {
		return ExitUsage
	}
	launchFlags := options.Revision != 0 || options.DraftDigest != "" || options.LaunchID != "" || *expected != ""
	if *status && (*join || *fixtures != "" || launchFlags) || *showOutput && !*join ||
		*join && (*fixtures == "" || launchFlags) ||
		!*status && !*join && (*fixtures == "" || options.Revision == 0 || options.DraftDigest == "" || options.LaunchID == "") {
		flags.Usage()
		return ExitUsage
	}
	scope := app.WorkflowScope{Workspace: flags.workspace, StateDir: flags.stateDir}
	var err error
	if *status {
		value, err := command.Service.ReadBuilderFixedPair(ctx, scope, flags.Arg(0))
		return command.builderFixedPairReceipt(label, value, err, flags.jsonOutput, false)
	}
	options.DraftID = flags.Arg(0)
	options.Fixtures, err = readBoundedCandidate(*fixtures, app.BuilderFixedPairInputLimit)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+":", err)
		return ExitUsage
	}
	if *join {
		view, err := command.Service.PreviewBuilderFixedPairJoin(ctx, scope, flags.Arg(0), options.Fixtures, *showOutput)
		if err != nil {
			fmt.Fprintln(command.Stderr, label+":", err)
			return exitFor(err)
		}
		if flags.jsonOutput {
			return command.writeJSONOutput(label, view)
		}
		fmt.Fprintf(command.Stdout, "Read-only join preview: %s from %s, %s. No downstream execution or human acceptance.\nOutput digest: %s\n",
			view.JoinNode, view.DependsOn[0], view.DependsOn[1], view.OutputDigest)
		if view.Output != nil {
			fmt.Fprintf(command.Stdout, "Joined text: %q\n", *view.Output)
		}
		return ExitOK
	}
	if *expected != "" {
		value, err := command.Service.RunBuilderFixedPair(ctx, scope, options, *expected)
		return command.builderFixedPairReceipt(label, value, err, flags.jsonOutput, true)
	}
	review, err := command.Service.PreviewBuilderFixedPair(ctx, scope, options)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+":", err)
		return exitFor(err)
	}
	if flags.jsonOutput {
		return command.writeJSONOutput(label, review)
	}
	fmt.Fprintf(command.Stdout, "Local fixed-response rehearsal only. %d reserved calls, no external model, downstream, or human acceptance.\n", review.ReservedCalls)
	for i, root := range review.Roots {
		fmt.Fprintf(command.Stdout, "%s: %q; input %q; fixed response %q; hold %dms\n", root.NodeID, review.Goals[i], root.Text, *root.Response, root.HoldMS)
	}
	fmt.Fprintf(command.Stdout, "Confirmation digest: %s\n", review.Digest)
	return ExitOK
}

// builderFixedPairReceipt 输出既有本机事实；审阅或冷读不会改变尝试状态。
func (command Command) builderFixedPairReceipt(label string, value app.BuilderFixedPairReceipt, err error, asJSON, running bool) int {
	if value.LaunchID != "" {
		if asJSON {
			if code := command.writeJSONOutput(label, value); code != ExitOK {
				return code
			}
		} else {
			fmt.Fprintf(command.Stdout, "Local fixed-response rehearsal %s: %s. No external model or acceptance.\n", value.LaunchID, value.State)
			if value.LocalCalls != nil && value.PeakLocalConcurrency != nil {
				fmt.Fprintf(command.Stdout, "Recorded local calls: %d; peak: %d.\n", *value.LocalCalls, *value.PeakLocalConcurrency)
			} else {
				fmt.Fprintln(command.Stdout, "Actual local calls and peak were not confirmed.")
			}

			if len(value.ObservedRootOutputs) != 0 {
				fmt.Fprintln(command.Stdout, "Recorded root outputs only; whole rehearsal not confirmed:")
				for _, output := range value.ObservedRootOutputs {
					fmt.Fprintf(command.Stdout, "%s: %s\n", output.NodeID, output.OutputDigest)
				}
			}
			for _, node := range value.Nodes {
				fmt.Fprintf(command.Stdout, "%s: %s %s\n", node.NodeID, node.State, node.Reason)
			}
		}
	}
	if err != nil {
		fmt.Fprintln(command.Stderr, label+":", err)
		return exitFor(err)
	}
	if running {
		for _, node := range value.Nodes {
			if node.State != "completed" {
				return ExitFailed
			}
		}
	}
	return ExitOK
}
