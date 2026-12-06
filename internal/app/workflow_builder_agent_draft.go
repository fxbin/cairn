// [INPUT]: 明确自然语言目标、已准入的当前预设与精确发送确认。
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
	provider, err := service.providerWithSendPolicy(scope.Config, v.Workspace, refuseBuilderRedirect, true)
	if err != nil {
		return BuilderAgentDraftCandidate{}, workflow.ErrConflict
	}
	review, err := service.DraftWorkflowBuilder(ctx, scope, v.Intent, providerBuilderDrafter{provider: provider, model: v.Model, instructions: builderAgentDraftInstructions})
	if err != nil {
		return BuilderAgentDraftCandidate{}, err
	}
	if _, err := builderAgentNodes(review.Draft.Nodes); err != nil {
		return BuilderAgentDraftCandidate{}, err
	}
	proposal, err := json.Marshal(review.Draft)
	if err != nil {
		return BuilderAgentDraftCandidate{}, err
	}
	roundtrip, err := service.PreviewWorkflowBuilder(ctx, scope, v.Intent, proposal)
	if err != nil || roundtrip.Digest != review.Digest {
		return BuilderAgentDraftCandidate{}, workflow.ErrConflict
	}
	return BuilderAgentDraftCandidate{Review: review, Proposal: proposal}, nil
}
