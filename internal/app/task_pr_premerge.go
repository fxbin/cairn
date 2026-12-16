// [INPUT]: 显式固定的公开 PR、Actions 运行和尝试、两端提交。
// [OUTPUT]: 仅在合并前的两次采样均匹配时返回原有四项检查关联。
// [POS]: 匿名只读；不证明过去的检出、原子快照、可合并性或审批。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 本文件核对公开主线、PR、运行及检查套件的同窗关联。
// Author: fxbin
package app

import (
	"context"
	"fmt"
	"math"
)

const cairnPRRepositoryID = 1339594836

// ObserveCairnPRPremerge 在四项检查前后额外要求开放的非草稿 PR、当前主线和唯一关联。
// 仍然只返回观察，不声明真实检出；离线保存的同形输出也不能证明使用了本模式。
func ObserveCairnPRPremerge(ctx context.Context, pull, run, attempt uint64, head, base string) (PRCheckRunObservation, error) {
	return observeCairnPRChecks(ctx, pull, run, attempt, head, base, true, nil)
}

// prCIExpectation 在读取套件与作业之前先核对独立指定的尝试和基线，可选合并前状态核对。
type prCIExpectation struct {
	base     string
	attempt  uint64
	premerge bool
}

// premergeRepository 只取仓库编号和全名；精简的关联对象可能仅提供编号。
type premergeRepository struct {
	ID       uint64 `json:"id"`
	FullName string `json:"full_name"`
}

// premergeRef 对照两端提交及仓库，不保留或输出分支内容。
type premergeRef struct {
	SHA  string             `json:"sha"`
	Ref  string             `json:"ref"`
	Repo premergeRepository `json:"repo"`
}

// premergeAssociation 只接收 PR 和运行、套件中共有的关联字段。
type premergeAssociation struct {
	Number     uint64 `json:"number"`
	Head, Base premergeRef
}

// validatePremergeAssociation 拒绝缺失、歧义或冲突的关联；不从其它记录补填。
func validatePremergeAssociation(links []premergeAssociation, pr auditPullRef) error {
	if len(links) != 1 {
		return prCIError{ErrPRCIUnverified, "expected one public PR association"}
	}
	link := links[0]
	if link.Number == 0 || !validPRAuditObject(link.Head.SHA) || !validPRAuditObject(link.Base.SHA) ||
		link.Head.Repo.ID == 0 || link.Base.Repo.ID == 0 || link.Base.Ref == "" {
		return prCIError{ErrPRCIUnverified, "incomplete public PR association"}
	}
	if link.Number != pr.Number || link.Head.SHA != pr.Head.SHA || link.Base.SHA != pr.Base.SHA || link.Base.Ref != "main" ||
		link.Head.Repo.ID != cairnPRRepositoryID || link.Base.Repo.ID != cairnPRRepositoryID ||
		(link.Head.Repo.FullName != "" && link.Head.Repo.FullName != prAuditProject) ||
		(link.Base.Repo.FullName != "" && link.Base.Repo.FullName != prAuditProject) {
		return prCIError{ErrPRCIStale, "public PR association mismatch"}
	}
	return nil
}

// readAuditPull 保留普通模式的字段与比较规则，仅在显式选择时核对合并前状态。
func readAuditPull(get func(string, any) error, path string, pr *auditPullRef, premerge bool) error {
	if !premerge {
		return get(path, pr)
	}
	var data struct {
		premergeAssociation
		State string `json:"state"`
		Draft *bool  `json:"draft"`
	}
	if err := get(path, &data); err != nil {
		return err
	}
	if data.State == "" || data.Draft == nil || data.Base.Ref == "" || data.Head.Repo.ID == 0 || data.Base.Repo.ID == 0 {
		return prCIError{ErrPRCIUnverified, "incomplete public PR state"}
	}
	if data.State != "open" || *data.Draft || data.Base.Ref != "main" || data.Head.Repo.ID != cairnPRRepositoryID || data.Base.Repo.ID != cairnPRRepositoryID {
		return prCIError{ErrPRCIStale, "not an open non-draft Cairn PR targeting main"}
	}
	pr.Number = data.Number
	pr.Head.SHA, pr.Base.SHA = data.Head.SHA, data.Base.SHA
	pr.Head.Repo.FullName, pr.Base.Repo.FullName = data.Head.Repo.FullName, data.Base.Repo.FullName
	return nil
}

// checkPremergeWindow 在作业及检查采样两侧核对相同的运行、套件和公开主线。
func checkPremergeWindow(get func(string, any) error, pr auditPullRef, rr auditActionsRun) error {
	missing := prCIError{ErrPRCIUnverified, "incomplete public premerge metadata"}
	stale := prCIError{ErrPRCIStale, "public premerge metadata mismatch"}
	if rr.CheckSuite == 0 || rr.CheckSuite > math.MaxInt64 || rr.Repository.ID == 0 || rr.Status != "completed" || rr.Conclusion != "success" {
		return missing
	}
	if rr.Repository.ID != cairnPRRepositoryID {
		return stale
	}
	if err := validatePremergeAssociation(rr.Pulls, pr); err != nil {
		return err
	}
	var suite struct {
		ID                 uint64 `json:"id"`
		Head               string `json:"head_sha"`
		Status, Conclusion string
		App                struct{ Slug string }
		Repository         premergeRepository
		Pulls              []premergeAssociation `json:"pull_requests"`
	}
	if err := get(fmt.Sprintf("check-suites/%d", rr.CheckSuite), &suite); err != nil {
		return err
	}
	if suite.ID == 0 || !validPRAuditObject(suite.Head) || suite.App.Slug == "" || suite.Repository.ID == 0 ||
		suite.Repository.FullName == "" || suite.Status == "" || suite.Conclusion == "" {
		return missing
	}
	if suite.ID != rr.CheckSuite || suite.Head != rr.Head || suite.App.Slug != "github-actions" || suite.Repository != rr.Repository ||
		suite.Status != rr.Status || suite.Conclusion != rr.Conclusion {
		return stale
	}
	if err := validatePremergeAssociation(suite.Pulls, pr); err != nil {
		return err
	}
	var main struct {
		Ref    string
		Object struct{ Type, SHA string }
	}
	if err := get("git/ref/heads/main", &main); err != nil {
		return err
	}
	if main.Ref == "" || main.Object.Type == "" || !validPRAuditObject(main.Object.SHA) {
		return missing
	}
	if main.Ref != "refs/heads/main" || main.Object.Type != "commit" || main.Object.SHA != pr.Base.SHA {
		return stale
	}
	return nil
}
