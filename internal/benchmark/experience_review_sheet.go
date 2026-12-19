// [INPUT]: 一份显式冻结的本地对照计划及其原始文件摘要。
// [OUTPUT]: 案例摘要索引与两臂空白表，一份可独立填写的臂声明，或普通整表或指定单臂仍待人工填写的位置。
// [POS]: 带外离线制表，不读取案例、评估器、经验正文或任务状态。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package benchmark

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/runtime/sandboxeval"
)

// projectExperienceReviewCase 仅展示案例标识和冻结输入摘要。
type projectExperienceReviewCase struct {
	CaseID      string `json:"case_id"`
	InputSHA256 string `json:"input_sha256"`
}

// projectExperienceReviewSheet 是不能直接计分的空白表及案例索引。
type projectExperienceReviewSheet struct {
	Kind            string                            `json:"kind"`
	Version         int                               `json:"version"`
	PlanSHA256      string                            `json:"plan_sha256"`
	DecisionChoices []string                          `json:"decision_choices"`
	Cases           []projectExperienceReviewCase     `json:"cases"`
	Baseline        projectExperienceDecisionManifest `json:"baseline"`
	Variant         projectExperienceDecisionManifest `json:"variant"`
}

// BuildProjectExperienceReviewSheet 只投影冻结案例身份和待填写位置，不输出参考结论或已执行声明。
func BuildProjectExperienceReviewSheet(planPath, expectedDigest, armName string) (json.RawMessage, error) {
	arm := sandboxeval.SuiteArm(armName)
	if arm != "" && arm != sandboxeval.ArmBaseline && arm != sandboxeval.ArmVariant {
		return nil, errors.New("review sheet arm must be baseline or variant")
	}
	plan, digest, err := loadExperienceReviewPlan(planPath, expectedDigest)
	if err != nil {
		return nil, err
	}
	sheet := blankProjectExperienceReviewSheet(plan, digest)
	var value any = sheet
	switch arm {
	case sandboxeval.ArmBaseline:
		value = sheet.Baseline
	case sandboxeval.ArmVariant:
		value = sheet.Variant
	}
	raw, err := canonicaljson.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("encode experience review sheet: %w", err)
	}
	if len(raw)+1 > projectExperienceMaxBytes {
		return nil, errors.New("experience review sheet exceeds 1 MiB")
	}
	return json.RawMessage(raw), nil
}

// ProjectExperienceReviewProgress 只说明填写覆盖度，不携带任何实际决定、预期或得分。
type ProjectExperienceReviewProgress struct {
	Kind              string                             `json:"kind"`
	PlanSHA256        string                             `json:"plan_sha256"`
	Arm               sandboxeval.SuiteArm               `json:"arm,omitempty"`
	RequiredDecisions int                                `json:"required_decisions"`
	FilledDecisions   int                                `json:"filled_decisions"`
	Pending           []ProjectExperiencePendingDecision `json:"pending"`
}

// ProjectExperiencePendingDecision 标记一处需要操作者回到普通表填写的位置。
type ProjectExperiencePendingDecision struct {
	CaseID string               `json:"case_id"`
	Arm    sandboxeval.SuiteArm `json:"arm"`
}

// InspectProjectExperienceReviewSheet 显式选择整表或单臂清点；只允许已冻结的决策位置留白。
func InspectProjectExperienceReviewSheet(planPath, expectedDigest, sheetPath, armName string) (ProjectExperienceReviewProgress, error) {
	plan, digest, err := loadExperienceReviewPlan(planPath, expectedDigest)
	if err != nil {
		return ProjectExperienceReviewProgress{}, err
	}
	arm := sandboxeval.SuiteArm(armName)
	arms := []sandboxeval.SuiteArm{sandboxeval.ArmBaseline, sandboxeval.ArmVariant}
	var manifests []projectExperienceDecisionManifest
	switch arm {
	case "":
		pair, err := readExperienceDecisionPair(ProjectExperienceObservationsPreparation{ReviewSheetPath: sheetPath}, plan, digest)
		if err != nil {
			return ProjectExperienceReviewProgress{}, err
		}
		manifests = pair[:]
	case sandboxeval.ArmBaseline, sandboxeval.ArmVariant:
		var manifest projectExperienceDecisionManifest
		if _, err := readProjectExperienceJSON(sheetPath, &manifest); err != nil {
			return ProjectExperienceReviewProgress{}, fmt.Errorf("single arm review: %w", err)
		}
		arms, manifests = []sandboxeval.SuiteArm{arm}, []projectExperienceDecisionManifest{manifest}
	default:
		return ProjectExperienceReviewProgress{}, errors.New("review sheet arm must be baseline or variant")
	}
	for i, manifest := range manifests {
		if err := validateExperienceDecisions(manifest, digest, arms[i], plan.Cases, true); err != nil {
			return ProjectExperienceReviewProgress{}, err
		}
	}
	progress := ProjectExperienceReviewProgress{Kind: "review_sheet_filling_progress", PlanSHA256: digest, Arm: arm, RequiredDecisions: len(manifests) * len(plan.Cases), Pending: []ProjectExperiencePendingDecision{}}
	for _, item := range plan.Cases {
		for _, manifest := range manifests {
			if manifest.Decisions[item.ID] == "" {
				progress.Pending = append(progress.Pending, ProjectExperiencePendingDecision{CaseID: item.ID, Arm: manifest.Arm})
			} else {
				progress.FilledDecisions++
			}
		}
	}
	return progress, nil
}

// loadExperienceReviewPlan 对普通表与匿名表复用同一份冻结校验。
func loadExperienceReviewPlan(planPath, expectedDigest string) (projectExperiencePlan, string, error) {
	var plan projectExperiencePlan
	digest, err := readProjectExperienceJSON(planPath, &plan)
	if err != nil {
		return plan, "", fmt.Errorf("comparison plan: %w", err)
	}
	if digest != expectedDigest {
		return plan, "", errors.New("comparison plan does not match the pinned file digest")
	}
	if _, err := validateProjectExperienceCasePlan(plan); err != nil {
		return plan, "", err
	}
	if err := validateProjectExperienceSourceDescriptor(plan.Source); err != nil {
		return plan, "", err
	}
	return plan, digest, nil
}

// blankProjectExperienceReviewSheet 共用空表合同，用于导出及核对回填表的索引。
func blankProjectExperienceReviewSheet(plan projectExperiencePlan, digest string) projectExperienceReviewSheet {
	cases := make([]projectExperienceReviewCase, 0, len(plan.Cases))
	decisions := make(map[string]string, len(plan.Cases))
	for _, item := range plan.Cases {
		cases = append(cases, projectExperienceReviewCase{CaseID: item.ID, InputSHA256: item.InputSHA256})
		// 空字符串明示待填写，观测装配会拒绝未填项。
		decisions[item.ID] = ""
	}
	baseline := projectExperienceDecisionManifest{
		Version: projectExperienceVersion, PlanSHA256: digest, Arm: sandboxeval.ArmBaseline, Decisions: decisions,
	}
	variant := baseline
	variant.Arm = sandboxeval.ArmVariant
	return projectExperienceReviewSheet{
		Kind: "blank_operator_review_sheet", Version: projectExperienceVersion, PlanSHA256: digest,
		DecisionChoices: []string{projectExperienceHold, projectExperienceRecommend}, Cases: cases, Baseline: baseline, Variant: variant,
	}
}

// validateProjectExperienceCasePlan 共用计划本体校验；不需要或制造观测。
func validateProjectExperienceCasePlan(plan projectExperiencePlan) (map[string]projectExperienceCase, error) {
	legacy := plan.Version == projectExperienceVersion && plan.AdviceSource == ""
	criterion := plan.Version == projectExperienceCriterionPlanVersion && plan.AdviceSource == projectExperienceCriterionAdvice
	if (!legacy && !criterion) || !validExperienceDigest(plan.AdviceSHA256) ||
		!validExperienceDigest(plan.EvaluatorSHA256) || len(plan.Cases) == 0 || len(plan.Cases) > projectExperienceMaxCases {
		return nil, errors.New("incomplete or incompatible project experience comparison")
	}
	expected := make(map[string]projectExperienceCase, len(plan.Cases))
	inputs := make(map[string]bool, len(plan.Cases))
	for _, item := range plan.Cases {
		if strings.TrimSpace(item.ID) == "" || !validExperienceDecision(item.Expected) || !validExperienceDigest(item.InputSHA256) {
			return nil, errors.New("invalid frozen comparison case")
		}
		if _, exists := expected[item.ID]; exists {
			return nil, errors.New("duplicate comparison case")
		}
		if inputs[item.InputSHA256] {
			return nil, errors.New("duplicate frozen comparison input digest")
		}
		inputs[item.InputSHA256] = true
		expected[item.ID] = item
	}
	return expected, nil
}

// validateProjectExperienceSourceDescriptor 只核对格式完整，最终来源仍由比较器在任务状态中重证。
func validateProjectExperienceSourceDescriptor(source ProjectExperienceSource) error {
	if source.WorkspaceHash == "" || source.TaskID == "" || source.TaskRevision == 0 || source.CriterionID == "" ||
		source.ReviewRunID == "" || source.ReviewSequence == 0 || source.ReviewEventHash == "" ||
		source.AcceptanceDigest == "" || source.EvidenceSHA256 == "" {
		return errors.New("comparison plan lacks a complete task source descriptor")
	}
	return nil
}
