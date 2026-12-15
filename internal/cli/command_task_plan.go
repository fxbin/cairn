// [INPUT]: 接收任务 ID、预期模板修订、可选单次请求上限、明确 Git 基线及审阅摘要。
// [OUTPUT]: 输出离线计划、已保存的模板修订或无路径的投影审阅状态，不启动工作流。
// [POS]: 将计划行为委托给 App，JSON 输出为 NDJSON。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 本文件提供任务计划的预览和显式保存入口。
// Author: fxbin
package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"

	"github.com/fxbin/cairn/internal/app"
)

// taskPlan 展示标准化计划或提交审阅过的版本。两个动作都不启动执行。
func (command Command) taskPlan(ctx context.Context, subcommand string, arguments []string) int {
	save := subcommand == "save-plan"
	label := "task " + subcommand
	signature := "<task-id> [--expected-revision <n>] [--max-model-requests <n>] [--projected-base <sha>]"
	if save {
		signature += " --task-revision <n> --plan-digest <sha256:...>"
	}
	flags := command.appFlags(label, signature)
	limit := modelRequestLimit(flags, "max-model-requests", "repeat the same positive decimal limit at plan and save-plan; shared by Worker and Reviewer, not HTTP retries, tokens or fees; disables delegation")
	projectedBase := flags.String("projected-base", "", "exact trusted Git base commit; saves scope only, no execution")
	expected := flags.Uint64("expected-revision", 0, "expected workflow definition revision (0 creates)")
	var revision uint64
	var digest string
	if save {
		flags.Uint64Var(&revision, "task-revision", 0, "observed task revision")
		flags.StringVar(&digest, "plan-digest", "", "reviewed plan digest from cairn task plan")
	}
	if !flags.parse(arguments, 1) {
		return ExitUsage
	}
	projected := false
	flags.Visit(func(option *flag.Flag) {
		if option.Name == "projected-base" {
			projected = true
		}
	})
	if (projected && *projectedBase == "") || (save && (revision == 0 || digest == "")) {
		flags.Usage()
		return ExitUsage
	}
	scope, err := command.taskScope(flags)
	if err != nil {
		fmt.Fprintln(command.Stderr, "configuration error:", err)
		return ExitUsage
	}
	id := app.TaskID(flags.Arg(0))
	if save {
		var definition app.WorkflowDefinition
		if projected {
			definition, err = command.Service.SaveProjectedTaskPlan(ctx, scope, id, revision, *expected, digest, *limit, *projectedBase)
		} else {
			definition, err = command.Service.SaveTaskPlanWithLimit(ctx, scope, id, revision, *expected, digest, *limit)
		}
		if err != nil {
			fmt.Fprintln(command.Stderr, label+" failed:", err)
			return exitFor(err)
		}
		if flags.jsonOutput {
			return command.writeJSONOutput(label, definition)
		}
		command.printReviewedTaskLimit(definition.MaxModelRequests)
		if projected {
			fmt.Fprintln(command.Stdout, "投影基线仅供审阅，不允许执行。")
		}
		fmt.Fprintf(command.Stdout, "definition: %s\nrevision: %d\nNo workflow or run started.\n", definition.ID, definition.Revision)
		return ExitOK
	}
	var plan app.TaskPlan
	if projected {
		plan, err = command.Service.PreviewProjectedTaskPlan(ctx, scope, id, *expected, *limit, *projectedBase)
	} else {
		plan, err = command.Service.PreviewTaskPlanWithLimit(ctx, scope, id, *expected, *limit)
	}
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	if flags.jsonOutput {
		return command.writeJSONOutput(label, plan)
	}
	encoder := json.NewEncoder(command.Stdout)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(plan); err != nil {
		fmt.Fprintln(command.Stderr, label+" output failed:", err)
		return ExitFailed
	}
	return ExitOK
}

// printReviewedTaskLimit 只展示已冻结的单次限额，未启用时保留原有输出。
func (command Command) printReviewedTaskLimit(limit uint64) {
	if limit != 0 {
		fmt.Fprintf(command.Stdout, "本任务模型请求上限：%d 次（Worker 与独立审查共用，禁用委派）。\n", limit)
	}
}

// taskPlanReady 核对用户提供的精确审阅锚点；只读，不启动工作流。
func (command Command) taskPlanReady(ctx context.Context, arguments []string) int {
	const label = "task plan-ready"
	flags := command.appFlags(label, "<task-id> --task-revision <n> --definition-revision <n> --plan-digest <sha256:...> [--projected-status]")
	projectedStatus := flags.Bool("projected-status", false, "require a frozen projected plan and report local scope, identity and disabled execution only")
	taskRevision := flags.Uint64("task-revision", 0, "observed task revision")
	definitionRevision := flags.Uint64("definition-revision", 0, "saved definition revision")
	digest := flags.String("plan-digest", "", "reviewed plan digest")
	if !flags.parse(arguments, 1) {
		return ExitUsage
	}
	if *taskRevision == 0 || *definitionRevision == 0 || *digest == "" {
		flags.Usage()
		return ExitUsage
	}
	scope, err := command.taskScope(flags)
	if err != nil {
		if *projectedStatus {
			fmt.Fprintln(command.Stderr, "projected status: configuration unavailable")
		} else {
			fmt.Fprintln(command.Stderr, "configuration error:", err)
		}
		return ExitUsage
	}
	id := app.TaskID(flags.Arg(0))
	anchor := app.TaskPlanReviewAnchor{
		TaskRevision: *taskRevision, DefinitionRevision: *definitionRevision, Digest: *digest,
	}
	if *projectedStatus {
		view, err := command.Service.CheckProjectedTaskPlanReadiness(ctx, scope, id, anchor)
		if err != nil {
			fmt.Fprintln(command.Stderr, "projected status: could not verify the reviewed anchor, cold state, configuration and local baseline")
			return exitFor(err)
		}
		return command.reportProjectedPlanStatus(view, flags.jsonOutput)
	}
	view, err := command.Service.CheckTaskPlanReadiness(ctx, scope, id, anchor)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	if flags.jsonOutput {
		return command.writeJSONOutput(label, view)
	}
	command.printReviewedTaskLimit(view.MaxModelRequests)
	if view.ProjectedBaseline != nil {
		fmt.Fprintln(command.Stdout, "投影基线仅供审阅，不允许执行。")
	}
	fmt.Fprintf(command.Stdout, "审阅锚点与已保存模板一致：%s · rev %d\n仅核对，没有绑定工作流或启动运行。\n",
		view.Definition.ID, view.Definition.Revision)
	return ExitOK
}

// projectedPlanStatus 只描述已核对的本地审阅身份；不把来源摘要当作远端背书或运行证据。
type projectedPlanStatus struct {
	TaskID               app.TaskID               `json:"task_id"`
	Anchor               app.TaskPlanReviewAnchor `json:"anchor"`
	DefinitionID         app.WorkflowDefinitionID `json:"definition_id"`
	DefinitionDigest     string                   `json:"definition_digest"`
	IssueSourceDigest    string                   `json:"issue_source_digest"`
	MaxModelRequests     uint64                   `json:"max_model_requests,omitempty"`
	Base                 string                   `json:"base"`
	Tree                 string                   `json:"tree"`
	Projection           string                   `json:"projection"`
	Files                int                      `json:"files"`
	Bytes                int64                    `json:"bytes"`
	Omitted              int                      `json:"omitted_tracked_files"`
	WorkspaceObservation string                   `json:"workspace_observation"`
	ProtectedDigest      string                   `json:"protected_digest"`
	ConfigFingerprint    string                   `json:"config_fingerprint"`
	LocalReview          string                   `json:"local_review"`
	RemoteIdentity       string                   `json:"remote_identity"`
	RunView              string                   `json:"run_view"`
	ExecutionEnabled     bool                     `json:"execution_enabled"`
	ExecutionBlocker     string                   `json:"execution_blocker"`
}

// reportProjectedPlanStatus 只接收刚由 App 复核的快照。普通计划不能被解释为投影计划。
func (command Command) reportProjectedPlanStatus(view app.TaskPlanReadiness, jsonOutput bool) int {
	base := view.ProjectedBaseline
	if base == nil {
		fmt.Fprintln(command.Stderr, "projected status: a saved projected plan is required")
		return ExitFailed
	}
	if jsonOutput {
		return command.writeJSONOutput("task plan-ready", projectedPlanStatus{
			TaskID: view.TaskID, Anchor: view.Anchor,
			DefinitionID: view.Definition.ID, DefinitionDigest: view.Definition.Artifact.SHA256,
			IssueSourceDigest: view.IssueSourceDigest, MaxModelRequests: view.MaxModelRequests,
			Base: base.Base, Tree: base.Tree, Projection: base.Projection,
			Files: base.Files, Bytes: base.Bytes, Omitted: base.Omitted,
			WorkspaceObservation: base.Observation, ProtectedDigest: base.ProtectedDigest,
			ConfigFingerprint: base.ConfigFingerprint,
			LocalReview:       "anchor_config_scope_matched",
			RemoteIdentity:    "not_verified",
			RunView:           "not_checked",
			ExecutionEnabled:  false,
			ExecutionBlocker:  "projected_plans_review_only",
		})
	}
	fmt.Fprintf(command.Stdout, "本地审阅锚点、配置与投影范围一致：任务 %s · rev %d，模板 %s · rev %d\n计划摘要：%s\n",
		view.TaskID, view.Anchor.TaskRevision, view.Definition.ID, view.Definition.Revision, view.Anchor.Digest)
	fmt.Fprintf(command.Stdout, "投影规则：%s · 可见 %d 个文件（%d 字节），省略 %d 个受保护的已跟踪文件\n基线：%s\n树：%s\n",
		base.Projection, base.Files, base.Bytes, base.Omitted, base.Base, base.Tree)
	fmt.Fprintf(command.Stdout, "Issue 来源摘要：%s（未核实远端身份）\n", view.IssueSourceDigest)
	command.printReviewedTaskLimit(view.MaxModelRequests)
	fmt.Fprintln(command.Stdout, "执行已禁用：投影计划仅供审阅。本次未创建或核验运行副本，未启动工作流。")
	return ExitOK
}
