// [INPUT]: 当前显式工作区和用户给出的数据周期 ID。
// [OUTPUT]: 已核验的时隙与证据摘要，不返回领取键、配置或数据。
// [POS]: Studio 的只读入口，不启动、不改变核验、无隐藏工作区检索。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package desktop

import (
	"context"
	"strings"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

// BuilderDataSeriesRequest 限定一次读取所在的工作区及所选系列。
type BuilderDataSeriesRequest struct {
	Workspace string `json:"workspace"`
	SeriesID  string `json:"series_id"`
}

// BuilderDataSeriesSlotView 裁剪领取键，保留实际可显示时间与证据。
type BuilderDataSeriesSlotView struct {
	RecurringScheduleSlotView
	State         string `json:"state"`
	ReceiptDigest string `json:"receipt_digest,omitempty"`
}

// BuilderDataSeriesDesktopView 传递已验证或确实不可恢复的范围，不声称运行许可。
type BuilderDataSeriesDesktopView struct {
	SeriesID string                      `json:"series_id"`
	State    string                      `json:"state"`
	Slots    []BuilderDataSeriesSlotView `json:"slots"`
}

// ReadBuilderDataSeriesStatus 冷读当前工作区已登记的 DAG 结果，不会开始或恢复周期。
func (service *Service) ReadBuilderDataSeriesStatus(ctx context.Context, request BuilderDataSeriesRequest) (BuilderDataSeriesDesktopView, error) {
	if strings.TrimSpace(request.Workspace) == "" || !workflow.DefinitionID(request.SeriesID).Valid() {
		return BuilderDataSeriesDesktopView{}, errInvalid("workspace and valid series_id are required")
	}
	scope, _, err := desktopWorkflowScope(request.Workspace, "")
	if err != nil {
		return BuilderDataSeriesDesktopView{}, err
	}
	v, err := service.api.service.ReadBuilderDataSeries(ctx, scope, request.SeriesID)
	if err != nil {
		return BuilderDataSeriesDesktopView{}, err
	}
	view := BuilderDataSeriesDesktopView{SeriesID: v.ID, State: v.State, Slots: make([]BuilderDataSeriesSlotView, 0, len(v.Slots))}
	for _, slot := range v.Slots {
		view.Slots = append(view.Slots, BuilderDataSeriesSlotView{
			RecurringScheduleSlotView: RecurringScheduleSlotView{Index: slot.Slot.Index, At: slot.Slot.At, ExpiresAt: slot.Slot.ExpiresAt},
			State:                     slot.State, ReceiptDigest: slot.ReceiptDigest,
		})
	}
	return view, nil
}
