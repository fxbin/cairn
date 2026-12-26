// [INPUT]: 从核对材料之外固定的 PR 锚点及工作流摘要、独立来源对象及同次 CI 观察及可选目录。
// [OUTPUT]: 离线证据一致性和提交、运行身份，不表示 GitHub 认证或合并许可。
// [POS]: 只组合既有的纯内存核对器，不发起观察、写入或执行。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package review

import "errors"

// PRCIEvidence 收集独立来源的对象和观察。锚点与已复核摘要不得从这些材料反填。
type PRCIEvidence struct {
	WorkflowSource PRWorkflowSourceProof
	CheckRuns      PRCheckRunObservation
	Jobs           []PRCheckoutJobV2
	Artifacts      []PRCheckoutArtifactV2
}

// PRCIEvidenceObservation 只描述同一锚点的离线一致性。Status 不传递任何认证或许可。
type PRCIEvidenceObservation struct {
	Status         string `json:"status"`
	Pull           uint64 `json:"pull"`
	Run            uint64 `json:"run"`
	Attempt        uint64 `json:"attempt"`
	CheckSuiteID   uint64 `json:"check_suite_id"`
	Integration    string `json:"integration"`
	WorkflowSHA256 string `json:"workflow_sha256"`
}

// InspectPRCIEvidence 用同一独立锚点核对已复核工作流和四项作业的 v2 证据。
// 缺少同次 PR 关联时只报告较弱的一致性：合并后旧的 PR merge ref 可能不再可读，
// 当前合并提交或检查清单不能替代该次观察。不据此认定实际检出或流程可获批准。
func InspectPRCIEvidence(anchor PRAuditAnchor, approvedWorkflowSHA256 string, evidence PRCIEvidence) (PRCIEvidenceObservation, error) {
	var zero PRCIEvidenceObservation
	source, err := InspectPRWorkflowSource(anchor, approvedWorkflowSHA256, evidence.WorkflowSource)
	if err != nil {
		return zero, err
	}
	checkout, err := InspectPRCheckoutWithCheckRuns(anchor, evidence.CheckRuns, evidence.Jobs, evidence.Artifacts)
	if err != nil {
		return zero, err
	}
	status := "offline_ci_evidence_consistent_pr_association_unobserved"
	if evidence.CheckRuns.RunAssociationVerified {
		status = "offline_ci_evidence_consistent_reported_pr_association"
	}
	return PRCIEvidenceObservation{
		Status: status, Pull: checkout.Pull, Run: checkout.Run, Attempt: checkout.Attempt,
		CheckSuiteID: evidence.CheckRuns.CheckSuiteID, Integration: source.Integration, WorkflowSHA256: source.WorkflowSHA256,
	}, nil
}

// InspectPRCIEvidenceWithCatalog 限首次运行，要求四个目录条目与同名归档的编号、摘要及实际长度一一对应。
// 目录不含上传步骤，仍须提交完整的检出证据；不据此认定目录来自 GitHub 或仍可下载。
func InspectPRCIEvidenceWithCatalog(anchor PRAuditAnchor, reviewed string, evidence PRCIEvidence, entries []PRCheckoutCatalogEntry) (PRCIEvidenceObservation, error) {
	var zero PRCIEvidenceObservation
	mismatch := errors.New("checkout_catalog_archive_mismatch")
	if anchor.Attempt != 1 || len(evidence.Artifacts) != prCheckoutJobCount {
		return zero, mismatch
	}
	catalog := PRCheckoutCatalog{TotalCount: len(entries), Artifacts: entries}
	checked, err := InspectPRCheckoutCatalog(anchor, evidence.CheckRuns, evidence.Jobs, catalog)
	if err != nil {
		return zero, err
	}
	byID := make(map[uint64]PRCheckoutCatalogEntry, prCheckoutJobCount)
	for _, entry := range checked {
		byID[entry.ID] = entry
	}
	for _, artifact := range evidence.Artifacts {
		entry, ok := byID[artifact.ID]
		if !ok || entry.Name != artifact.Name || entry.Digest != artifact.Digest || entry.SizeInBytes != uint64(len(artifact.ZIP)) {
			return zero, mismatch
		}
		delete(byID, artifact.ID)
	}
	result, err := InspectPRCIEvidence(anchor, reviewed, evidence)
	if err != nil {
		return zero, err
	}
	result.Status += "_catalog_consistent"
	return result, nil
}
