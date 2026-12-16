// [INPUT]: 固定的 Cairn PR、运行、尝试及 PR 两端的提交。
// [OUTPUT]: 匿名 GitHub 元数据中的作业与检查关联；不认证检出提交、工作流内容或合并资格。
// [POS]: 只读取固定公开仓库，不读凭据、日志或制品。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 本文件以独立公开检查记录核对作业身份。
// Author: fxbin
package app

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// PRCheckRunLink 只绑定同轮 Actions 作业与 GitHub Checks 记录。
type PRCheckRunLink struct {
	Job        string `json:"job"`
	JobID      uint64 `json:"job_id"`
	CheckRunID uint64 `json:"check_run_id"`
}

// PRCheckRunObservation 不会把检查关联提升为 PR 绑定或检出证明。
type PRCheckRunObservation struct {
	PRCIObservation
	CheckSuiteID uint64           `json:"check_suite_id"`
	Checks       []PRCheckRunLink `json:"checks"`
}

// ObserveCairnPRCheckRuns 只在匿名元数据可完整核对时返回四个检查关联，沿用已有的 PR 关联状态。
func ObserveCairnPRCheckRuns(ctx context.Context, pull, run, attempt uint64, head, base string) (PRCheckRunObservation, error) {
	return observeCairnPRChecks(ctx, pull, run, attempt, head, base, false, nil)
}

// observeCairnPRChecks 复用同一轮作业与检查读取，可选收紧合并前的身份要求。
func observeCairnPRChecks(ctx context.Context, pull, run, attempt uint64, head, base string, premerge bool, catalog func(func(string, any) error, auditActionsRun, []auditActionsJob, []PRCheckRunLink) error) (PRCheckRunObservation, error) {
	var out PRCheckRunObservation
	if pull == 0 || run == 0 || attempt == 0 || pull > math.MaxInt64 || run > math.MaxInt64 || attempt > math.MaxInt64 ||
		!validPRAuditObject(head) || !validPRAuditObject(base) || head == base {
		return out, prCIError{ErrPRCIUnverified, "invalid check-run anchors"}
	}
	var expected *prCIExpectation
	if premerge || catalog != nil {
		expected = &prCIExpectation{base: base, attempt: attempt, premerge: premerge}
	}
	observation, err := observeCairnPRCI(ctx, pull, run, head, expected, func(get func(string, any) error, pr auditPullRef, rr auditActionsRun, jobs []auditActionsJob) error {
		if pr.Base.SHA != base || rr.Attempt != attempt {
			return prCIError{ErrPRCIStale, "base or attempt differs from check-run anchors"}
		}
		var err error
		out.CheckSuiteID = rr.CheckSuite
		out.Checks, err = collectCairnCheckRunLinks(get, rr, jobs)
		if err != nil || catalog == nil {
			return err
		}
		return catalog(get, rr, jobs, out.Checks)
	})
	if err != nil {
		return PRCheckRunObservation{}, err
	}
	out.PRCIObservation = observation
	return out, nil
}

// auditCheckRun 保留判定来源与归属所需的最少字段。
type auditCheckRun struct {
	ID         uint64 `json:"id"`
	Name       string `json:"name"`
	Head       string `json:"head_sha"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	Details    string `json:"details_url"`
	App        struct {
		Slug string `json:"slug"`
	} `json:"app"`
	CheckSuite struct {
		ID uint64 `json:"id"`
	} `json:"check_suite"`
}

// collectCairnCheckRunLinks 从固定端点核对同轮四个必需检查。
func collectCairnCheckRunLinks(get func(string, any) error, rr auditActionsRun, jobs []auditActionsJob) ([]PRCheckRunLink, error) {
	missing := prCIError{ErrPRCIUnverified, "incomplete GitHub check-run identity"}
	mismatch := prCIError{ErrPRCIStale, "GitHub check-run identity mismatch"}
	if rr.CheckSuite == 0 || rr.CheckSuite > math.MaxInt64 || rr.Status != "completed" || rr.Conclusion != "success" {
		return nil, missing
	}
	pending := map[string]bool{"gate": true, "frontend": true, "desktop": true, "bwrap-e2e": true}
	checkIDs := map[uint64]bool{}
	links := make([]PRCheckRunLink, 0, len(pending))
	const prefix = "https://api.github.com/repos/fxbin/cairn/check-runs/"
	extended := false
	for _, job := range jobs {
		if job.Name == "extended" {
			if extended || job.Status != "completed" || job.Conclusion != "skipped" {
				return nil, mismatch
			}
			extended = true
			continue
		}
		idText, ok := strings.CutPrefix(job.CheckRunURL, prefix)
		id, err := strconv.ParseUint(idText, 10, 63)
		if !ok || err != nil || id == 0 || strconv.FormatUint(id, 10) != idText || job.ID > math.MaxInt64 ||
			!pending[job.Name] || checkIDs[id] || job.Status != "completed" || job.Conclusion != "success" {
			return nil, missing
		}
		var check auditCheckRun
		if err := get("check-runs/"+idText, &check); err != nil {
			return nil, err
		}
		if check.ID == 0 || check.Name == "" || check.Head == "" || check.Status == "" || check.Conclusion == "" ||
			check.Details == "" || check.App.Slug == "" || check.CheckSuite.ID == 0 {
			return nil, missing
		}
		if check.ID != id || check.Name != job.Name || check.Head != job.Head || check.Status != job.Status ||
			check.Conclusion != job.Conclusion || check.App.Slug != "github-actions" || check.CheckSuite.ID != rr.CheckSuite ||
			check.Details != fmt.Sprintf("https://github.com/fxbin/cairn/actions/runs/%d/job/%d", rr.ID, job.ID) {
			return nil, mismatch
		}
		delete(pending, job.Name)
		checkIDs[id] = true
		links = append(links, PRCheckRunLink{Job: job.Name, JobID: job.ID, CheckRunID: id})
	}
	if len(pending) != 0 {
		return nil, missing
	}
	return links, nil
}
