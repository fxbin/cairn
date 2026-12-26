// [INPUT]: 冻结验收合同、已绑定的程序与独立验证事实。
// [OUTPUT]: 可持久化的验证范围、覆盖清单、发现与验收结论；V2 可另绑定真实双根来源。
// [POS]: 从已核验的 Run 证据纯投影报告，不写 Journal 或授予权限。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 本文件组合工作流的验收报告。
// Author: fxbin
package app

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/fxbin/cairn/internal/app/internal/verification"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
)

const (
	workflowProgramCoverageID = verification.ProgramCoverageID
	workflowReviewCoverageID  = verification.ReviewCoverageID
)

// WorkflowVerificationReport 汇总同一工作区版本的验证证据和验收结论。
type WorkflowVerificationReport struct {
	WorkerRunID             domain.RunID                           `json:"worker_run_id"`
	ProgramRunID            domain.RunID                           `json:"program_run_id,omitempty"`
	ReviewRunID             domain.RunID                           `json:"review_run_id,omitempty"`
	Scope                   contract.VerificationScope             `json:"scope"`
	Coverage                contract.CoverageManifest              `json:"coverage"`
	Findings                ValidatedFindings                      `json:"findings"`
	Evaluation              contract.AcceptanceEvaluation          `json:"evaluation"`
	ResearchProvenance      *TaskParallelResearchProvenanceV2      `json:"research_provenance,omitempty"`
	BatchResearchProvenance *TaskParallelBatchResearchProvenanceV1 `json:"batch_research_provenance_v1,omitempty"`

	BatchSecondResearchProvenance *TaskParallelBatchSecondResearchProvenanceV2 `json:"batch_second_research_provenance_v2,omitempty"`
}

// workflowVerificationInputs 仅传递应用层已核对的证据。
type workflowVerificationInputs = verification.Inputs

// buildWorkflowVerificationReport 保留旧序列化字段顺序，研究来源仍由各世代单独附加。
func buildWorkflowVerificationReport(input workflowVerificationInputs) (WorkflowVerificationReport, error) {
	result, err := verification.BuildReport(input)
	if err != nil {
		return WorkflowVerificationReport{}, err
	}
	return WorkflowVerificationReport{
		WorkerRunID: result.WorkerRunID, ProgramRunID: result.ProgramRunID, ReviewRunID: result.ReviewRunID,
		Scope: result.Scope, Coverage: result.Coverage, Findings: result.Findings, Evaluation: result.Evaluation,
	}, nil
}

// workflowVerificationDigest 将人工决定固定在完整的核验证据及候选版本上。
func workflowVerificationDigest(report *WorkflowVerificationReport) (string, error) {
	if report == nil {
		return "", errors.New("no workflow verification report")
	}
	data, err := json.Marshal(report)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("sha256:%x", sha256.Sum256(data)), nil
}
