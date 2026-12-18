// [INPUT]: 精确冻结的计划字节及其固定摘要，两份单臂声明或整张回填的评审表。
// [OUTPUT]: 兼容比较器的两臂观测字节和精确摘要，不认证声明来源。
// [POS]: 带外离线装配，不读取任务状态、评估器和经验正文，不执行任何一臂。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package benchmark

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/runtime/sandboxeval"
)

// ProjectExperienceObservationsPreparation 固定已选计划和独立记录的两份本地声明。
type ProjectExperienceObservationsPreparation struct {
	PlanPath           string
	ExpectedPlanSHA256 string
	BaselinePath       string
	VariantPath        string
	ReviewSheetPath    string
}

// PreparedProjectExperienceObservations 只包含可交给比较器的字节和准确摘要。
type PreparedProjectExperienceObservations struct {
	ObservationsJSON   []byte
	ObservationsSHA256 string
}

type projectExperienceDecisionManifest struct {
	Version    int                  `json:"version"`
	PlanSHA256 string               `json:"plan_sha256"`
	Arm        sandboxeval.SuiteArm `json:"arm"`
	Decisions  map[string]string    `json:"decisions"`
}

// PrepareProjectExperienceObservations 从声明装配观测而不执行或认证两臂，历史验收由比较器另行重核。
func PrepareProjectExperienceObservations(input ProjectExperienceObservationsPreparation) (PreparedProjectExperienceObservations, error) {
	var plan projectExperiencePlan
	digest, err := readProjectExperienceJSON(input.PlanPath, &plan)
	if err != nil {
		return PreparedProjectExperienceObservations{}, fmt.Errorf("comparison plan: %w", err)
	}
	if digest != input.ExpectedPlanSHA256 {
		return PreparedProjectExperienceObservations{}, errors.New("comparison plan does not match the pinned file digest")
	}
	if _, err := validateProjectExperienceCasePlan(plan); err != nil {
		return PreparedProjectExperienceObservations{}, err
	}
	if err := validateProjectExperienceSourceDescriptor(plan.Source); err != nil {
		return PreparedProjectExperienceObservations{}, err
	}
	manifests, err := readExperienceDecisionPair(input, plan, digest)
	if err != nil {
		return PreparedProjectExperienceObservations{}, err
	}
	for i, arm := range []sandboxeval.SuiteArm{sandboxeval.ArmBaseline, sandboxeval.ArmVariant} {
		if err := validateExperienceDecisions(manifests[i], digest, arm, plan.Cases); err != nil {
			return PreparedProjectExperienceObservations{}, err
		}
	}
	baseline, variant := manifests[0].Decisions, manifests[1].Decisions
	observations := projectExperienceObservations{
		Version: projectExperienceVersion, PlanSHA256: digest, Records: make([]projectExperienceObservation, 0, 2*len(plan.Cases)),
	}
	for _, item := range plan.Cases {
		base := projectExperienceObservation{
			CaseID: item.ID, Arm: sandboxeval.ArmBaseline, EvaluatorSHA256: plan.EvaluatorSHA256,
			InputSHA256: item.InputSHA256, Decision: baseline[item.ID],
		}
		withAdvice := base
		withAdvice.Arm, withAdvice.Decision, withAdvice.AdviceSHA256 = sandboxeval.ArmVariant, variant[item.ID], plan.AdviceSHA256
		observations.Records = append(observations.Records, base, withAdvice)
	}
	// 复用比较器的冻结案例和观测合同，不输出评分，也不把声明当验收事实。
	if _, err := compareExperienceObservations(plan, observations, digest, ProjectExperienceCompareOptions{}); err != nil {
		return PreparedProjectExperienceObservations{}, err
	}
	raw, err := canonicaljson.Marshal(observations)
	if err != nil {
		return PreparedProjectExperienceObservations{}, fmt.Errorf("encode comparison observations: %w", err)
	}
	raw = append(raw, '\n')
	if len(raw) > projectExperienceMaxBytes {
		return PreparedProjectExperienceObservations{}, errors.New("comparison observations exceed 1 MiB")
	}
	return PreparedProjectExperienceObservations{ObservationsJSON: raw, ObservationsSHA256: fmt.Sprintf("sha256:%x", sha256.Sum256(raw))}, nil
}

// readExperienceDecisionPair 接受一张完整回填表或两份独立声明，不混用来源。
func readExperienceDecisionPair(input ProjectExperienceObservationsPreparation, plan projectExperiencePlan, digest string) ([2]projectExperienceDecisionManifest, error) {
	var pair [2]projectExperienceDecisionManifest
	if input.ReviewSheetPath != "" {
		if input.BaselinePath != "" || input.VariantPath != "" {
			return pair, errors.New("provide the review sheet or both arm files, not both forms")
		}
		var sheet projectExperienceReviewSheet
		if _, err := readProjectExperienceJSON(input.ReviewSheetPath, &sheet); err != nil {
			return pair, fmt.Errorf("review sheet: %w", err)
		}
		want := blankProjectExperienceReviewSheet(plan, digest)
		if sheet.Kind != want.Kind || sheet.Version != want.Version || sheet.PlanSHA256 != want.PlanSHA256 ||
			!slices.Equal(sheet.DecisionChoices, want.DecisionChoices) || !slices.Equal(sheet.Cases, want.Cases) {
			return pair, errors.New("review sheet metadata does not match the frozen plan")
		}
		pair[0], pair[1] = sheet.Baseline, sheet.Variant
		return pair, nil
	}
	if input.BaselinePath == "" || input.VariantPath == "" {
		return pair, errors.New("both arm decision files are required without a review sheet")
	}
	for i, path := range []string{input.BaselinePath, input.VariantPath} {
		if _, err := readProjectExperienceJSON(path, &pair[i]); err != nil {
			return pair, fmt.Errorf("arm decision file %d: %w", i+1, err)
		}
	}
	return pair, nil
}

// validateExperienceDecisions 对两种输入方式统一核对冻结计划、臂及逐案决策完整性。
func validateExperienceDecisions(manifest projectExperienceDecisionManifest, digest string, arm sandboxeval.SuiteArm, cases []projectExperienceCase) error {
	if manifest.Version != projectExperienceVersion || manifest.PlanSHA256 != digest || manifest.Arm != arm {
		return fmt.Errorf("%s decisions do not match frozen plan/version/arm", arm)
	}
	if len(manifest.Decisions) != len(cases) {
		return fmt.Errorf("%s decisions must cover exactly the frozen cases", arm)
	}
	for i, item := range cases {
		decision, present := manifest.Decisions[item.ID]
		if !present || !validExperienceDecision(decision) {
			return fmt.Errorf("%s decisions have a missing or invalid value for frozen case %d", arm, i+1)
		}
	}
	return nil
}
