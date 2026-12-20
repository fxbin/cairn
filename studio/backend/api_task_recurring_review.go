// [INPUT]: 原生前台显式通过的当前 Task、精确选中系列和已提交验收回执。
// [OUTPUT]: 经只读复核的短时下一槽审阅提示，不含执行、领取或再次验收权。
// [POS]: 掉线、核验失败和时隙变化都静默，不改变原 Task 事实或回执。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package desktop

import (
	"context"
	"strconv"
	"sync"
	"time"

	"github.com/fxbin/cairn/internal/app"
)

// TaskRecurringReviewHint 仅呈现当前手动验收命中的一个未来审阅窗口。
type TaskRecurringReviewHint struct {
	TaskID           string    `json:"task_id"`
	AcceptedRevision string    `json:"accepted_revision"`
	WorkflowID       string    `json:"workflow_id"`
	SeriesID         string    `json:"series_id"`
	EventKey         string    `json:"event_key"`
	SlotIndex        int       `json:"slot_index"`
	At               time.Time `json:"at"`
	ReviewOnly       bool      `json:"review_only"`
}

type taskRecurringReviewReader interface {
	ReadRecurringNextForContinue(context.Context, app.TaskScope, string) (app.RecurringNextView, error)
	ReadRecurringScheduleResults(context.Context, app.TaskScope, string) (app.RecurringScheduleResults, error)
	ReadRecurringSchedule(context.Context, app.TaskScope, string) (app.RecurringScheduleView, error)
}

const taskRecurringReviewLifetime = 5 * time.Second

// TaskRecurringReviewReadRequest 只重读本次成功验收所签入的桌面内存观察，不接受自选状态根。
type TaskRecurringReviewReadRequest struct {
	Workspace        string `json:"workspace"`
	TaskID           string `json:"task_id"`
	SeriesID         string `json:"series_id"`
	AcceptedRevision string `json:"accepted_revision"`
	ObservationID    string `json:"observation_id"`
}

// TaskRecurringReviewReadAck 缺少提示是正常结果，独立于原验收回执。
type TaskRecurringReviewReadAck struct {
	Hint *TaskRecurringReviewHint `json:"hint,omitempty"`
}

type pendingTaskRecurringReview struct {
	id, workspace, canonical, stateDir, configuration string
	request                                           TaskControlRequest
	accepted                                          app.Task
	expires                                           time.Time
}

// taskRecurringReviewSlot 只保留桌面当前一次短时观察。编号只是同进程关联，不是能力或凭据。
type taskRecurringReviewSlot struct {
	mu      sync.Mutex
	serial  uint64
	pending *pendingTaskRecurringReview
}

func (slot *taskRecurringReviewSlot) issue(req TaskControlRequest, scope app.TaskScope, accepted app.Task, now time.Time) string {
	slot.mu.Lock()
	defer slot.mu.Unlock()
	if slot.serial == ^uint64(0) {
		return ""
	}
	slot.serial++
	id := strconv.FormatUint(slot.serial, 10)
	// 不缓存 Task 正文、配置对象或运行数据；只留原验收锚点。
	slot.pending = &pendingTaskRecurringReview{id: id, workspace: req.Workspace, canonical: scope.Workspace, stateDir: scope.StateDir,
		configuration: accepted.WorkflowBinding.ConfigFingerprint, request: TaskControlRequest{Action: req.Action, TaskID: req.TaskID,
			ReviewRecurringSeriesID: req.ReviewRecurringSeriesID, Revision: req.Revision, RunID: req.RunID},
		accepted: app.Task{ID: accepted.ID, WorkspaceHash: accepted.WorkspaceHash, State: accepted.State, Revision: accepted.Revision,
			WorkflowBinding: accepted.WorkflowBinding, Completion: accepted.Completion}, expires: now.Add(taskRecurringReviewLifetime)}
	return id
}

func (slot *taskRecurringReviewSlot) take(req TaskRecurringReviewReadRequest, now time.Time) *pendingTaskRecurringReview {
	slot.mu.Lock()
	defer slot.mu.Unlock()
	current := slot.pending
	if current == nil {
		return nil
	}
	if now.IsZero() || !now.Before(current.expires) {
		slot.pending = nil
		return nil
	}
	if req.ObservationID != current.id || req.Workspace != current.workspace || req.TaskID != current.request.TaskID ||
		req.SeriesID != current.request.ReviewRecurringSeriesID || req.AcceptedRevision != strconv.FormatUint(current.accepted.Revision, 10) {
		return nil
	}
	slot.pending = nil
	return current
}

// isLatest 在慢读后挡住被另一笔手动验收取代的观察，不恢复已消费的编号。
func (slot *taskRecurringReviewSlot) isLatest(id string) bool {
	slot.mu.Lock()
	defer slot.mu.Unlock()
	return slot.serial != 0 && id == strconv.FormatUint(slot.serial, 10)
}

// ReadTaskRecurringReviewHint 单独前台复核一次。HTTP 构建在触碰路径或读取前拒绝。
func (service *Service) ReadTaskRecurringReviewHint(ctx context.Context, request TaskRecurringReviewReadRequest) (TaskRecurringReviewReadAck, error) {
	if !nativeTaskRecurringReviewEnabled {
		return TaskRecurringReviewReadAck{}, errInvalid("recurring review pilot is only available in native Studio")
	}
	if ctx.Err() != nil {
		return TaskRecurringReviewReadAck{}, nil
	}
	receipt := service.api.recurringReview.take(request, time.Now())
	if receipt == nil {
		return TaskRecurringReviewReadAck{}, nil
	}
	ctx, cancel := context.WithDeadline(ctx, receipt.expires)
	defer cancel()
	scope, _, err := desktopWorkflowScope(request.Workspace, "")
	if err != nil || scope.Workspace != receipt.canonical || scope.StateDir != receipt.stateDir ||
		scope.Config.Fingerprint() != receipt.configuration || ctx.Err() != nil {
		return TaskRecurringReviewReadAck{}, nil
	}
	hint := checkTaskRecurringReviewHint(ctx, service.api.service, app.TaskScope(scope), receipt.request, receipt.accepted, time.Now)
	if hint == nil || !service.api.recurringReview.isLatest(receipt.id) || !taskRecurringObservationCurrent(ctx, time.Now(), receipt.expires) {
		return TaskRecurringReviewReadAck{}, nil
	}
	return TaskRecurringReviewReadAck{Hint: hint}, nil
}

// taskRecurringObservationCurrent 在可能阻塞的只读操作之后显式关闭过期回执；不把 deadline 当成硬性 I/O 停止保证。
func taskRecurringObservationCurrent(ctx context.Context, now, expires time.Time) bool {
	return ctx.Err() == nil && !now.IsZero() && now.Before(expires)
}

func validTaskRecurringReviewCompletion(req TaskControlRequest, accepted app.Task) bool {
	series := req.ReviewRecurringSeriesID
	binding, evidence := accepted.WorkflowBinding, accepted.Completion
	return req.Action == "complete" && app.WorkflowDefinitionID(series).Valid() && accepted.WorkspaceHash != "" &&
		string(accepted.ID) == req.TaskID && accepted.State == "completed" && accepted.Revision > 1 &&
		accepted.Revision-1 == req.Revision && binding != nil && binding.Attached && binding.RecurringSeriesID == series &&
		binding.RecurringSlotIndex > 0 && binding.MaxModelRequests > 0 && binding.ConfigFingerprint != "" && evidence != nil &&
		evidence.RunID != "" && string(evidence.RunID) == req.RunID && evidence.WorkflowID == binding.WorkflowID &&
		evidence.Sequence > 0 && evidence.EventHash != "" && evidence.EvidenceRef != nil && evidence.EvidenceRef.SHA256 != ""
}

// checkTaskRecurringReviewHint 在原作用域重读，保持确认、占位和时间核验与执行分离。
func checkTaskRecurringReviewHint(ctx context.Context, reader taskRecurringReviewReader, scope app.TaskScope,
	req TaskControlRequest, accepted app.Task, now func() time.Time) *TaskRecurringReviewHint {
	if ctx.Err() != nil || scope.Workspace == "" || scope.StateDir == "" || !validTaskRecurringReviewCompletion(req, accepted) {
		return nil
	}
	series := req.ReviewRecurringSeriesID
	binding, evidence := accepted.WorkflowBinding, accepted.Completion
	view, err := reader.ReadRecurringNextForContinue(ctx, scope, series)
	if err != nil || !view.ReviewOnly || view.SeriesID != series || view.SeriesState != "confirmed" ||
		view.Reason != "future_slot_review" || view.ContinueReview == nil {
		return nil
	}
	review := view.ContinueReview
	wake := review.Wake
	if review.Authorized || wake == nil || !wake.ReviewOnly || wake.SeriesID != series ||
		wake.WorkspaceHash != accepted.WorkspaceHash || wake.EventKey == "" || wake.Slot.Index != binding.RecurringSlotIndex+1 ||
		review.FutureSlotIndex != wake.Slot.Index || review.MaxModelRequestsPerSlot != binding.MaxModelRequests ||
		len(review.Accepted) != binding.RecurringSlotIndex {
		return nil
	}
	last := review.Accepted[len(review.Accepted)-1]
	if last.Index != binding.RecurringSlotIndex || last.TaskID != accepted.ID || last.TaskRevision != accepted.Revision ||
		last.WorkflowID != binding.WorkflowID || last.WorkflowSequence == 0 || last.RunID != evidence.RunID ||
		last.Sequence != evidence.Sequence || last.EventHash != evidence.EventHash || last.EvidenceDigest != evidence.EvidenceRef.SHA256 {
		return nil
	}
	latest, err := reader.ReadRecurringScheduleResults(ctx, scope, series)
	if err != nil || latest.SeriesID != series || latest.State != "confirmed" || wake.Slot.Index > len(latest.Slots) {
		return nil
	}
	// 再读时必须仍看得见原验收。领取库缺失不能被误当成下一槽安全。
	for i, row := range latest.Slots {
		if row.Index != i+1 {
			return nil
		}
		if i < len(review.Accepted) {
			prior := review.Accepted[i]
			if !row.AcceptedPredecessorEvidence || row.State != "workflow_linked" || row.TaskID != prior.TaskID ||
				row.WorkflowID != prior.WorkflowID || row.WorkflowPhase != "completed" {
				return nil
			}
		} else if row.State != "unclaimed" || row.TaskID != "" || row.WorkflowID != "" || row.WorkflowPhase != "" || row.AcceptedPredecessorEvidence {
			return nil
		}
	}
	current := latest.Slots[wake.Slot.Index-1]
	if !current.At.Equal(wake.Slot.At) || !current.ExpiresAt.Equal(wake.Slot.ExpiresAt) {
		return nil
	}
	consent, err := reader.ReadRecurringSchedule(ctx, scope, series)
	spec := consent.Terms.Schedule
	index := wake.Slot.Index
	if err != nil || consent.State != "confirmed" || spec.ID != series || spec.Revision != wake.SeriesRevision ||
		spec.WorkspaceHash != accepted.WorkspaceHash || spec.ConfigFingerprint != review.ConfigFingerprint ||
		spec.RecipeDigest != review.RecipeDigest || !consent.Terms.Sequential ||
		consent.Terms.MaxModelRequestsPerSlot != binding.MaxModelRequests || index > len(consent.Slots) || ctx.Err() != nil {
		return nil
	}
	frozen := consent.Slots[index-1]
	at := now()
	if at.IsZero() || frozen.Index != index || !frozen.At.Equal(wake.Slot.At) ||
		!frozen.ExpiresAt.Equal(wake.Slot.ExpiresAt) || !at.Before(frozen.At) {
		return nil
	}
	return &TaskRecurringReviewHint{
		TaskID: string(accepted.ID), AcceptedRevision: strconv.FormatUint(accepted.Revision, 10),
		WorkflowID: binding.WorkflowID, SeriesID: series, EventKey: wake.EventKey, SlotIndex: index, At: frozen.At, ReviewOnly: true,
	}
}
