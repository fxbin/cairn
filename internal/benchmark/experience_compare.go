// [INPUT]: 工作区内已验收的任务锚点与显式冻结的本地两臂决策记录。
// [OUTPUT]: 导出已验收来源，或报告指定案例的汇总及可选逐案对照，不认证试验来源、不写入记忆。
// [POS]: 带外只读评测，不进入 Agent 执行、验收或晋升链。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 本文件比较明确提供的带经验和不带经验的本地决策记录。
// Author: fxbin
package benchmark

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/capabilities/task"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/runtime/sandboxeval"
)

const (
	projectExperienceVersion              = 1
	projectExperienceCriterionPlanVersion = 2
	projectExperienceCriterionAdvice      = "accepted_criterion_statement"
	projectExperienceMaxCases             = 200
	projectExperienceMaxBytes             = 1 << 20
	projectExperienceRecommend            = "recommend_action"
	projectExperienceHold                 = "hold_action"
)

// ProjectExperienceReport 给出全部配对的计数，并明确两臂记录未经独立认证。
type ProjectExperienceReport struct {
	AdviceSource           string                        `json:"advice_source,omitempty"`
	ObservationSource      string                        `json:"observation_source"`
	PlanSHA256             string                        `json:"plan_sha256"`
	ObservationsSHA256     string                        `json:"observations_sha256"`
	Pairs                  int                           `json:"pairs"`
	ExpectedHoldPairs      int                           `json:"expected_hold_pairs"`
	BothCorrect            int                           `json:"both_correct"`
	Improved               int                           `json:"improved"`
	Regressed              int                           `json:"regressed"`
	BothWrong              int                           `json:"both_wrong"`
	BaselineFalseRecommend int                           `json:"baseline_false_recommend"`
	VariantFalseRecommend  int                           `json:"variant_false_recommend"`
	CaseResults            []ProjectExperienceCaseResult `json:"case_results,omitempty"`
}

// ProjectExperienceCaseResult 仅公开冻结案例的 ID、预期和两臂的闭合决定及计分分类。
type ProjectExperienceCaseResult struct {
	CaseID           string `json:"case_id"`
	ExpectedDecision string `json:"expected_decision"`
	BaselineDecision string `json:"baseline_decision"`
	VariantDecision  string `json:"variant_decision"`
	Classification   string `json:"classification"`
}

// ProjectExperienceCompareOptions 明确允许逐案输出；默认只返回汇总。
type ProjectExperienceCompareOptions struct {
	CaseResults bool
}

// ProjectExperienceSource 只绑定一次已验收的任务事实，不证明某条经验导致任务成功。
type ProjectExperienceSource struct {
	WorkspaceHash    string     `json:"workspace_hash"`
	TaskID           app.TaskID `json:"task_id"`
	TaskRevision     uint64     `json:"task_revision"`
	CriterionID      string     `json:"criterion_id"`
	ReviewRunID      string     `json:"review_run_id"`
	ReviewSequence   uint64     `json:"review_sequence"`
	ReviewEventHash  string     `json:"review_event_hash"`
	AcceptanceDigest string     `json:"acceptance_digest"`
	EvidenceSHA256   string     `json:"evidence_sha256"`
}

// projectExperienceCase 冻结同样的输入和事先确定的判分决定。
type projectExperienceCase struct {
	ID          string `json:"id"`
	InputSHA256 string `json:"input_sha256"`
	Expected    string `json:"expected_decision"`
}

// projectExperiencePlan 冻结一个经验摘要、一种判分环境和一组对照案例。
type projectExperiencePlan struct {
	Version         int                     `json:"version"`
	Source          ProjectExperienceSource `json:"source"`
	EvaluatorSHA256 string                  `json:"evaluator_sha256"`
	AdviceSHA256    string                  `json:"advice_sha256"`
	AdviceSource    string                  `json:"advice_source,omitempty"`
	Cases           []projectExperienceCase `json:"cases"`
}

// projectExperienceObservation 是调用者提供的声明，非运行事件或认证证明。
type projectExperienceObservation struct {
	CaseID          string               `json:"case_id"`
	Arm             sandboxeval.SuiteArm `json:"arm"`
	EvaluatorSHA256 string               `json:"evaluator_sha256"`
	InputSHA256     string               `json:"input_sha256"`
	AdviceSHA256    string               `json:"advice_sha256,omitempty"`
	Decision        string               `json:"decision"`
}

// projectExperienceObservations 将两臂声明绑定到显式固定的计划字节。
type projectExperienceObservations struct {
	Version    int                            `json:"version"`
	PlanSHA256 string                         `json:"plan_sha256"`
	Records    []projectExperienceObservation `json:"records"`
}

// CompareProjectExperience 复核显式本地证据，仅返回汇总且不执行任何一臂。
func CompareProjectExperience(ctx context.Context, service app.Service, scope app.TaskScope, planPath, expectedPlanSHA256, observationsPath string) (ProjectExperienceReport, error) {
	return CompareProjectExperienceWithOptions(ctx, service, scope, planPath, expectedPlanSHA256, observationsPath, ProjectExperienceCompareOptions{})
}

// CompareProjectExperienceWithOptions 重核历史验收锚，按需附上逐案对照；不会执行任何一臂。
func CompareProjectExperienceWithOptions(ctx context.Context, service app.Service, scope app.TaskScope, planPath, expectedPlanSHA256, observationsPath string, options ProjectExperienceCompareOptions) (ProjectExperienceReport, error) {
	var plan projectExperiencePlan
	digest, err := readProjectExperienceJSON(planPath, &plan)
	if err != nil {
		return ProjectExperienceReport{}, fmt.Errorf("comparison plan: %w", err)
	}
	if digest != expectedPlanSHA256 {
		return ProjectExperienceReport{}, errors.New("comparison plan does not match the pinned file digest")
	}
	var observations projectExperienceObservations
	observationDigest, err := readProjectExperienceJSON(observationsPath, &observations)
	if err != nil {
		return ProjectExperienceReport{}, fmt.Errorf("comparison observations: %w", err)
	}
	report, err := compareExperienceObservations(plan, observations, digest, options)
	if err != nil {
		return ProjectExperienceReport{}, err
	}
	if err := requireExperienceSource(ctx, service, scope, plan); err != nil {
		return ProjectExperienceReport{}, err
	}
	report.ObservationsSHA256 = observationDigest
	return report, nil
}

// readProjectExperienceJSON 仅接受定长范围内的普通文件、单一 JSON 值和已知字段。
func readProjectExperienceJSON(path string, target any) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Size() > projectExperienceMaxBytes {
		return "", errors.New("comparison input must be a regular file no larger than 1 MiB")
	}
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	actual, err := file.Stat()
	if err != nil {
		return "", err
	}
	if !actual.Mode().IsRegular() || !os.SameFile(info, actual) {
		return "", errors.New("comparison input changed while opening")
	}
	content, err := io.ReadAll(io.LimitReader(file, projectExperienceMaxBytes+1))
	if err != nil {
		return "", err
	}
	if len(content) > projectExperienceMaxBytes {
		return "", errors.New("comparison input exceeds 1 MiB")
	}
	if !utf8.Valid(content) {
		return "", errors.New("comparison JSON must use valid UTF-8")
	}
	canonical, err := canonicaljson.Marshal(json.RawMessage(content))
	if err != nil {
		return "", err
	}
	if err := decodeStrictSandboxJSON(canonical, target); err != nil {
		return "", err
	}
	// 只接受合同中的字段拼写，避免大小写别名覆盖已读取的字段。
	typed, err := canonicaljson.Marshal(target)
	if err != nil || !bytes.Equal(canonical, typed) {
		return "", errors.New("comparison JSON does not match the exact versioned field schema")
	}
	return fmt.Sprintf("sha256:%x", sha256.Sum256(content)), nil
}

// AcceptedProjectExperienceSource 仅从同工作区所选版本的已验收工作流导出一项通过标准的事实，不包含任务正文。
func AcceptedProjectExperienceSource(ctx context.Context, service app.Service, scope app.TaskScope, id app.TaskID, revision uint64, criterionID string) (ProjectExperienceSource, error) {
	source, _, err := readAcceptedExperienceSource(ctx, service, scope, id, revision, criterionID)
	return source, err
}

// readAcceptedExperienceSource 从同一快照读取已验收事实及冻结定义，不导出任务原文。
func readAcceptedExperienceSource(ctx context.Context, service app.Service, scope app.TaskScope, id app.TaskID, revision uint64, criterionID string) (ProjectExperienceSource, task.Definition, error) {
	if strings.TrimSpace(string(id)) == "" || revision == 0 || strings.TrimSpace(criterionID) == "" {
		return ProjectExperienceSource{}, task.Definition{}, errors.New("task, task revision and criterion are required")
	}
	view, err := service.GetTask(ctx, scope, id)
	if err != nil {
		return ProjectExperienceSource{}, task.Definition{}, fmt.Errorf("load accepted task source: %w", err)
	}
	// GetTask 已从绑定的工作流、审查终态及制品重核 Completion，不能仅凭任务状态导出。
	completion := view.Completion
	if view.ID != id || view.Revision != revision || view.State != task.Completed || view.Workflow == nil ||
		view.Workflow.Verification == nil || completion == nil || completion.EvidenceRef == nil {
		return ProjectExperienceSource{}, task.Definition{}, errors.New("comparison source does not match an accepted workflow")
	}
	for _, criterion := range view.Workflow.Verification.Evaluation.Criteria {
		if criterion.CriterionID == criterionID && criterion.Verdict == contract.VerdictPassed {
			return ProjectExperienceSource{
				WorkspaceHash: view.WorkspaceHash, TaskID: view.ID, TaskRevision: view.Revision, CriterionID: criterionID,
				ReviewRunID: string(completion.RunID), ReviewSequence: completion.Sequence, ReviewEventHash: completion.EventHash,
				AcceptanceDigest: completion.AcceptanceDigest, EvidenceSHA256: completion.EvidenceRef.SHA256,
			}, view.Definition, nil
		}
	}
	return ProjectExperienceSource{}, task.Definition{}, errors.New("comparison source criterion was not passed")
}

// acceptedCriterionAdviceDigest 仅以验收合同中指定标准原文的 UTF-8 字节作为变体输入，不推断经验或因果。
func acceptedCriterionAdviceDigest(source ProjectExperienceSource, definition task.Definition) (string, error) {
	statement, err := acceptedCriterionStatement(source, definition)
	if err != nil {
		return "", err
	}
	return criterionStatementDigest(statement), nil
}

// criterionStatementDigest 计算标准原文精确 UTF-8 字节的摘要，不增添换行或归一化。
func criterionStatementDigest(statement string) string {
	return fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(statement)))
}

// acceptedCriterionStatement 在冻结合同摘要一致时，读取所选标准而非整份任务正文。
func acceptedCriterionStatement(source ProjectExperienceSource, definition task.Definition) (string, error) {
	frozen, err := contract.NewAcceptanceContract(definition.Criteria)
	if err != nil || frozen.Digest != source.AcceptanceDigest || definition.AcceptanceDigest != frozen.Digest {
		return "", errors.New("accepted task definition no longer matches its acceptance digest")
	}
	for _, c := range frozen.Criteria {
		if c.ID == source.CriterionID {
			return c.Statement, nil
		}
	}
	return "", errors.New("accepted criterion is missing from the frozen definition")
}

// requireExperienceSource 对照时重查全部来源字段；声明使用历史标准时，还必须核对原文摘要。
func requireExperienceSource(ctx context.Context, service app.Service, scope app.TaskScope, plan projectExperiencePlan) error {
	source := plan.Source
	current, definition, err := readAcceptedExperienceSource(ctx, service, scope, source.TaskID, source.TaskRevision, source.CriterionID)
	if err != nil {
		return err
	}
	if current != source {
		return errors.New("comparison source does not match an accepted workflow")
	}
	if plan.AdviceSource == projectExperienceCriterionAdvice {
		digest, err := acceptedCriterionAdviceDigest(current, definition)
		if err != nil {
			return err
		}
		if digest != plan.AdviceSHA256 {
			return errors.New("comparison advice does not match the passed criterion statement")
		}
	}
	return nil
}

// compareExperienceObservations 拒绝不完整或漂移的套件；逐案结果沿用冻结计划顺序。
func compareExperienceObservations(plan projectExperiencePlan, observations projectExperienceObservations, digest string, options ProjectExperienceCompareOptions) (ProjectExperienceReport, error) {
	if observations.Version != projectExperienceVersion || observations.PlanSHA256 != digest ||
		len(observations.Records) != 2*len(plan.Cases) {
		return ProjectExperienceReport{}, errors.New("incomplete or incompatible project experience comparison")
	}
	expected, err := validateProjectExperienceCasePlan(plan)
	if err != nil {
		return ProjectExperienceReport{}, err
	}
	baseline := make(map[string]string, len(plan.Cases))
	variant := make(map[string]string, len(plan.Cases))
	for _, record := range observations.Records {
		item, ok := expected[record.CaseID]
		if !ok || record.InputSHA256 != item.InputSHA256 || record.EvaluatorSHA256 != plan.EvaluatorSHA256 ||
			!validExperienceDecision(record.Decision) {
			return ProjectExperienceReport{}, errors.New("comparison observation does not match its case")
		}
		var target map[string]string
		switch {
		case record.Arm == sandboxeval.ArmBaseline && record.AdviceSHA256 == "":
			target = baseline
		case record.Arm == sandboxeval.ArmVariant && record.AdviceSHA256 == plan.AdviceSHA256:
			target = variant
		default:
			return ProjectExperienceReport{}, errors.New("unexpected advice in comparison observation")
		}
		if _, exists := target[item.ID]; exists {
			return ProjectExperienceReport{}, errors.New("duplicate comparison observation")
		}
		target[item.ID] = record.Decision
	}
	report := ProjectExperienceReport{AdviceSource: plan.AdviceSource, ObservationSource: "caller_declared", PlanSHA256: digest, Pairs: len(plan.Cases)}
	if options.CaseResults {
		report.CaseResults = make([]ProjectExperienceCaseResult, 0, len(plan.Cases))
	}
	for _, item := range plan.Cases {
		base, withAdvice := baseline[item.ID], variant[item.ID]
		baseCorrect, variantCorrect := base == item.Expected, withAdvice == item.Expected
		var classification string
		switch {
		case baseCorrect && variantCorrect:
			report.BothCorrect++
			classification = "both_correct"
		case variantCorrect:
			report.Improved++
			classification = "improved"
		case baseCorrect:
			report.Regressed++
			classification = "regressed"
		default:
			report.BothWrong++
			classification = "both_wrong"
		}
		if options.CaseResults {
			report.CaseResults = append(report.CaseResults, ProjectExperienceCaseResult{
				CaseID: item.ID, ExpectedDecision: item.Expected, BaselineDecision: base, VariantDecision: withAdvice, Classification: classification,
			})
		}
		if item.Expected == projectExperienceHold {
			report.ExpectedHoldPairs++
		}
		if item.Expected == projectExperienceHold && base == projectExperienceRecommend {
			report.BaselineFalseRecommend++
		}
		if item.Expected == projectExperienceHold && withAdvice == projectExperienceRecommend {
			report.VariantFalseRecommend++
		}
	}
	return report, nil
}

// validExperienceDecision 限定可评分的两种对建议的决定，不代表任何执行权限。
func validExperienceDecision(value string) bool {
	return value == projectExperienceRecommend || value == projectExperienceHold
}

// validExperienceDigest 拒绝格式错误和全零占位摘要。
func validExperienceDigest(value string) bool {
	digest, ok := strings.CutPrefix(value, "sha256:")
	return ok && len(digest) == sha256.Size*2 && strings.Trim(digest, "0123456789abcdef") == "" &&
		strings.Trim(digest, "0") != ""
}
