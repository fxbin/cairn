// [INPUT]: 依赖 App 工作流历史及显式执行入口。
// [OUTPUT]: 分派工作流命令（含只读冻结角色），状态文本标出已核验的当前 Run。
// [POS]: CLI 展示 App 投影。JSON 标准输出为 NDJSON。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 本文件连接工作流命令分派、旧计划和实例结果。
// Author: fxbin
package cli

import (
	"context"
	"flag"
	"fmt"
	"strings"

	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/config"
)

// workflowCommand 分派固定计划与已声明定义的工作流命令。
func (command Command) workflowCommand(ctx context.Context, arguments []string) int {
	if len(arguments) == 0 {
		fmt.Fprintln(command.Stderr, "workflow requires a subcommand: project-verify, isolated-rehearse, isolated-status, isolated-candidate-status, isolated-accept, isolated-settle, isolated-series, isolated-series-status, builder-preview, builder-save, builder-get, builder-agent-template, builder-agent-role-inspect, builder-agent-draft-preview, builder-agent-draft-generate, builder-agent-preview, builder-agent-start, builder-agent-status, builder-agent-cancel-pending, builder-agent-settle, builder-agent-step-preview, builder-agent-step-run, builder-agent-root-pair, builder-agent-join-target-preview, builder-agent-series-preview, builder-agent-series-run, builder-agent-series-status, builder-schedule-preview, builder-schedule-simulate, builder-schedule-dry-run, builder-data-bindings, builder-data-preview, builder-data-run, builder-data-receipt, builder-artifact-save, builder-artifact-input-preview, builder-artifact-input-run, builder-data-series-preview, builder-data-series-run, builder-data-series-status, evidence, artifact-ref, memory-preview, memory-capture, status, run, resume, accept, definitions, save-definition, start, schedule-preview, schedule-register, schedule-registration, schedule-check, schedule-authorization-preview, schedule-authorize, schedule-authorization, schedule-revoke, schedule-continuation-preview, schedule-continuation-confirm, schedule-continuation-status, schedule-continuation-revoke, schedule-continuation-run, schedule-tail-opt-in-preview, schedule-tail-opt-in-confirm, schedule-tail-opt-in-status, schedule-tail-opt-in-revoke, schedule-await, schedule-await-with-tail, schedule-host-preview, schedule-host-run, recurring-preview, recurring-confirm, recurring-status, recurring-revoke, recurring-slot-prepare, recurring-slot-status, recurring-run, recurring-continue, schedule-wake-status, schedule-watch, schedule-dispatch-status, history, pause, continue, cancel, approve, reject, retry, reconcile")
		return ExitUsage
	}
	switch arguments[0] {
	case "project-verify":
		return command.workflowProjectVerify(ctx, arguments[1:])
	case "isolated-series-status":
		return command.workflowIsolatedSeriesStatus(ctx, arguments[1:])
	case "isolated-series":
		return command.workflowIsolatedSeries(ctx, arguments[1:])
	case "isolated-candidate-status":
		return command.workflowIsolatedCandidateStatus(ctx, arguments[1:])
	case "isolated-status":
		return command.workflowIsolatedReceipt(ctx, "status", arguments[1:])
	case "isolated-accept", "isolated-settle":
		return command.workflowIsolatedReceipt(ctx, strings.TrimPrefix(arguments[0], "isolated-"), arguments[1:])
	case "isolated-rehearse":
		return command.workflowIsolatedRehearsal(ctx, arguments[1:])
	case "builder-agent-root-pair":
		return command.workflowBuilderFixedPair(ctx, arguments[1:])
	case "builder-agent-join-target-preview":
		return command.workflowBuilderFixedJoinTargetPreview(ctx, arguments[1:])
	case "builder-agent-step-preview", "builder-agent-step-run":
		return command.workflowBuilderAgentStep(ctx, arguments[0], arguments[1:])
	case "builder-agent-status":
		return command.workflowBuilderAgentStatus(ctx, arguments[1:])
	case "builder-agent-cancel-pending":
		return command.workflowBuilderAgentCancelPending(ctx, arguments[1:])
	case "builder-agent-settle":
		return command.workflowBuilderAgentSettle(ctx, arguments[1:])
	case "builder-agent-series-status":
		return command.workflowBuilderAgentSeriesStatus(ctx, arguments[1:])
	case "builder-agent-series-preview", "builder-agent-series-run":
		return command.workflowBuilderAgentSeries(ctx, arguments[0], arguments[1:])
	case "builder-agent-template":
		return command.workflowBuilderAgentTemplate(ctx, arguments[1:])
	case "builder-agent-role-inspect":
		return command.workflowBuilderAgentRoleInspect(ctx, arguments[1:])
	case "builder-agent-draft-preview", "builder-agent-draft-generate":
		return command.workflowBuilderAgentDraft(ctx, arguments[0], arguments[1:])
	case "builder-agent-preview", "builder-agent-start":
		return command.workflowBuilderAgent(ctx, arguments[0], arguments[1:])
	case "builder-data-series-status":
		return command.workflowBuilderDataSeriesStatus(ctx, arguments[1:])
	case "builder-data-series-preview", "builder-data-series-run":
		return command.workflowBuilderDataSeries(ctx, arguments[0], arguments[1:])
	case "builder-artifact-save":
		return command.workflowBuilderArtifactSave(ctx, arguments[1:])
	case "builder-artifact-input-preview", "builder-artifact-input-run":
		return command.workflowBuilderArtifactInput(ctx, arguments[0], arguments[1:])
	case "builder-data-receipt":
		return command.workflowBuilderDataReceipt(ctx, arguments[1:])
	case "builder-data-bindings":
		return command.workflowConstructBuilderDataBindings(ctx, arguments[1:])
	case "builder-data-preview", "builder-data-run":
		return command.workflowBuilderData(ctx, arguments[0], arguments[1:])
	case "builder-schedule-preview", "builder-schedule-simulate", "builder-schedule-dry-run":
		return command.workflowBuilderSchedule(ctx, arguments[0], arguments[1:])
	case "builder-save", "builder-get":
		return command.workflowBuilderVersion(ctx, arguments[0], arguments[1:])
	case "builder-preview":
		return command.workflowBuilderPreview(ctx, arguments[1:])
	case "memory-preview", "memory-capture":
		return command.workflowMemory(ctx, arguments[0], arguments[1:])
	case "artifact-ref":
		return command.workflowArtifactReference(ctx, arguments[1:])
	case "evidence":
		return command.workflowEvidence(ctx, arguments[1:])
	case "status":
		return command.workflowStatus(ctx, arguments[1:])
	case "run":
		return command.workflowRun(ctx, arguments[1:])
	case "resume":
		return command.workflowResume(ctx, arguments[1:])
	case "accept":
		return command.workflowAccept(ctx, arguments[1:])
	case "definitions":
		return command.workflowDefinitions(ctx, arguments[1:])
	case "save-definition":
		return command.workflowSaveDefinition(ctx, arguments[1:])
	case "start":
		return command.workflowStart(ctx, arguments[1:])
	case "schedule-register":
		return command.workflowScheduleRegister(ctx, arguments[1:])
	case "schedule-authorize", "schedule-authorization", "schedule-revoke":
		return command.workflowScheduleConsent(ctx, arguments[0], arguments[1:])
	case "schedule-continuation-preview", "schedule-continuation-confirm", "schedule-continuation-status", "schedule-continuation-revoke", "schedule-continuation-run":
		return command.workflowScheduleContinuation(ctx, arguments[0], arguments[1:])
	case "recurring-cycle-export":
		return command.workflowRecurringCycleExport(ctx, arguments[1:])
	case "recurring-next":
		return command.workflowRecurringNext(ctx, arguments[1:])
	case "recurring-run", "recurring-continue":
		return command.workflowRecurringForegroundRun(ctx, arguments[0], arguments[1:])
	case "recurring-slot-prepare", "recurring-slot-status":
		return command.workflowRecurringSlot(ctx, arguments[0], arguments[1:])
	case "recurring-preview", "recurring-confirm", "recurring-status", "recurring-revoke":
		return command.workflowRecurringSchedule(ctx, arguments[0], arguments[1:])
	case "schedule-host-preview", "schedule-host-run":
		return command.workflowScheduleForegroundHost(ctx, arguments[0], arguments[1:])
	case "schedule-await-with-tail":
		return command.workflowScheduleAwaitWithTail(ctx, arguments[1:])
	case "schedule-await":
		return command.workflowScheduleAwait(ctx, arguments[1:])
	case "schedule-wake-status":
		return command.workflowScheduleWakeStatus(ctx, arguments[1:])
	case "schedule-watch":
		return command.workflowScheduleWatch(ctx, arguments[1:])
	case "schedule-dispatch-status":
		return command.workflowScheduleDispatchStatus(ctx, arguments[1:])
	case "schedule-tail-opt-in-preview", "schedule-tail-opt-in-confirm", "schedule-tail-opt-in-status", "schedule-tail-opt-in-revoke":
		return command.workflowScheduleTailOptIn(ctx, arguments[0], arguments[1:])
	case "schedule-authorization-preview":
		return command.workflowScheduleAuthorizationPreview(ctx, arguments[1:])
	case "schedule-check":
		return command.workflowScheduleCheck(ctx, arguments[1:])
	case "schedule-registration":
		return command.workflowScheduleRegistration(ctx, arguments[1:])
	case "schedule-preview":
		return command.workflowSchedulePreview(arguments[1:])
	case "history":
		return command.workflowHistory(ctx, arguments[1:])
	case "pause", "continue", "cancel", "retry":
		return command.workflowControl(ctx, arguments[0], arguments[1:])
	case "approve", "reject":
		return command.workflowDecide(ctx, arguments[0], arguments[1:])
	case "reconcile":
		return command.workflowReconcile(ctx, arguments[1:])
	default:
		fmt.Fprintf(command.Stderr, "unknown workflow subcommand %q\n", arguments[0])
		return ExitUsage
	}
}

// workflowArtifactReference 依据已有节点证据读回一个引用，不提供正文或操作入口。
func (command Command) workflowArtifactReference(ctx context.Context, arguments []string) int {
	const label = "workflow artifact-ref"
	flags := command.appFlags(label, "<instance|data-receipt|model-attempt> <id> <node-id> [--attempt <n>] [--expected-ref <sha256>]")
	expected := flags.String("expected-ref", "", "require this previously observed artifact reference ID")
	attempt := flags.Int("attempt", 0, "select an exact historical instance attempt")
	if !flags.parse(arguments, 3) {
		return ExitUsage
	}
	switch flags.Arg(0) {
	case app.WorkflowEvidenceInstance, app.WorkflowEvidenceDataReceipt, app.WorkflowEvidenceModelAttempt:
	default:
		fmt.Fprintln(command.Stderr, "artifact reference source must be instance, data-receipt, or model-attempt")
		return ExitUsage
	}
	scope, err := command.workflowScope(flags)
	if err != nil {
		return ExitUsage
	}
	var ref app.WorkflowArtifactReference
	if *attempt < 0 || (*attempt > 0 && flags.Arg(0) != app.WorkflowEvidenceInstance) {
		fmt.Fprintln(command.Stderr, "an explicit artifact attempt requires a positive instance attempt")
		return ExitUsage
	}
	if *attempt > 0 {
		ref, err = command.Service.ReadWorkflowAttemptArtifactReference(ctx, scope, flags.Arg(1), flags.Arg(2), *attempt, *expected)
	} else {
		ref, err = command.Service.ReadWorkflowArtifactReference(ctx, scope, flags.Arg(0), flags.Arg(1), flags.Arg(2), *expected)
	}
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	if flags.jsonOutput {
		return command.writeJSONOutput(label, ref)
	}
	fmt.Fprintf(command.Stdout, "%s · %s · %s\n", ref.ID, ref.Storage, ref.OutputDigest)
	return ExitOK
}

// workflowEvidence 只读输出选定来源的统一节点证据。
func (command Command) workflowEvidence(ctx context.Context, arguments []string) int {
	const label = "workflow evidence"
	flags := command.appFlags(label, "<instance|data-receipt|model-attempt> <id> [--expected-seq <n>]")
	expectedSeq := flags.Uint64("expected-seq", 0, "require this previously observed instance sequence")
	if !flags.parse(arguments, 2) {
		return ExitUsage
	}
	source := flags.Arg(0)
	switch source {
	case app.WorkflowEvidenceInstance, app.WorkflowEvidenceDataReceipt, app.WorkflowEvidenceModelAttempt:
	default:
		fmt.Fprintln(command.Stderr, "evidence source must be instance, data-receipt, or model-attempt")
		return ExitUsage
	}
	scope, err := command.workflowScope(flags)
	if err != nil {
		return ExitUsage
	}
	if *expectedSeq != 0 && source != app.WorkflowEvidenceInstance {
		fmt.Fprintln(command.Stderr, "an expected sequence requires instance evidence")
		return ExitUsage
	}
	result, err := command.Service.ReadWorkflowNodeEvidence(ctx, scope, source, flags.Arg(1))
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	if err := result.RequireSequence(*expectedSeq); err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	if flags.jsonOutput {
		return command.writeJSONOutput(label, result)
	}
	fmt.Fprintf(command.Stdout, "%s %s · definition %s revision %d\n", result.Source, result.SourceID, result.DefinitionID, result.Revision)
	for _, node := range result.Nodes {
		fmt.Fprintf(command.Stdout, "%s: %s", node.NodeID, node.State)
		if node.Detail != "" {
			fmt.Fprintf(command.Stdout, " (%s)", node.Detail)
		}
		if node.OutputDigest != "" {
			fmt.Fprint(command.Stdout, " · ", node.OutputDigest)
		}
		fmt.Fprintln(command.Stdout)
	}
	return ExitOK
}

// workflowStatus 输出指定工作流的重放状态投影；只读，不触碰执行路径。
func (command Command) workflowStatus(ctx context.Context, arguments []string) int {
	flags := flag.NewFlagSet("workflow status", flag.ContinueOnError)
	flags.SetOutput(command.Stderr)
	workspace := flags.String("workspace", "", "workspace path (default: current directory)")
	stateDir := flags.String("state-dir", "", "state directory")
	configPath := flags.String("config", "", "configuration path")
	jsonOutput := flags.Bool("json", false, "write the workflow status as NDJSON to stdout")
	normalized := normalizeFlagsThenPositionals(arguments, map[string]struct{}{
		"--workspace": {}, "--state-dir": {}, "--config": {},
	})
	if err := flags.Parse(normalized); err != nil {
		return ExitUsage
	}
	if flags.NArg() != 1 {
		fmt.Fprintln(command.Stderr, "workflow status requires a workflow ID")
		return ExitUsage
	}
	configuration, err := command.loadConfig(*workspace, *configPath, config.Overrides{})
	if err != nil {
		fmt.Fprintln(command.Stderr, "configuration error:", err)
		return ExitUsage
	}
	view, err := command.Service.WorkflowStatus(ctx, *workspace, *stateDir, configuration, app.WorkflowID(flags.Arg(0)))
	if err != nil {
		fmt.Fprintln(command.Stderr, "workflow status failed:", err)
		return exitFor(err)
	}
	if *jsonOutput {
		return command.writeJSONOutput("workflow status", view)
	}
	command.printWorkflowView(view)
	command.printCurrentWorkflowRun(view)
	return ExitOK
}

// printCurrentWorkflowRun 只给出当前步骤经 Journal 核验的 Run，不把预留或历史编号作为定位结果。
func (command Command) printCurrentWorkflowRun(view app.WorkflowStatusView) {
	if !view.Finished && view.ResumeIndex >= 0 && view.ResumeIndex < len(view.Steps) {
		step := view.Steps[view.ResumeIndex]
		if step.State == "running" && step.RunID != "" && step.RunPhase != "" && step.RunPhase != "binding_unconfirmed" {
			fmt.Fprintf(command.Stdout, "current run: %s (%s: %s)\n", step.RunID, step.ID, step.RunPhase)
			return
		}
		if step.RunPhase == "binding_unconfirmed" {
			fmt.Fprintln(command.Stdout, "current run: not confirmed by the run journal")
			return
		}
	}
	fmt.Fprintln(command.Stdout, "current run: none")
}

// workflowRun 创建固定计划工作流并顺序推进；需要人工介入时按稳定退出码
// 退出并在错误信息中给出恢复指引。
func (command Command) workflowRun(ctx context.Context, arguments []string) int {
	flags := flag.NewFlagSet("workflow run", flag.ContinueOnError)
	flags.SetOutput(command.Stderr)
	workspace := flags.String("workspace", "", "workspace path (default: current directory)")
	stateDir := flags.String("state-dir", "", "state directory")
	configPath := flags.String("config", "", "configuration path")
	jsonOutput := flags.Bool("json", false, "write the workflow outcome as NDJSON to stdout")
	normalized := normalizeFlagsThenPositionals(arguments, map[string]struct{}{
		"--workspace": {}, "--state-dir": {}, "--config": {},
	})
	if err := flags.Parse(normalized); err != nil {
		return ExitUsage
	}
	if flags.NArg() != 1 {
		fmt.Fprintln(command.Stderr, "workflow run requires a task text")
		return ExitUsage
	}
	configuration, err := command.loadConfig(*workspace, *configPath, config.Overrides{})
	if err != nil {
		fmt.Fprintln(command.Stderr, "configuration error:", err)
		return ExitUsage
	}
	outcome, err := command.Service.WorkflowRun(ctx, app.WorkflowRunOptions{
		Task: flags.Arg(0), Workspace: *workspace, StateDir: *stateDir, Config: configuration,
	})
	return command.reportWorkflowOutcome("workflow run", outcome, err, *jsonOutput)
}

// workflowResume 恢复既有工作流：回填中断步骤、续跑遗留 run 并顺序推进；
// 暂停的实例通过显式 continue 解除。
func (command Command) workflowResume(ctx context.Context, arguments []string) int {
	flags := flag.NewFlagSet("workflow resume", flag.ContinueOnError)
	flags.SetOutput(command.Stderr)
	workspace := flags.String("workspace", "", "workspace path (default: current directory)")
	stateDir := flags.String("state-dir", "", "state directory")
	configPath := flags.String("config", "", "configuration path")
	seq := flags.Uint64("seq", 0, "observed workflow sequence")
	jsonOutput := flags.Bool("json", false, "write the workflow outcome as NDJSON to stdout")
	normalized := normalizeFlagsThenPositionals(arguments, map[string]struct{}{
		"--workspace": {}, "--state-dir": {}, "--config": {}, "--seq": {},
	})
	if err := flags.Parse(normalized); err != nil {
		return ExitUsage
	}
	if flags.NArg() != 1 {
		fmt.Fprintln(command.Stderr, "workflow resume requires a workflow ID")
		return ExitUsage
	}
	configuration, err := command.loadConfig(*workspace, *configPath, config.Overrides{})
	if err != nil {
		fmt.Fprintln(command.Stderr, "configuration error:", err)
		return ExitUsage
	}
	outcome, err := command.Service.WorkflowResume(ctx, app.WorkflowResumeOptions{
		WorkflowID: app.WorkflowID(flags.Arg(0)), Workspace: *workspace, StateDir: *stateDir, Config: configuration, Sequence: *seq,
	})
	return command.reportWorkflowOutcome("workflow resume", outcome, err, *jsonOutput)
}

// workflowAccept 显式通过人工审批门；仅当工作流停在 accept 步骤时生效。
func (command Command) workflowAccept(ctx context.Context, arguments []string) int {
	flags := flag.NewFlagSet("workflow accept", flag.ContinueOnError)
	flags.SetOutput(command.Stderr)
	workspace := flags.String("workspace", "", "workspace path (default: current directory)")
	stateDir := flags.String("state-dir", "", "state directory")
	configPath := flags.String("config", "", "configuration path")
	jsonOutput := flags.Bool("json", false, "write the workflow outcome as NDJSON to stdout")
	normalized := normalizeFlagsThenPositionals(arguments, map[string]struct{}{
		"--workspace": {}, "--state-dir": {}, "--config": {},
	})
	if err := flags.Parse(normalized); err != nil {
		return ExitUsage
	}
	if flags.NArg() != 1 {
		fmt.Fprintln(command.Stderr, "workflow accept requires a workflow ID")
		return ExitUsage
	}
	configuration, err := command.loadConfig(*workspace, *configPath, config.Overrides{})
	if err != nil {
		fmt.Fprintln(command.Stderr, "configuration error:", err)
		return ExitUsage
	}
	outcome, err := command.Service.WorkflowAccept(ctx, app.WorkflowAcceptOptions{
		WorkflowID: app.WorkflowID(flags.Arg(0)), Workspace: *workspace, StateDir: *stateDir, Config: configuration,
	})
	return command.reportWorkflowOutcome("workflow accept", outcome, err, *jsonOutput)
}

// reportWorkflowOutcome 输出可继续的实例身份并保持稳定退出码。
func (command Command) reportWorkflowOutcome(label string, outcome app.WorkflowOutcome, err error, jsonOutput bool) int {
	if err == nil || (outcome.View.Definition != nil && outcome.View.WorkflowID != "") {
		if jsonOutput {
			if code := command.writeJSONOutput(label, outcome); code != ExitOK {
				return code
			}
		} else {
			command.printWorkflowView(outcome.View)
			if outcome.NextAction != "" {
				fmt.Fprintln(command.Stdout, "next action:", outcome.NextAction)
			}
		}
	}
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	return ExitOK
}

// printWorkflowView 输出人类可读的工作流状态块；只读查询与执行类命令共用。
func (command Command) printWorkflowView(view app.WorkflowStatusView) {
	state := "running"
	if view.Phase != "" {
		state = view.Phase
	}
	if view.Finished {
		state = "finished: " + view.FinishState
	}
	fmt.Fprintf(command.Stdout, "workflow: %s\nstate: %s\n", view.WorkflowID, state)
	fmt.Fprintf(command.Stdout, "created: %s\n", view.CreatedAt.Format("2006-01-02 15:04:05 MST"))
	fmt.Fprintf(command.Stdout, "workspace: %s\n", view.WorkspaceHash)
	fmt.Fprintf(command.Stdout, "config fingerprint: %s\n", view.ConfigFingerprint)
	fmt.Fprintf(command.Stdout, "plan digest: %s\n", view.PlanSHA256)
	fmt.Fprintf(command.Stdout, "authorization: %s\n", view.Authorization)
	if view.Definition != nil {
		fmt.Fprintf(command.Stdout, "definition: %s · revision %d · %s\n", view.Definition.ID, view.Definition.Revision, view.DefinitionName)
		fmt.Fprintf(command.Stdout, "sequence: %d\n", view.Sequence)
	}
	if approval := view.PendingApproval; approval != nil {
		fmt.Fprintf(command.Stdout, "pending approval: run %s · operation %s · fingerprint %s\n", approval.RunID, approval.OperationID, approval.Fingerprint)
		if approval.Summary != "" {
			fmt.Fprintln(command.Stdout, approval.Summary)
		}
	}
	if pending := view.PendingReconcile; pending != nil {
		fmt.Fprintf(command.Stdout, "pending reconciliation: run %s · operation %s · %s · %s\n",
			pending.RunID, pending.OperationID, pending.ToolName, pending.SideEffectClass)
	}
	if len(view.RetryTargets) != 0 {
		fmt.Fprintln(command.Stdout, "retry targets:", strings.Join(view.RetryTargets, ", "))
	}
	if view.Finished {
		fmt.Fprintln(command.Stdout, "next step: none")
	} else if len(view.RequiresReconcile) > 0 {
		fmt.Fprintf(command.Stdout, "next step: blocked, reconcile first: %s\n", strings.Join(view.RequiresReconcile, ","))
	} else if view.ResumeIndex >= 0 && view.ResumeIndex < len(view.Steps) {
		next := view.Steps[view.ResumeIndex]
		fmt.Fprintf(command.Stdout, "next step: %d. %s (%s)\n", next.Index+1, next.ID, next.Kind)
	} else {
		fmt.Fprintln(command.Stdout, "next step: none")
	}
	for _, step := range view.Steps {
		line := fmt.Sprintf("  %d. %s [%s] %s", step.Index+1, step.ID, step.Kind, step.State)
		if step.ErrorClass != "" {
			line += fmt.Sprintf(" (%s)", step.ErrorClass)
		}
		fmt.Fprintln(command.Stdout, line)
		for _, attempt := range step.Attempts {
			fmt.Fprintf(command.Stdout, "     attempt %d · %s", attempt.Number, attempt.State)
			if attempt.RunID != "" {
				fmt.Fprintf(command.Stdout, " · run %s", attempt.RunID)
			}
			if attempt.Decision != "" {
				fmt.Fprintf(command.Stdout, " · %s", attempt.Decision)
			}
			fmt.Fprintln(command.Stdout)
		}
	}
}
