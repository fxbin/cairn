// [INPUT]: Cairn 仓库的显式 PR、Actions 运行编号与源提交。
// [OUTPUT]: GitHub 只读 CI 元数据、可选检查关联与可分类的错误。不会代填 CI 实际检出提交。
// [POS]: 不执行写请求，不读取授权令牌或签发合并资格。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 本文件为操作者提供有限的 GitHub 公共元数据观察。
// Author: fxbin
package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

var (
	// ErrPRCIStale 表示现有身份与明确锚点冲突，或同轮观察期间事实发生变化。
	ErrPRCIStale = errors.New("PR CI observation changed")
	// ErrPRCIUnavailable 仅表示本轮暂时不可用，不能据此自动重试。
	ErrPRCIUnavailable = errors.New("PR CI observation unavailable")
	// ErrPRCIUnverified 表示请求或证据不完整、不合法或无法核验。
	ErrPRCIUnverified = errors.New("PR CI observation unverified")
)

// prCIError 保留原有命令行提示，只向调用者暴露稳定的错误分类。
type prCIError struct {
	kind    error
	message string
}

// Error 只返回固定提示或状态码，不包含响应正文、头或底层网络错误。
func (e prCIError) Error() string { return e.message }

// Unwrap 允许调用者通过 errors.Is 判断本次失败的类别。
func (e prCIError) Unwrap() error { return e.kind }

// prCIReadError 仅将明确的超时或请求中断归为暂不可用，不透传底层错误。
func prCIReadError(err error, message string) error {
	var network net.Error
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) ||
		(errors.As(err, &network) && network.Timeout()) {
		return prCIError{ErrPRCIUnavailable, message}
	}
	return prCIError{ErrPRCIUnverified, message}
}

// prCIHTTPError 区分明确限流、临时服务故障与其他不可核验响应。
func prCIHTTPError(response *http.Response) error {
	kind := ErrPRCIUnverified
	switch response.StatusCode {
	case http.StatusRequestTimeout, http.StatusTooManyRequests, http.StatusInternalServerError,
		http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		kind = ErrPRCIUnavailable
	case http.StatusForbidden:
		if response.Header.Get("X-RateLimit-Remaining") == "0" || response.Header.Get("Retry-After") != "" {
			kind = ErrPRCIUnavailable
		}
	}
	return prCIError{kind, fmt.Sprintf("GitHub metadata unavailable (HTTP %d)", response.StatusCode)}
}

// PRCIObservation 表示已观测的 API 元数据，不是任务、分支保护或 CI 实测树的认证。
type PRCIObservation struct {
	Repository             string             `json:"repository"`
	Pull                   uint64             `json:"pull"`
	Head                   string             `json:"head"`
	Base                   string             `json:"base"`
	Workflow               uint64             `json:"workflow"`
	Run                    uint64             `json:"run"`
	Attempt                uint64             `json:"attempt"`
	Status                 string             `json:"status"`
	Conclusion             string             `json:"conclusion"`
	Jobs                   []JobCIObservation `json:"jobs"`
	RunAssociationVerified bool               `json:"run_association_verified"`
	TestedCheckoutVerified bool               `json:"tested_checkout_verified"`
}

// JobCIObservation 只携带本次尝试下的作业身份和状态。
type JobCIObservation struct {
	Head       string `json:"head_sha"`
	ID         uint64 `json:"id"`
	Name       string `json:"name"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	Run        uint64 `json:"run_id"`
	Attempt    uint64 `json:"run_attempt"`
}

// auditGitRef 绑定仓库和提交，避免仅凭同名引用判断来源。
type auditGitRef struct {
	SHA  string `json:"sha"`
	Repo struct {
		FullName string `json:"full_name"`
	} `json:"repo"`
}

// auditPullRef 保存 PR 两端的身份，以便前后核对。
type auditPullRef struct {
	Number     uint64 `json:"number"`
	Head, Base auditGitRef
}

// auditActionsRun 限定在公开工作流的运行与关联元数据。
type auditActionsRun struct {
	CheckSuite                      uint64 `json:"check_suite_id"`
	ID                              uint64 `json:"id"`
	Workflow                        uint64 `json:"workflow_id"`
	Attempt                         uint64 `json:"run_attempt"`
	Head                            string `json:"head_sha"`
	Event, Status, Conclusion, Path string
	Repository                      premergeRepository    `json:"repository"`
	Pulls                           []premergeAssociation `json:"pull_requests"`
}

// ObserveCairnPRCI 只读取固定公开仓库和固定工作流的最少元数据。
func ObserveCairnPRCI(ctx context.Context, pull, run uint64, head string) (PRCIObservation, error) {
	return observeCairnPRCI(ctx, pull, run, head, nil, nil)
}

// auditActionsJob 将传输层检查链接与原有观察输出分开。
type auditActionsJob struct {
	JobCIObservation
	CheckRunURL string          `json:"check_run_url"`
	Steps       json.RawMessage `json:"steps"`
}

// observeCairnPRCI 在前后身份核对之间运行可选检查观测。
func observeCairnPRCI(ctx context.Context, pull, run uint64, head string, expected *prCIExpectation, checkRuns func(func(string, any) error, auditPullRef, auditActionsRun, []auditActionsJob) error) (PRCIObservation, error) {
	var zero PRCIObservation
	if pull == 0 || run == 0 || !validPRAuditObject(head) {
		return zero, prCIError{ErrPRCIUnverified, "invalid PR, run, or expected head"}
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	transport := &http.Transport{DisableCompression: true}
	defer transport.CloseIdleConnections()
	client := http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	get := func(endpoint string, target any) error {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.github.com/repos/fxbin/cairn/"+endpoint, nil)
		if err != nil {
			return prCIError{ErrPRCIUnverified, "invalid GitHub metadata request"}
		}
		req.Header.Set("Accept", "application/vnd.github+json")
		req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
		req.Header.Set("User-Agent", "Cairn read-only PR CI observer")
		response, err := client.Do(req)
		if err != nil {
			return prCIReadError(err, "GitHub metadata request failed")
		}
		defer response.Body.Close()
		if response.StatusCode != http.StatusOK {
			return prCIHTTPError(response)
		}
		body, err := io.ReadAll(io.LimitReader(response.Body, (1<<20)+1))
		if err != nil {
			return prCIReadError(err, "invalid or oversized GitHub metadata")
		}
		if len(body) > 1<<20 || json.Unmarshal(body, target) != nil {
			return prCIError{ErrPRCIUnverified, "invalid or oversized GitHub metadata"}
		}
		if strings.Contains(response.Header.Get("Link"), `rel="next"`) {
			return prCIError{ErrPRCIUnverified, "incomplete GitHub metadata page"}
		}
		return nil
	}
	premerge := expected != nil && expected.premerge
	var pr, afterPR auditPullRef
	var rr, afterRun auditActionsRun
	prURL, runURL := fmt.Sprintf("pulls/%d", pull), fmt.Sprintf("actions/runs/%d", run)
	if err := readAuditPull(get, prURL, &pr, premerge); err != nil {
		return zero, err
	}
	if err := get(runURL, &rr); err != nil {
		return zero, err
	}
	if err := validateAuditRun(pr, rr, pull, run, head); err != nil {
		return zero, err
	}
	if expected != nil && (pr.Base.SHA != expected.base || rr.Attempt != expected.attempt) {
		message := "base or attempt differs from check-run anchors"
		if premerge {
			message = "base or attempt differs from premerge anchors"
		}
		return zero, prCIError{ErrPRCIStale, message}
	}
	if premerge {
		if err := checkPremergeWindow(get, pr, rr); err != nil {
			return zero, err
		}
	}
	var page struct {
		Total int `json:"total_count"`
		Jobs  []auditActionsJob
	}
	if err := get(fmt.Sprintf("%s/attempts/%d/jobs?per_page=20", runURL, rr.Attempt), &page); err != nil {
		return zero, err
	}
	if page.Total != len(page.Jobs) || page.Total < 1 || page.Total > 20 {
		return zero, prCIError{ErrPRCIUnverified, "incomplete GitHub jobs"}
	}
	found := map[uint64]bool{}
	jobs := make([]JobCIObservation, 0, len(page.Jobs))
	for _, j := range page.Jobs {
		if j.ID == 0 || found[j.ID] || j.Run == 0 || j.Attempt == 0 || !validPRAuditObject(j.Head) || !knownAuditJob(j.Name) {
			return zero, prCIError{ErrPRCIUnverified, "unverified GitHub job identity"}
		}
		if j.Run != run || j.Attempt != rr.Attempt || j.Head != head {
			return zero, prCIError{ErrPRCIStale, "unverified GitHub job identity"}
		}
		found[j.ID] = true
		jobs = append(jobs, j.JobCIObservation)
	}
	if checkRuns != nil {
		if err := checkRuns(get, pr, rr, page.Jobs); err != nil {
			return zero, err
		}
	}
	if err := get(runURL, &afterRun); err != nil {
		return zero, err
	}
	if err := readAuditPull(get, prURL, &afterPR, premerge); err != nil {
		return zero, err
	}
	if err := validateAuditRun(afterPR, afterRun, pull, run, head); err != nil {
		return zero, err
	}
	const changed = "GitHub observation changed; retry explicitly"
	if pr != afterPR || rr.Attempt != afterRun.Attempt || (checkRuns != nil && rr.CheckSuite != afterRun.CheckSuite) ||
		(expected != nil && rr.Repository != afterRun.Repository) {
		return zero, prCIError{ErrPRCIStale, changed}
	}
	if (len(rr.Pulls) > 0) != (len(afterRun.Pulls) > 0) {
		return zero, prCIError{ErrPRCIUnverified, changed}
	}
	if rr.Status != afterRun.Status || rr.Conclusion != afterRun.Conclusion {
		if rr.Status == "" || afterRun.Status == "" || (rr.Status == "completed" && rr.Conclusion == "") || (afterRun.Status == "completed" && afterRun.Conclusion == "") {
			return zero, prCIError{ErrPRCIUnverified, changed}
		}
		return zero, prCIError{ErrPRCIStale, changed}
	}
	if premerge {
		if err := checkPremergeWindow(get, afterPR, afterRun); err != nil {
			return zero, err
		}
	}
	return PRCIObservation{Repository: prAuditProject, Pull: pull, Head: head, Base: pr.Base.SHA, Workflow: rr.Workflow, Run: run, Attempt: rr.Attempt, Status: rr.Status, Conclusion: rr.Conclusion, Jobs: jobs, RunAssociationVerified: len(rr.Pulls) > 0}, nil
}

// knownAuditJob 只认可已知工作流的作业名称。
func knownAuditJob(name string) bool {
	switch name {
	case "gate", "frontend", "desktop", "bwrap-e2e", "extended":
		return true
	default:
		return false
	}
}

// validateAuditRun 区分已知身份冲突与无法证明关联；空关联历史仅保留部分观察。
func validateAuditRun(pr auditPullRef, rr auditActionsRun, pull, run uint64, head string) error {
	const mismatch = "PR or Actions identity does not match"
	if pr.Number == 0 || !validPRAuditObject(pr.Head.SHA) || !validPRAuditObject(pr.Base.SHA) || pr.Head.Repo.FullName == "" || pr.Base.Repo.FullName == "" ||
		rr.ID == 0 || rr.Attempt == 0 || rr.Workflow == 0 || !validPRAuditObject(rr.Head) || rr.Event == "" || rr.Path == "" || rr.Repository.FullName == "" {
		return prCIError{ErrPRCIUnverified, mismatch}
	}
	if pr.Number != pull || pr.Head.SHA != head || pr.Head.Repo.FullName != prAuditProject || pr.Base.Repo.FullName != prAuditProject ||
		rr.ID != run || rr.Workflow != 399372773 || rr.Head != head || rr.Event != "pull_request" || rr.Path != prAuditWorkflow || rr.Repository.FullName != prAuditProject {
		return prCIError{ErrPRCIStale, mismatch}
	}
	if len(rr.Pulls) == 0 {
		// 允许返回部分元数据，但不据此确认关联。
		return nil
	}
	kind := ErrPRCIStale
	for _, association := range rr.Pulls {
		if association.Number == 0 || !validPRAuditObject(association.Head.SHA) || !validPRAuditObject(association.Base.SHA) {
			kind = ErrPRCIUnverified
		}
		if association.Number == pull && association.Head.SHA == head && association.Base.SHA == pr.Base.SHA {
			return nil
		}
	}
	return prCIError{kind, "GitHub did not verify this run's association with the exact PR head and base"}
}
