// [INPUT]: 显式工作区和状态目录内已经确认的有限周期，以及持久时隙结果。
// [OUTPUT]: 冷读核验的历史验收前缀、首个可审阅未验收位置与只读唤醒键，不回显确认摘要。
// [POS]: 只投影确认和领取证据，不发放启动权，不接管、续跑或判断进程存活。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"fmt"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/domain"
)

// RecurringNextView 汇总有序周期的核验前缀和第一个需要人工查看的位置。
type RecurringNextView struct {
	SeriesID       string               `json:"series_id"`
	SeriesState    string               `json:"series_state"`
	Sequential     bool                 `json:"sequential"`
	AcceptedPrefix int                  `json:"accepted_prefix"`
	Reason         string               `json:"reason"`
	Slot           *RecurringSlotResult `json:"slot,omitempty"`
	Inspect        RecurringNextInspect `json:"inspect"`
	ReviewOnly     bool                 `json:"review_only"`
	ContinueReview *RecurringNextReview `json:"continue_review,omitempty"`
}

// RecurringNextReview 只供操作者检查前序证据和原系列单槽上限，不签发启动材料。
type RecurringNextReview struct {
	Authorized              bool                    `json:"authorized"`
	ConfigFingerprint       string                  `json:"config_fingerprint"`
	RecipeDigest            string                  `json:"recipe_digest"`
	MaxModelRequestsPerSlot uint64                  `json:"max_model_requests_per_slot"`
	FutureSlotIndex         int                     `json:"future_slot_index,omitempty"`
	Accepted                []RecurringAcceptedSlot `json:"accepted_predecessors"`
	Wake                    *RecurringReviewWake    `json:"wake,omitempty"`
}

// RecurringAcceptedSlot 指向核验过的 Task 验收以及关联工作流和 Run，省略证据正文。
type RecurringAcceptedSlot struct {
	Index            int          `json:"index"`
	TaskID           TaskID       `json:"task_id"`
	TaskRevision     uint64       `json:"task_revision"`
	WorkflowID       string       `json:"workflow_id"`
	WorkflowSequence uint64       `json:"workflow_sequence"`
	RunID            domain.RunID `json:"run_id"`
	Sequence         uint64       `json:"seq"`
	EventHash        string       `json:"event_hash"`
	EvidenceDigest   string       `json:"evidence_digest,omitempty"`
}

// RecurringNextInspect 标记应重新读取的证据类型，不包含命令授权或确认材料。
type RecurringNextInspect string

const (
	RecurringInspectSeries   RecurringNextInspect = "series"
	RecurringInspectSlot     RecurringNextInspect = "slot"
	RecurringInspectWorkflow RecurringNextInspect = "workflow"
	RecurringInspectTask     RecurringNextInspect = "task"
)

// ReadRecurringNext 从冷读的领取证据中定位阻塞；返回的未来时隙仍须走独立前台准入。
func (service Service) ReadRecurringNext(ctx context.Context, scope TaskScope, id string) (RecurringNextView, error) {
	return service.readRecurringNext(ctx, scope, id, false)
}

// ReadRecurringNextForContinue 为原有只读查询补充前序验收锚点和该槽预算，不领取时隙。
func (service Service) ReadRecurringNextForContinue(ctx context.Context, scope TaskScope, id string) (RecurringNextView, error) {
	return service.readRecurringNext(ctx, scope, id, true)
}

// readRecurringNext 让普通查询与审阅包使用相同的时隙分类和配方复核。
func (service Service) readRecurringNext(ctx context.Context, scope TaskScope, id string, includeReview bool) (RecurringNextView, error) {
	if scope.Workspace == "" || scope.StateDir == "" {
		return RecurringNextView{}, fmt.Errorf("%w: explicit workspace and state directory are required", workflow.ErrConflict)
	}
	scope, hash, err := scope.resolve()
	if err != nil {
		return RecurringNextView{}, err
	}
	consent, err := service.ReadRecurringSchedule(ctx, scope, id)
	if err != nil {
		return RecurringNextView{}, err
	}
	var observeAccepted func(int, TaskView)
	var accepted []RecurringAcceptedSlot
	if includeReview {
		accepted = make([]RecurringAcceptedSlot, 0, len(consent.Slots))
		observeAccepted = func(index int, owner TaskView) {
			item := RecurringAcceptedSlot{
				Index: index, TaskID: owner.ID, TaskRevision: owner.Revision, WorkflowID: owner.Workflow.WorkflowID,
				WorkflowSequence: owner.Workflow.Sequence, RunID: owner.Completion.RunID,
				Sequence: owner.Completion.Sequence, EventHash: owner.Completion.EventHash,
			}
			if ref := owner.Completion.EvidenceRef; ref != nil {
				item.EvidenceDigest = ref.SHA256
			}
			accepted = append(accepted, item)
		}
	}
	results, err := service.readRecurringScheduleResults(ctx, scope, hash, consent, observeAccepted)
	if err != nil {
		return RecurringNextView{}, err
	}
	view, err := projectRecurringNext(consent, results, scope.Config.Fingerprint(), time.Now())
	if err != nil {
		return view, err
	}
	if view.Reason == "future_slot_review" {
		// 只在预览未来时隙前确认原配方没有漂移；实际领取仍必须重新检查。
		if _, err := service.checkRecurringSource(ctx, scope, consent.Terms); err != nil {
			return RecurringNextView{}, fmt.Errorf("recurring source no longer matches the confirmed plan: %w", err)
		}
	}
	if includeReview {
		review, err := projectRecurringNextReview(consent, view, accepted)
		if err != nil {
			return RecurringNextView{}, err
		}
		// 配方复核期间可能已到时。旧检查结果仍可显示，但不为已到时隙生成新唤醒。
		review.Wake, err = projectRecurringReviewWake(scope.StateDir, hash, time.Now(), consent, results, view, review)
		if err != nil {
			return RecurringNextView{}, err
		}
		view.ContinueReview = &review
	}
	return view, nil
}

// projectRecurringNextReview 只认连续、已核验的前序；未来槽编号不是启动许可。
func projectRecurringNextReview(consent RecurringScheduleView, view RecurringNextView, accepted []RecurringAcceptedSlot) (RecurringNextReview, error) {
	if view.AcceptedPrefix > len(accepted) {
		return RecurringNextReview{}, ErrStateCorrupt
	}
	prefix := accepted[:view.AcceptedPrefix]
	for i, item := range prefix {
		if item.Index != i+1 || item.TaskID == "" || item.TaskRevision == 0 || item.WorkflowID == "" ||
			item.WorkflowSequence == 0 || item.RunID == "" || item.Sequence == 0 || item.EventHash == "" {
			return RecurringNextReview{}, ErrStateCorrupt
		}
	}
	result := RecurringNextReview{
		Authorized: false, Accepted: prefix, ConfigFingerprint: consent.Terms.Schedule.ConfigFingerprint,
		RecipeDigest: consent.Terms.Schedule.RecipeDigest, MaxModelRequestsPerSlot: consent.Terms.MaxModelRequestsPerSlot,
	}
	if result.MaxModelRequestsPerSlot > 0 && view.AcceptedPrefix > 0 && view.Reason == "future_slot_review" && view.Slot != nil {
		result.FutureSlotIndex = view.Slot.Index
	}
	return result, nil
}

// projectRecurringNext 用显式时间归类首个未验收槽位；不把现有工作流终态当作任务验收。
func projectRecurringNext(consent RecurringScheduleView, results RecurringScheduleResults, fingerprint string, now time.Time) (RecurringNextView, error) {
	if results.SeriesID != consent.Terms.Schedule.ID || len(results.Slots) != len(consent.Slots) || len(results.Slots) == 0 {
		return RecurringNextView{}, ErrStateCorrupt
	}
	view := RecurringNextView{
		SeriesID: results.SeriesID, SeriesState: results.State, Sequential: consent.Terms.Sequential, Inspect: RecurringInspectSeries, ReviewOnly: true,
	}
	switch results.State {
	case "revoked":
		view.Reason = "series_revoked"
	case "clock_before_confirmation":
		view.Reason = "clock_before_confirmation"
	case "confirmed", "expired":
	default:
		return RecurringNextView{}, ErrStateCorrupt
	}
	if !view.Sequential {
		if view.Reason == "" {
			view.Reason = "not_sequential"
		}
		return view, nil
	}
	seen := make(map[TaskID]struct{}, len(results.Slots))
	for index, slot := range results.Slots {
		if frozen := consent.Slots[index]; frozen.Index != slot.Index || !frozen.At.Equal(slot.At) || !frozen.ExpiresAt.Equal(slot.ExpiresAt) {
			return RecurringNextView{}, ErrStateCorrupt
		}
		if slot.TaskID != "" {
			if _, duplicate := seen[slot.TaskID]; duplicate {
				return RecurringNextView{}, ErrStateCorrupt
			}
			seen[slot.TaskID] = struct{}{}
		}
		if view.Slot != nil {
			continue
		}
		if slot.AcceptedPredecessorEvidence {
			view.AcceptedPrefix++
			continue
		}
		view.Slot = &slot
	}
	// 撤销与时钟回退不抹去已核验历史，也不能据此生成下一槽建议或唤醒。
	if view.Reason != "" {
		view.Slot = nil
		return view, nil
	}
	if view.Slot == nil {
		view.Reason = "all_slots_accepted"
		return view, nil
	}
	slot := *view.Slot
	switch slot.State {
	case "claimed_needs_reconciliation", "prepared":
		view.Reason, view.Inspect = slot.State, RecurringInspectSlot
	case "workflow_linked":
		switch slot.WorkflowPhase {
		case "waiting_human":
			view.Reason, view.Inspect = "workflow_waiting_for_human", RecurringInspectWorkflow
		case workflow.RunStateCompleted:
			view.Reason, view.Inspect = "task_acceptance_not_verified", RecurringInspectTask
		default:
			view.Reason, view.Inspect = "workflow_requires_inspection", RecurringInspectWorkflow
		}
	case "unclaimed":
		switch {
		case results.State == "expired" || !now.Before(slot.ExpiresAt):
			view.Reason = "missed_slot"
		case !now.Before(slot.At):
			view.Reason = "slot_not_future"
		case fingerprint != consent.Terms.Schedule.ConfigFingerprint:
			view.Reason = "configuration_changed"
		default:
			if slot.Index < len(results.Slots) {
				for _, later := range results.Slots[slot.Index:] {
					if later.State != "unclaimed" {
						view.Reason = "later_claim_requires_inspection"
						return view, nil
					}
				}
			}
			view.Reason = "future_slot_review"
		}
	default:
		return RecurringNextView{}, ErrStateCorrupt
	}
	return view, nil
}
