// [INPUT]: 原工作区、当前交接以及操作者显式选择的上一批交接。
// [OUTPUT]: 已重验完整前缀关系和实际验收尾锚，仅用于本次只读记忆指导。
// [POS]: 不写入交接、记忆或授权，不接准备、模型输入及派发。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"fmt"
	"slices"

	"github.com/fxbin/cairn/internal/contract"
)

// GoalMemoryLineage 记录本次核验的旧批完整前缀及真实尾项证据，不证明历史上使用了某个续批命令。
type GoalMemoryLineage struct {
	PreviousSequenceDigest string                `json:"previous_sequence_digest"`
	CurrentSequenceDigest  string                `json:"current_sequence_digest"`
	AcceptedPrefix         int                   `json:"accepted_prefix"`
	Predecessor            GoalMemoryLineageTail `json:"predecessor"`
}

// GoalMemoryLineageTail 仅携带受核验的任务身份和验收定位，不包含运行正文。
type GoalMemoryLineageTail struct {
	TaskID           TaskID `json:"task_id"`
	TaskRevision     uint64 `json:"task_revision"`
	WorkflowID       string `json:"workflow_id"`
	ReviewRunID      string `json:"review_run_id"`
	ReviewSequence   uint64 `json:"review_sequence"`
	ReviewEventHash  string `json:"review_event_hash"`
	AcceptanceDigest string `json:"acceptance_digest"`
	EvidenceSHA256   string `json:"evidence_sha256"`
}

// ReviewGoalNextMemoryFromHandoff 通过另一个明确交接仅核验整批验收后的首个续批项，不移交权限。
func (service Service) ReviewGoalNextMemoryFromHandoff(ctx context.Context, scope TaskScope, raw, previous []byte, expected, criterionID string, showGuidance bool) (GoalNextAdmission, error) {
	if len(previous) == 0 || (expected != "" && !validIssueDigest(expected)) ||
		(showGuidance && !validIssueDigest(expected)) ||
		(criterionID != "" && !contract.ValidAcceptanceIdentifier(criterionID)) {
		return GoalNextAdmission{}, fmt.Errorf("%w: an explicit previous handoff and valid memory review anchors are required", ErrTaskConflict)
	}
	var selected *GoalMemoryCriterionReview
	if criterionID != "" {
		selected = &GoalMemoryCriterionReview{CriterionID: criterionID}
	}
	return service.reviewGoalNextMemoryWithLineage(ctx, scope, raw, previous, expected, showGuidance, selected)
}

// verifyGoalMemoryLineage 重读旧交接的完整验收事实，拒绝缺失、替换、移动或未覆盖标准之外的追加。
func (service Service) verifyGoalMemoryLineage(ctx context.Context, scope TaskScope, current goalSequenceScan, previous []byte) (GoalMemoryLineage, error) {
	return service.verifyGoalMemoryLineageAtStatus(ctx, scope, current, previous, goalNextReview)
}

// verifyGoalMemoryLineageAtStatus 共用前缀事实核验；仅已独立核对准备绑定的首启参考入口可要求 blocked。
func (service Service) verifyGoalMemoryLineageAtStatus(ctx context.Context, scope TaskScope, current goalSequenceScan, previous []byte, expectedStatus string) (GoalMemoryLineage, error) {
	old, err := service.scanGoalHandoff(ctx, scope, previous)
	if err != nil {
		return GoalMemoryLineage{}, err
	}
	p, c := old.preview, current.preview
	if p.Status != goalNextListAccepted || p.Total == 0 || p.AcceptedPrefix != p.Total ||
		c.Status != expectedStatus || c.AcceptedPrefix != p.Total || c.Total <= p.Total ||
		p.GoalTaskID != c.GoalTaskID || p.GoalRevision != c.GoalRevision ||
		p.SequenceDigest == c.SequenceDigest || !slices.Equal(old.candidates, current.candidates[:p.Total]) {
		return GoalMemoryLineage{}, fmt.Errorf("%w: previous handoff must be the exact fully accepted prefix of this continuation", ErrTaskConflict)
	}
	a, err := goalMemoryLineageTail(old.predecessor, p.SequenceDigest)
	if err != nil {
		return GoalMemoryLineage{}, err
	}
	b, err := goalMemoryLineageTail(current.predecessor, p.SequenceDigest)
	if err != nil {
		return GoalMemoryLineage{}, err
	}
	if a != b || a.TaskID != old.candidates[p.Total-1].TaskID {
		return GoalMemoryLineage{}, fmt.Errorf("%w: previous acceptance anchor differs from the current prefix", ErrTaskConflict)
	}
	coverage, err := service.goalCriteriaFromProgress(ctx, scope, projectGoalProgress(old))
	if err != nil {
		return GoalMemoryLineage{}, err
	}
	for _, item := range current.candidates[p.Total:] {
		if !slices.ContainsFunc(coverage.Criteria, func(row GoalCriterionCoverage) bool {
			return row.CriterionID == item.CriterionID && row.Uncovered
		}) {
			return GoalMemoryLineage{}, fmt.Errorf("%w: continuation must add previously unlisted goal criteria", ErrTaskConflict)
		}
	}
	return GoalMemoryLineage{PreviousSequenceDigest: p.SequenceDigest, CurrentSequenceDigest: c.SequenceDigest, AcceptedPrefix: p.Total, Predecessor: a}, nil
}

// goalMemoryLineageTail 不接受事后补造的清单关联，只消费扫描已验证的原首启绑定及完成锚。
func goalMemoryLineageTail(view *TaskView, sequenceDigest string) (GoalMemoryLineageTail, error) {
	if view == nil || view.WorkflowBinding == nil || view.Completion == nil ||
		view.WorkflowBinding.GoalSequenceDigest != sequenceDigest || view.Completion.EvidenceRef == nil {
		return GoalMemoryLineageTail{}, fmt.Errorf("%w: accepted predecessor is not bound to the previous goal sequence", ErrTaskConflict)
	}
	b, e := view.WorkflowBinding, view.Completion
	if e.WorkflowID != b.WorkflowID || e.RunID == "" || e.Sequence == 0 || e.EventHash == "" ||
		!validIssueDigest(e.AcceptanceDigest) || !validIssueDigest(e.EvidenceRef.SHA256) {
		return GoalMemoryLineageTail{}, ErrStateCorrupt
	}
	return GoalMemoryLineageTail{TaskID: view.ID, TaskRevision: view.Revision, WorkflowID: b.WorkflowID,
		ReviewRunID: string(e.RunID), ReviewSequence: e.Sequence, ReviewEventHash: e.EventHash,
		AcceptanceDigest: e.AcceptanceDigest, EvidenceSHA256: e.EvidenceRef.SHA256}, nil
}
