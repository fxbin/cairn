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
	WorkflowSource *WorkflowScriptArtifactSource
}

// WorkflowScriptArtifactSource 固定同一实例中的一次脚本尝试及预先查得的制品身份。
type WorkflowScriptArtifactSource struct {
	InstanceID  string
	NodeID      string
	Attempt     int
	ReferenceID string
}

// BuilderArtifactInputReview 记清来源和目标的精确范围，不回显额外正文。
type BuilderArtifactInputReview struct {
	Data             BuilderDataReview          `json:"data"`
	ArtifactDigest   string                     `json:"artifact_digest"`
	SourceAttempt    string                     `json:"source_attempt_id,omitempty"`
	SourceDraft      string                     `json:"source_draft_id,omitempty"`
	SourceRevision   uint64                     `json:"source_draft_revision,omitempty"`
	SourceNode       string                     `json:"source_node_id,omitempty"`
	SourceOutput     string                     `json:"source_output_digest,omitempty"`
	SourceField      string                     `json:"source_field,omitempty"`
	ProjectedInput   string                     `json:"projected_input_digest,omitempty"`
	TargetNode       string                     `json:"target_node_id"`
	Digest           string                     `json:"digest"`
	WorkflowArtifact *WorkflowArtifactReference `json:"workflow_artifact,omitempty"`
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
	v, input, err := service.builderLocalArtifactSource(ctx, scope, options)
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
	v.Data, v.TargetNode = review, options.TargetNodeID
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

// builderLocalArtifactSource 按显式来源读取数据；历史脚本制品不能进入模型调用或字段投影。
func (service Service) builderLocalArtifactSource(ctx context.Context, scope WorkflowScope, options BuilderArtifactInputOptions) (BuilderArtifactInputReview, string, error) {
	if source := options.WorkflowSource; source != nil {
		if options.ArtifactDigest != "" || options.SourceField != "" {
			return BuilderArtifactInputReview{}, "", workflow.ErrConflict
		}
		ref, text, err := service.readWorkflowScriptArtifact(ctx, scope, *source)
		if err != nil {
			return BuilderArtifactInputReview{}, "", err
		}
		return BuilderArtifactInputReview{ArtifactDigest: ref.OutputDigest, WorkflowArtifact: &ref}, text, nil
	}
	source, err := service.ReadBuilderModelArtifact(ctx, scope, options.ArtifactDigest)
	if err != nil {
		return BuilderArtifactInputReview{}, "", err
	}
	input, err := projectBuilderArtifactInput(source, options.SourceField)
	if err != nil {
		return BuilderArtifactInputReview{}, "", err
	}
	return BuilderArtifactInputReview{
		ArtifactDigest: options.ArtifactDigest, SourceAttempt: source.AttemptID,
		SourceDraft: source.DraftID, SourceRevision: source.DraftVersion,
		SourceNode: source.NodeID, SourceOutput: source.OutputDigest,
	}, input, nil
}

// readWorkflowScriptArtifact 仅交接原工作区已成功的固定脚本制品，不重新运行或回退到最新尝试。
func (service Service) readWorkflowScriptArtifact(ctx context.Context, scope WorkflowScope, source WorkflowScriptArtifactSource) (WorkflowArtifactReference, string, error) {
	if source.Attempt < 1 || !workflow.DefinitionID(source.NodeID).Valid() || !validBuilderReceiptDigest(source.ReferenceID) {
		return WorkflowArtifactReference{}, "", workflow.ErrConflict
	}
	scope, hash, err := scope.resolve()
	if err != nil {
		return WorkflowArtifactReference{}, "", err
	}
	view, err := service.WorkflowStatus(ctx, scope.Workspace, scope.StateDir, scope.Config, workflow.ID(source.InstanceID))
	if err != nil {
		return WorkflowArtifactReference{}, "", err
	}
	header, err := workflowInstanceEvidenceHeader(view)
	if err != nil {
		return WorkflowArtifactReference{}, "", err
	}
	for _, step := range view.Steps {
		if step.ID != source.NodeID || step.Kind != workflow.StepKindScript {
			continue
		}
		for _, attempt := range step.Attempts {
			if attempt.Number != source.Attempt {
				continue
			}
			ref, err := verifiedWorkflowAttemptArtifact(header, step.ID, attempt)
			if err != nil || ref.ID != source.ReferenceID {
				return WorkflowArtifactReference{}, "", fmt.Errorf("%w: selected script artifact does not match", workflow.ErrConflict)
			}
			execution := workflowExecution{stateDir: scope.StateDir, workspaceHash: hash}
			outputs, err := execution.readWorkflowDependencies([]workflow.Dependency{{StepID: step.ID, Output: attempt.Output}})
			if err != nil {
				return WorkflowArtifactReference{}, "", err
			}
			output := outputs[0]
			if output.RunID != ref.RunID || output.Verification != nil {
				return WorkflowArtifactReference{}, "", fmt.Errorf("%w: script artifact does not match its run", ErrStateCorrupt)
			}
			if output.Truncated || output.Response == "" {
				return WorkflowArtifactReference{}, "", fmt.Errorf("%w: script artifact has no complete text", workflow.ErrConflict)
			}
			return ref, output.Response, nil
		}
	}
	return WorkflowArtifactReference{}, "", fmt.Errorf("%w: verified script attempt not found", workflow.ErrConflict)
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
