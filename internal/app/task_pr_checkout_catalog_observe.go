// [INPUT]: 操作者显式指定的本仓 PR、成功运行第 1 次尝试及两端提交。
// [OUTPUT]: 同一读取窗口中与四项作业上传步骤相符的目录元数据；不下载归档。
// [POS]: 仅固定公开 GitHub 端点的匿名 GET，不用凭据、不落地、不授予权限。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 本文件把只读检查关联和制品目录诊断连接到同一读取窗口。
// Author: fxbin
package app

import (
	"context"
	"encoding/json"
	"fmt"
)

// PRCheckoutCatalogObservation 仅提供人工核对目录所需字段；保存的输出不是签名或实测证明。
type PRCheckoutCatalogObservation struct {
	CheckRuns PRCheckRunObservation    `json:"check_runs"`
	Artifacts []PRCheckoutCatalogEntry `json:"artifacts"`
}

// ObserveCairnPRCheckoutCatalog 在同一轮公开读取内核对第 1 次尝试的四项目录，不发起下载。
func ObserveCairnPRCheckoutCatalog(ctx context.Context, pull, run, attempt uint64, head, base string, premerge bool) (PRCheckoutCatalogObservation, error) {
	var out PRCheckoutCatalogObservation
	if attempt != 1 {
		return out, prCIError{ErrPRCIUnverified, "checkout catalog supports only attempt 1"}
	}
	anchor := PRAuditAnchor{Repository: prAuditProject, BaseBranch: "main", Policy: prAuditPolicy,
		Pull: pull, Run: run, Attempt: attempt, WorkflowID: prReviewWorkflowID, Head: head, Base: base}
	checks, err := observeCairnPRChecks(ctx, pull, run, attempt, head, base, premerge,
		func(get func(string, any) error, rr auditActionsRun, jobs []auditActionsJob, links []PRCheckRunLink) error {
			var err error
			out.Artifacts, err = collectCairnCheckoutCatalog(get, anchor, rr, jobs, links)
			return err
		})
	if err != nil {
		return PRCheckoutCatalogObservation{}, err
	}
	out.CheckRuns = checks
	return out, nil
}

// collectCairnCheckoutCatalog 只投影已核对作业的步骤，并单独从固定目录端点取得编号及摘要。
func collectCairnCheckoutCatalog(get func(string, any) error, anchor PRAuditAnchor, rr auditActionsRun, jobs []auditActionsJob, links []PRCheckRunLink) ([]PRCheckoutCatalogEntry, error) {
	if rr.Repository.ID != cairnPRRepositoryID || rr.Attempt != 1 {
		return nil, prCIError{ErrPRCIUnverified, "incomplete public checkout catalog run identity"}
	}
	ids := make(map[uint64]uint64, len(links))
	for _, link := range links {
		ids[link.JobID] = link.CheckRunID
	}
	observed := PRCheckRunObservation{PRCIObservation: PRCIObservation{
		Repository: rr.Repository.FullName, Pull: anchor.Pull, Head: rr.Head, Base: anchor.Base,
		Run: rr.ID, Attempt: rr.Attempt, Workflow: rr.Workflow, Status: rr.Status, Conclusion: rr.Conclusion,
	}, CheckSuiteID: rr.CheckSuite, Checks: links}
	candidates := make([]PRCheckoutJobV2, 0, len(links))
	for _, job := range jobs {
		observed.Jobs = append(observed.Jobs, job.JobCIObservation)
		if checkID := ids[job.ID]; checkID != 0 {
			candidate := PRCheckoutJobV2{JobCIObservation: job.JobCIObservation, CheckRunID: checkID}
			if json.Unmarshal(job.Steps, &candidate.Steps) != nil || len(candidate.Steps) < 5 || len(candidate.Steps) > maxPRCheckoutSteps {
				return nil, prCIError{ErrPRCIUnverified, "incomplete public checkout steps"}
			}
			candidates = append(candidates, candidate)
		}
	}
	var catalog PRCheckoutCatalog
	if err := get(fmt.Sprintf("actions/runs/%d/artifacts?per_page=5", anchor.Run), &catalog); err != nil {
		return nil, err
	}
	out, err := InspectPRCheckoutCatalog(anchor, observed, candidates, catalog)
	if err != nil {
		return nil, prCIError{ErrPRCIUnverified, "public checkout catalog incomplete or inconsistent"}
	}
	return out, nil
}
