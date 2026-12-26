// [INPUT]: 两次只读任务核对、操作者预先冻结的目标，以及仅含元数据的离线快照。
// [OUTPUT]: 仅当所有身份、版本、门禁一致时，返回未认证的人工复核提示。
// [POS]: 独立候选规范；不是远端事实源，不签发合并或发布权限。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 本文件核对不可信的离线 PR 快照，不签发验收或授权。
// Author: fxbin
package review

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"

	"github.com/fxbin/cairn/internal/app/delivery"
	"github.com/fxbin/cairn/internal/contract"
)

const (
	Repository        = "fxbin/cairn"
	prAuditPolicy     = "cairn-pr-v1"
	prAuditWorkflow   = ".github/workflows/ci.yml"
	prAuditManualOnly = "offline_snapshot_consistent_human_review_required"
)

var (
	prAuditGitID  = regexp.MustCompile("^[a-f0-9]{40}$")
	prAuditDigest = regexp.MustCompile("^sha256:[a-f0-9]{64}$")
)

// PRAuditAnchor 由外部控制器从已授权的任务绑定和二次确认的 PR 选择构建，不能从证据包自行生成。
type PRAuditAnchor struct {
	Repository, BaseBranch, Policy, IssueRevision, TaskDigest, Base, Head, Tree string
	ExpectedIntegration                                                         string
	Issue, Pull, WorkflowID, Run, Attempt                                       uint64
}

// PRAuditPullSnapshot 只表示一次外部读取；不得接收请求正文、指令、令牌或任意回调地址。
type PRAuditPullSnapshot struct {
	Repository, HeadRepository, BaseBranch, IssueRevision, Base, Head, Tree                     string
	Issue, LinkedIssue, Pull                                                                    uint64
	IssueOpen, PullOpen, NonDraft, Unmerged, NoBlockingReview, Mergeable, CurrentBase, Complete bool
}

// PRAuditJobSnapshot 按同一工作流执行的同一尝试归档，不从其他尝试补齐证据。
type PRAuditJobSnapshot struct {
	ID, Run, Attempt         uint64
	Name, Status, Conclusion string
}

// PRAuditRunSnapshot 的 Head 是 PR 源提交，绝不把临时合并提交当作已核对的本地提交。
type PRAuditRunSnapshot struct {
	Repository, Base, Head, Workflow, Event, Status, Conclusion string
	TestedCommit, TestedRef, TestedBase, TestedHead             string
	Pull, WorkflowID, Run, Attempt                              uint64
	Latest, Complete                                            bool
	Jobs                                                        []PRAuditJobSnapshot
}

// PRAuditReport 不拥有“已验收”或“可合并”标志，不参与任何写操作。
type PRAuditReport struct {
	Status, Policy, TaskDigest string
	Issue, Pull, Run, Attempt  uint64
}

// PRTaskDigest 把任务、工作区、检查与审查、完整或投影范围一起绑定；不证明输入的来源真实性。
func PRTaskDigest(check delivery.TaskDeliveryCheck) (string, error) {
	b, err := json.Marshal(check)
	if err != nil {
		return "", err
	}
	h := sha256.Sum256(append([]byte("cairn/task-delivery/v1\x00"), b...))
	return "sha256:" + hex.EncodeToString(h[:]), nil
}

// ValidGitObject 排除空锚和全零占位。
func ValidGitObject(value string) bool {
	return prAuditGitID.MatchString(value) && strings.Trim(value, "0") != ""
}

// checkedPRAuditJobs 仅允许精确四门及可选的计划任务，拒绝重复、跳过、跨次拼接或未覆盖的新增门禁。
func checkedPRAuditJobs(run PRAuditRunSnapshot) bool {
	required := map[string]bool{"gate": true, "desktop": true, "frontend": true, "bwrap-e2e": true}
	if len(run.Jobs) < len(required) || len(run.Jobs) > len(required)+1 {
		return false
	}
	ids := map[uint64]bool{}
	extended := false
	for _, job := range run.Jobs {
		if job.ID == 0 || ids[job.ID] || job.Run != run.Run || job.Attempt != run.Attempt || job.Status != "completed" {
			return false
		}
		ids[job.ID] = true
		if job.Name == "extended" && !extended && job.Conclusion == "skipped" {
			extended = true
			continue
		}
		if !required[job.Name] || job.Conclusion != "success" {
			return false
		}
		delete(required, job.Name)
	}
	return len(required) == 0
}

// ReviewPullEvidence 比较两次现查 M1 证据和冻结锚点。仅支持普通一次性待人工验收任务。
func ReviewPullEvidence(anchor PRAuditAnchor, first, last delivery.TaskDeliveryCheck, pr PRAuditPullSnapshot, run PRAuditRunSnapshot) (PRAuditReport, error) {
	var empty PRAuditReport
	if anchor.Repository != Repository || anchor.Policy != prAuditPolicy || anchor.BaseBranch != "main" ||
		anchor.Issue == 0 || anchor.Pull == 0 || anchor.Pull == anchor.Issue || anchor.WorkflowID == 0 || anchor.Run == 0 || anchor.Attempt == 0 ||
		!contract.ValidEvidenceDigest(anchor.IssueRevision) || !contract.ValidEvidenceDigest(anchor.TaskDigest) ||
		!ValidGitObject(anchor.Base) || !ValidGitObject(anchor.Head) || !ValidGitObject(anchor.Tree) ||
		anchor.Base == anchor.Head || !ValidGitObject(anchor.ExpectedIntegration) || anchor.ExpectedIntegration == anchor.Base || anchor.ExpectedIntegration == anchor.Head {
		return empty, errors.New("invalid_anchor")
	}
	hash, err := PRTaskDigest(first)
	if err != nil || hash != anchor.TaskDigest || first != last || first.Phase != "waiting_human" ||
		first.Projection != "" || first.Omitted != 0 || first.TaskID == "" || first.TaskRevision == 0 || first.WorkflowID == "" || first.Sequence == 0 || first.ReviewedPlanDigest == "" ||
		first.RecurringSeriesID != "" || first.RecurringSlotIndex != 0 || first.ReworkAttemptsUsed != 0 ||
		first.ProgramEvidenceSHA256 == "" || first.ReviewEvidenceSHA256 == "" || first.VerificationDigest == "" ||
		first.Head != anchor.Head || first.Parent != anchor.Base || first.Tree != anchor.Tree {
		return empty, errors.New("local_evidence_mismatch")
	}
	if !pr.Complete || pr.Repository != Repository || pr.HeadRepository != Repository || pr.BaseBranch != anchor.BaseBranch || pr.Issue != anchor.Issue ||
		pr.LinkedIssue != anchor.Issue || pr.IssueRevision != anchor.IssueRevision || pr.Pull != anchor.Pull ||
		pr.Head != anchor.Head || pr.Base != anchor.Base || pr.Tree != anchor.Tree ||
		!pr.IssueOpen || !pr.PullOpen || !pr.NonDraft || !pr.Unmerged || !pr.NoBlockingReview || !pr.Mergeable || !pr.CurrentBase {
		return empty, errors.New("pull_evidence_mismatch")
	}
	expectedRef := "refs/pull/" + strconv.FormatUint(anchor.Pull, 10) + "/merge"
	if run.TestedCommit != anchor.ExpectedIntegration || run.TestedRef != expectedRef || run.TestedBase != anchor.Base || run.TestedHead != anchor.Head {
		return empty, errors.New("ci_integration_identity_unverified")
	}
	if !run.Complete || !run.Latest || run.Repository != Repository || run.Base != anchor.Base || run.Head != anchor.Head ||
		run.Workflow != prAuditWorkflow || run.WorkflowID != anchor.WorkflowID || run.Event != "pull_request" || run.Pull != anchor.Pull ||
		run.Run != anchor.Run || run.Attempt != anchor.Attempt || run.Status != "completed" || run.Conclusion != "success" || !checkedPRAuditJobs(run) {
		return empty, errors.New("ci_evidence_mismatch")
	}
	return PRAuditReport{Status: prAuditManualOnly, Policy: prAuditPolicy, TaskDigest: hash, Issue: anchor.Issue, Pull: anchor.Pull, Run: anchor.Run, Attempt: anchor.Attempt}, nil
}
