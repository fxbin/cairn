// [INPUT]: 模型发送回执目录、显式指定并有效准入的工作区预设及当前发送确认。
// [OUTPUT]: 只读的可审阅草案，不保存、不启动。
// [POS]: 默认不选预设；不发探测，不跟随 HTTP 重定向。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"net/http"
	"net/url"
	"strings"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

// WorkflowBuilderNamedSource 是已核验预设的发送范围，不包含凭据。
type WorkflowBuilderNamedSource struct {
	Preset      string
	Destination string
	Model       string
}

// InspectWorkflowBuilderNamedSource 不探测或读凭据；核验显式预设仍是当前预设并已准入。
func (service Service) InspectWorkflowBuilderNamedSource(scope WorkflowScope, name string) (WorkflowBuilderNamedSource, error) {
	scope, hash, err := scope.resolve()
	if err != nil {
		return WorkflowBuilderNamedSource{}, err
	}
	p := scope.Config.Provider
	if name == "" || name != p.Use || strings.TrimSpace(p.Model) == "" {
		return WorkflowBuilderNamedSource{}, workflow.ErrConflict
	}
	endpoint, err := url.Parse(p.BaseURL)
	if err != nil || endpoint.Scheme != "https" || endpoint.Hostname() == "" || endpoint.User != nil ||
		endpoint.RawQuery != "" || endpoint.Fragment != "" || endpoint.ForceQuery {
		return WorkflowBuilderNamedSource{}, workflow.ErrConflict
	}
	status, err := checkAdmissionGate(scope.StateDir, hash, scope.Config)
	if err != nil || !status.Admitted {
		return WorkflowBuilderNamedSource{}, workflow.ErrConflict
	}
	return WorkflowBuilderNamedSource{Preset: name, Destination: p.BaseURL, Model: p.Model}, nil
}

// DraftWorkflowBuilderFromNamedSource 复核原确认目的地后单次请求，不装配普通 Agent。
func (service Service) DraftWorkflowBuilderFromNamedSource(ctx context.Context, scope WorkflowScope, intent string, expected WorkflowBuilderNamedSource) (workflow.ReviewedBuilderDraft, error) {
	if err := ctx.Err(); err != nil {
		return workflow.ReviewedBuilderDraft{}, err
	}
	if _, err := workflow.ValidateBuilderIntent(intent); err != nil {
		return workflow.ReviewedBuilderDraft{}, err
	}
	source, err := service.InspectWorkflowBuilderNamedSource(scope, expected.Preset)
	if err != nil || source != expected {
		return workflow.ReviewedBuilderDraft{}, workflow.ErrConflict
	}
	client, err := service.withModelState(scope.StateDir).providerWithRedirectCheck(scope.Config, scope.Workspace, refuseBuilderRedirect)
	if err != nil {
		return workflow.ReviewedBuilderDraft{}, workflow.ErrConflict
	}
	return service.DraftWorkflowBuilderWithProvider(ctx, scope, intent, client, source.Model)
}

// refuseBuilderRedirect 阻断当前预览目的地以外的重定向跳转。
func refuseBuilderRedirect(_ *http.Request, _ []*http.Request) error {
	return http.ErrUseLastResponse
}
