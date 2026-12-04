// [INPUT]: 明确冻结草案和操作员提供的确定性数据绑定。
// [OUTPUT]: 精确审阅凭据或同步实际运算结果，完全不改变持久工作流状态。
// [POS]: 只处理显式数据、不外发、不创建 Agent Run 或调度。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

// BuilderDataOptions 锚定明确的冻结版本与供复核的运算输入。
type BuilderDataOptions struct {
	DraftID     string
	Revision    uint64
	DraftDigest string
	Bindings    []byte
}

// BuilderDataStepView 展示固定操作、依赖与显式文本输入摘要，不回显输入。
type BuilderDataStepView struct {
	NodeID      string   `json:"node_id"`
	Operation   string   `json:"operation,omitempty"`
	DependsOn   []string `json:"depends_on,omitempty"`
	InputBytes  *int     `json:"input_bytes,omitempty"`
	InputDigest string   `json:"input_digest,omitempty"`
}

// BuilderDataReview 绑定素材、操作、版本和依赖，不是定时或 Agent 执行许可。
type BuilderDataReview struct {
	DraftID     string                `json:"draft_id"`
	Revision    uint64                `json:"draft_revision"`
	DraftDigest string                `json:"draft_digest"`
	Steps       []BuilderDataStepView `json:"steps"`
	Digest      string                `json:"digest"`
}

// BuilderDataExecution 仅刻画本次同步操作，结果不冒充 Agent、调度或人工验收记录。
type BuilderDataExecution struct {
	ReceiptDigest string                       `json:"receipt_digest,omitempty"`
	Review        BuilderDataReview            `json:"review"`
	Results       []workflow.BuilderDataResult `json:"results"`
}

// PreviewBuilderData 展示真正可运行的有限计划，不运行节点，不生成结果。
func (service Service) PreviewBuilderData(ctx context.Context, scope WorkflowScope, options BuilderDataOptions) (BuilderDataReview, error) {
	review, _, err := service.compileBuilderData(ctx, scope, options)
	return review, err
}

// ExecuteBuilderData 重新编译同一明确来源和运算后匹配审阅凭据；只同步计算和返回结果。
func (service Service) ExecuteBuilderData(ctx context.Context, scope WorkflowScope, options BuilderDataOptions, expected string) (BuilderDataExecution, error) {
	review, plan, err := service.compileBuilderData(ctx, scope, options)
	if err != nil {
		return BuilderDataExecution{}, err
	}
	if expected == "" || expected != review.Digest {
		return BuilderDataExecution{}, fmt.Errorf("%w: exact data review digest required", workflow.ErrConflict)
	}
	results, err := workflow.ExecuteBuilderDataPlan(ctx, plan)
	if err != nil {
		return BuilderDataExecution{}, err
	}
	return BuilderDataExecution{Review: review, Results: results}, nil
}

// compileBuilderData 复用冻结草案完整性检查，并隔离文本运算与其他审阅模式的摘要。
func (service Service) compileBuilderData(ctx context.Context, scope WorkflowScope, options BuilderDataOptions) (BuilderDataReview, workflow.BuilderDataPlan, error) {
	return service.compileBuilderDataMode(ctx, scope, options, workflow.CompileBuilderDataPlan)
}

// compileBuilderDataMode 绑定冻结草案与显式选择的单一编译入口；普通数据审阅摘要保持不变。
func (service Service) compileBuilderDataMode(ctx context.Context, scope WorkflowScope, options BuilderDataOptions, compile func(workflow.BuilderDraft, []byte) (workflow.BuilderDataPlan, error)) (BuilderDataReview, workflow.BuilderDataPlan, error) {
	if options.Revision == 0 || options.DraftDigest == "" {
		return BuilderDataReview{}, workflow.BuilderDataPlan{}, workflow.ErrConflict
	}
	v, err := service.ReadWorkflowBuilderVersion(ctx, scope, options.DraftID, options.Revision)
	if err != nil {
		return BuilderDataReview{}, workflow.BuilderDataPlan{}, err
	}
	if v.Review.Digest != options.DraftDigest || v.Revision != options.Revision {
		return BuilderDataReview{}, workflow.BuilderDataPlan{}, workflow.ErrConflict
	}
	plan, err := compile(v.Review.Draft, options.Bindings)
	if err != nil {
		return BuilderDataReview{}, workflow.BuilderDataPlan{}, err
	}
	steps := plan.ReviewSteps()
	view := BuilderDataReview{DraftID: v.ID, Revision: v.Revision, DraftDigest: v.Review.Digest, Steps: make([]BuilderDataStepView, 0, len(steps))}
	for _, step := range steps {
		row := BuilderDataStepView{NodeID: step.NodeID, Operation: step.Operation, DependsOn: step.DependsOn}
		if step.Text != nil {
			size := len(*step.Text)
			sum := sha256.Sum256([]byte(*step.Text))
			row.InputBytes, row.InputDigest = &size, fmt.Sprintf("sha256:%x", sum)
		}
		view.Steps = append(view.Steps, row)
	}
	body, err := json.Marshal(view)
	if err != nil {
		return BuilderDataReview{}, workflow.BuilderDataPlan{}, err
	}
	sum := sha256.Sum256(append([]byte("cairn-builder-data-review-v1\x00"), body...))
	view.Digest = fmt.Sprintf("sha256:%x", sum)
	return view, plan, nil
}
