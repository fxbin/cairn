// [INPUT]: 原已验收交接、唯一冻结子计划与独立请求限额，或原有界审阅包及操作者明确确认。
// [OUTPUT]: 单个可保存审阅 JSON、一次真实首启或原领取冷读；保留现有退出码。
// [POS]: 不调用模型生成计划、不重新选项、不代审批；未知只读原尝试，不建议补跑。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/canonicaljson"
)

// continuationFlag 仅接收操作者提供的一次非空选择，拒绝重复旗标的歧义。
func continuationFlag(flags *appCommandFlags, name, help string) *string {
	var selected string
	flags.Func(name, help, func(value string) error {
		if strings.TrimSpace(value) == "" || selected != "" {
			return errors.New("provide one nonempty explicit choice")
		}
		selected = value
		return nil
	})
	return &selected
}

// taskReviewGoalContinuation 输出原类型化审核包；stderr 显示同一任务合同与冻结计划供本机操作者审阅。
func (command Command) taskReviewGoalContinuation(ctx context.Context, args []string) int {
	const label = "task review-goal-continuation"
	flags := command.appFlags(label, "<accepted-handoff.json> --match-plan <task:task-revision:definition-revision> --max-model-requests <n> --workspace <path> --state-dir <path> [--config <path>]")
	planRaw := continuationFlag(flags, "match-plan", "one exact independently saved child task plan")
	limit := taskRequestLimit(flags)
	if !flags.parse(args, 1) {
		return ExitUsage
	}
	next, err := parseGoalPlanRef(strings.Split(*planRaw, ":"))
	if err != nil || *limit == 0 || flags.workspace == "" || flags.stateDir == "" {
		flags.Usage()
		return ExitUsage
	}
	accepted, err := readBoundedCandidate(flags.Arg(0), app.GoalHandoffMaxBytes)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return ExitUsage
	}
	scope, err := command.taskScope(flags)
	if err != nil {
		fmt.Fprintln(command.Stderr, "configuration error:", err)
		return ExitUsage
	}
	review, err := command.Service.ReviewGoalContinuationV1(ctx, scope, accepted, next, *limit)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	details, err := command.Service.ReadGoalContinuationPlanDetailsV1(ctx, scope, review)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	body, err := canonicaljson.Marshal(review)
	if err != nil || len(body)+1 > app.GoalContinuationReviewMaxBytes {
		fmt.Fprintln(command.Stderr, label+" failed: invalid or oversized review")
		return ExitFailed
	}
	// 展示确切内容而非只给摘要；stderr 不污染用于保存的 stdout 审阅 JSON。
	display, err := json.MarshalIndent(details, "", "  ")
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed: plan rendering failed")
		return ExitFailed
	}
	p := review.Next.Checkpoint
	if _, err = fmt.Fprintf(command.Stderr, "仅供审阅：目标 %q 修订 %d，下一项 %q，标准 %q；独立逻辑请求上限 %d（不含 HTTP 重试）。\n配置指纹 %s；审阅摘要 %s。\n原计划：\n%s\n未领取或执行；另行明确确认，不代表工具审批或人工验收。\n", p.GoalTaskID, p.GoalRevision, p.TaskID, p.CriterionID, review.Admission.MaxModelRequests, review.Admission.ConfigFingerprint, review.Digest, display); err != nil {
		return ExitFailed
	}
	return command.writeJSONOutput(label, review)
}

// readGoalContinuationReview 只读原有界包并通过 App 严格类型/指纹解析，不信任调用方重建的数据。
func readGoalContinuationReview(path string) (app.GoalContinuationReviewV1, error) {
	body, err := readBoundedCandidate(path, app.GoalContinuationReviewMaxBytes)
	if err != nil {
		return app.GoalContinuationReviewV1{}, err
	}
	return app.DecodeGoalContinuationReviewV1(body)
}

// taskStartReviewedGoalContinuation 记录调用者本次明确选择；不认证身份、不转移工具或验收授权、只调用 App 首启一次。
func (command Command) taskStartReviewedGoalContinuation(ctx context.Context, args []string) int {
	const label = "task start-reviewed-goal-continuation"
	flags := command.appFlags(label, "<review.json> --confirm-digest <sha256:...> --reason <explicit decision> [--accepted-at <UTC RFC3339Nano>] --workspace <path> --state-dir <path> [--config <path>] [--json]")
	digest := continuationFlag(flags, "confirm-digest", "exact independently reviewed digest")
	reason := continuationFlag(flags, "reason", "explicit operator decision; not tool or acceptance approval")
	acceptedAt := continuationFlag(flags, "accepted-at", "optional original explicit decision time in UTC; default now, expires after 15 minutes")
	if !flags.parse(args, 1) {
		return ExitUsage
	}
	if *digest == "" || *reason == "" || flags.workspace == "" || flags.stateDir == "" {
		flags.Usage()
		return ExitUsage
	}
	review, err := readGoalContinuationReview(flags.Arg(0))
	if err != nil || *digest != review.Digest {
		fmt.Fprintln(command.Stderr, label+" failed: exact original reviewed packet and digest required")
		return ExitUsage
	}
	var when time.Time
	if *acceptedAt != "" {
		when, err = time.Parse(time.RFC3339Nano, *acceptedAt)
		if err != nil || when.IsZero() || when.Location() != time.UTC || when.Format(time.RFC3339Nano) != *acceptedAt {
			fmt.Fprintln(command.Stderr, label+" failed: canonical UTC decision time required")
			return ExitUsage
		}
	}
	scope, err := command.taskScope(flags)
	if err != nil {
		fmt.Fprintln(command.Stderr, "configuration error:", err)
		return ExitUsage
	}
	if *acceptedAt == "" {
		when = time.Now().UTC()
	}
	view, err := command.Service.StartReviewedGoalContinuationV1(ctx, scope, review, app.GoalContinuationDecisionV1{ReviewDigest: *digest, AcceptedAt: when, Reason: *reason}, nil)
	code := command.reportTaskExecution(label, flags.jsonOutput, view, err)
	if code != ExitOK {
		fmt.Fprintln(command.Stderr, "仅使用同一 review.json 的 task goal-continuation-status 冷读原领取与任务；结果不确定时不得重试首启或改走旧首启。待审批时另行核对原审批节点。")
	}
	return code
}

// taskGoalContinuationStatus 冷读原领取及任务事实；缺失、不匹配或读取失败均不宣称可重新派发。
func (command Command) taskGoalContinuationStatus(ctx context.Context, args []string) int {
	const label = "task goal-continuation-status"
	flags := command.appFlags(label, "<review.json> --workspace <path> --state-dir <path> [--config <path>]")
	if !flags.parse(args, 1) {
		return ExitUsage
	}
	if flags.workspace == "" || flags.stateDir == "" {
		flags.Usage()
		return ExitUsage
	}
	review, err := readGoalContinuationReview(flags.Arg(0))
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed: invalid original review")
		return ExitUsage
	}
	scope, err := command.taskScope(flags)
	if err != nil {
		fmt.Fprintln(command.Stderr, "configuration error:", err)
		return ExitUsage
	}
	observation, err := command.Service.ReadGoalContinuationV1(ctx, scope, review)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		fmt.Fprintln(command.Stderr, "缺失、冲突或未知不表示首启安全可重试。")
		return exitFor(err)
	}
	if _, err := fmt.Fprintln(command.Stderr, "仅展示原领取与当前任务事实，不授权再次首启；未知只核对，待审批须另行处理原节点。"); err != nil {
		return ExitFailed
	}
	return command.writeJSONOutput(label, observation)
}
