// [INPUT]: 明确自然语言、普通候选或单事项双角色素材，以及原保存所需摘要。
// [OUTPUT]: 只读候选或草案库中的新版本，不引入执行权限。
// [POS]: 桌面桥复用 App 的校验与比较写入，不接模型或调度。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package desktop

import (
	"context"
	"strings"

	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

// BuilderCandidateRequest 只包含明确输入，不从聊天历史或工作区取材。
type BuilderCandidateRequest struct {
	Workspace   string  `json:"workspace"`
	Intent      string  `json:"intent"`
	Proposal    string  `json:"proposal"`
	PreviewMode *string `json:"preview_mode,omitempty"`
}

// BuilderCandidateSaveRequest 将同一候选与用户确认的目标修订绑定。
type BuilderCandidateSaveRequest struct {
	BuilderCandidateRequest
	DraftID          string `json:"draft_id"`
	ExpectedRevision uint64 `json:"expected_revision"`
	ConfirmedDigest  string `json:"confirmed_digest"`
}

// builderCandidateScope 校验输入尺寸并解析当前显式工作区。
func builderCandidateScope(request BuilderCandidateRequest) (app.WorkflowScope, error) {
	if strings.TrimSpace(request.Workspace) == "" || len(request.Intent) > workflow.BuilderIntentLimit || len(request.Proposal) > workflow.BuilderProposalLimit {
		return app.WorkflowScope{}, errInvalid("explicit workspace and bounded draft are required")
	}
	scope, _, err := desktopWorkflowScope(request.Workspace, "")
	return scope, err
}

// PreviewWorkflowBuilderCandidate 复核普通候选，或显式以同一字段提供有界双角色素材。
func (service *Service) PreviewWorkflowBuilderCandidate(ctx context.Context, request BuilderCandidateRequest) (workflow.ReviewedBuilderDraft, error) {
	if request.PreviewMode != nil {
		if *request.PreviewMode != "case-assignment" || strings.TrimSpace(request.Workspace) == "" ||
			len(request.Intent) > workflow.BuilderIntentLimit || len(request.Proposal) == 0 || len(request.Proposal) > app.BuilderAgentCaseAssignmentInputLimit {
			return workflow.ReviewedBuilderDraft{}, errInvalid("explicit workspace and bounded case assignment are required")
		}
		assignment, err := app.CompileBuilderAgentCaseAssignment(request.Intent, []byte(request.Proposal))
		if err != nil {
			return workflow.ReviewedBuilderDraft{}, err
		}
		scope, err := builderCandidateScope(request)
		if err != nil {
			return workflow.ReviewedBuilderDraft{}, err
		}
		candidate, err := service.api.service.PreviewBuilderAgentCaseAssignment(ctx, scope, assignment)
		return candidate.Review, err
	}
	scope, err := builderCandidateScope(request)
	if err != nil {
		return workflow.ReviewedBuilderDraft{}, err
	}
	return service.api.service.PreviewWorkflowBuilder(ctx, scope, request.Intent, []byte(request.Proposal))
}

// SaveWorkflowBuilderCandidate 使用精确摘要和基准版本写入草案库。
func (service *Service) SaveWorkflowBuilderCandidate(ctx context.Context, request BuilderCandidateSaveRequest) (app.WorkflowBuilderVersion, error) {
	if request.PreviewMode != nil {
		return app.WorkflowBuilderVersion{}, errInvalid("preview mode cannot be used to save a draft")
	}
	scope, err := builderCandidateScope(request.BuilderCandidateRequest)
	if err != nil {
		return app.WorkflowBuilderVersion{}, err
	}
	return service.api.service.SaveWorkflowBuilderVersion(ctx, scope, request.DraftID, request.ExpectedRevision, request.Intent, []byte(request.Proposal), request.ConfirmedDigest)
}
