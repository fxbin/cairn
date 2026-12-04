// [INPUT]: 当前工作区、明确草案修订及用户单独输入的时间规则。
// [OUTPUT]: 已冻结流程结构和只读时隙。不输出内部领取键。
// [POS]: Studio 门面复用 App 冷读和纯预览，不保存、不启动。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package desktop

import (
	"context"
	"time"

	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

// BuilderReviewLookup 指定工作区内不可变草案版本，不接收“最新”哨兵。
type BuilderReviewLookup struct {
	Workspace string `json:"workspace"`
	DraftID   string `json:"draft_id"`
	Revision  uint64 `json:"revision"`
}

// BuilderTimingReviewRequest 将精确草案摘要和用户输入的时窗绑定。
type BuilderTimingReviewRequest struct {
	BuilderReviewLookup
	DraftDigest     string `json:"draft_digest"`
	FirstAt         string `json:"first_at"`
	IntervalMinutes int    `json:"interval_minutes"`
	WindowMinutes   int    `json:"window_minutes"`
	Count           int    `json:"count"`
}

// BuilderTimingReviewView 仅返回可核对的时隙，不返回任何授权或领取字段。
type BuilderTimingReviewView struct {
	Digest string                      `json:"digest"`
	Slots  []RecurringScheduleSlotView `json:"slots"`
}

// builderReviewScope 拒绝空工作区或未固定的草案版本。
func builderReviewScope(request BuilderReviewLookup) (app.WorkflowScope, error) {
	if request.Workspace == "" || !workflow.DefinitionID(request.DraftID).Valid() || request.Revision == 0 {
		return app.WorkflowScope{}, errInvalid("workspace and exact builder revision are required")
	}
	scope, _, err := desktopWorkflowScope(request.Workspace, "")
	return scope, err
}

// ReadWorkflowBuilderReview 冷读固定草案版本，不写入目录或状态。
func (service *Service) ReadWorkflowBuilderReview(ctx context.Context, request BuilderReviewLookup) (app.WorkflowBuilderVersion, error) {
	scope, err := builderReviewScope(request)
	if err != nil {
		return app.WorkflowBuilderVersion{}, err
	}
	return service.api.service.ReadWorkflowBuilderVersion(ctx, scope, request.DraftID, request.Revision)
}

// builderTimingOptions 统一解析排期预览与虚拟演练的时间范围。
func builderTimingOptions(request BuilderTimingReviewRequest) (app.BuilderScheduleOptions, error) {
	at, err := time.Parse(time.RFC3339, request.FirstAt)
	if err != nil || request.IntervalMinutes < 1 || request.IntervalMinutes > 1440 || request.WindowMinutes < 1 || request.WindowMinutes > request.IntervalMinutes {
		return app.BuilderScheduleOptions{}, errInvalid("invalid builder timing")
	}
	return app.BuilderScheduleOptions{
		DraftID: request.DraftID, Revision: request.Revision, DraftDigest: request.DraftDigest,
		FirstAt: at, Interval: time.Duration(request.IntervalMinutes) * time.Minute,
		Window: time.Duration(request.WindowMinutes) * time.Minute, Count: request.Count,
	}, nil
}

// PreviewWorkflowBuilderTiming 计算有限时窗，不注册、确认或启动。
func (service *Service) PreviewWorkflowBuilderTiming(ctx context.Context, request BuilderTimingReviewRequest) (BuilderTimingReviewView, error) {
	scope, err := builderReviewScope(request.BuilderReviewLookup)
	if err != nil {
		return BuilderTimingReviewView{}, err
	}
	opt, err := builderTimingOptions(request)
	if err != nil {
		return BuilderTimingReviewView{}, err
	}
	view, err := service.api.service.PreviewBuilderSchedule(ctx, scope, opt)
	if err != nil {
		return BuilderTimingReviewView{}, err
	}
	slots := make([]RecurringScheduleSlotView, 0, len(view.Slots))
	for _, slot := range view.Slots {
		slots = append(slots, RecurringScheduleSlotView{Index: slot.Index, At: slot.At, ExpiresAt: slot.ExpiresAt})
	}
	return BuilderTimingReviewView{Digest: view.Digest, Slots: slots}, nil
}
