// [INPUT]: 经 App 读取工作流合同。精确排期预览、显式虚拟时间、逐非人工步骤假结果。
// [OUTPUT]: 所选时间窗口内的模拟状态，不返回领取键。
// [POS]: 只调用 App 演练，不调用工作流执行或审批。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package desktop

import (
	"context"
	"encoding/json"
	"time"

	"github.com/fxbin/cairn/internal/app"
)

// builderRehearsalOutcomeLimit 限定最多八个步骤的草案中非人工步骤的数量。
const builderRehearsalOutcomeLimit = 7

// BuilderRehearsalOutcome 是一个明确选择的模拟结果，不是执行回执。
type BuilderRehearsalOutcome struct {
	NodeID  string `json:"node_id"`
	Outcome string `json:"outcome"`
}

// BuilderRehearsalFixture 是本次模拟的显式假结果集合。
type BuilderRehearsalFixture struct {
	Results []BuilderRehearsalOutcome `json:"results"`
}

// BuilderRehearsalRequest 携带原预览输入与精确摘要，不以当前时间代替。
type BuilderRehearsalRequest struct {
	BuilderTimingReviewRequest
	PreviewDigest string `json:"preview_digest"`
	ObserveAt     string `json:"observe_at"`
	BuilderRehearsalFixture
}

// BuilderRehearsalView 只暴露可见时隙编号和演练结果。
type BuilderRehearsalView struct {
	SlotIndex int               `json:"slot_index"`
	Graph     app.BuilderDryRun `json:"graph"`
}

// RehearseWorkflowBuilderTiming 在虚拟窗口中投影模拟传播；人工节点由 App 拒绝注入。
func (service *Service) RehearseWorkflowBuilderTiming(ctx context.Context, request BuilderRehearsalRequest) (BuilderRehearsalView, error) {
	scope, err := builderReviewScope(request.BuilderReviewLookup)
	if err != nil {
		return BuilderRehearsalView{}, err
	}
	opt, err := builderTimingOptions(request.BuilderTimingReviewRequest)
	if err != nil {
		return BuilderRehearsalView{}, err
	}
	at, err := time.Parse(time.RFC3339, request.ObserveAt)
	if err != nil || len(request.Results) == 0 || len(request.Results) > builderRehearsalOutcomeLimit {
		return BuilderRehearsalView{}, errInvalid("invalid rehearsal time or outcomes")
	}
	for _, result := range request.Results {
		if !app.WorkflowDefinitionID(result.NodeID).Valid() || (result.Outcome != "passed" && result.Outcome != "failed") {
			return BuilderRehearsalView{}, errInvalid("invalid rehearsal outcome")
		}
	}
	fixture, err := json.Marshal(request.BuilderRehearsalFixture)
	if err != nil {
		return BuilderRehearsalView{}, err
	}
	view, err := service.api.service.DryRunBuilderSchedule(ctx, scope, opt, request.PreviewDigest, at, fixture)
	if err != nil {
		return BuilderRehearsalView{}, err
	}
	if view.Window.Next.Slot == nil {
		return BuilderRehearsalView{}, app.ErrWorkflowDefinitionConflict
	}
	return BuilderRehearsalView{SlotIndex: view.Window.Next.Slot.Index, Graph: view.Graph}, nil
}
