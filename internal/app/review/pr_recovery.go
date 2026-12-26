// [INPUT]: 同一操作冻结的非占位摘要与目标、前后任务采样、独立 Run 与 PR/CI 观察。
// [OUTPUT]: 显示状态；无重试、审批、任务完成或合并能力。
// [POS]: App 只读状态投影，不持久化，不认证证据来源，不连接控制器。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 本文件仅解释当前一批只读证据，不执行后续操作。
// Author: fxbin
package review

import (
	"context"
	"errors"
	"strconv"

	"github.com/fxbin/cairn/internal/app/delivery"
	"github.com/fxbin/cairn/internal/capabilities/task"
	"github.com/fxbin/cairn/internal/contract"
)

// PRReviewState 仅用于展示，不是审批或授权。
type PRReviewState string

const (
	prReviewWorkflowID = 399372773
	prReviewMaxJobs    = 5

	PRReobserve PRReviewState = "fresh_observation_required"
	PRStale     PRReviewState = "stale_binding"
	PRBlocked   PRReviewState = "insufficient_evidence"
	PRPending   PRReviewState = "ci_pending"
	PRFailed    PRReviewState = "ci_not_successful"
	PRReconcile PRReviewState = "manual_reconciliation_required"
	PRHuman     PRReviewState = "human_review_required"
)

// prReadFailure 仅识别显式分类，事实变化优先于暂时不可用；未知错误保守阻断。
func prReadFailure(err error) PRReviewState {
	switch {
	case errors.Is(err, task.ErrConflict), errors.Is(err, ErrPRCIStale):
		return PRStale
	case errors.Is(err, ErrPRCIUnverified):
		return PRBlocked
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled), errors.Is(err, ErrPRCIUnavailable):
		return PRReobserve
	default:
		return PRBlocked
	}
}

// PRReviewOperation 由上层保证每个观察流和每次进程启动的代号唯一、操作序号严格单调及结果原子应用。纯值相等性不证明真实时序。
type PRReviewOperation struct {
	epoch      [16]byte
	generation uint64
}

// PRReviewView 的零值可发起首次观察；仅保存最近操作的身份、锚点和显示状态。
type PRReviewView struct {
	op      PRReviewOperation
	anchor  PRAuditAnchor
	State   PRReviewState
	waiting bool
}

// Begin 返回新视图及回包应携带的不透明操作标识；序号用尽时不得回绕。新进程从空视图和新 epoch 开始。
func (v PRReviewView) Begin(epoch [16]byte, a PRAuditAnchor) (PRReviewView, PRReviewOperation, bool) {
	if epoch == ([16]byte{}) || (v.op.generation != 0 && v.op.epoch != epoch) || v.op.generation == ^uint64(0) {
		return v, PRReviewOperation{}, false
	}
	op := PRReviewOperation{epoch, v.op.generation + 1}
	return PRReviewView{op: op, anchor: a, State: PRReobserve, waiting: true}, op, true
}

// Finish 仅在当前视图应用一次匹配的回包，丢弃无效、迟到或重复结果，不允许覆盖较新结果（包括错误）。
func (v PRReviewView) Finish(op PRReviewOperation, s *PRReviewSample, readErr error) (PRReviewView, bool) {
	if !v.waiting || op != v.op || op.generation == 0 || op.epoch == ([16]byte{}) {
		return v, false
	}
	v.waiting = false
	v.State = projectPRReview(v.anchor, s, readErr)
	return v, true
}

// PRReviewSample 中 nil 表示缺记录，不可从零值推断关闭、执行中、失败或成功。不得拿离线报告补齐。
type PRReviewSample struct {
	First, Last *delivery.TaskDeliveryCheck
	Pull        *PRAuditPullSnapshot
	Run         *PRAuditRunSnapshot
	Observed    *PRCIObservation
}

// prAnchorOK 要求外部事先冻结完整目标，禁止根据本轮响应补填身份。
func prAnchorOK(a PRAuditAnchor) bool {
	return a.Repository == Repository && a.BaseBranch == "main" && a.Policy == prAuditPolicy &&
		a.WorkflowID == prReviewWorkflowID && a.Run != 0 && a.Attempt != 0 && a.Issue != 0 && a.Pull != 0 && a.Issue != a.Pull &&
		contract.ValidEvidenceDigest(a.IssueRevision) && contract.ValidEvidenceDigest(a.TaskDigest) &&
		ValidGitObject(a.Base) && ValidGitObject(a.Head) &&
		ValidGitObject(a.Tree) && ValidGitObject(a.ExpectedIntegration) &&
		a.Base != a.Head && a.ExpectedIntegration != a.Head && a.ExpectedIntegration != a.Base
}

// prLocalPresent 排除缺失的任务与工作树标识，避免将零值当作漂移。
func prLocalPresent(t delivery.TaskDeliveryCheck) bool {
	return t.TaskID != "" && t.TaskRevision > 0 && t.WorkflowID != "" && t.Sequence > 0 && t.Phase != "" &&
		t.ReviewedPlanDigest != "" && t.ProgramEvidenceSHA256 != "" && t.ReviewEvidenceSHA256 != "" && t.VerificationDigest != "" &&
		ValidGitObject(t.Head) && ValidGitObject(t.Tree) && ValidGitObject(t.Parent)
}

// 仅比较同批次完整记录。返回空值表示继续进行状态分类，不表示验收。
func prCheckRecords(a PRAuditAnchor, s *PRReviewSample) PRReviewState {
	if !prAnchorOK(a) || s == nil || s.First == nil || s.Last == nil || s.Pull == nil || s.Run == nil || s.Observed == nil {
		return PRBlocked
	}
	first, last, p, r, o := *s.First, *s.Last, *s.Pull, *s.Run, *s.Observed
	if !prLocalPresent(first) || !prLocalPresent(last) || !p.Complete ||
		p.Repository == "" || p.HeadRepository == "" || p.Pull == 0 || p.Issue == 0 || p.LinkedIssue == 0 || !contract.ValidEvidenceDigest(p.IssueRevision) ||
		!ValidGitObject(p.Head) || !ValidGitObject(p.Base) || !ValidGitObject(p.Tree) || p.BaseBranch == "" ||
		r.Repository == "" || r.Pull == 0 || r.Run == 0 || r.Attempt == 0 || r.WorkflowID == 0 || r.Workflow == "" || r.Event == "" ||
		!ValidGitObject(r.Head) || !ValidGitObject(r.Base) ||
		o.Repository == "" || o.Pull == 0 || !ValidGitObject(o.Head) || !ValidGitObject(o.Base) ||
		o.Workflow == 0 || o.Run == 0 || o.Attempt == 0 {
		return PRBlocked
	}
	d, err := PRTaskDigest(first)
	if err != nil {
		return PRBlocked
	}
	if first != last || d != a.TaskDigest || first.Head != a.Head || first.Tree != a.Tree || first.Parent != a.Base ||
		p.Repository != a.Repository || p.HeadRepository != a.Repository || p.Pull != a.Pull || p.Issue != a.Issue ||
		p.LinkedIssue != a.Issue || p.IssueRevision != a.IssueRevision || p.Head != a.Head || p.Base != a.Base ||
		p.Tree != a.Tree || p.BaseBranch != a.BaseBranch ||
		o.Repository != a.Repository || o.Pull != a.Pull || o.Head != a.Head || o.Base != a.Base ||
		o.Workflow != a.WorkflowID || o.Run != a.Run || o.Attempt != a.Attempt ||
		r.Repository != a.Repository || r.Pull != a.Pull || r.Head != a.Head || r.Base != a.Base ||
		r.WorkflowID != a.WorkflowID || r.Workflow != prAuditWorkflow || r.Event != "pull_request" || r.Run != a.Run || r.Attempt != a.Attempt ||
		(r.TestedCommit != "" && r.TestedCommit != a.ExpectedIntegration) || (r.TestedHead != "" && r.TestedHead != a.Head) ||
		(r.TestedBase != "" && r.TestedBase != a.Base) || (r.TestedRef != "" && r.TestedRef != "refs/pull/"+strconv.FormatUint(a.Pull, 10)+"/merge") {
		return PRStale
	}
	if first.Phase != "waiting_human" || first.Projection != "" || first.Omitted != 0 || first.RecurringSeriesID != "" ||
		first.RecurringSlotIndex != 0 || first.ReworkAttemptsUsed != 0 || !r.Complete || !r.Latest ||
		o.Status == "" || r.Status != o.Status || r.Conclusion != o.Conclusion {
		return PRBlocked
	}
	return ""
}

// prCompareJobs 按作业编号核对两份记录，禁止跨尝试拼接或以顺序推定身份。
func prCompareJobs(a PRAuditAnchor, r PRAuditRunSnapshot, o PRCIObservation) PRReviewState {
	if len(o.Jobs) == 0 || len(o.Jobs) != len(r.Jobs) || len(r.Jobs) > prReviewMaxJobs {
		return PRBlocked
	}
	jobs := make(map[uint64]PRAuditJobSnapshot, len(r.Jobs))
	names := map[string]bool{}
	for _, j := range r.Jobs {
		if j.ID == 0 || j.Run == 0 || j.Attempt == 0 || !knownAuditJob(j.Name) || names[j.Name] || j.Status == "" {
			return PRBlocked
		}
		if j.Run != a.Run || j.Attempt != a.Attempt {
			return PRStale
		}
		if _, ok := jobs[j.ID]; ok {
			return PRBlocked
		}
		jobs[j.ID] = j
		names[j.Name] = true
	}
	for _, j := range o.Jobs {
		if !ValidGitObject(j.Head) || j.Run == 0 || j.Attempt == 0 {
			return PRBlocked
		}
		if j.Head != a.Head || j.Run != a.Run || j.Attempt != a.Attempt {
			return PRStale
		}
		expected, ok := jobs[j.ID]
		if !ok || j.Status != expected.Status || j.Conclusion != expected.Conclusion || j.Name != expected.Name {
			return PRBlocked
		}
		delete(jobs, j.ID)
	}
	return ""
}

// projectPRReview 不保留上次结论；即使本轮数据一致，也至多提示人工复核。
func projectPRReview(a PRAuditAnchor, s *PRReviewSample, readErr error) PRReviewState {
	if readErr != nil {
		return prReadFailure(readErr)
	}
	if state := prCheckRecords(a, s); state != "" {
		return state
	}
	p, r, o := *s.Pull, *s.Run, *s.Observed
	if !p.PullOpen || !p.Unmerged || !p.IssueOpen {
		return PRReconcile
	}
	if !p.NonDraft || !p.NoBlockingReview || !p.Mergeable || !p.CurrentBase || !o.RunAssociationVerified {
		return PRBlocked
	}
	if state := prCompareJobs(a, r, o); state != "" {
		return state
	}
	switch r.Status {
	case "queued", "in_progress", "waiting", "pending", "requested":
		if r.Conclusion != "" {
			return PRBlocked
		}
		return PRPending
	case "completed":
		switch r.Conclusion {
		case "success":
		case "failure", "cancelled", "timed_out", "skipped", "neutral", "action_required", "stale", "startup_failure":
			return PRFailed
		default:
			return PRBlocked
		}
	default:
		return PRBlocked
	}
	// 公开观察器仅返回元数据，不推断实测检出身份；调用方的声明也不等于可信来源。
	if !o.TestedCheckoutVerified {
		return PRBlocked
	}
	if _, err := ReviewPullEvidence(a, *s.First, *s.Last, p, r); err != nil {
		return PRBlocked
	}
	return PRHuman
}
