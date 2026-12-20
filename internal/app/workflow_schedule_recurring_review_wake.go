// [INPUT]: 已核验周期、原冻结窗口、读取到的领取状态和前序 Task 验收锚点。
// [OUTPUT]: 可去重的只读审阅唤醒；缺少已验收前序或未来窗口时不生成。
// [POS]: 纯计算。不是事件源、启动凭证或对工作流状态的原子保证。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package app

import (
	"time"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

// RecurringReviewWake 将原验收前缀关联到一个未来审阅窗口，不领取、不签发执行权。
type RecurringReviewWake struct {
	EventKey       string             `json:"event_key"`
	WorkspaceHash  string             `json:"workspace_hash"`
	SeriesID       string             `json:"series_id"`
	SeriesRevision uint64             `json:"series_revision"`
	Slot           RecurringStartSlot `json:"slot"`
	ReviewOnly     bool               `json:"review_only"`
}

// projectRecurringReviewWake 只用同一只读路径重核的 Task 验收与窗口定锚；当前提不成立时不建议补跑。
func projectRecurringReviewWake(stateDir, workspaceHash string, observedAt time.Time, consent RecurringScheduleView, results RecurringScheduleResults,
	view RecurringNextView, review RecurringNextReview) (*RecurringReviewWake, error) {
	if view.Reason != "future_slot_review" || view.AcceptedPrefix == 0 || review.MaxModelRequestsPerSlot == 0 {
		return nil, nil
	}
	schedule := consent.Terms.Schedule
	index := view.AcceptedPrefix
	if stateDir == "" || workspaceHash == "" || schedule.WorkspaceHash != workspaceHash ||
		!view.ReviewOnly || review.Authorized || !view.Sequential || !consent.Terms.Sequential ||
		view.SeriesID != schedule.ID || results.SeriesID != schedule.ID ||
		view.SeriesState != "confirmed" || consent.State != "confirmed" || results.State != "confirmed" ||
		review.RecipeDigest != schedule.RecipeDigest || review.ConfigFingerprint != schedule.ConfigFingerprint ||
		review.MaxModelRequestsPerSlot != consent.Terms.MaxModelRequestsPerSlot ||
		index != len(review.Accepted) || len(consent.Slots) != len(results.Slots) || index >= len(results.Slots) ||
		view.Slot == nil || view.Slot.Index != index+1 || review.FutureSlotIndex != index+1 {
		return nil, ErrStateCorrupt
	}
	slots, err := schedule.Slots()
	if err != nil || len(slots) != len(consent.Slots) {
		return nil, ErrStateCorrupt
	}
	for i, row := range results.Slots {
		frozen := consent.Slots[i]
		if frozen != slots[i] || row.Index != frozen.Index || !row.At.Equal(frozen.At) || !row.ExpiresAt.Equal(frozen.ExpiresAt) {
			return nil, ErrStateCorrupt
		}
		if i >= index {
			if row.State != "unclaimed" || row.AcceptedPredecessorEvidence || row.TaskID != "" || row.WorkflowID != "" || row.WorkflowPhase != "" {
				return nil, ErrStateCorrupt
			}
			continue
		}
		evidence := review.Accepted[i]
		if !row.AcceptedPredecessorEvidence || row.State != "workflow_linked" || row.WorkflowPhase != workflow.RunStateCompleted ||
			evidence.Index != row.Index || evidence.TaskID != row.TaskID || evidence.WorkflowID != row.WorkflowID ||
			evidence.TaskID == "" || evidence.WorkflowID == "" || evidence.TaskRevision == 0 || evidence.WorkflowSequence == 0 ||
			evidence.RunID == "" || evidence.Sequence == 0 || evidence.EventHash == "" || evidence.EvidenceDigest == "" {
			return nil, ErrStateCorrupt
		}
	}
	frozen := consent.Slots[index]
	if observedAt.IsZero() || !observedAt.Before(frozen.At) {
		return nil, nil
	}
	if *view.Slot != results.Slots[index] {
		return nil, ErrStateCorrupt
	}
	slot := RecurringStartSlot{Index: frozen.Index, At: frozen.At.UTC(), ExpiresAt: frozen.ExpiresAt.UTC()}
	// 不包含确认或领取凭证，状态根只参与本地去重键，不随结果输出。
	identity := struct {
		StateDir     string
		Schedule     workflow.RecurringScheduleSpec
		Slot         RecurringStartSlot
		RequestLimit uint64
		Accepted     []RecurringAcceptedSlot
	}{stateDir, schedule, slot, review.MaxModelRequestsPerSlot, review.Accepted}
	key, err := canonicaljson.Fingerprint("cairn.workflow.recurring-review-wake.v1", identity)
	if err != nil {
		return nil, err
	}
	return &RecurringReviewWake{EventKey: key, WorkspaceHash: schedule.WorkspaceHash, SeriesID: schedule.ID,
		SeriesRevision: schedule.Revision, Slot: slot, ReviewOnly: true}, nil
}
