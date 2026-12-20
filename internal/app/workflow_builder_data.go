// [INPUT]: 明确冻结草案和操作员提供的确定性数据绑定。
// [OUTPUT]: 仅构造的绑定、精确审阅凭据或运算结果，不改变持久工作流状态。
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

// BuilderDataParallelLimit 是调用端可展示的本地数据并行上限。
const BuilderDataParallelLimit = workflow.BuilderLocalParallelLimit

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
	MaxParallel int                   `json:"max_parallel,omitempty"`
	Digest      string                `json:"digest"`
}

// BuilderDataExecution 仅刻画本次同步操作，结果不冒充 Agent、调度或人工验收记录。
type BuilderDataExecution struct {
	ReceiptDigest string                       `json:"receipt_digest,omitempty"`
	Review        BuilderDataReview            `json:"review"`
	Results       []workflow.BuilderDataResult `json:"results"`
}

// ConstructBuilderDataBindings 只读取同工作区的明确草案修订，不审阅、确认或执行。
func (service Service) ConstructBuilderDataBindings(ctx context.Context, scope WorkflowScope, id string, revision uint64, digest string, roots []byte) (json.RawMessage, error) {
	if scope.Workspace == "" || scope.StateDir == "" || !validBuilderReceiptDigest(digest) {
		return nil, workflow.ErrConflict
	}
	version, err := service.readBuilderDataVersion(ctx, scope, id, revision, digest)
	if err != nil {
		return nil, err
	}
	return workflow.ConstructBuilderDataBindings(version.Review.Draft, roots)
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

// PreviewBuilderDataWaves 把明确的本地并发上限纳入同一冻结数据计划的审阅摘要。
func (service Service) PreviewBuilderDataWaves(ctx context.Context, scope WorkflowScope, options BuilderDataOptions, limit int) (BuilderDataReview, error) {
	review, _, err := service.compileBuilderDataWaves(ctx, scope, options, limit)
	return review, err
}

// ExecuteBuilderDataWaves 只接受同一有界并发计划的精确确认，不接受串行、模型或周期摘要。
func (service Service) ExecuteBuilderDataWaves(ctx context.Context, scope WorkflowScope, options BuilderDataOptions, limit int, expected string) (BuilderDataExecution, error) {
	review, plan, err := service.compileBuilderDataWaves(ctx, scope, options, limit)
	if err != nil {
		return BuilderDataExecution{}, err
	}
	if expected == "" || expected != review.Digest {
		return BuilderDataExecution{}, fmt.Errorf("%w: exact local wave review digest required", workflow.ErrConflict)
	}
	results, err := workflow.ExecuteBuilderLocalWaves(ctx, plan, limit)
	if err != nil {
		return BuilderDataExecution{}, err
	}
	return BuilderDataExecution{Review: review, Results: results}, nil
}

// compileBuilderDataWaves 只进入纯文本编译入口；并发模式与上限都绑定到确认。
func (service Service) compileBuilderDataWaves(ctx context.Context, scope WorkflowScope, options BuilderDataOptions, limit int) (BuilderDataReview, workflow.BuilderDataPlan, error) {
	if limit < 1 || limit > workflow.BuilderLocalParallelLimit {
		return BuilderDataReview{}, workflow.BuilderDataPlan{}, workflow.ErrConflict
	}
	review, plan, err := service.compileBuilderData(ctx, scope, options)
	if err != nil {
		return BuilderDataReview{}, workflow.BuilderDataPlan{}, err
	}
	review.MaxParallel = limit
	review.Digest, err = builderDataReviewDigest("cairn-builder-local-waves-v1", review)
	return review, plan, err
}

// compileBuilderData 复用冻结草案完整性检查，并隔离文本运算与其他审阅模式的摘要。
func (service Service) compileBuilderData(ctx context.Context, scope WorkflowScope, options BuilderDataOptions) (BuilderDataReview, workflow.BuilderDataPlan, error) {
	return service.compileBuilderDataMode(ctx, scope, options, workflow.CompileBuilderDataPlan)
}

// compileBuilderDataMode 绑定冻结草案与显式选择的单一编译入口；普通数据审阅摘要保持不变。
func (service Service) compileBuilderDataMode(ctx context.Context, scope WorkflowScope, options BuilderDataOptions, compile func(workflow.BuilderDraft, []byte) (workflow.BuilderDataPlan, error)) (BuilderDataReview, workflow.BuilderDataPlan, error) {
	v, err := service.readBuilderDataVersion(ctx, scope, options.DraftID, options.Revision, options.DraftDigest)
	if err != nil {
		return BuilderDataReview{}, workflow.BuilderDataPlan{}, err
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
	view.Digest, err = builderDataReviewDigest("cairn-builder-data-review-v1", view)
	return view, plan, err
}

// readBuilderDataVersion 同一入口拒绝最新版本回退与摘要错配。
func (service Service) readBuilderDataVersion(ctx context.Context, scope WorkflowScope, id string, revision uint64, digest string) (WorkflowBuilderVersion, error) {
	if revision == 0 || digest == "" {
		return WorkflowBuilderVersion{}, workflow.ErrConflict
	}
	version, err := service.ReadWorkflowBuilderVersion(ctx, scope, id, revision)
	if err != nil {
		return WorkflowBuilderVersion{}, err
	}
	if version.Review.Digest != digest || version.Revision != revision {
		return WorkflowBuilderVersion{}, workflow.ErrConflict
	}
	return version, nil
}

// builderDataReviewDigest 按原口径编码摘要为空的审阅正文。
func builderDataReviewDigest(label string, review BuilderDataReview) (string, error) {
	review.Digest = ""
	body, err := json.Marshal(review)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(append([]byte(label+"\x00"), body...))
	return fmt.Sprintf("sha256:%x", sum), nil
}
