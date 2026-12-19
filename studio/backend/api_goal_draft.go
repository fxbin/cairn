// [INPUT]: 用户已选工作区、已导入的有界交接正文和显式预算建议。
// [OUTPUT]: Studio 只读下一批任务简报，不透出 Run 凭据或可执行命令。
// [POS]: 仅原生宿主；沿用 Studio 状态目录，不调用 CLI、Provider 或控制器。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package desktop

import (
	"context"
	"path/filepath"
	"strconv"

	"github.com/fxbin/cairn/internal/app"
)

const studioGoalDraftLimit = 8

// GoalBatchDraftRequest 只接收已选择交接的正文和建议预算；调用者不能覆盖 Studio 状态目录。
type GoalBatchDraftRequest struct {
	Workspace                string `json:"workspace"`
	Handoff                  string `json:"handoff"`
	ProposedMaxModelRequests string `json:"proposed_max_model_requests"`
}

// GoalBatchDraftRow 是去除持久证据定位信息后的简报，预算以十进制字符串跨桥传输。
type GoalBatchDraftRow struct {
	CriterionID              string   `json:"criterion_id"`
	Statement                string   `json:"statement"`
	Goal                     string   `json:"goal"`
	Deliverable              string   `json:"deliverable"`
	StopCondition            string   `json:"stop_condition"`
	ProposedMaxModelRequests string   `json:"proposed_max_model_requests"`
	MissingChecks            []string `json:"missing_checks,omitempty"`
}

// GoalBatchDraftView 给出重验后的前缀和待复核建议，不承诺任务可运行。
type GoalBatchDraftView struct {
	Status            string              `json:"status"`
	ReviewOnly        bool                `json:"review_only"`
	AcceptedPrefix    int                 `json:"accepted_prefix"`
	RemainingRequired int                 `json:"remaining_required"`
	Items             []GoalBatchDraftRow `json:"items"`
}

// PreviewGoalBatchDraft 在原生模式重验同一交接，只返回可供人工复核的字段。
func (service *Service) PreviewGoalBatchDraft(ctx context.Context, request GoalBatchDraftRequest) (GoalBatchDraftView, error) {
	if !nativeGoalDraftEnabled {
		return GoalBatchDraftView{}, errInvalid("goal batch draft preview is available only in native Studio")
	}
	budget, err := strconv.ParseUint(request.ProposedMaxModelRequests, 10, 64)
	if !filepath.IsAbs(request.Workspace) || len(request.Handoff) == 0 || len(request.Handoff) > app.GoalHandoffMaxBytes ||
		err != nil || budget == 0 || len(request.ProposedMaxModelRequests) > 20 {
		return GoalBatchDraftView{}, errInvalid("explicit workspace, bounded goal handoff and fresh positive budget suggestion are required")
	}
	scope, _, err := desktopWorkflowScope(request.Workspace, "")
	if err != nil {
		return GoalBatchDraftView{}, err
	}
	draft, err := service.api.service.DraftGoalNextBatch(ctx, app.TaskScope(scope), []byte(request.Handoff), studioGoalDraftLimit, budget)
	if err != nil {
		return GoalBatchDraftView{}, err
	}
	view := GoalBatchDraftView{Status: draft.Status, ReviewOnly: draft.ReviewOnly, AcceptedPrefix: draft.AcceptedPrefix,
		RemainingRequired: draft.RemainingRequired, Items: make([]GoalBatchDraftRow, 0, len(draft.Items))}
	for _, item := range draft.Items {
		view.Items = append(view.Items, GoalBatchDraftRow{CriterionID: item.Criterion.ID, Statement: item.Criterion.Statement,
			Goal: item.Goal, Deliverable: item.Deliverable, StopCondition: item.StopCondition,
			ProposedMaxModelRequests: strconv.FormatUint(item.ProposedMaxModelRequests, 10), MissingChecks: item.MissingChecks})
	}
	return view, nil
}
