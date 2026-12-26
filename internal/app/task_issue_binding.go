// [INPUT]: 操作者单独指定的 Issue 元数据、任务修订和审阅摘要，以及本机交付核对与任务冻结来源。
// [OUTPUT]: 只读绑定候选，或与调用者先前另存的候选摘要比对的结果。
// [POS]: 不读远端正文，不持久化；不是历史来源证明、人工验收或合并授权。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 本文件限定一次性已审任务在人工门前的本地 Issue 绑定观察。
// Author: fxbin
package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"

	"github.com/fxbin/cairn/internal/app/review"
	"github.com/fxbin/cairn/internal/contract"
)

// TaskIssueAnchor 由调用者独立选定，不从 PR 快照、任务正文或 Git 地址推断。
type TaskIssueAnchor struct {
	Repository         string `json:"repository"`
	Issue              uint64 `json:"issue"`
	IssueRevision      string `json:"issue_revision"`
	TaskRevision       uint64 `json:"task_revision"`
	ReviewedPlanDigest string `json:"reviewed_plan_digest"`
}

// matchesFrozenSource 比较候选与已审计划共同的来源字段；完整来源摘要已由计划核对。
// 仅在任务和计划均未声明来源时保留旧任务的离线候选语义。
func (a TaskIssueAnchor) matchesFrozenSource(source *TaskIssueSource, digest string) bool {
	if source == nil {
		return digest == ""
	}
	return digest != "" && source.Repository == a.Repository && source.Issue == a.Issue && source.IssueRevision == a.IssueRevision
}

// TaskIssueCandidate 的任务摘要覆盖完整本地交付回执，状态不参与摘要。
type TaskIssueCandidate struct {
	TaskIssueAnchor
	TaskID     TaskID `json:"task_id"`
	Head       string `json:"head"`
	Sequence   uint64 `json:"sequence"`
	TaskDigest string `json:"task_digest"`
}

// TaskIssueObservation 只说明本次查询与显式输入的关系，不能证明任务创建时已经关联该 Issue。
type TaskIssueObservation struct {
	TaskIssueCandidate
	BindingDigest string `json:"binding_digest"`
	Status        string `json:"status"`
}

// validIssueDigest 复用任务交付的非零摘要判定。
func validIssueDigest(value string) bool { return contract.ValidEvidenceDigest(value) }

// CheckTaskIssueBinding 重新采样严格本地交付证据；expected 为空时只生成待独立留存的候选。
func (service Service) CheckTaskIssueBinding(ctx context.Context, scope TaskScope, id TaskID, head string, seq uint64, anchor TaskIssueAnchor, expected string) (TaskIssueObservation, error) {
	return service.checkTaskIssueBinding(ctx, scope, id, head, seq, anchor, expected, "")
}

// checkTaskIssueBinding 可额外要求已审任务的完整来源摘要；缺省只保留原有离线候选语义。
func (service Service) checkTaskIssueBinding(ctx context.Context, scope TaskScope, id TaskID, head string, seq uint64, anchor TaskIssueAnchor, expected, requiredSourceDigest string) (TaskIssueObservation, error) {
	var empty TaskIssueObservation
	if anchor.Repository != review.Repository || anchor.Issue == 0 || anchor.TaskRevision == 0 ||
		!validIssueDigest(anchor.IssueRevision) || !validIssueDigest(anchor.ReviewedPlanDigest) ||
		(expected != "" && !validIssueDigest(expected)) || !review.ValidGitObject(head) || seq == 0 || id == "" {
		return empty, errors.New("invalid_issue_binding_anchor")
	}
	local, err := service.checkTaskDelivery(ctx, scope, id, head, "", seq, &anchor)
	if err != nil {
		return empty, err
	}
	if (requiredSourceDigest != "" && local.IssueSourceDigest != requiredSourceDigest) ||
		local.TaskID != id || local.Head != head || local.Sequence != seq || local.TaskRevision != anchor.TaskRevision ||
		local.ReviewedPlanDigest != anchor.ReviewedPlanDigest || local.Phase != "waiting_human" ||
		local.Projection != "" || local.Omitted != 0 || local.RecurringSeriesID != "" || local.RecurringSlotIndex != 0 || local.ReworkAttemptsUsed != 0 {
		return empty, errors.New("issue_task_evidence_mismatch")
	}
	taskDigest, err := review.PRTaskDigest(local)
	if err != nil {
		return empty, err
	}
	candidate := TaskIssueCandidate{TaskIssueAnchor: anchor, TaskID: id, Head: head, Sequence: seq, TaskDigest: taskDigest}
	data, err := json.Marshal(candidate)
	if err != nil {
		return empty, err
	}
	sum := sha256.Sum256(append([]byte("cairn/task-issue-candidate/v1\x00"), data...))
	digest := "sha256:" + hex.EncodeToString(sum[:])
	status := "offline_issue_binding_candidate_human_review_required"
	if expected != "" {
		if expected != digest {
			return empty, errors.New("issue_binding_digest_mismatch")
		}
		status = "offline_issue_binding_matches_human_review_required"
	}
	return TaskIssueObservation{TaskIssueCandidate: candidate, BindingDigest: digest, Status: status}, nil
}
