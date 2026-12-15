// [INPUT]: 同工作区已审阅且未启动的任务配方、有限 UTC 周期、可选顺序策略、独立时隙限额及明确确认。
// [OUTPUT]: 可审阅、可撤销的周期约定，不创建 Task、领取或 Run。
// [POS]: 与一次性回执分离；不接受绑定 Issue 的计划。同工作区锁内检查锚点后记录。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/cairn/internal/capabilities/workflow/storage/sqlite"
)

// recurringConsentHorizon 限制自确认时刻到最后一个槽位截止的最长时间。
const recurringConsentHorizon = 24 * time.Hour

// RecurringScheduleOptions 锚定用户已经审阅的配方，而不是从会话复制指令。
type RecurringScheduleOptions struct {
	ID                      string
	TaskID                  TaskID
	Anchor                  TaskPlanReviewAnchor
	Draft                   RecurringDraftAnchor
	FirstAt                 time.Time
	Interval                time.Duration
	Window                  time.Duration
	Count                   int
	Sequential              bool
	MaxModelRequestsPerSlot uint64
}

// RecurringScheduleTerms 冻结模板引用和可重算的有限时隙规则。
type RecurringScheduleTerms struct {
	Schedule                workflow.RecurringScheduleSpec `json:"schedule"`
	TaskID                  TaskID                         `json:"task_id"`
	Anchor                  TaskPlanReviewAnchor           `json:"anchor"`
	Definition              WorkflowDefinitionRef          `json:"definition"`
	DraftID                 string                         `json:"draft_id,omitempty"`
	DraftRevision           uint64                         `json:"draft_revision,omitempty"`
	DraftDigest             string                         `json:"draft_digest,omitempty"`
	Sequential              bool                           `json:"sequential,omitempty"`
	MaxModelRequestsPerSlot uint64                         `json:"max_model_requests_per_slot,omitempty"`
}

// RecurringScheduleView 区分只读提议和持久确认，不表示安装或启用。
type RecurringScheduleView struct {
	Terms       RecurringScheduleTerms           `json:"terms"`
	Slots       []workflow.RecurringScheduleSlot `json:"slots"`
	Digest      string                           `json:"digest"`
	State       string                           `json:"state"`
	ConfirmedAt *time.Time                       `json:"confirmed_at,omitempty"`
	RevokedAt   *time.Time                       `json:"revoked_at,omitempty"`
}

// PreviewRecurringSchedule 从现有任务审阅重读配方，不保存任何记录。
func (service Service) PreviewRecurringSchedule(ctx context.Context, scope TaskScope, opt RecurringScheduleOptions) (RecurringScheduleView, error) {
	scope, hash, err := scope.resolve()
	if err != nil {
		return RecurringScheduleView{}, err
	}
	if opt.MaxModelRequestsPerSlot != 0 && scope.Config.Tools.DelegateAsync {
		return RecurringScheduleView{}, errors.New("per-slot model request limit does not support asynchronous delegation")
	}
	ready, err := service.checkRecurringRecipe(ctx, scope, opt.TaskID, opt.Anchor, opt.Draft)
	if err != nil {
		return RecurringScheduleView{}, err
	}
	terms := RecurringScheduleTerms{
		Schedule: workflow.RecurringScheduleSpec{ID: opt.ID, Revision: 1, WorkspaceHash: hash, RecipeDigest: ready.Anchor.Digest, ConfigFingerprint: ready.ConfigFingerprint, FirstAt: opt.FirstAt.UTC(), Interval: opt.Interval, Window: opt.Window, Count: opt.Count},
		TaskID:   ready.TaskID, Anchor: ready.Anchor, Definition: ready.Definition,
		DraftID: opt.Draft.DraftID, DraftRevision: opt.Draft.Revision, DraftDigest: opt.Draft.Digest, Sequential: opt.Sequential, MaxModelRequestsPerSlot: opt.MaxModelRequestsPerSlot,
	}
	view, _, err := buildRecurringScheduleView(terms, time.Now())
	return view, err
}

// checkRecurringRecipe 在预览、确认和执行前共用同一只读检查。独立子任务不能继承或抹去已审来源。
func (service Service) checkRecurringRecipe(ctx context.Context, scope TaskScope, id TaskID, anchor TaskPlanReviewAnchor, draft RecurringDraftAnchor) (ReviewedTaskExecutionAdmission, error) {
	if err := service.checkRecurringDraft(ctx, scope, draft); err != nil {
		return ReviewedTaskExecutionAdmission{}, err
	}
	ready, err := service.CheckReviewedTaskExecution(ctx, scope, id, anchor)
	if err != nil {
		return ReviewedTaskExecutionAdmission{}, err
	}
	if ready.IssueSourceDigest != "" {
		return ReviewedTaskExecutionAdmission{}, fmt.Errorf("%w: a task plan bound to an issue cannot be a recurring recipe", ErrTaskTransition)
	}
	return ready, nil
}

// buildRecurringScheduleView 从冻结范围和观察时间重算独立版本摘要。
func buildRecurringScheduleView(terms RecurringScheduleTerms, observedAt time.Time) (RecurringScheduleView, []byte, error) {
	if !workflow.DefinitionID(terms.TaskID).Valid() || terms.Definition.ID != taskPlanDefinitionID(terms.TaskID) ||
		terms.Anchor.Digest != terms.Schedule.RecipeDigest || terms.Anchor.TaskRevision == 0 || terms.Anchor.DefinitionRevision != terms.Definition.Revision {
		return RecurringScheduleView{}, nil, ErrTaskConflict
	}
	if err := validateRecurringDraftAnchor(terms.recurringDraftAnchor()); err != nil {
		return RecurringScheduleView{}, nil, err
	}
	if err := terms.Definition.Validate(); err != nil {
		return RecurringScheduleView{}, nil, err
	}
	slots, err := terms.Schedule.Slots()
	if err != nil {
		return RecurringScheduleView{}, nil, err
	}
	if !terms.Schedule.FirstAt.After(observedAt) || slots[len(slots)-1].ExpiresAt.After(observedAt.Add(recurringConsentHorizon)) {
		return RecurringScheduleView{}, nil, fmt.Errorf("%w: recurring schedule must start in the future and finish its windows within 24 hours", workflow.ErrConflict)
	}
	body, err := json.Marshal(terms)
	if err != nil {
		return RecurringScheduleView{}, nil, err
	}
	digest := sha256.Sum256(append([]byte("cairn-recurring-consent-v1\x00"), body...))
	return RecurringScheduleView{Terms: terms, Slots: slots, Digest: fmt.Sprintf("sha256:%x", digest), State: "preview"}, body, nil
}

// ConfirmRecurringSchedule 仅对仍精确匹配的未来范围落独立不可覆盖回执。
func (service Service) ConfirmRecurringSchedule(ctx context.Context, scope TaskScope, opt RecurringScheduleOptions, expected string) (RecurringScheduleView, error) {
	scope, hash, err := scope.resolve()
	if err != nil {
		return RecurringScheduleView{}, err
	}
	if expected == "" {
		return RecurringScheduleView{}, workflow.ErrConflict
	}
	lease, err := acquireWorkspaceLock(scope.StateDir, hash)
	if err != nil {
		return RecurringScheduleView{}, err
	}
	defer lease.Release()
	preview, err := service.PreviewRecurringSchedule(ctx, scope, opt)
	if err != nil {
		return RecurringScheduleView{}, err
	}
	now := time.Now().UTC()
	exact, body, err := buildRecurringScheduleView(preview.Terms, now)
	if err != nil {
		return RecurringScheduleView{}, err
	}
	if exact.Digest != expected {
		return RecurringScheduleView{}, fmt.Errorf("%w: recurring proposal changed", workflow.ErrConflict)
	}
	store, err := workflowsqlite.OpenScheduleContinuationStore(ctx, recurringScheduleDBPath(scope.StateDir, hash), false)
	if err != nil {
		return RecurringScheduleView{}, err
	}
	defer store.Close()
	record, err := store.Save(ctx, opt.ID, workflowsqlite.ScheduleContinuationRecord{Body: body, Digest: expected, ConfirmedAt: now})
	if err != nil {
		return RecurringScheduleView{}, err
	}
	return projectRecurringSchedule(record, opt.ID, hash, now)
}

// ReadRecurringSchedule 冷读现有回执，不创建状态、不使用当前版本替代历史锚点。
func (service Service) ReadRecurringSchedule(ctx context.Context, scope TaskScope, id string) (RecurringScheduleView, error) {
	return service.readOrRevokeRecurringSchedule(ctx, scope, id, "")
}

// RevokeRecurringSchedule 匹配精确摘要执行不可逆的撤销，未授权的调用不写数据库。
func (service Service) RevokeRecurringSchedule(ctx context.Context, scope TaskScope, id, expected string) (RecurringScheduleView, error) {
	if expected == "" {
		return RecurringScheduleView{}, workflow.ErrConflict
	}
	return service.readOrRevokeRecurringSchedule(ctx, scope, id, expected)
}

// readOrRevokeRecurringSchedule 在已有回执复核后才允许撤销，读路径不加写锁。
func (service Service) readOrRevokeRecurringSchedule(ctx context.Context, scope TaskScope, id, revoke string) (RecurringScheduleView, error) {
	if !workflow.DefinitionID(id).Valid() {
		return RecurringScheduleView{}, workflow.ErrConflict
	}
	scope, hash, err := scope.resolve()
	if err != nil {
		return RecurringScheduleView{}, err
	}
	if revoke != "" {
		lease, err := acquireWorkspaceLock(scope.StateDir, hash)
		if err != nil {
			return RecurringScheduleView{}, err
		}
		defer lease.Release()
	}
	path := recurringScheduleDBPath(scope.StateDir, hash)
	store, err := workflowsqlite.OpenScheduleContinuationStore(ctx, path, true)
	if os.IsNotExist(err) {
		return RecurringScheduleView{}, ErrWorkflowNotFound
	}
	if err != nil {
		return RecurringScheduleView{}, err
	}
	record, err := store.Read(ctx, id)
	_ = store.Close()
	if errors.Is(err, sql.ErrNoRows) {
		return RecurringScheduleView{}, ErrWorkflowNotFound
	}
	if err != nil {
		return RecurringScheduleView{}, err
	}
	view, err := projectRecurringSchedule(record, id, hash, time.Now())
	if err != nil || revoke == "" {
		return view, err
	}
	if view.Digest != revoke {
		return RecurringScheduleView{}, workflow.ErrConflict
	}
	store, err = workflowsqlite.OpenScheduleContinuationStore(ctx, path, false)
	if err != nil {
		return RecurringScheduleView{}, err
	}
	defer store.Close()
	now := time.Now().UTC()
	record, err = store.Revoke(ctx, id, revoke, now)
	if err != nil {
		return RecurringScheduleView{}, err
	}
	return projectRecurringSchedule(record, id, hash, now)
}

// projectRecurringSchedule 重验规范化内容、工作区、ID 及历史确认时刻。
func projectRecurringSchedule(record workflowsqlite.ScheduleContinuationRecord, id, hash string, now time.Time) (RecurringScheduleView, error) {
	var terms RecurringScheduleTerms
	if err := json.Unmarshal(record.Body, &terms); err != nil || terms.Schedule.ID != id || terms.Schedule.WorkspaceHash != hash {
		return RecurringScheduleView{}, ErrStateCorrupt
	}
	view, body, err := buildRecurringScheduleView(terms, record.ConfirmedAt)
	if err != nil || view.Digest != record.Digest || !bytes.Equal(body, record.Body) {
		return RecurringScheduleView{}, ErrStateCorrupt
	}
	view.ConfirmedAt, view.RevokedAt = &record.ConfirmedAt, record.RevokedAt
	view.State = "confirmed"
	switch {
	case record.RevokedAt != nil:
		view.State = "revoked"
	case now.Before(record.ConfirmedAt):
		view.State = "clock_before_confirmation"
	case !now.Before(view.Slots[len(view.Slots)-1].ExpiresAt):
		view.State = "expired"
	}
	return view, nil
}

// recurringScheduleDBPath 隔离周期回执和一次性调度授权。
func recurringScheduleDBPath(stateDir, hash string) string {
	return filepath.Join(filepath.Dir(scheduleRegistrationDBPath(stateDir, hash)), "schedule-recurring-consents.db")
}
