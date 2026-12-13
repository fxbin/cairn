// [INPUT]: 有来源的同工作区制品、冻结图和独立启用的命名模型。
// [OUTPUT]: 绑定精确来源及出站内容的审阅，或一次人工确认的同步结果。
// [POS]: 默认本地路径不能调用此模式；无工具、自动重试、排期或持久正文。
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

// BuilderArtifactModelReview 列出实际来源、目的地和两条出站消息，不暴露普通模型确认摘要。
type BuilderArtifactModelReview struct {
	Data           BuilderDataReview `json:"data"`
	ArtifactDigest string            `json:"artifact_digest"`
	SourceAttempt  string            `json:"source_attempt_id"`
	SourceDraft    string            `json:"source_draft_id"`
	SourceRevision uint64            `json:"source_draft_revision"`
	SourceNode     string            `json:"source_node_id"`
	SourceOutput   string            `json:"source_output_digest"`
	TargetNode     string            `json:"target_node_id"`
	Preset         string            `json:"preset"`
	Destination    string            `json:"destination"`
	Model          string            `json:"model"`
	Instruction    string            `json:"instruction"`
	Payload        string            `json:"payload"`
	Digest         string            `json:"digest"`
}

// reviewBuilderArtifactModel 从完整的来源验证和原模型预览组合独立确认域。
func (service Service) reviewBuilderArtifactModel(ctx context.Context, scope WorkflowScope, options BuilderArtifactInputOptions, preset string) (BuilderArtifactModelReview, BuilderDataOptions, string, error) {
	if options.WorkflowSource != nil || options.SourceField != "" || !workflow.DefinitionID(options.TargetNodeID).Valid() {
		return BuilderArtifactModelReview{}, BuilderDataOptions{}, "", workflow.ErrConflict
	}
	source, err := service.ReadBuilderModelArtifact(ctx, scope, options.ArtifactDigest)
	if err != nil {
		return BuilderArtifactModelReview{}, BuilderDataOptions{}, "", err
	}
	data := options.BuilderDataOptions
	data.Bindings, err = insertBuilderArtifactInput(data.Bindings, options.TargetNodeID, source.Text)
	if err != nil {
		return BuilderArtifactModelReview{}, BuilderDataOptions{}, "", err
	}
	model, err := service.PreviewBuilderModelData(ctx, scope, data, preset)
	if err != nil {
		return BuilderArtifactModelReview{}, BuilderDataOptions{}, "", err
	}
	if !builderArtifactFeedsModel(model.Data.Steps, options.TargetNodeID) {
		return BuilderArtifactModelReview{}, BuilderDataOptions{}, "", workflow.ErrConflict
	}
	view := BuilderArtifactModelReview{
		Data: model.Data, ArtifactDigest: options.ArtifactDigest, SourceAttempt: source.AttemptID,
		SourceDraft: source.DraftID, SourceRevision: source.DraftVersion, SourceNode: source.NodeID,
		SourceOutput: source.OutputDigest, TargetNode: options.TargetNodeID,
		Preset: model.Preset, Destination: model.Destination, Model: model.Model, Instruction: model.Instruction, Payload: model.Payload,
	}
	body, err := json.Marshal(struct {
		ModelDigest string                     `json:"model_digest"`
		View        BuilderArtifactModelReview `json:"view"`
	}{model.Digest, view})
	if err != nil {
		return BuilderArtifactModelReview{}, BuilderDataOptions{}, "", err
	}
	sum := sha256.Sum256(append([]byte("cairn-builder-artifact-model-input-v1\x00"), body...))
	view.Digest = fmt.Sprintf("sha256:%x", sum)
	return view, data, model.Digest, nil
}

// builderArtifactFeedsModel 沿稳定拓扑核对用户选择的制品确实进入模型步骤的依赖。
func builderArtifactFeedsModel(steps []BuilderDataStepView, source string) bool {
	influenced := map[string]bool{source: true}
	for _, step := range steps {
		for _, dependency := range step.DependsOn {
			if influenced[dependency] {
				influenced[step.NodeID] = true
				break
			}
		}
		if step.Operation == "summarize_with_model" {
			return influenced[step.NodeID]
		}
	}
	return false
}

// PreviewBuilderArtifactModelInput 展示制品来源和将发送的实际文本，不请求模型。
func (service Service) PreviewBuilderArtifactModelInput(ctx context.Context, scope WorkflowScope, options BuilderArtifactInputOptions, preset string) (BuilderArtifactModelReview, error) {
	view, _, _, err := service.reviewBuilderArtifactModel(ctx, scope, options, preset)
	return view, err
}

// ExecuteBuilderArtifactModelInput 独立确认后复核来源、冻结计划及出站消息，仍只发送一次。
func (service Service) ExecuteBuilderArtifactModelInput(ctx context.Context, scope WorkflowScope, options BuilderArtifactInputOptions, preset, expected string) (BuilderModelDataExecution, error) {
	if expected == "" {
		return BuilderModelDataExecution{}, workflow.ErrConflict
	}
	scope, _, err := scope.resolve()
	if err != nil {
		return BuilderModelDataExecution{}, err
	}
	view, data, modelDigest, err := service.reviewBuilderArtifactModel(ctx, scope, options, preset)
	if err != nil {
		return BuilderModelDataExecution{}, err
	}
	if view.Digest != expected {
		return BuilderModelDataExecution{}, workflow.ErrConflict
	}
	out, err := service.ExecuteBuilderModelData(ctx, scope, data, preset, modelDigest)
	if err != nil {
		return BuilderModelDataExecution{}, err
	}
	out.ReviewDigest = view.Digest
	return out, nil
}
