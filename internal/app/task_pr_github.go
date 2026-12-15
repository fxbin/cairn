// [INPUT]: Cairn 仓库的显式 PR、Actions 运行编号与源提交。
// [OUTPUT]: GitHub 只读 CI 元数据。不会代填 CI 实际检出提交。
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
	"net/http"
	"strings"
	"time"
)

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

type JobCIObservation struct {
	Head       string `json:"head_sha"`
	ID         uint64 `json:"id"`
	Name       string `json:"name"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	Run        uint64 `json:"run_id"`
	Attempt    uint64 `json:"run_attempt"`
}

type auditGitRef struct {
	SHA  string `json:"sha"`
	Repo struct {
		FullName string `json:"full_name"`
	} `json:"repo"`
}

type auditPullRef struct {
	Number     uint64 `json:"number"`
	Head, Base auditGitRef
}

type auditActionsRun struct {
	ID                              uint64 `json:"id"`
	Workflow                        uint64 `json:"workflow_id"`
	Attempt                         uint64 `json:"run_attempt"`
	Head                            string `json:"head_sha"`
	Event, Status, Conclusion, Path string
	Repository                      struct {
		FullName string `json:"full_name"`
	} `json:"repository"`
	Pulls []auditPullRef `json:"pull_requests"`
}

// ObserveCairnPRCI 只读取固定公开仓库和固定工作流的最少元数据。
func ObserveCairnPRCI(ctx context.Context, pull, run uint64, head string) (PRCIObservation, error) {
	var zero PRCIObservation
	if pull == 0 || run == 0 || !validPRAuditObject(head) {
		return zero, errors.New("invalid PR, run, or expected head")
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	transport := &http.Transport{DisableCompression: true}
	defer transport.CloseIdleConnections()
	client := http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	get := func(endpoint string, target any) error {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.github.com/repos/fxbin/cairn/"+endpoint, nil)
		if err != nil {
			return errors.New("invalid GitHub metadata request")
		}
		req.Header.Set("Accept", "application/vnd.github+json")
		req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
		req.Header.Set("User-Agent", "Cairn read-only PR CI observer")
		response, err := client.Do(req)
		if err != nil {
			return errors.New("GitHub metadata request failed")
		}
		defer response.Body.Close()
		if response.StatusCode != http.StatusOK {
			return fmt.Errorf("GitHub metadata unavailable (HTTP %d)", response.StatusCode)
		}
		body, err := io.ReadAll(io.LimitReader(response.Body, (1<<20)+1))
		if err != nil || len(body) > 1<<20 || json.Unmarshal(body, target) != nil {
			return errors.New("invalid or oversized GitHub metadata")
		}
		if strings.Contains(response.Header.Get("Link"), `rel="next"`) {
			return errors.New("incomplete GitHub metadata page")
		}
		return nil
	}
	var pr, afterPR auditPullRef
	var rr, afterRun auditActionsRun
	prURL, runURL := fmt.Sprintf("pulls/%d", pull), fmt.Sprintf("actions/runs/%d", run)
	if err := get(prURL, &pr); err != nil {
		return zero, err
	}
	if err := get(runURL, &rr); err != nil {
		return zero, err
	}
	if err := validateAuditRun(pr, rr, pull, run, head); err != nil {
		return zero, err
	}
	var page struct {
		Total int `json:"total_count"`
		Jobs  []JobCIObservation
	}
	if err := get(fmt.Sprintf("%s/attempts/%d/jobs?per_page=20", runURL, rr.Attempt), &page); err != nil {
		return zero, err
	}
	if page.Total != len(page.Jobs) || page.Total < 1 || page.Total > 20 {
		return zero, errors.New("incomplete GitHub jobs")
	}
	found := map[uint64]bool{}
	for _, j := range page.Jobs {
		if j.ID == 0 || found[j.ID] || j.Run != run || j.Attempt != rr.Attempt || j.Head != head || !knownAuditJob(j.Name) {
			return zero, errors.New("unverified GitHub job identity")
		}
		found[j.ID] = true
	}
	if err := get(runURL, &afterRun); err != nil {
		return zero, err
	}
	if err := get(prURL, &afterPR); err != nil {
		return zero, err
	}
	if err := validateAuditRun(afterPR, afterRun, pull, run, head); err != nil {
		return zero, err
	}
	if pr != afterPR || rr.Attempt != afterRun.Attempt || rr.Status != afterRun.Status || rr.Conclusion != afterRun.Conclusion || (len(rr.Pulls) > 0) != (len(afterRun.Pulls) > 0) {
		return zero, errors.New("GitHub observation changed; retry explicitly")
	}
	return PRCIObservation{Repository: prAuditProject, Pull: pull, Head: head, Base: pr.Base.SHA, Workflow: rr.Workflow, Run: run, Attempt: rr.Attempt, Status: rr.Status, Conclusion: rr.Conclusion, Jobs: page.Jobs, RunAssociationVerified: len(rr.Pulls) > 0}, nil
}

func knownAuditJob(name string) bool {
	switch name {
	case "gate", "frontend", "desktop", "bwrap-e2e", "extended":
		return true
	default:
		return false
	}
}

func validateAuditRun(pr auditPullRef, rr auditActionsRun, pull, run uint64, head string) error {
	if pr.Number != pull || pr.Head.SHA != head || !validPRAuditObject(pr.Base.SHA) || pr.Head.Repo.FullName != prAuditProject || pr.Base.Repo.FullName != prAuditProject ||
		rr.ID != run || rr.Attempt == 0 || rr.Workflow != 399372773 || rr.Head != head || rr.Event != "pull_request" || rr.Path != prAuditWorkflow || rr.Repository.FullName != prAuditProject {
		return errors.New("PR or Actions identity does not match")
	}
	if len(rr.Pulls) == 0 {
		// GitHub may omit association history; expose only partial observations.
		return nil
	}
	for _, association := range rr.Pulls {
		if association.Number == pull && association.Head.SHA == head && association.Base.SHA == pr.Base.SHA {
			return nil
		}
	}
	return errors.New("GitHub did not verify this run's association with the exact PR head and base")
}
