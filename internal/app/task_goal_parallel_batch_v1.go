// [INPUT]: 显式私有固定夹具、同一未运行 Goal、两个已保存 V2 计划及各自配置。
// [OUTPUT]: 独立版本的双任务冻结审阅、规范清单交接、未准备草案冷读与唯一首项审阅。
// [POS]: 只核实际计划、标准、目标预条件及合成逻辑请求上限；不准备、批准、派发或捕获先前任务来源。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"unicode/utf8"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/capabilities/task"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/contract"
)

const (
	// 独立 Goal 清单版本，不替换 V2 Task 定义或原 V2 Goal 交接格式。
	GoalParallelBatchVersionV1      = 3
	GoalParallelBatchModeV1         = "task-parallel-batch-v1"
	goalParallelBatchDigestDomainV1 = "cairn.task.goal-parallel-batch.v1"
	goalParallelBatchTargetDomainV1 = "cairn.task.goal-parallel-batch-target.v1"
	goalParallelBatchBudgetBasisV1  = "synthetic_logical_model_requests"
)

// GoalParallelBatchScopeV1 的两份配置仅供本次内存核验；不得输出或写入审阅文件。
type GoalParallelBatchScopeV1 struct {
	Workspace string           `json:"-"`
	StateDir  string           `json:"-"`
	Configs   [2]config.Config `json:"-"`
}

type GoalParallelBatchTargetPinV1 struct {
	Path                        string `json:"path"`
	ExpectedBeforeSHA256        string `json:"expected_before_sha256"`
	ExpectedAfterSHA256         string `json:"expected_after_sha256"`
	ExpectedAfterBytes          uint64 `json:"expected_after_bytes"`
	CheckID                     string `json:"check_id"`
	VerificationArgumentsSHA256 string `json:"verification_arguments_sha256"`
}

// GoalParallelBatchPredecessorRuleV1 是未来须另行冷审的来源要求，不是实际来源、许可或提示正文。
type GoalParallelBatchPredecessorRuleV1 struct {
	SourceOrdinal int    `json:"source_ordinal"`
	Recipient     string `json:"recipient"`
	MaterialKind  string `json:"material_kind"`
	MaxBytes      uint64 `json:"max_bytes"`
}

type GoalParallelBatchItemV1 struct {
	TaskID            TaskID                              `json:"task_id"`
	CriterionID       string                              `json:"criterion_id"`
	Plan              TaskPlanReviewAnchor                `json:"plan"`
	Definition        WorkflowDefinitionRef               `json:"definition"`
	AcceptanceDigest  string                              `json:"acceptance_digest"`
	ConfigFingerprint string                              `json:"config_fingerprint"`
	NodeLimits        workflow.TaskParallelBudgetsV2      `json:"node_limits"`
	MaxModelRequests  uint64                              `json:"max_model_requests"`
	Target            GoalParallelBatchTargetPinV1        `json:"target"`
	TargetPinDigest   string                              `json:"target_pin_digest"`
	PredecessorRule   *GoalParallelBatchPredecessorRuleV1 `json:"predecessor_rule,omitempty"`
}

type GoalParallelBatchPlanV1 struct {
	Version                 int                       `json:"version"`
	Mode                    string                    `json:"mode"`
	TaskPlanMode            string                    `json:"task_plan_mode"`
	WorkspaceHash           string                    `json:"workspace_hash"`
	GoalTaskID              TaskID                    `json:"goal_task_id"`
	GoalRevision            uint64                    `json:"goal_revision"`
	GoalAcceptanceDigest    string                    `json:"goal_acceptance_digest"`
	Items                   []GoalParallelBatchItemV1 `json:"items"`
	BudgetBasis             string                    `json:"budget_basis"`
	MaxModelRequests        uint64                    `json:"max_model_requests"`
	AdmissionProbesIncluded bool                      `json:"admission_probes_included"`
}

type GoalParallelBatchReviewV1 struct {
	Plan       GoalParallelBatchPlanV1 `json:"plan"`
	Digest     string                  `json:"digest"`
	ReviewOnly bool                    `json:"review_only"`
}

type GoalParallelBatchHandoffV1 struct {
	Version    int                       `json:"version"`
	Mode       string                    `json:"mode"`
	Review     GoalParallelBatchReviewV1 `json:"review"`
	Checkpoint GoalNextTaskPreview       `json:"checkpoint"`
}

type GoalParallelBatchNextReviewV1 struct {
	BatchDigest            string                  `json:"batch_digest"`
	ExpectedAcceptedPrefix int                     `json:"expected_accepted_prefix"`
	Ordinal                int                     `json:"ordinal"`
	Item                   GoalParallelBatchItemV1 `json:"item"`
	ReviewOnly             bool                    `json:"review_only"`
}

type GoalParallelBatchDraftReadV1 struct {
	Handoff  GoalParallelBatchHandoffV1    `json:"handoff"`
	Progress GoalProgressView              `json:"progress"`
	Next     GoalParallelBatchNextReviewV1 `json:"next"`
}

func goalParallelBatchTargetV1(ordinal int) (path, line string, ok bool) {
	switch ordinal {
	case 1:
		return "answer.txt", "fixture-result", true
	case 2:
		return "answer-next.txt", "fixture-result-next", true
	default:
		return "", "", false
	}
}

// expectedGoalParallelBatchTargetPinV1 核对固定配置原命令字节，供未来实际宿主另行核对同一目标。
func expectedGoalParallelBatchTargetPinV1(ordinal int, cfg config.Config) (GoalParallelBatchTargetPinV1, error) {
	path, line, ok := goalParallelBatchTargetV1(ordinal)
	if !ok || len(cfg.Verification.Commands) != 1 || cfg.Verification.VolatilePaths == nil || len(cfg.Verification.VolatilePaths) != 0 || cfg.Verification.AutoAfterPatch {
		return GoalParallelBatchTargetPinV1{}, ErrTaskConflict
	}
	cmd := cfg.Verification.Commands[0]
	if cmd.ID != "check" || !slices.Equal(cmd.Argv, []string{"/usr/bin/grep", "-x", line, path}) || (cmd.CWD != "" && cmd.CWD != ".") || cmd.Timeout != "" || cmd.MaxOutputBytes != 0 || len(cmd.Env) != 0 {
		return GoalParallelBatchTargetPinV1{}, ErrTaskConflict
	}
	commands, err := verificationCommands(cfg.Verification)
	if err != nil || len(commands) != 1 || commands[0].ID != "check" {
		return GoalParallelBatchTargetPinV1{}, errors.Join(ErrTaskConflict, err)
	}
	content := []byte(line + "\n")
	return GoalParallelBatchTargetPinV1{Path: path, ExpectedBeforeSHA256: "absent", ExpectedAfterSHA256: taskParallelEvidenceDigestV2(content), ExpectedAfterBytes: uint64(len(content)), CheckID: "check", VerificationArgumentsSHA256: taskParallelEvidenceDigestV2(contract.RedactJSON(commands[0].Arguments))}, nil
}

// validateGoalParallelBatchConfigV1 复用原固定夹具配置装载器核对全部非目标字段。
// 只在审阅内存中用第二个固定验收命令比较等价安全配置；旧装载器和真实执行入口不变。
func validateGoalParallelBatchConfigV1(ordinal int, cfg config.Config) (GoalParallelBatchTargetPinV1, error) {
	pin, err := expectedGoalParallelBatchTargetPinV1(ordinal, cfg)
	if err != nil {
		return pin, err
	}
	p := cfg.Provider
	if !taskPlannerTextAllowed(p.Model) {
		return pin, ErrTaskConflict
	}
	raw, err := json.Marshal(map[string]any{
		"version": config.CurrentVersion, "preset": config.PresetCoding,
		"provider":     map[string]any{"id": contract.ProviderIDCustom, "admission": config.ProviderAdmissionRequired, "protocol": config.ProtocolOpenAIChatCompletions, "base_url": p.BaseURL, "model": p.Model, "api_key_env": taskParallelNoCredentialV2, "request_timeout": p.RequestTimeout, "capability": map[string]bool{"tool_calls": true, "streaming_usage": true}},
		"policy":       map[string]string{"write": "ask", "exec": "ask"},
		"verification": map[string]any{"volatile_paths": []string{}, "commands": []any{map[string]any{"id": "check", "argv": []string{"/usr/bin/grep", "-x", "fixture-result", "answer.txt"}, "cwd": cfg.Verification.Commands[0].CWD}}},
	})
	if err != nil {
		return pin, ErrTaskConflict
	}
	expected, err := config.LoadRuntimeHostFixtureJSON(raw)
	if err != nil {
		return pin, ErrTaskConflict
	}
	path, line, _ := goalParallelBatchTargetV1(ordinal)
	expected.Verification.Commands[0].Argv = []string{"/usr/bin/grep", "-x", line, path}
	if !reflect.DeepEqual(expected, cfg) {
		return pin, ErrTaskConflict
	}
	return pin, nil
}

func checkGoalParallelBatchTargetAbsentV1(scope TaskScope, pin GoalParallelBatchTargetPinV1) error {
	// 只核原规范私有工作区内两个固定叶路径；符号链接（含断链）也不属于不存在。
	_, err := os.Lstat(filepath.Join(scope.Workspace, pin.Path))
	if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%w: the fixed batch draft target must be absent", ErrTaskConflict)
	}
	return nil
}

func goalParallelBatchCheckpointV1(review GoalParallelBatchReviewV1) GoalNextTaskPreview {
	item := review.Plan.Items[0]
	return GoalNextTaskPreview{SequenceVersion: GoalParallelBatchVersionV1, SequenceDigest: review.Digest, AcceptedPrefix: 0, Total: 2, GoalTaskID: review.Plan.GoalTaskID, GoalRevision: review.Plan.GoalRevision, Status: goalNextReview, TaskID: item.TaskID, CriterionID: item.CriterionID, ReviewOnly: true}
}

func goalParallelBatchUnstartedV1(view TaskView) bool {
	return view.State == task.Active && view.Definition.IssueSource == nil && view.WorkflowBinding == nil && view.Workflow == nil && view.Completion == nil && len(view.Assignments) == 0
}

// PreviewGoalParallelBatchPlanV1 只从两个实际未绑定保存计划生成固定隔离草案。
// 在动态来源/执行合同接线前，不接纳已准备或已完成的 Task，也不宣告未来准入。
func (service Service) PreviewGoalParallelBatchPlanV1(ctx context.Context, input GoalParallelBatchScopeV1, goalID TaskID, revision uint64, items []GoalSequenceItem) (GoalParallelBatchReviewV1, error) {
	var empty GoalParallelBatchReviewV1
	if len(items) != 2 || revision == 0 || !taskPlannerTextAllowed(string(goalID)) || items[0].TaskID == items[1].TaskID || items[0].CriterionID == items[1].CriterionID {
		return empty, ErrTaskConflict
	}
	var scopes [2]TaskScope
	var pins [2]GoalParallelBatchTargetPinV1
	var hash string
	for i, cfg := range input.Configs {
		pin, err := validateGoalParallelBatchConfigV1(i+1, cfg)
		if err != nil {
			return empty, err
		}
		scope, h, err := taskParallelExecutionScopeV2(TaskScope{Workspace: input.Workspace, StateDir: input.StateDir, Config: cfg})
		if err != nil {
			return empty, err
		}
		if i == 0 {
			hash = h
		} else if hash != h || scope.Workspace != scopes[0].Workspace || scope.StateDir != scopes[0].StateDir {
			return empty, ErrTaskConflict
		}
		if err := checkGoalParallelBatchTargetAbsentV1(scope, pin); err != nil {
			return empty, err
		}
		scopes[i], pins[i] = scope, pin
	}
	goal, err := service.GetTask(ctx, scopes[0], goalID)
	if err != nil {
		return empty, err
	}
	if goal.Revision != revision || !goalParallelBatchUnstartedV1(goal) {
		return empty, ErrTaskConflict
	}
	acceptance, structured, err := goal.Definition.Contract()
	if err != nil || !structured || len(acceptance.Criteria) != 2 {
		return empty, ErrTaskConflict
	}
	declared := map[string]contract.AcceptanceCriterion{}
	for _, c := range acceptance.Criteria {
		declared[c.ID] = c
	}
	plan := GoalParallelBatchPlanV1{Version: GoalParallelBatchVersionV1, Mode: GoalParallelBatchModeV1, TaskPlanMode: workflow.TaskParallelPlanMode, WorkspaceHash: hash, GoalTaskID: goalID, GoalRevision: revision, GoalAcceptanceDigest: acceptance.Digest, Items: make([]GoalParallelBatchItemV1, 0, 2), BudgetBasis: goalParallelBatchBudgetBasisV1, AdmissionProbesIncluded: false}
	fixedCaps := workflow.TaskParallelBudgetsV2{ResearchA: 2, ResearchB: 2, Worker: 3, Review: 2}
	for i, item := range items {
		if item.TaskID == goalID || !taskPlannerTextAllowed(string(item.TaskID)) || item.TaskRevision == 0 || item.DefinitionRevision == 0 {
			return empty, ErrTaskConflict
		}
		criterion, found := declared[item.CriterionID]
		path, line, _ := goalParallelBatchTargetV1(i + 1)
		statement := fmt.Sprintf("%s contains exactly %s followed by one newline", path, line)
		if !found || !criterion.Required || criterion.Statement != statement || !slices.Equal(criterion.Checks, []string{"check"}) {
			return empty, ErrTaskConflict
		}
		view, err := service.GetTask(ctx, scopes[i], item.TaskID)
		if err != nil {
			return empty, err
		}
		if !goalParallelBatchUnstartedV1(view) || view.Revision != item.TaskRevision {
			return empty, ErrTaskConflict
		}
		child, structured, err := view.Definition.Contract()
		if err != nil || !structured || len(child.Criteria) != 1 || !child.Criteria[0].Required || child.Criteria[0].Statement != criterion.Statement || !slices.Equal(child.Criteria[0].Checks, []string{"check"}) {
			return empty, ErrTaskConflict
		}
		saved, ref, err := service.readSavedTaskParallelPlanV2(ctx, scopes[i], item.TaskID, item.TaskRevision, item.DefinitionRevision)
		if err != nil {
			return empty, err
		}
		if saved.Definition.ParallelBudgets == nil || *saved.Definition.ParallelBudgets != fixedCaps {
			return empty, ErrTaskConflict
		}
		caps := *saved.Definition.ParallelBudgets
		total, err := caps.TotalModelRequests()
		if err != nil || total != 9 || total != saved.Definition.MaxModelRequests || total > math.MaxUint64-plan.MaxModelRequests {
			return empty, ErrTaskConflict
		}
		anchor := TaskPlanReviewAnchor{TaskRevision: item.TaskRevision, DefinitionRevision: item.DefinitionRevision, Digest: saved.Digest}
		admission, err := service.checkTaskParallelGoalAdmissionV2(ctx, scopes[i], item.TaskID, anchor)
		if err != nil {
			return empty, err
		}
		if admission.Anchor != anchor || admission.Definition != ref || admission.MaxModelRequests != total || admission.ConfigFingerprint != scopes[i].Config.Fingerprint() {
			return empty, ErrTaskConflict
		}
		ref.Artifact.TruncatedPreview = ""
		targetDigest, err := canonicaljson.Fingerprint(goalParallelBatchTargetDomainV1, pins[i])
		if err != nil {
			return empty, err
		}
		row := GoalParallelBatchItemV1{TaskID: item.TaskID, CriterionID: item.CriterionID, Plan: anchor, Definition: ref, AcceptanceDigest: child.Digest, ConfigFingerprint: admission.ConfigFingerprint, NodeLimits: caps, MaxModelRequests: total, Target: pins[i], TargetPinDigest: targetDigest}
		if i == 1 {
			row.PredecessorRule = &GoalParallelBatchPredecessorRuleV1{SourceOrdinal: 1, Recipient: "research-a", MaterialKind: "accepted-workflow-report-summary-v1", MaxBytes: 4096}
		}
		plan.Items = append(plan.Items, row)
		plan.MaxModelRequests += total
	}
	if plan.MaxModelRequests != 18 || plan.Items[0].ConfigFingerprint == plan.Items[1].ConfigFingerprint || plan.Items[0].Definition.ID == plan.Items[1].Definition.ID || plan.Items[0].Target.Path == plan.Items[1].Target.Path {
		return empty, ErrTaskConflict
	}
	// 不授予许可的采样，返回前仍重核原 Goal、两计划的当前版本及目标不存在。
	latest, err := service.GetTask(ctx, scopes[0], goalID)
	if err != nil {
		return empty, err
	}
	if !goalParallelBatchUnstartedV1(latest) || latest.Revision != revision || latest.Definition.AcceptanceDigest != acceptance.Digest {
		return empty, ErrTaskConflict
	}
	for i, row := range plan.Items {
		p, ref, err := service.readSavedTaskParallelPlanV2(ctx, scopes[i], row.TaskID, row.Plan.TaskRevision, row.Plan.DefinitionRevision)
		if err != nil {
			return empty, err
		}
		ref.Artifact.TruncatedPreview = ""
		if p.Digest != row.Plan.Digest || ref != row.Definition {
			return empty, ErrTaskConflict
		}
		if err := checkGoalParallelBatchTargetAbsentV1(scopes[i], pins[i]); err != nil {
			return empty, err
		}
	}
	digest, err := canonicaljson.Fingerprint(goalParallelBatchDigestDomainV1, plan)
	if err != nil {
		return empty, err
	}
	return GoalParallelBatchReviewV1{Plan: plan, Digest: digest, ReviewOnly: true}, nil
}

// decodeGoalParallelBatchJSONV1 拒重复键、别名、未知字段、缺省字段及非规范数字；允许对象顺序和空白。
func decodeGoalParallelBatchJSONV1(raw []byte, out any) error {
	if len(raw) == 0 || len(raw) > GoalHandoffMaxBytes || !utf8.Valid(raw) {
		return ErrTaskConflict
	}
	canonical, err := canonicaljson.Marshal(json.RawMessage(raw))
	if err != nil || json.Unmarshal(canonical, out) != nil {
		return ErrTaskConflict
	}
	exact, err := canonicaljson.Marshal(out)
	if err != nil || !bytes.Equal(exact, canonical) {
		return ErrTaskConflict
	}
	return nil
}

func (service Service) verifyGoalParallelBatchReviewV1(ctx context.Context, scope GoalParallelBatchScopeV1, review GoalParallelBatchReviewV1) (GoalParallelBatchReviewV1, error) {
	if !review.ReviewOnly || !validIssueDigest(review.Digest) || review.Plan.Version != GoalParallelBatchVersionV1 || review.Plan.Mode != GoalParallelBatchModeV1 || len(review.Plan.Items) != 2 {
		return GoalParallelBatchReviewV1{}, ErrTaskConflict
	}
	items := make([]GoalSequenceItem, 0, 2)
	for _, row := range review.Plan.Items {
		items = append(items, GoalSequenceItem{TaskID: row.TaskID, CriterionID: row.CriterionID, TaskRevision: row.Plan.TaskRevision, DefinitionRevision: row.Plan.DefinitionRevision})
	}
	actual, err := service.PreviewGoalParallelBatchPlanV1(ctx, scope, review.Plan.GoalTaskID, review.Plan.GoalRevision, items)
	if err != nil {
		return GoalParallelBatchReviewV1{}, err
	}
	if !reflect.DeepEqual(actual, review) {
		return GoalParallelBatchReviewV1{}, ErrTaskConflict
	}
	return actual, nil
}

// ExportGoalParallelBatchHandoffV1 冷审原版本和全量审阅选择，生成仅未准备草案交接。
func (service Service) ExportGoalParallelBatchHandoffV1(ctx context.Context, scope GoalParallelBatchScopeV1, raw []byte) (GoalParallelBatchHandoffV1, error) {
	var review GoalParallelBatchReviewV1
	if len(raw) > TaskPlannerCandidateMaxBytes || decodeGoalParallelBatchJSONV1(raw, &review) != nil {
		return GoalParallelBatchHandoffV1{}, ErrTaskConflict
	}
	actual, err := service.verifyGoalParallelBatchReviewV1(ctx, scope, review)
	if err != nil {
		return GoalParallelBatchHandoffV1{}, err
	}
	return GoalParallelBatchHandoffV1{Version: GoalParallelBatchVersionV1, Mode: GoalParallelBatchModeV1, Review: actual, Checkpoint: goalParallelBatchCheckpointV1(actual)}, nil
}

// ReadGoalParallelBatchHandoffV1 首阶段只支持 0/2 的真实未准备草案；后继实际来源和执行仍未接线。
func (service Service) ReadGoalParallelBatchHandoffV1(ctx context.Context, scope GoalParallelBatchScopeV1, raw []byte) (GoalParallelBatchDraftReadV1, error) {
	var h GoalParallelBatchHandoffV1
	if decodeGoalParallelBatchJSONV1(raw, &h) != nil || h.Version != GoalParallelBatchVersionV1 || h.Mode != GoalParallelBatchModeV1 {
		return GoalParallelBatchDraftReadV1{}, ErrTaskConflict
	}
	actual, err := service.verifyGoalParallelBatchReviewV1(ctx, scope, h.Review)
	if err != nil {
		return GoalParallelBatchDraftReadV1{}, err
	}
	next := goalParallelBatchCheckpointV1(actual)
	if h.Checkpoint != next {
		return GoalParallelBatchDraftReadV1{}, ErrTaskConflict
	}
	progress := GoalProgressView{Preview: next, Items: []GoalProgressItem{{Position: 1, TaskID: actual.Plan.Items[0].TaskID, CriterionID: actual.Plan.Items[0].CriterionID, Status: goalNextReview}, {Position: 2, TaskID: actual.Plan.Items[1].TaskID, CriterionID: actual.Plan.Items[1].CriterionID, Status: "not_evaluated"}}}
	return GoalParallelBatchDraftReadV1{Handoff: h, Progress: progress, Next: GoalParallelBatchNextReviewV1{BatchDigest: actual.Digest, ExpectedAcceptedPrefix: 0, Ordinal: 1, Item: actual.Plan.Items[0], ReviewOnly: true}}, nil
}

// ReviewGoalParallelBatchNextV1 只能明确预审当前首项；第二项尚无已验收前序，不返回实际来源或权限。
func (service Service) ReviewGoalParallelBatchNextV1(ctx context.Context, scope GoalParallelBatchScopeV1, raw []byte, requested TaskID) (GoalParallelBatchNextReviewV1, error) {
	read, err := service.ReadGoalParallelBatchHandoffV1(ctx, scope, raw)
	if err != nil {
		return GoalParallelBatchNextReviewV1{}, err
	}
	if requested == "" || requested != read.Next.Item.TaskID {
		return GoalParallelBatchNextReviewV1{}, ErrTaskConflict
	}
	return read.Next, nil
}
