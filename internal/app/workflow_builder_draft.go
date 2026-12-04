// [INPUT]: 用户显式表达的目标、当前工作区与可选的隔离建议接口。
// [OUTPUT]: 可审阅的受限依赖图，不保存、启动或生成授权。
// [POS]: 不连接真实模型、工具、工作流存储和调度器。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"errors"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

// WorkflowBuilderDrafter 是宿主显式提供的候选来源，默认未接入。
type WorkflowBuilderDrafter interface {
	DraftWorkflow(context.Context, string) ([]byte, error)
}

// PreviewWorkflowBuilder 草案只在当前工作区复核，无法作为执行模板使用。
func (Service) PreviewWorkflowBuilder(ctx context.Context, scope WorkflowScope, intent string, proposal []byte) (workflow.ReviewedBuilderDraft, error) {
	if err := ctx.Err(); err != nil {
		return workflow.ReviewedBuilderDraft{}, err
	}
	_, hash, err := scope.resolve()
	if err != nil {
		return workflow.ReviewedBuilderDraft{}, err
	}
	return workflow.ReviewBuilderDraft(hash, intent, proposal)
}

// DraftWorkflowBuilder 只向显式候选端交给有界自然语言，生成后仍按固定合同复核。
func (service Service) DraftWorkflowBuilder(ctx context.Context, scope WorkflowScope, intent string, drafter WorkflowBuilderDrafter) (workflow.ReviewedBuilderDraft, error) {
	if drafter == nil {
		return workflow.ReviewedBuilderDraft{}, workflow.ErrConflict
	}
	if err := ctx.Err(); err != nil {
		return workflow.ReviewedBuilderDraft{}, err
	}
	resolved, _, err := scope.resolve()
	if err != nil {
		return workflow.ReviewedBuilderDraft{}, err
	}
	intent, err = workflow.ValidateBuilderIntent(intent)
	if err != nil {
		return workflow.ReviewedBuilderDraft{}, err
	}
	proposal, err := drafter.DraftWorkflow(ctx, intent)
	if err != nil {
		return workflow.ReviewedBuilderDraft{}, errors.New("workflow builder proposal source failed")
	}
	return service.PreviewWorkflowBuilder(ctx, resolved, intent, proposal)
}
