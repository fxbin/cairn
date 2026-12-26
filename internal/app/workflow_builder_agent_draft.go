// [INPUT]: 模型发送回执目录、明确目标及本地模板，或已准入的当前预设与精确发送确认。
// [OUTPUT]: 适用于现有受限 Agent 编排的待审阅候选及保存入口可复核的摘要。
// [POS]: 只通过有界无工具候选端；不读取工作区正文、不保存、不排期、不启动 Worker。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

const builderAgentDraftInstructions = builderDraftInstructions +
	"\n当前是只读 Agent 编排，只允许 analyse 和 summarize 执行节点，最后一项必须是 human；不要使用 verify。"

type BuilderAgentDraftSourceReview struct {
	Workspace   string `json:"workspace"`
	Preset      string `json:"preset"`
	Destination string `json:"destination"`
	Model       string `json:"model"`
	Intent      string `json:"intent"`
	DataScope   string `json:"data_scope"`
	Digest      string `json:"digest"`
}

// BuilderAgentCandidateMaxBytes 限制包含草案、审阅和依赖顺序的生成记录。
const BuilderAgentCandidateMaxBytes = 3 * workflow.BuilderProposalLimit

// BuilderAgentDraftCandidate 捆绑只读审阅与可另行确认保存的规范提案。
type BuilderAgentDraftCandidate struct {
	Review   workflow.ReviewedBuilderDraft `json:"review"`
	Proposal json.RawMessage               `json:"proposal"`
}

func (service Service) PreviewBuilderAgentDraftSource(ctx context.Context, scope WorkflowScope, preset, intent string) (BuilderAgentDraftSourceReview, error) {
	if err := ctx.Err(); err != nil {
		return BuilderAgentDraftSourceReview{}, err
	}
	intent, err := workflow.ValidateBuilderIntent(intent)
	if err != nil {
		return BuilderAgentDraftSourceReview{}, err
	}
	scope, hash, err := scope.resolve()
	if err != nil {
		return BuilderAgentDraftSourceReview{}, err
	}
	if err := requireStateOutsideWorkspace(scope.Workspace, scope.StateDir, "builder Agent state must be outside the workspace"); err != nil {
		return BuilderAgentDraftSourceReview{}, err
	}
	if _, err := builderAgentConfig(scope.Config); err != nil {
		return BuilderAgentDraftSourceReview{}, err
	}
	source, err := service.InspectWorkflowBuilderNamedSource(scope, preset)
	if err != nil {
		return BuilderAgentDraftSourceReview{}, err
	}
	view := BuilderAgentDraftSourceReview{Workspace: scope.Workspace, Preset: source.Preset, Destination: source.Destination, Model: source.Model, Intent: intent,
		DataScope: "仅发送下方目标和固定草案格式指引。不发送工作区文件、历史、记忆或工具。"}
	body, err := json.Marshal(struct {
		Domain, WorkspaceHash, StateDir, Config, Instructions string
		View                                                  BuilderAgentDraftSourceReview
	}{"cairn-agent-draft-source-v1", hash, scope.StateDir, scope.Config.Fingerprint(), builderAgentDraftInstructions, view})
	if err != nil {
		return BuilderAgentDraftSourceReview{}, err
	}
	view.Digest = fmt.Sprintf("sha256:%x", sha256.Sum256(body))
	return view, nil
}

// GenerateBuilderAgentDraftCandidate 仅在精确确认后向已准入模型请求无工具候选。
func (service Service) GenerateBuilderAgentDraftCandidate(ctx context.Context, scope WorkflowScope, preset, intent, digest string) (BuilderAgentDraftCandidate, error) {
	v, err := service.PreviewBuilderAgentDraftSource(ctx, scope, preset, intent)
	if err != nil {
		return BuilderAgentDraftCandidate{}, err
	}
	if digest == "" || digest != v.Digest {
		return BuilderAgentDraftCandidate{}, workflow.ErrConflict
	}
	if err := ctx.Err(); err != nil {
		return BuilderAgentDraftCandidate{}, err
	}
	provider, err := service.withModelState(scope.StateDir).providerWithSendPolicy(scope.Config, v.Workspace, refuseBuilderRedirect, true)
	if err != nil {
		return BuilderAgentDraftCandidate{}, workflow.ErrConflict
	}
	review, err := service.DraftWorkflowBuilder(ctx, scope, v.Intent, providerBuilderDrafter{provider: provider, model: v.Model, instructions: builderAgentDraftInstructions})
	if err != nil {
		return BuilderAgentDraftCandidate{}, err
	}
	return service.sealBuilderAgentDraft(ctx, scope, v.Intent, review)
}

// TemplateBuilderAgentDraftCandidate 将目标组装成本地双角度审阅草案，不加载预设、不联网、不保存或启动。
// 两个分支各自拿到目标；汇总依赖双方产出，人工门只接收汇总。
func (service Service) TemplateBuilderAgentDraftCandidate(ctx context.Context, scope WorkflowScope, template, intent string) (BuilderAgentDraftCandidate, error) {
	if template != "dual-review" {
		return BuilderAgentDraftCandidate{}, fmt.Errorf("%w: unknown local Agent template (available: dual-review)", workflow.ErrConflict)
	}
	intent, err := workflow.ValidateBuilderIntent(intent)
	if err != nil {
		return BuilderAgentDraftCandidate{}, err
	}
	const evidencePrompt = "找出支持以下目标的证据，注明证据来源，没有证据就明确说明："
	const gapsPrompt = "独立审阅以下目标，列出反例、缺口和无法判断之处："
	const limit = workflow.BuilderNodeTextLimit - max(len(evidencePrompt), len(gapsPrompt))
	if len(intent) > limit || strings.ContainsAny(intent, "\n\r\t") {
		return BuilderAgentDraftCandidate{}, fmt.Errorf("%w: dual-review needs a single-line objective of at most %d UTF-8 bytes; shorten it and preview again", workflow.ErrConflict, limit)
	}
	draft := workflow.BuilderDraft{Name: "双角度交叉审阅", Nodes: []workflow.BuilderNode{
		{ID: "evidence", Kind: "analyse", Goal: evidencePrompt + intent},
		{ID: "gaps", Kind: "analyse", Goal: gapsPrompt + intent},
		{ID: "summary", Kind: "summarize", Goal: "对照两路输入，区分支持项、冲突项和待核实项，不把推测写成结论。", DependsOn: []string{"evidence", "gaps"}},
		{ID: "review", Kind: "human", Goal: "人工核对汇总结论和未决问题，决定是否接受。", DependsOn: []string{"summary"}},
	}}
	return service.previewBuilderAgentDraft(ctx, scope, intent, draft)
}

// previewBuilderAgentDraft 复用现有工作区草案审阅，不创建执行或保存记录。
func (service Service) previewBuilderAgentDraft(ctx context.Context, scope WorkflowScope, intent string, draft workflow.BuilderDraft) (BuilderAgentDraftCandidate, error) {
	body, err := json.Marshal(draft)
	if err != nil {
		return BuilderAgentDraftCandidate{}, err
	}
	review, err := service.PreviewWorkflowBuilder(ctx, scope, intent, body)
	if err != nil {
		return BuilderAgentDraftCandidate{}, err
	}
	return service.sealBuilderAgentDraft(ctx, scope, intent, review)
}

// sealBuilderAgentDraft 让固定模板和模型候选共用编排兼容性、规范编码及摘要回读校验。
func (service Service) sealBuilderAgentDraft(ctx context.Context, scope WorkflowScope, intent string, review workflow.ReviewedBuilderDraft) (BuilderAgentDraftCandidate, error) {
	if _, err := builderAgentNodes(review.Draft.Nodes); err != nil {
		return BuilderAgentDraftCandidate{}, err
	}
	proposal, err := json.Marshal(review.Draft)
	if err != nil {
		return BuilderAgentDraftCandidate{}, err
	}
	roundtrip, err := service.PreviewWorkflowBuilder(ctx, scope, intent, proposal)
	if err != nil || roundtrip.Digest != review.Digest {
		return BuilderAgentDraftCandidate{}, workflow.ErrConflict
	}
	return BuilderAgentDraftCandidate{Review: review, Proposal: proposal}, nil
}
