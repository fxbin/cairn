// [INPUT]: 通过 App 审阅用例核对。人工门前的普通任务、独立指定的完整 Issue 来源、已审计划与先前留存的绑定摘要。
// [OUTPUT]: 仅返回本次交付期间公开元数据与冻结来源一致的人工复核提示。
// [POS]: 仅显式调用时匿名复读固定仓库，不证明正文历史或 PR 关联，不触发验收。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"errors"

	"github.com/fxbin/cairn/internal/app/review"
)

// CheckTaskIssueDelivery 在两次严格本地绑定核对之间复读公开 Issue。
// 必须事先独立留存绑定摘要，不接受缺少冻结来源的旧任务；一致仅指离散采样，不构成授权。
func (service Service) CheckTaskIssueDelivery(ctx context.Context, scope TaskScope, id TaskID, head string, seq uint64, anchor TaskIssueAnchor, source TaskIssueSource, expected string) (TaskIssueObservation, error) {
	var empty TaskIssueObservation
	digest, err := taskPlanIssueDigest(&source)
	if err != nil || !validIssueDigest(digest) || !validIssueDigest(expected) || !anchor.matchesFrozenSource(&source, digest) {
		return empty, errors.New("invalid_issue_delivery_anchor")
	}
	read := func() (TaskIssueObservation, error) {
		if err := ctx.Err(); err != nil {
			return empty, err
		}
		return service.checkTaskIssueBinding(ctx, scope, id, head, seq, anchor, expected, digest)
	}
	first, err := read()
	if err != nil {
		return empty, err
	}
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	issue, err := review.ObserveCairnIssue(ctx, source.Issue)
	if err != nil {
		return empty, err
	}
	if issue.State != "open" || issue.Locked || issue.Repository != source.Repository || issue.RepositoryID != source.RepositoryID ||
		issue.Number != source.Issue || issue.IssueID != source.IssueID || issue.MetadataSHA256 != source.IssueRevision {
		return empty, errors.New("issue_delivery_metadata_mismatch")
	}
	last, err := read()
	if err != nil {
		return empty, err
	}
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	if last != first {
		return empty, errors.New("issue_delivery_binding_changed")
	}
	last.Status = "delivery_issue_metadata_matches_human_review_required"
	return last, nil
}
