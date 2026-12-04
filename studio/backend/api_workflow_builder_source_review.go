// [INPUT]: 宿主单独注入的模型、目的地及用户显式填写的目标。
// [OUTPUT]: 无副作用的发送范围预览，确认后返回只读候选。
// [POS]: 默认宿主不注入候选源；此处不构建连接、不启动或保存。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package desktop

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/ports"
)

// WorkflowDraftSource 是宿主独立注入的候选来源；不会读取工作区模型默认值。
type WorkflowDraftSource struct {
	Provider    ports.Provider
	Destination string
	Model       string
}

// BuilderSourceReviewRequest 仅提供用户填写的目标和所在工作区。
type BuilderSourceReviewRequest struct {
	Workspace string `json:"workspace"`
	Intent    string `json:"intent"`
}

// BuilderSourceReviewView 展示目的地、实际提交的目标及该选择的精确摘要。
type BuilderSourceReviewView struct {
	Destination string `json:"destination"`
	Model       string `json:"model"`
	Intent      string `json:"intent"`
	Digest      string `json:"digest"`
}

// BuilderSourceGenerateRequest 携带用户刚才查看的发送范围摘要。
type BuilderSourceGenerateRequest struct {
	BuilderSourceReviewRequest
	ConfirmedDigest string `json:"confirmed_digest"`
}

// BuilderSourceGenerateView 提供只读图和可供既有显式保存入口复核的规范候选。
type BuilderSourceGenerateView struct {
	Review   workflow.ReviewedBuilderDraft `json:"review"`
	Proposal string                        `json:"proposal"`
}

// NewServiceWithWorkflowDraftSource 仅为明确接入的宿主添加来源；默认 NewService 不启用。
func NewServiceWithWorkflowDraftSource(api *API, source WorkflowDraftSource) (*Service, error) {
	destination, err := url.Parse(source.Destination)
	if err != nil || destination.Scheme != "https" || destination.Hostname() == "" ||
		destination.User != nil || destination.RawQuery != "" || destination.Fragment != "" || destination.ForceQuery ||
		source.Provider == nil || strings.TrimSpace(source.Model) == "" {
		return nil, errInvalid("workflow draft source needs a reviewable HTTPS destination and explicit model")
	}
	source.Model = strings.TrimSpace(source.Model)
	service := NewService(api)
	service.workflowDraftSource = &source
	return service, nil
}

// NewServiceWithNamedWorkflowDraftSource 只在宿主显式填入预设名时开启真实来源查找。
func NewServiceWithNamedWorkflowDraftSource(api *API, preset string) *Service {
	service := NewService(api)
	service.namedWorkflowDraftSource = strings.TrimSpace(preset)
	return service
}

// builderSourceReview 重新解析工作区，冻结目标、配置和已注入的目标地址，不请求模型。
func (service *Service) builderSourceReview(request BuilderSourceReviewRequest) (BuilderSourceReviewView, app.WorkflowScope, error) {
	source := service.workflowDraftSource
	if (source == nil && service.namedWorkflowDraftSource == "") || strings.TrimSpace(request.Workspace) == "" {
		return BuilderSourceReviewView{}, app.WorkflowScope{}, workflow.ErrConflict
	}
	intent, err := workflow.ValidateBuilderIntent(request.Intent)
	if err != nil {
		return BuilderSourceReviewView{}, app.WorkflowScope{}, err
	}
	scope, _, err := desktopWorkflowScope(request.Workspace, "")
	if err != nil {
		return BuilderSourceReviewView{}, app.WorkflowScope{}, err
	}
	destination, model := "", ""
	if source != nil {
		destination, model = source.Destination, source.Model
	} else {
		named, err := service.api.service.InspectWorkflowBuilderNamedSource(scope, service.namedWorkflowDraftSource)
		if err != nil {
			return BuilderSourceReviewView{}, app.WorkflowScope{}, err
		}
		destination, model = named.Destination, named.Model
	}
	body, err := json.Marshal([]string{scope.Workspace, scope.Config.Fingerprint(), destination, model, intent})
	if err != nil {
		return BuilderSourceReviewView{}, app.WorkflowScope{}, err
	}
	hash := sha256.Sum256(append([]byte("cairn-studio-builder-source-review-v1\x00"), body...))
	return BuilderSourceReviewView{Destination: destination, Model: model, Intent: intent, Digest: fmt.Sprintf("sha256:%x", hash)}, scope, nil
}

// PreviewWorkflowBuilderSource 展示发送范围，默认无来源时拒绝，不发出网络请求。
func (service *Service) PreviewWorkflowBuilderSource(ctx context.Context, request BuilderSourceReviewRequest) (BuilderSourceReviewView, error) {
	if err := ctx.Err(); err != nil {
		return BuilderSourceReviewView{}, err
	}
	view, _, err := service.builderSourceReview(request)
	return view, err
}

// GenerateWorkflowBuilderSource 仅以相同发送范围生成只读候选，不赋予保存或运行权限。
func (service *Service) GenerateWorkflowBuilderSource(ctx context.Context, request BuilderSourceGenerateRequest) (BuilderSourceGenerateView, error) {
	if err := ctx.Err(); err != nil {
		return BuilderSourceGenerateView{}, err
	}
	view, scope, err := service.builderSourceReview(request.BuilderSourceReviewRequest)
	if err != nil {
		return BuilderSourceGenerateView{}, err
	}
	if request.ConfirmedDigest != view.Digest {
		return BuilderSourceGenerateView{}, workflow.ErrConflict
	}
	var review workflow.ReviewedBuilderDraft
	if source := service.workflowDraftSource; source != nil {
		review, err = service.api.service.DraftWorkflowBuilderWithProvider(ctx, scope, view.Intent, source.Provider, view.Model)
	} else {
		review, err = service.api.service.DraftWorkflowBuilderFromNamedSource(ctx, scope, view.Intent, app.WorkflowBuilderNamedSource{
			Preset: service.namedWorkflowDraftSource, Destination: view.Destination, Model: view.Model,
		})
	}
	if err != nil {
		return BuilderSourceGenerateView{}, err
	}
	raw, err := json.Marshal(review.Draft)
	if err != nil {
		return BuilderSourceGenerateView{}, err
	}
	// 确保规范候选可交回既有保存入口，摘要不变。
	resolved, err := service.api.service.PreviewWorkflowBuilder(ctx, scope, view.Intent, raw)
	if err != nil || resolved.Digest != review.Digest {
		return BuilderSourceGenerateView{}, workflow.ErrConflict
	}
	return BuilderSourceGenerateView{Review: review, Proposal: string(raw)}, nil
}
