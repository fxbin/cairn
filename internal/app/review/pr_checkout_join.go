// [INPUT]: 独立固定的 PR 锚点、公开 CI 作业与检查关联、同次 v2 检出制品。
// [OUTPUT]: 仅返回未认证的离线关联一致性；不认证检出、工作流内容或合并资格。
// [POS]: 纯内存证据比对，不查询 GitHub、不持久化、不改变验收门禁。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 本文件核对公开检查记录与离线制品对应同一作业及尝试。
// Author: fxbin
package review

import (
	"errors"
	"math"
)

// InspectPRCheckoutWithCheckRuns 先按独立观察核对作业及检查编号，再检查同轮 v2 制品。
// 结果不证明输入来自 GitHub、实际检出或运行已关联 PR，也不可用于授予审批或合并权限。
func InspectPRCheckoutWithCheckRuns(anchor PRAuditAnchor, observed PRCheckRunObservation, jobs []PRCheckoutJobV2, artifacts []PRCheckoutArtifactV2) (PRCheckoutObservation, error) {
	var zero PRCheckoutObservation
	if err := checkPRCheckoutJobLinks(anchor, observed, jobs, len(artifacts), true); err != nil {
		return zero, err
	}
	result, err := InspectPRCheckoutArtifactsV2(anchor, jobs, artifacts)
	if err != nil {
		return zero, err
	}
	result.Status = "untrusted_checkout_v2_metadata_and_check_links_consistent"
	return result, nil
}

// checkPRCheckoutJobLinks 核对固定锚点、同次作业和独立检查关联；具体制品另行逐项匹配。
func checkPRCheckoutJobLinks(anchor PRAuditAnchor, observed PRCheckRunObservation, jobs []PRCheckoutJobV2, artifactCount int, requireIntegration bool) error {
	if !validPRCheckoutPullAnchor(anchor) || (requireIntegration && !validPRCheckoutAnchor(anchor)) || anchor.WorkflowID != prReviewWorkflowID ||
		observed.Repository != anchor.Repository || observed.Pull != anchor.Pull || observed.Workflow != anchor.WorkflowID ||
		observed.Run != anchor.Run || observed.Attempt != anchor.Attempt || observed.Head != anchor.Head || observed.Base != anchor.Base ||
		observed.Status != "completed" || observed.Conclusion != "success" || observed.TestedCheckoutVerified ||
		observed.CheckSuiteID == 0 || observed.CheckSuiteID > math.MaxInt64 {
		return errors.New("checkout_check_observation_mismatch")
	}
	if len(jobs) != prCheckoutJobCount || artifactCount != prCheckoutJobCount || len(observed.Checks) != prCheckoutJobCount ||
		len(observed.Jobs) < prCheckoutJobCount || len(observed.Jobs) > prCheckoutJobCount+1 {
		return errors.New("incomplete_checkout_check_inputs")
	}
	seenJobs := make(map[uint64]bool, len(observed.Jobs))
	observedJobs := make(map[uint64]JobCIObservation, prCheckoutJobCount)
	extended := false
	for _, job := range observed.Jobs {
		if job.ID == 0 || job.ID > math.MaxInt64 || seenJobs[job.ID] ||
			job.Head != anchor.Head || job.Run != anchor.Run || job.Attempt != anchor.Attempt || job.Status != "completed" ||
			!knownAuditJob(job.Name) {
			return errors.New("checkout_check_job_mismatch")
		}
		seenJobs[job.ID] = true
		if job.Name == "extended" {
			if extended || job.Conclusion != "skipped" {
				return errors.New("checkout_check_job_mismatch")
			}
			extended = true
			continue
		}
		if job.Conclusion != "success" {
			return errors.New("checkout_check_job_mismatch")
		}
		observedJobs[job.ID] = job
	}
	if len(observedJobs) != prCheckoutJobCount {
		return errors.New("incomplete_checkout_check_inputs")
	}
	checkIDs := make(map[uint64]bool, prCheckoutJobCount)
	links := make(map[uint64]PRCheckRunLink, prCheckoutJobCount)
	for _, link := range observed.Checks {
		job, ok := observedJobs[link.JobID]
		if !ok || link.Job != job.Name || link.CheckRunID == 0 || link.CheckRunID > math.MaxInt64 ||
			checkIDs[link.CheckRunID] || links[link.JobID].CheckRunID != 0 {
			return errors.New("checkout_check_link_mismatch")
		}
		checkIDs[link.CheckRunID] = true
		links[link.JobID] = link
	}
	for _, job := range jobs {
		link, ok := links[job.ID]
		if !ok || job.JobCIObservation != observedJobs[job.ID] || job.CheckRunID != link.CheckRunID {
			return errors.New("checkout_check_job_mismatch")
		}
		delete(links, job.ID)
	}
	return nil
}
