// [INPUT]: 明确选中的草案版本、预设和单次启动标识。
// [OUTPUT]: 审阅有限数据范围，或控制冻结启动的未派发步骤及单步续跑，或只读列出依赖就绪波次及其阻塞原因。
// [POS]: 启动须提交独立的精确确认；不产生定时任务。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/domain"
)

func (command Command) workflowBuilderAgent(ctx context.Context, action string, args []string) int {
	label := "workflow " + action
	flags := command.appFlags(label, "<draft-id> --revision <n> --preset <name> --launch-id <id> [--confirm-digest <sha256:...>]")
	rev := flags.Uint64("revision", 0, "exact saved builder revision")
	preset := flags.String("preset", "", "current admitted named provider")
	launch := flags.String("launch-id", "", "unique operator-chosen ID for this invocation")
	confirm := flags.String("confirm-digest", "", "exact builder Agent review digest")
	start := action == "builder-agent-start"
	if !flags.parse(args, 1) {
		return ExitUsage
	}
	if *rev == 0 || *preset == "" || *launch == "" || start != (*confirm != "") {
		flags.Usage()
		return ExitUsage
	}
	scope, err := command.workflowScope(flags)
	if err != nil {
		return ExitUsage
	}
	selection := app.BuilderAgentSelection{DraftID: flags.Arg(0), Revision: *rev, Preset: *preset, LaunchID: *launch}
	if start {
		outcome, err := command.Service.StartBuilderAgent(ctx, scope, selection, *confirm, nil)
		return command.reportWorkflowOutcome(label, outcome, err, flags.jsonOutput)
	}
	review, err := command.Service.PreviewBuilderAgent(ctx, scope, selection)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	if flags.jsonOutput {
		return command.writeJSONOutput(label, review)
	}
	fmt.Fprintf(command.Stdout, "Workspace: %s\nProvider: %s (%s)\n%s\n", review.Workspace, review.Model, review.Destination, review.DataScope)
	for _, node := range review.Nodes {
		fmt.Fprintf(command.Stdout, "%s [%s] %s\n", node.ID, node.Kind, node.Prompt)
	}
	fmt.Fprintf(command.Stdout, "Confirmation digest: %s\n", review.Digest)
	return ExitOK
}

// workflowBuilderAgentStatus 仅凭原启动标识定位持久状态，不重新启动或加载当前配置。
func (command Command) workflowBuilderAgentStatus(ctx context.Context, args []string) int {
	const label = "workflow builder-agent-status"
	flags := command.appFlags(label, "<launch-id> [--ready-wave]")
	wave := flags.Bool("ready-wave", false, "inspect dependency-ready Workers and the separate human gate; does not dispatch")
	if !flags.parse(args, 1) || flags.configPath != "" {
		return ExitUsage
	}
	scope := app.WorkflowScope{Workspace: flags.workspace, StateDir: flags.stateDir}
	if *wave {
		view, err := command.Service.ReadBuilderAgentWave(ctx, scope, flags.Arg(0))
		if err != nil {
			fmt.Fprintln(command.Stderr, label+" failed:", err)
			return exitFor(err)
		}
		if flags.jsonOutput {
			return command.writeJSONOutput(label, view)
		}
		fmt.Fprintf(command.Stdout, "Workflow: %s · sequence %d · %s (dependency view only; no dispatch)\n", view.WorkflowID, view.Sequence, view.Phase)
		if view.Wave == nil {
			fmt.Fprintln(command.Stdout, "No wave available in this workflow state.")
		} else {
			fmt.Fprintf(command.Stdout, "Dependency-ready Workers (%d): %s\n", len(view.Wave.ReadyWorkers), strings.Join(view.Wave.ReadyWorkers, ", "))
			for _, blocked := range view.Wave.BlockedNodes {
				upstream := make([]string, 0, len(blocked.Upstream))
				for _, prior := range blocked.Upstream {
					upstream = append(upstream, fmt.Sprintf("%s (%s)", prior.ID, builderAgentUpstreamLabel(prior.State)))
				}
				fmt.Fprintf(command.Stdout, "Blocked %s: waiting on %s\n", blocked.ID, strings.Join(upstream, ", "))
			}
			if view.Wave.HumanReview != "" {
				fmt.Fprintln(command.Stdout, "Awaiting human review:", view.Wave.HumanReview)
			}
		}
		return ExitOK
	}
	view, err := command.Service.ReadBuilderAgentLaunch(ctx, scope, flags.Arg(0))
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	if flags.jsonOutput {
		return command.writeJSONOutput(label, view)
	}
	command.printWorkflowView(view)
	return ExitOK
}

// builderAgentUpstreamLabel 区分尚未开始和有启动记录未收束，不将账本状态宣称为实时存活。
func builderAgentUpstreamLabel(state workflow.StepState) string {
	switch state {
	case workflow.StepPending:
		return "not started"
	case workflow.StepRunning:
		return "started; terminal result not recorded"
	case workflow.StepUncertain:
		return "outcome uncertain"
	default:
		return string(state)
	}
}

// workflowBuilderAgentCancelPending 按原启动标识明确取消未派发步骤，不读当前配置。
func (command Command) workflowBuilderAgentCancelPending(ctx context.Context, args []string) int {
	const label = "workflow builder-agent-cancel-pending"
	flags := command.appFlags(label, "<launch-id> --seq <n> --reason <text>")
	sequence := flags.Uint64("seq", 0, "observed workflow sequence")
	reason := flags.String("reason", "", "why pending dispatch is being cancelled")
	if !flags.parse(args, 1) || flags.configPath != "" || *sequence == 0 || *reason == "" {
		return ExitUsage
	}
	outcome, err := command.Service.CancelPendingBuilderAgentLaunch(ctx, app.WorkflowScope{
		Workspace: flags.workspace, StateDir: flags.stateDir,
	}, flags.Arg(0), *sequence, *reason)
	return command.reportWorkflowOutcome(label, outcome, err, flags.jsonOutput)
}

// workflowBuilderAgentSettle 仅回填指定 Worker 的现成终态，不恢复执行。
func (command Command) workflowBuilderAgentSettle(ctx context.Context, args []string) int {
	const label = "workflow builder-agent-settle"
	flags := command.appFlags(label, "<workflow-id> --seq <n> --run <id>")
	sequence := flags.Uint64("seq", 0, "observed workflow sequence")
	run := flags.String("run", "", "verified terminal Worker run ID")
	if !flags.parse(args, 1) {
		return ExitUsage
	}
	if *sequence == 0 || *run == "" {
		flags.Usage()
		return ExitUsage
	}
	scope, err := command.workflowScope(flags)
	if err != nil {
		return ExitUsage
	}
	outcome, err := command.Service.SettleBuilderAgent(ctx, scope, app.WorkflowID(flags.Arg(0)), *sequence, domain.RunID(*run))
	return command.reportWorkflowOutcome(label, outcome, err, flags.jsonOutput)
}

// workflowBuilderAgentStep 审阅或确认单个未派发 Worker；摘要不允许用于其他步骤。
func (command Command) workflowBuilderAgentStep(ctx context.Context, action string, args []string) int {
	label := "workflow " + action
	flags := command.appFlags(label, "<workflow-id> [--confirm-digest <sha256:...>]")
	confirm := flags.String("confirm-digest", "", "exact single-step Agent review digest")
	run := action == "builder-agent-step-run"
	if !flags.parse(args, 1) {
		return ExitUsage
	}
	if run != (*confirm != "") {
		flags.Usage()
		return ExitUsage
	}
	scope, err := command.workflowScope(flags)
	if err != nil {
		return ExitUsage
	}
	id := app.WorkflowID(flags.Arg(0))
	if run {
		outcome, err := command.Service.RunBuilderAgentStep(ctx, scope, id, *confirm)
		return command.reportWorkflowOutcome(label, outcome, err, flags.jsonOutput)
	}
	review, err := command.Service.PreviewBuilderAgentStep(ctx, scope, id)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	if flags.jsonOutput {
		return command.writeJSONOutput(label, review)
	}
	fmt.Fprintf(command.Stdout, "Workflow: %s (sequence %d)\nWorkspace: %s\nProvider: %s (%s)\n%s\n%s: %s\n",
		review.WorkflowID, review.Sequence, review.Workspace, review.Model, review.Destination, review.DataScope, review.StepID, review.Goal)
	for _, input := range review.Dependencies {
		fmt.Fprintf(command.Stdout, "Input: %s (attempt %d) %s\n", input.StepID, input.Attempt, input.Output.Ref)
	}
	fmt.Fprintf(command.Stdout, "Confirmation digest: %s\n", review.Digest)
	return ExitOK
}
