// [INPUT]: 同工作区的已核验制品、明确目标根节点与冻结数据计划。
// [OUTPUT]: 精确来源审阅，确认后仅执行本地文本运算。
// [POS]: 不接模型、调度、外部工具或隐式文件读取，不写入新状态。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"unicode/utf8"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

// BuilderArtifactInputOptions 把一个明确制品锚定到一个显式根节点，不能替换任意输入。
type BuilderArtifactInputOptions struct {
	BuilderDataOptions
	ArtifactDigest string
	TargetNodeID   string
	SourceField    string
}

// BuilderArtifactInputReview 记清来源和目标的精确范围，不回显额外正文。
type BuilderArtifactInputReview struct {
	Data           BuilderDataReview `json:"data"`
	ArtifactDigest string            `json:"artifact_digest"`
	SourceAttempt  string            `json:"source_attempt_id"`
	SourceDraft    string            `json:"source_draft_id"`
	SourceRevision uint64            `json:"source_draft_revision"`
	SourceNode     string            `json:"source_node_id"`
	SourceOutput   string            `json:"source_output_digest"`
	SourceField    string            `json:"source_field,omitempty"`
	ProjectedInput string            `json:"projected_input_digest,omitempty"`
	TargetNode     string            `json:"target_node_id"`
	Digest         string            `json:"digest"`
}

// BuilderArtifactInputExecution 仅返回这次本地计算，不保存新制品。
type BuilderArtifactInputExecution struct {
	ReviewDigest string                       `json:"review_digest"`
	Results      []workflow.BuilderDataResult `json:"results"`
}

// insertBuilderArtifactInput 只补一个没有手填文本的 normalize_text 绑定。
func insertBuilderArtifactInput(raw []byte, target, text string) ([]byte, error) {
	if len(raw) == 0 || len(raw) > 16*1024 || !utf8.Valid(raw) {
		return nil, workflow.ErrConflict
	}
	var data struct {
		Bindings []workflow.BuilderDataBinding `json:"bindings"`
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&data) != nil || len(data.Bindings) < 1 || len(data.Bindings) > 7 {
		return nil, workflow.ErrConflict
	}
	var extra json.RawMessage
	if decoder.Decode(&extra) != io.EOF {
		return nil, workflow.ErrConflict
	}
	found := false
	for i, entry := range data.Bindings {
		if entry.NodeID != target {
			continue
		}
		if found || entry.Text != nil || entry.Operation != "normalize_text" {
			return nil, workflow.ErrConflict
		}
		found = true
		data.Bindings[i].Text = &text
	}
	if !found {
		return nil, workflow.ErrConflict
	}
	return json.Marshal(data)
}

// projectBuilderArtifactInput 只接受固定结构报告的一个显式字段，不解释 JSON 路径或字符串内容。
func projectBuilderArtifactInput(source BuilderModelArtifact, field string) (string, error) {
	if field == "" {
		return source.Text, nil
	}
	if source.OutputFormat != workflow.BuilderStructuredSummaryV1 {
		return "", workflow.ErrConflict
	}
	var report workflow.BuilderStructuredSummary
	if json.Unmarshal([]byte(source.Text), &report) != nil {
		return "", ErrStateCorrupt
	}
	var selected []string
	switch field {
	case "summary":
		return report.Summary, nil
	case "key_points":
		selected = report.KeyPoints
	case "open_questions":
		selected = report.OpenQuestions
	default:
		return "", workflow.ErrConflict
	}
	if len(selected) == 0 {
		return "", fmt.Errorf("%w: selected report field is empty", workflow.ErrConflict)
	}
	body, err := json.Marshal(selected)
	return string(body), err
}

// compileBuilderArtifactInput 冷读受限本地库，然后让原编译器再次拒绝非根节点和模型操作。
func (service Service) compileBuilderArtifactInput(ctx context.Context, scope WorkflowScope, options BuilderArtifactInputOptions) (BuilderArtifactInputReview, workflow.BuilderDataPlan, error) {
	scope, hash, err := scope.resolve()
	if err != nil {
		return BuilderArtifactInputReview{}, workflow.BuilderDataPlan{}, err
	}
	if !workflow.DefinitionID(options.TargetNodeID).Valid() {
		return BuilderArtifactInputReview{}, workflow.BuilderDataPlan{}, workflow.ErrConflict
	}
	source, err := service.ReadBuilderModelArtifact(ctx, scope, options.ArtifactDigest)
	if err != nil {
		return BuilderArtifactInputReview{}, workflow.BuilderDataPlan{}, err
	}
	input, err := projectBuilderArtifactInput(source, options.SourceField)
	if err != nil {
		return BuilderArtifactInputReview{}, workflow.BuilderDataPlan{}, err
	}
	data := options.BuilderDataOptions
	data.Bindings, err = insertBuilderArtifactInput(data.Bindings, options.TargetNodeID, input)
	if err != nil {
		return BuilderArtifactInputReview{}, workflow.BuilderDataPlan{}, err
	}
	review, plan, err := service.compileBuilderData(ctx, scope, data)
	if err != nil {
		return BuilderArtifactInputReview{}, workflow.BuilderDataPlan{}, err
	}
	v := BuilderArtifactInputReview{
		Data: review, ArtifactDigest: options.ArtifactDigest, SourceAttempt: source.AttemptID,
		SourceDraft: source.DraftID, SourceRevision: source.DraftVersion, SourceNode: source.NodeID,
		SourceOutput: source.OutputDigest, TargetNode: options.TargetNodeID,
	}
	if options.SourceField != "" {
		sum := sha256.Sum256([]byte(input))
		v.SourceField, v.ProjectedInput = options.SourceField, fmt.Sprintf("sha256:%x", sum)
	}
	body, err := json.Marshal(struct {
		Workspace string                     `json:"workspace_hash"`
		Review    BuilderArtifactInputReview `json:"review"`
	}{hash, v})
	if err != nil {
		return BuilderArtifactInputReview{}, workflow.BuilderDataPlan{}, err
	}
	sum := sha256.Sum256(append([]byte("cairn-builder-artifact-local-input-v1\x00"), body...))
	v.Digest = fmt.Sprintf("sha256:%x", sum)
	return v, plan, nil
}

// PreviewBuilderArtifactInput 只核对明确来源与计划，不运行或写入。
func (service Service) PreviewBuilderArtifactInput(ctx context.Context, scope WorkflowScope, options BuilderArtifactInputOptions) (BuilderArtifactInputReview, error) {
	view, _, err := service.compileBuilderArtifactInput(ctx, scope, options)
	return view, err
}

// ExecuteBuilderArtifactInput 只有独立来源摘要精确匹配才同步执行确定性 DAG。
func (service Service) ExecuteBuilderArtifactInput(ctx context.Context, scope WorkflowScope, options BuilderArtifactInputOptions, expected string) (BuilderArtifactInputExecution, error) {
	if expected == "" {
		return BuilderArtifactInputExecution{}, workflow.ErrConflict
	}
	view, plan, err := service.compileBuilderArtifactInput(ctx, scope, options)
	if err != nil {
		return BuilderArtifactInputExecution{}, err
	}
	if view.Digest != expected {
		return BuilderArtifactInputExecution{}, workflow.ErrConflict
	}
	result, err := workflow.ExecuteBuilderDataPlan(ctx, plan)
	if err != nil {
		return BuilderArtifactInputExecution{}, err
	}
	return BuilderArtifactInputExecution{ReviewDigest: view.Digest, Results: result}, nil
}
