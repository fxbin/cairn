// [INPUT]: 精确冻结的计划字节及其固定摘要，另有两份按案例 ID 记录的本地声明。
// [OUTPUT]: 兼容比较器的两臂观测字节和精确摘要，不认证声明来源。
// [POS]: 带外离线装配，不读取任务状态、评估器和经验正文，不执行任何一臂。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package benchmark

import (
	"crypto/sha256"
	"errors"
	"fmt"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/runtime/sandboxeval"
)

// ProjectExperienceObservationsPreparation 固定已选计划和独立记录的两份本地声明。
type ProjectExperienceObservationsPreparation struct {
	PlanPath           string
	ExpectedPlanSHA256 string
	BaselinePath       string
	VariantPath        string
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
	if plan.Version != projectExperienceVersion || len(plan.Cases) == 0 || len(plan.Cases) > projectExperienceMaxCases {
		return PreparedProjectExperienceObservations{}, errors.New("incomplete or incompatible project experience comparison")
	}
	source := plan.Source
	if source.WorkspaceHash == "" || source.TaskID == "" || source.TaskRevision == 0 || source.CriterionID == "" ||
		source.ReviewRunID == "" || source.ReviewSequence == 0 || source.ReviewEventHash == "" ||
		source.AcceptanceDigest == "" || source.EvidenceSHA256 == "" {
		return PreparedProjectExperienceObservations{}, errors.New("comparison plan lacks a complete task source descriptor")
	}
	baseline, err := readExperienceDecisions(input.BaselinePath, digest, sandboxeval.ArmBaseline, plan.Cases)
	if err != nil {
		return PreparedProjectExperienceObservations{}, err
	}
	variant, err := readExperienceDecisions(input.VariantPath, digest, sandboxeval.ArmVariant, plan.Cases)
	if err != nil {
		return PreparedProjectExperienceObservations{}, err
	}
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

// readExperienceDecisions 先核对声明的计划、执行臂与覆盖范围，不推断执行事实。
func readExperienceDecisions(path, digest string, arm sandboxeval.SuiteArm, cases []projectExperienceCase) (map[string]string, error) {
	var manifest projectExperienceDecisionManifest
	if _, err := readProjectExperienceJSON(path, &manifest); err != nil {
		return nil, fmt.Errorf("%s decisions: %w", arm, err)
	}
	if manifest.Version != projectExperienceVersion || manifest.PlanSHA256 != digest || manifest.Arm != arm {
		return nil, fmt.Errorf("%s decisions do not match frozen plan/version/arm", arm)
	}
	if len(manifest.Decisions) != len(cases) {
		return nil, fmt.Errorf("%s decisions must cover exactly the frozen cases", arm)
	}
	for i, item := range cases {
		decision, present := manifest.Decisions[item.ID]
		if !present || !validExperienceDecision(decision) {
			return nil, fmt.Errorf("%s decisions have a missing or invalid value for frozen case %d", arm, i+1)
		}
	}
	return manifest.Decisions, nil
}
