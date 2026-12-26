// [INPUT]: 依赖持久任务应用门面、运行身份及任务与周期共用的请求上限解析。
// [OUTPUT]: 暴露任务定义、会话分配、自主推进、可选请求上限、验收报告、显式 Issue 来源、公开 Issue 观察与计划来源核对、离线检出观测和只读候选核对，及按显式清单预览、准备、续跑或验收确切的当前项，并只读复核下一项及本地多路首启准入。
// [POS]: CLI 仅提交显式修订和身份。状态与证据来自应用层。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 本文件提供持久任务入口。
// Author: fxbin
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"strconv"
	"strings"

	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
)

// taskCommand 分派持久任务查询、分配和生命周期命令。
func (command Command) taskCommand(ctx context.Context, arguments []string) int {
	if len(arguments) == 0 {
		fmt.Fprintln(command.Stderr, "task requires a subcommand: create, list, get, context, delivery-check, issue-observe, issue-plan-check, pr-ci-observe, pr-checkout-inspect, pr-snapshot-check, plan, planner-review, build-goal-sequence, goal-progress, goal-criteria, export-goal-handoff, resume-goal-handoff, review-goal-next, draft-goal-next-batch, review-goal-continuation, start-reviewed-goal-continuation, goal-continuation-status, prepare-goal-next, goal-fanout-preview, start-goal-next, review-prepared-goal-worker-memory, start-goal-next-with-memory, replan-goal-sequence, next-preview, save-plan, plan-ready, plan-admission, prepare-reviewed-plan, run-reviewed-plan, progress, run, automate, continue, pause, resume, cancel, complete")
		return ExitUsage
	}
	switch arguments[0] {
	case "create":
		return command.taskCreate(ctx, arguments[1:])
	case "list":
		return command.taskList(ctx, arguments[1:])
	case "get":
		return command.taskGet(ctx, arguments[1:])
	case "delivery-check":
		return command.taskDeliveryCheck(ctx, arguments[1:])
	case "issue-plan-check":
		return command.taskIssuePlanCheck(ctx, arguments[1:])
	case "issue-observe":
		return command.taskIssueObserve(ctx, arguments[1:])
	case "pr-checkout-inspect":
		return command.taskPRCheckoutInspect(arguments[1:])
	case "pr-ci-observe":
		return command.taskPRCIObserve(ctx, arguments[1:])
	case "pr-snapshot-check":
		return command.taskPRSnapshotCheck(ctx, arguments[1:])
	case "context":
		return command.taskContext(ctx, arguments[1:])
	case "plan-admission", "prepare-reviewed-plan", "run-reviewed-plan":
		return command.taskReviewedExecution(ctx, arguments[0], arguments[1:])
	case "plan-ready":
		return command.taskPlanReady(ctx, arguments[1:])
	case "planner-review":
		return command.taskPlannerCandidate(ctx, arguments[1:])
	case "build-goal-sequence":
		return command.taskBuildGoalSequence(ctx, arguments[1:])
	case "export-goal-handoff", "resume-goal-handoff", "review-goal-next":
		return command.taskGoalHandoff(ctx, arguments[0], arguments[1:])
	case "draft-goal-next-batch":
		return command.taskDraftGoalNextBatch(ctx, arguments[1:])
	case "review-goal-continuation":
		return command.taskReviewGoalContinuation(ctx, arguments[1:])
	case "start-reviewed-goal-continuation":
		return command.taskStartReviewedGoalContinuation(ctx, arguments[1:])
	case "goal-continuation-status":
		return command.taskGoalContinuationStatus(ctx, arguments[1:])
	case "prepare-goal-next":
		return command.taskPrepareGoalNext(ctx, arguments[1:])
	case "goal-fanout-preview":
		return command.taskGoalFanoutPreview(ctx, arguments[1:])
	case "start-goal-next":
		return command.taskStartGoalNext(ctx, arguments[1:])
	case "review-prepared-goal-worker-memory":
		return command.taskReviewPreparedGoalWorkerMemory(ctx, arguments[1:])
	case "start-goal-next-with-memory":
		return command.taskStartGoalNextWithMemory(ctx, arguments[1:])
	case "replan-goal-sequence":
		return command.taskReplanGoalSequence(ctx, arguments[1:])
	case "goal-criteria":
		return command.taskGoalCriteria(ctx, arguments[1:])
	case "goal-progress":
		return command.taskGoalProgress(ctx, arguments[1:])
	case "next-preview":
		return command.taskNextPreview(ctx, arguments[1:])
	case "plan", "save-plan":
		return command.taskPlan(ctx, arguments[0], arguments[1:])
	case "run":
		return command.taskRun(ctx, arguments[1:])
	case "automate", "continue":
		return command.taskWorkflow(ctx, arguments[0], arguments[1:])
	case "progress", "pause", "resume", "cancel", "complete":
		return command.taskChange(ctx, arguments[0], arguments[1:])
	default:
		fmt.Fprintf(command.Stderr, "unknown task subcommand %q\n", arguments[0])
		return ExitUsage
	}
}

// taskScope 为持久任务复用统一工作区旗标。
func (command Command) taskScope(flags *appCommandFlags) (app.TaskScope, error) {
	configuration, err := command.loadAppConfiguration(flags)
	return app.TaskScope{Workspace: flags.workspace, StateDir: flags.stateDir, Config: configuration}, err
}

// taskRequestLimit 只在显式新授权时接受一个正十进制上限。冷恢复不能改写它。
func taskRequestLimit(flags *appCommandFlags) *uint64 {
	return modelRequestLimit(flags, "max-model-requests", "positive decimal limit shared by Worker, rework and Reviewer; counts logical model admissions, not HTTP retries; disables delegation")
}

// modelRequestLimit 只在各自的新授权入口接受一次正十进制逻辑请求数。
func modelRequestLimit(flags *appCommandFlags, name, help string) *uint64 {
	var limit uint64
	flags.Func(name, help, func(value string) error {
		n, err := strconv.ParseUint(value, 10, 64)
		if err != nil || n == 0 || limit != 0 {
			return errors.New("provide one positive model request limit")
		}
		limit = n
		return nil
	})
	return &limit
}

// taskCreate 保存用户提供的目标、验收条件和可选的结构化检查绑定。显式 Issue 来源仅供创建，不自动启动。
func (command Command) taskCreate(ctx context.Context, arguments []string) int {
	flags := command.appFlags("task create", "<goal> --accept <condition> [--accept <condition> ...] [--check <ids> ... | --coding] [--criterion-id <id> ...] [--autonomous [--rework-attempts <n>] [--max-model-requests <n>] | --issue-repository fxbin/cairn --issue-repository-id 1339594836 --issue <number> --issue-id <id> --issue-revision <sha256:...>]")
	var origin taskCreateSourceFlags
	origin.register(flags)
	maxRequests := taskRequestLimit(flags)
	autonomous := flags.Bool("autonomous", false, "create and start a persistent verification workflow")
	attempts := flags.Int("rework-attempts", 0, "explicit maximum automatic rework attempts")
	var acceptance stringListFlag
	var checks stringListFlag
	var criterionIDs stringListFlag
	useCoding := flags.Bool("coding", false, "bind acceptance to standard Coding checks (build/test/lint/diff) by position; requires verification commands with matching id in config")
	flags.Var(&acceptance, "accept", "acceptance condition (repeatable)")
	flags.Var(&checks, "check", "comma-separated verification check ids bound to the acceptance at the same position")
	flags.Var(&criterionIDs, "criterion-id", "stable criterion id at the same position (auto-generated when absent)")
	if !flags.parse(arguments, 1) {
		return ExitUsage
	}
	if len(acceptance) == 0 {
		flags.Usage()
		return ExitUsage
	}
	source, err := origin.source()
	if err != nil {
		fmt.Fprintln(command.Stderr, err)
		return ExitUsage
	}
	if source != nil && *autonomous {
		fmt.Fprintln(command.Stderr, "issue source cannot be combined with --autonomous")
		return ExitUsage
	}
	selectedChecks := []string(checks)
	if *useCoding {
		if len(checks) != 0 {
			fmt.Fprintln(command.Stderr, "acceptance error: --coding cannot be combined with --check")
			return ExitUsage
		}
		standard := app.CodingCheckIDs()
		if len(acceptance) > len(standard) {
			fmt.Fprintln(command.Stderr, "acceptance error: more criteria than standard Coding checks")
			return ExitUsage
		}
		selectedChecks = standard[:len(acceptance)]
	}
	criteria, err := buildAcceptanceCriteria(acceptance, selectedChecks, criterionIDs)
	if err != nil {
		fmt.Fprintln(command.Stderr, "acceptance error:", err)
		return ExitUsage
	}
	if !*autonomous && *maxRequests != 0 {
		fmt.Fprintln(command.Stderr, "--max-model-requests requires --autonomous")
		return ExitUsage
	}
	if *attempts < 0 || *attempts > app.MaxTaskWorkflowReworkAttempts || (!*autonomous && *attempts != 0) || (*autonomous && len(criteria) == 0) {
		fmt.Fprintln(command.Stderr, "autonomous task creation requires structured acceptance; rework attempts must be explicitly bounded")
		return ExitUsage
	}
	scope, err := command.taskScope(flags)
	if err != nil {
		fmt.Fprintln(command.Stderr, "configuration error:", err)
		return ExitUsage
	}
	if *maxRequests != 0 && scope.Config.Tools.DelegateAsync {
		fmt.Fprintln(command.Stderr, "--max-model-requests is incompatible with asynchronous delegation")
		return ExitUsage
	}
	definition := app.TaskDefinition{Goal: flags.Arg(0), Acceptance: acceptance, IssueSource: source}
	if len(criteria) != 0 {
		definition.Criteria = criteria
	}
	current, err := command.Service.CreateTask(ctx, scope, definition)
	if err == nil && *autonomous {
		view, startErr := command.Service.StartTaskWorkflow(ctx, scope, current.ID, app.TaskWorkflowOptions{
			Revision: current.Revision, ReworkAttempts: *attempts, MaxModelRequests: *maxRequests,
		})
		if view.ID == "" {
			return command.reportTask("task create", flags.jsonOutput, &current, nil, startErr)
		}
		return command.reportTaskExecution("task create", flags.jsonOutput, view, startErr)
	}
	return command.reportTask("task create", flags.jsonOutput, &current, nil, err)
}

// buildAcceptanceCriteria 把并列的 --accept/--check/--criterion-id 参数组装为
// 结构化合同。未提供任何 --check 时返回空切片，保持旧任务的自由文本兼容。
func buildAcceptanceCriteria(acceptance, checks, criterionIDs []string) ([]contract.AcceptanceCriterion, error) {
	if len(checks) == 0 {
		if len(criterionIDs) != 0 {
			return nil, errors.New("--criterion-id requires --check")
		}
		return nil, nil
	}
	if len(checks) != len(acceptance) {
		return nil, errors.New("--check count must match --accept count")
	}
	if len(criterionIDs) != 0 && len(criterionIDs) != len(acceptance) {
		return nil, errors.New("--criterion-id count must match --accept count")
	}
	criteria := make([]contract.AcceptanceCriterion, 0, len(acceptance))
	for index, statement := range acceptance {
		id := fmt.Sprintf("criterion-%d", index+1)
		if len(criterionIDs) != 0 {
			id = strings.TrimSpace(criterionIDs[index])
		}
		bound := strings.Split(checks[index], ",")
		for position, check := range bound {
			bound[position] = strings.TrimSpace(check)
		}
		criteria = append(criteria, contract.AcceptanceCriterion{ID: id, Statement: statement, Required: true, Checks: bound})
	}
	return criteria, nil
}

// taskGet 展示任务当前修订及持久分配的运行历史。
func (command Command) taskGet(ctx context.Context, arguments []string) int {
	flags := command.appFlags("task get", "<task-id> [--memory-status]")
	memoryStatus := flags.Bool("memory-status", false, "show memory eligibility and currently saved candidate for this task only; read-only")
	if !flags.parse(arguments, 1) {
		return ExitUsage
	}
	scope, err := command.taskScope(flags)
	if err != nil {
		fmt.Fprintln(command.Stderr, "configuration error:", err)
		return ExitUsage
	}
	if *memoryStatus {
		return command.taskMemoryStatus(ctx, scope, app.TaskID(flags.Arg(0)), flags.jsonOutput)
	}
	view, err := command.Service.GetTask(ctx, scope, app.TaskID(flags.Arg(0)))
	return command.reportTask("task get", flags.jsonOutput, nil, &view, err)
}

// taskList 读取当前工作区分页目录，JSON 模式输出单行 NDJSON。
func (command Command) taskList(ctx context.Context, arguments []string) int {
	flags := command.appFlags("task list", "[--limit <n>] [--cursor <cursor>]")
	limit := flags.Int("limit", 0, "page size (default 20, maximum 100)")
	cursor := flags.String("cursor", "", "next_cursor from the prior page")
	if !flags.parse(arguments, 0) {
		return ExitUsage
	}
	scope, err := command.taskScope(flags)
	if err != nil {
		fmt.Fprintln(command.Stderr, "configuration error:", err)
		return ExitUsage
	}
	page, err := command.Service.ListTasks(ctx, scope, app.TaskCatalogOptions{Limit: *limit, Cursor: *cursor})
	if err != nil {
		fmt.Fprintln(command.Stderr, "task list failed:", err)
		if errors.Is(err, app.ErrTaskCatalogRequest) {
			return ExitUsage
		}
		return exitFor(err)
	}
	if flags.jsonOutput {
		return command.writeJSONOutput("task list", page)
	}
	for _, item := range page.Tasks {
		if item.SourceState == contract.TaskFactBlocked {
			fmt.Fprintf(command.Stdout, "%s\t%s\t%s\n", item.ID, item.SourceState, item.Reason)
			continue
		}
		fmt.Fprintf(command.Stdout, "%s\t%s\tr%d\t%s\n", item.ID, item.State, item.Revision, item.Goal)
	}
	if page.NextCursor != "" {
		fmt.Fprintln(command.Stdout, "next cursor:", page.NextCursor)
	}
	return ExitOK
}

// taskContext 以只读方式输出任务上下文：--json 输出一行 NDJSON，默认输出交接摘要。
// 字段落 blocked 或 unknown 不算失败，投影本身就是产出；任务不存在与状态损坏分别映射
// 退出码。
func (command Command) taskContext(ctx context.Context, arguments []string) int {
	flags := command.appFlags("task context", "<task-id>")
	if !flags.parse(arguments, 1) {
		return ExitUsage
	}
	scope, err := command.taskScope(flags)
	if err != nil {
		fmt.Fprintln(command.Stderr, "configuration error:", err)
		return ExitUsage
	}
	taskContext, err := command.Service.TaskContext(ctx, scope, app.TaskID(flags.Arg(0)))
	if err != nil {
		if errors.Is(err, app.ErrTaskNotFound) {
			fmt.Fprintln(command.Stderr, "task not found:", flags.Arg(0))
			return ExitFailed
		}
		fmt.Fprintln(command.Stderr, "task context failed:", err)
		return exitFor(err)
	}
	if flags.jsonOutput {
		return command.writeJSONOutput("task context", taskContext)
	}
	fmt.Fprint(command.Stdout, contract.RenderTaskHandoff(taskContext))
	return ExitOK
}

// taskRun 使用显式分配标识及预期任务修订启动或查回同一请求。
func (command Command) taskRun(ctx context.Context, arguments []string) int {
	flags := command.appFlags("task run", "<task-id> --revision <n> --assignment <id> --session <id> [--previous-run <run-id>]")
	revision := flags.Uint64("revision", 0, "expected task revision")
	assignment := flags.String("assignment", "", "idempotent assignment identifier")
	session := flags.String("session", "", "session identifier")
	previous := flags.String("previous-run", "", "previous run within the session")
	if !flags.parse(arguments, 1) {
		return ExitUsage
	}
	if *revision == 0 || strings.TrimSpace(*assignment) == "" || strings.TrimSpace(*session) == "" {
		flags.Usage()
		return ExitUsage
	}
	scope, err := command.taskScope(flags)
	if err != nil {
		fmt.Fprintln(command.Stderr, "configuration error:", err)
		return ExitUsage
	}
	view, err := command.Service.RunTask(ctx, scope, app.TaskID(flags.Arg(0)), app.TaskRunOptions{
		Revision: *revision, AssignmentID: *assignment, SessionID: *session, PreviousRunID: domain.RunID(*previous),
	})
	return command.reportTask("task run", flags.jsonOutput, nil, &view, err)
}

// taskGoalScopeFlags 收集显式目标交接选项；任一旗标出现都不得回退到非目标命令。
type taskGoalScopeFlags struct {
	path, digest string
}

// register 为允许限定目标的动作登记交接文件和独立核对的清单摘要。
func (goal *taskGoalScopeFlags) register(flags *appCommandFlags) {
	flags.StringVar(&goal.path, "goal-handoff", "", "restrict the action to the current task in this goal handoff")
	flags.StringVar(&goal.digest, "sequence-digest", "", "exact independently reviewed goal sequence")
}

// selected 区分无旗标与显式空值，并要求原工作区及状态目录都显式给出。
func (goal taskGoalScopeFlags) selected(flags *appCommandFlags) (bool, bool) {
	var supplied bool
	flags.Visit(func(f *flag.Flag) {
		if f.Name == "goal-handoff" || f.Name == "sequence-digest" {
			supplied = true
		}
	})
	return supplied, !supplied || goal.path != "" && goal.digest != "" && flags.workspace != "" && flags.stateDir != ""
}

// taskWorkflow 通过任务门面启动或恢复同一个持久工作流。
func (command Command) taskWorkflow(ctx context.Context, action string, arguments []string) int {
	label := "task " + action
	signature := "<task-id>"
	var revision uint64
	var attempts int
	var maxRequests *uint64
	if action == "automate" {
		signature += " --revision <n> [--rework-attempts <n>] [--max-model-requests <n>]"
	} else {
		signature += " [--goal-handoff <file> --sequence-digest <digest> --workspace <path> --state-dir <path>]"
	}
	flags := command.appFlags(label, signature)
	var goal taskGoalScopeFlags
	if action == "automate" {
		flags.Uint64Var(&revision, "revision", 0, "expected task revision")
		maxRequests = taskRequestLimit(flags)
		flags.IntVar(&attempts, "rework-attempts", 0, "explicit maximum automatic rework attempts")
	} else {
		goal.register(flags)
	}
	if !flags.parse(arguments, 1) {
		return ExitUsage
	}
	goalScoped, valid := goal.selected(flags)
	if !valid || action == "automate" && (revision == 0 || attempts < 0 || attempts > app.MaxTaskWorkflowReworkAttempts) {
		flags.Usage()
		return ExitUsage
	}
	scope, err := command.taskScope(flags)
	if err != nil {
		fmt.Fprintln(command.Stderr, "configuration error:", err)
		return ExitUsage
	}
	id := app.TaskID(flags.Arg(0))
	var view app.TaskView
	if action == "automate" {
		view, err = command.Service.StartTaskWorkflow(ctx, scope, id, app.TaskWorkflowOptions{Revision: revision, ReworkAttempts: attempts, MaxModelRequests: *maxRequests})
	} else if goalScoped {
		raw, readErr := readBoundedCandidate(goal.path, app.GoalHandoffMaxBytes)
		if readErr != nil {
			fmt.Fprintln(command.Stderr, label+" failed:", readErr)
			return ExitUsage
		}
		view, err = command.Service.ContinueGoalTaskWorkflow(ctx, scope, id, raw, goal.digest, nil)
	} else {
		view, err = command.Service.ContinueTaskWorkflow(ctx, scope, id, nil)
	}
	return command.reportTaskExecution(label, flags.jsonOutput, view, err)
}

// reportTaskExecution 区分读取任务成功与自主执行的失败终态。
func (command Command) reportTaskExecution(label string, jsonOutput bool, view app.TaskView, err error) int {
	code := command.reportTask(label, jsonOutput, nil, &view, err)
	if code != ExitOK || view.Workflow == nil {
		return code
	}
	switch view.Workflow.FinishState {
	case "failed":
		return ExitFailed
	case "cancelled":
		return ExitCancelled
	default:
		return ExitOK
	}
}

// taskChange 提交绑定所见修订的状态迁移或进度替换。
func (command Command) taskChange(ctx context.Context, action string, arguments []string) int {
	label := "task " + action
	signature := "<task-id> --revision <n>"
	switch action {
	case "progress":
		signature += " [--summary <text>] [--remaining <item> ...]"
	case "complete":
		signature += " --run <run-id> [--goal-handoff <file> --sequence-digest <digest>]"
	}
	flags := command.appFlags(label, signature)
	revision := flags.Uint64("revision", 0, "expected task revision")
	var progress app.TaskProgress
	var remaining stringListFlag
	var run string
	var goal taskGoalScopeFlags
	if action == "progress" {
		flags.StringVar(&progress.Summary, "summary", "", "user-confirmed progress summary")
		flags.Var(&remaining, "remaining", "remaining item (repeatable, replaces the previous list)")
	}
	if action == "complete" {
		flags.StringVar(&run, "run", "", "latest run with trusted verification")
		goal.register(flags)
	}
	if !flags.parse(arguments, 1) {
		return ExitUsage
	}
	goalScoped, valid := goal.selected(flags)
	if !valid || *revision == 0 || (action == "complete" && strings.TrimSpace(run) == "") {
		flags.Usage()
		return ExitUsage
	}
	scope, err := command.taskScope(flags)
	if err != nil {
		fmt.Fprintln(command.Stderr, "configuration error:", err)
		return ExitUsage
	}
	id := app.TaskID(flags.Arg(0))
	var current app.Task
	switch action {
	case "progress":
		progress.Remaining = remaining
		current, err = command.Service.UpdateTaskProgress(ctx, scope, id, *revision, progress)
	case "pause":
		current, err = command.Service.PauseTask(ctx, scope, id, *revision)
	case "resume":
		current, err = command.Service.ResumeTask(ctx, scope, id, *revision)
	case "cancel":
		current, err = command.Service.CancelTask(ctx, scope, id, *revision)
	case "complete":
		if goalScoped {
			raw, readErr := readBoundedCandidate(goal.path, app.GoalHandoffMaxBytes)
			if readErr != nil {
				fmt.Fprintln(command.Stderr, label+" failed:", readErr)
				return ExitUsage
			}
			current, err = command.Service.CompleteGoalTask(ctx, scope, id, *revision, domain.RunID(run), raw, goal.digest)
		} else {
			current, err = command.Service.CompleteTask(ctx, scope, id, *revision, domain.RunID(run))
		}
	}
	return command.reportTask(label, flags.jsonOutput, &current, nil, err)
}

// reportTask 输出可用的持久记录，随后报告审批、对账或其他错误。
func (command Command) reportTask(label string, jsonOutput bool, current *app.Task, view *app.TaskView, err error) int {
	if view != nil {
		current = &view.Task
	}
	if current.ID != "" {
		if jsonOutput {
			var value any = current
			if view != nil {
				value = view
			}
			if code := command.writeJSONOutput(label, value); code != ExitOK {
				return code
			}
		} else {
			command.printTask(*current)
			if view != nil {
				if view.Workflow != nil {
					command.printTaskWorkflow(*view.Workflow)
				}
				for _, assignment := range view.Assignments {
					fmt.Fprintf(command.Stdout, "  assignment %s · run %s · session %s · %s\n",
						assignment.ID, assignment.RunID, assignment.SessionID, assignment.Phase)
				}
			}
		}
	}
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	return ExitOK
}

// printTaskWorkflow 展示阶段、逐标准结论及能回溯到 Journal 的 Run 标识。
func (command Command) printTaskWorkflow(view app.WorkflowStatusView) {
	fmt.Fprintf(command.Stdout, "workflow: %s · %s\n", view.WorkflowID, view.Phase)
	if view.FinishReason != "" {
		fmt.Fprintln(command.Stdout, "  reason:", view.FinishReason)
	}
	for _, step := range view.Steps {
		fmt.Fprintf(command.Stdout, "  %s · %s · %d attempt(s)\n", step.ID, step.State, len(step.Attempts))
	}
	if view.ResumeIndex >= 0 && view.ResumeIndex < len(view.Steps) {
		step := view.Steps[view.ResumeIndex].ID
		if pending := view.PendingApproval; pending != nil {
			fmt.Fprintf(command.Stdout, "  approval · step %s · seq %d · run %s · operation %s · fingerprint %s\n",
				step, view.Sequence, pending.RunID, pending.OperationID, pending.Fingerprint)
		}
		if pending := view.PendingReconcile; pending != nil {
			fmt.Fprintf(command.Stdout, "  reconcile · step %s · seq %d · run %s · operation %s\n", step, view.Sequence, pending.RunID, pending.OperationID)
		}
	}
	report := view.Verification
	if report == nil {
		return
	}
	fmt.Fprintln(command.Stdout, "verification:", report.Evaluation.Verdict)
	for _, criterion := range report.Evaluation.Criteria {
		fmt.Fprintf(command.Stdout, "  %s · %s", criterion.CriterionID, criterion.Verdict)
		if criterion.Reason != "" {
			fmt.Fprintf(command.Stdout, " · %s", criterion.Reason)
		}
		fmt.Fprintln(command.Stdout)
	}
	for _, entry := range report.Coverage.Entries {
		fmt.Fprintf(command.Stdout, "  coverage %s · %s\n", entry.ObjectID, entry.Status)
	}
	fmt.Fprintf(command.Stdout, "  evidence runs · worker %s · program %s · review %s\n", report.WorkerRunID, report.ProgramRunID, report.ReviewRunID)
	if view.TaskState == "active" && report.ReviewRunID != "" && report.Evaluation.Verdict == contract.VerdictPassed {
		fmt.Fprintln(command.Stdout, "  use the Review run ID for explicit task completion")
	}
}

// printTask 展示持久任务的目标、进度与已记录验收依据。
func (command Command) printTask(current app.Task) {
	fmt.Fprintf(command.Stdout, "task: %s\nstate: %s\nrevision: %d\ngoal: %s\n", current.ID, current.State, current.Revision, current.Definition.Goal)
	for _, item := range current.Definition.Acceptance {
		fmt.Fprintf(command.Stdout, "  acceptance: %s\n", item)
	}
	if current.Definition.AcceptanceDigest != "" {
		fmt.Fprintf(command.Stdout, "acceptance_digest: %s\n", current.Definition.AcceptanceDigest)
		for _, criterion := range current.Definition.Criteria {
			fmt.Fprintf(command.Stdout, "  criterion: %s required=%t checks=%s\n", criterion.ID, criterion.Required, strings.Join(criterion.Checks, ","))
		}
	}
	if current.Progress.Summary != "" {
		fmt.Fprintf(command.Stdout, "progress: %s\n", current.Progress.Summary)
	}
	for _, item := range current.Progress.Remaining {
		fmt.Fprintf(command.Stdout, "  remaining: %s\n", item)
	}
	if current.Completion != nil {
		fmt.Fprintf(command.Stdout, "completion: run %s seq %d %s\n", current.Completion.RunID, current.Completion.Sequence, current.Completion.EventHash)
	}
}
