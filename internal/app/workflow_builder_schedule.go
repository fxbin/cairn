// [INPUT]: 显式冻结的流程草案版本、精确摘要和操作员独立输入的周期。
// [OUTPUT]: 只读时隙与假定时钟下的观察，不代表一次性或周期授权。
// [POS]: 没有写入、领取、任务、计时器、Provider 或派发入口。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

// BuilderScheduleOptions 固定一个明确的草案版本与操作员独立指定的时窗。
type BuilderScheduleOptions struct {
	DraftID     string
	Revision    uint64
	DraftDigest string
	FirstAt     time.Time
	Interval    time.Duration
	Window      time.Duration
	Count       int
}

// BuilderSchedulePreview 只展示固定版本的有限时隙。摘要不能作为执行授权。
type BuilderSchedulePreview struct {
	DraftID     string                           `json:"draft_id"`
	Revision    uint64                           `json:"revision"`
	DraftDigest string                           `json:"draft_digest"`
	Name        string                           `json:"name"`
	Schedule    workflow.RecurringScheduleSpec   `json:"schedule"`
	Slots       []workflow.RecurringScheduleSlot `json:"slots"`
	Digest      string                           `json:"digest"`
	ReviewOnly  bool                             `json:"review_only"`
}

// BuilderScheduleSimulation 使用提供的时间投影候选，未开始、领取或补跑任何槽位。
type BuilderScheduleSimulation struct {
	ScheduleDigest string                         `json:"schedule_digest"`
	ObservedAt     time.Time                      `json:"observed_at"`
	Next           workflow.RecurringSlotDecision `json:"next"`
	Simulated      bool                           `json:"simulated"`
}

// PreviewBuilderSchedule 将时间规则与冷读到的确切草案版本绑定，不使用“最新”或建议值。
func (service Service) PreviewBuilderSchedule(ctx context.Context, scope WorkflowScope, opt BuilderScheduleOptions) (BuilderSchedulePreview, error) {
	if !workflow.DefinitionID(opt.DraftID).Valid() || opt.Revision == 0 || opt.DraftDigest == "" {
		return BuilderSchedulePreview{}, workflow.ErrConflict
	}
	scope, hash, err := scope.resolve()
	if err != nil {
		return BuilderSchedulePreview{}, err
	}
	stored, err := service.ReadWorkflowBuilderVersion(ctx, scope, opt.DraftID, opt.Revision)
	if err != nil {
		return BuilderSchedulePreview{}, err
	}
	if stored.Revision != opt.Revision || stored.Review.Digest != opt.DraftDigest {
		return BuilderSchedulePreview{}, fmt.Errorf("%w: builder draft revision or digest changed", workflow.ErrConflict)
	}
	spec := workflow.RecurringScheduleSpec{
		ID: stored.ID, Revision: stored.Revision, WorkspaceHash: hash, RecipeDigest: stored.Review.Digest,
		ConfigFingerprint: scope.Config.Fingerprint(), FirstAt: opt.FirstAt.UTC(), Interval: opt.Interval, Window: opt.Window, Count: opt.Count,
	}
	slots, err := spec.Slots()
	if err != nil {
		return BuilderSchedulePreview{}, err
	}
	now := time.Now().UTC()
	if !spec.FirstAt.After(now) || slots[len(slots)-1].ExpiresAt.After(now.Add(recurringConsentHorizon)) {
		return BuilderSchedulePreview{}, fmt.Errorf("%w: schedule preview requires future slots within 24 hours", workflow.ErrConflict)
	}
	body, err := json.Marshal(spec)
	if err != nil {
		return BuilderSchedulePreview{}, err
	}
	digest := sha256.Sum256(append([]byte("cairn-builder-schedule-preview-v1\x00"), body...))
	return BuilderSchedulePreview{DraftID: stored.ID, Revision: stored.Revision, DraftDigest: stored.Review.Digest,
		Name: stored.Review.Draft.Name, Schedule: spec, Slots: slots, Digest: fmt.Sprintf("sha256:%x", digest), ReviewOnly: true}, nil
}

// SimulateBuilderSchedule 对同一已展示的摘要做纯观察，不启动机器时钟或改状态。
func (service Service) SimulateBuilderSchedule(ctx context.Context, scope WorkflowScope, opt BuilderScheduleOptions, expected string, at time.Time) (BuilderScheduleSimulation, error) {
	if expected == "" || at.IsZero() {
		return BuilderScheduleSimulation{}, workflow.ErrConflict
	}
	preview, err := service.PreviewBuilderSchedule(ctx, scope, opt)
	if err != nil {
		return BuilderScheduleSimulation{}, err
	}
	if preview.Digest != expected {
		return BuilderScheduleSimulation{}, fmt.Errorf("%w: exact schedule preview digest required", workflow.ErrConflict)
	}
	result, err := preview.Schedule.NextSlot(at, nil)
	if err != nil {
		return BuilderScheduleSimulation{}, err
	}
	return BuilderScheduleSimulation{ScheduleDigest: preview.Digest, ObservedAt: at.UTC(), Next: result, Simulated: true}, nil
}
