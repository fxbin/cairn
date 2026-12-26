// [INPUT]: 明确保存的续批审阅 JSON、原物理范围及固定的 B 审阅计划。
// [OUTPUT]: 严格有界的类型化审阅解析或供操作者独立复看之原任务合同与计划。
// [POS]: 只读，不授予授权、建立领取或启动任务。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"unicode/utf8"

	"github.com/fxbin/cairn/internal/canonicaljson"
)

// GoalContinuationReviewMaxBytes 为两份原交接及冻结摘要保留明确上限，包含输出换行。
const GoalContinuationReviewMaxBytes = 2*GoalHandoffMaxBytes + 16384

// DecodeGoalContinuationReviewV1 只接受完整的原类型及重新计算的审阅指纹，拒绝重复键、未知字段、缺失字段、非规范数字和尾随内容。
func DecodeGoalContinuationReviewV1(raw []byte) (GoalContinuationReviewV1, error) {
	if len(raw) == 0 || len(raw) > GoalContinuationReviewMaxBytes || !utf8.Valid(raw) {
		return GoalContinuationReviewV1{}, ErrTaskConflict
	}
	canonical, err := canonicaljson.Marshal(json.RawMessage(raw))
	if err != nil {
		return GoalContinuationReviewV1{}, ErrTaskConflict
	}
	var review GoalContinuationReviewV1
	if err := json.Unmarshal(canonical, &review); err != nil {
		return GoalContinuationReviewV1{}, ErrTaskConflict
	}
	typed, err := canonicaljson.Marshal(review)
	if err != nil || !bytes.Equal(canonical, typed) || review.Version != goalContinuationVersion || !validResidentDigest(review.Digest) {
		return GoalContinuationReviewV1{}, ErrTaskConflict
	}
	digest, err := goalContinuationReviewDigestV1(review)
	if err != nil || digest != review.Digest {
		return GoalContinuationReviewV1{}, ErrTaskConflict
	}
	return review, nil
}

// GoalContinuationPlanDetailsV1 只展示本次精确选中 B 的当前合同与冻结执行计划，不是新的审阅包或授权。
type GoalContinuationPlanDetailsV1 struct {
	Task       TaskDefinition     `json:"task"`
	Definition WorkflowDefinition `json:"definition"`
}

// ReadGoalContinuationPlanDetailsV1 以原审阅重新计算完整准入并核对定义制品，避免在操作者确认之前展示另一版计划。
func (service Service) ReadGoalContinuationPlanDetailsV1(ctx context.Context, scope TaskScope, review GoalContinuationReviewV1) (GoalContinuationPlanDetailsV1, error) {
	previous, err := canonicaljson.Marshal(review.Accepted)
	if err != nil {
		return GoalContinuationPlanDetailsV1{}, err
	}
	p := review.Next.Checkpoint
	anchor := review.Admission.Anchor
	again, err := service.ReviewGoalContinuationV1(ctx, scope, previous, GoalSequenceItem{TaskID: p.TaskID, TaskRevision: anchor.TaskRevision, DefinitionRevision: anchor.DefinitionRevision}, review.Admission.MaxModelRequests)
	if err != nil || again.Digest != review.Digest {
		return GoalContinuationPlanDetailsV1{}, errors.Join(ErrTaskConflict, err)
	}
	item, err := service.GetTask(ctx, scope, p.TaskID)
	if err != nil || item.Revision != anchor.TaskRevision || item.WorkflowBinding != nil {
		return GoalContinuationPlanDetailsV1{}, errors.Join(ErrTaskConflict, err)
	}
	ref := review.Admission.Definition
	definition, actual, err := service.ReadWorkflowDefinitionSnapshot(ctx, WorkflowScope(scope), ref.ID, ref.Revision)
	if err != nil || actual != ref {
		return GoalContinuationPlanDetailsV1{}, errors.Join(ErrTaskConflict, err)
	}
	if err := service.checkGoalContinuationPriorV1(ctx, scope, review); err != nil {
		return GoalContinuationPlanDetailsV1{}, err
	}
	_, _, scopeDigest, err := goalContinuationScopeV1(scope)
	if err != nil || scopeDigest != review.ScopeDigest {
		return GoalContinuationPlanDetailsV1{}, errors.Join(ErrTaskConflict, err)
	}
	return GoalContinuationPlanDetailsV1{Task: item.Definition, Definition: definition}, nil
}
