// [INPUT]: 任务创建时冻结的 Issue 来源、独立确认的 Issue 身份和修订、本地交付前后样本及离线 PR/CI 快照。
// [OUTPUT]: 仅在 Issue 语义和原有严格交付条件都一致时返回待人工复核提示。
// [POS]: 显式选择的纯比较入口，不读取来源、不认证快照、不授予执行或合并权限。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package review

import (
	"errors"

	"github.com/fxbin/cairn/internal/app/delivery"
	"github.com/fxbin/cairn/internal/capabilities/task"
)

// ReviewFrozenIssuePullEvidence 是 ReviewPullEvidence 的显式强化模式。调用方从
// 本地持久任务读取 frozen，从独立信任渠道采集 observed；不能从待验 PR 快照
// 或当前锚点反填二者。本函数只比对输入，不能证明远端真实来源或历史授权。
func ReviewFrozenIssuePullEvidence(frozen, observed task.IssueSource, anchor PRAuditAnchor, first, last delivery.TaskDeliveryCheck, pr PRAuditPullSnapshot, run PRAuditRunSnapshot) (PRAuditReport, error) {
	if frozen != observed || frozen.Repository != anchor.Repository || frozen.Issue != anchor.Issue || frozen.IssueRevision != anchor.IssueRevision {
		return PRAuditReport{}, errors.New("frozen_issue_evidence_mismatch")
	}
	digest, err := delivery.IssueDigest(&frozen)
	if err != nil || digest == "" || first.IssueSourceDigest != digest || last.IssueSourceDigest != digest {
		return PRAuditReport{}, errors.New("frozen_issue_evidence_mismatch")
	}
	return ReviewPullEvidence(anchor, first, last, pr, run)
}
