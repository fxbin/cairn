// [INPUT]: 宿主显式注入的模型端口与用户提供的目标；没有工作区正文。
// [OUTPUT]: 用现有规则严格复核的只读草案，不保存、排期或授权。
// [POS]: 候选端仅消费一次文本流，不装配模型、不暴露工具。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"strings"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/ports"
)

// builderDraftTimeout 限制一次候选生成等待时间，不重试。
const builderDraftTimeout = 20 * time.Second

// builderDraftInstructions 将请求限定为无执行配置的审阅图。
const builderDraftInstructions = `将用户目标整理为待审阅流程，只输出一个 JSON 对象：
{"name":"名称","nodes":[{"id":"analyse","kind":"analyse","goal":"分析已提供资料"},{"id":"review","kind":"human","goal":"人工确认","depends_on":["analyse"]}]}。
使用 2 至 8 个节点，ID 使用 ASCII 小写字母、数字、短横线。kind 只能是 analyse、summarize、verify、human。
节点仅可有 id、kind、goal、depends_on。依赖必须无环，且所有分支最终汇入唯一的 human 节点。
不请求工具，不添加权限、命令、文件路径、真实排期、密钥或可执行配置，也不要输出 Markdown。`

// providerBuilderDrafter 把一次显式的模型文本流限制为草案候选字节。
type providerBuilderDrafter struct {
	provider     ports.Provider
	model        string
	instructions string
}

// DraftWorkflowBuilderWithProvider 仅使用调用者提供的端口，不探测凭据或自动选用工作区模型。
func (service Service) DraftWorkflowBuilderWithProvider(ctx context.Context, scope WorkflowScope, intent string, provider ports.Provider, model string) (workflow.ReviewedBuilderDraft, error) {
	model = strings.TrimSpace(model)
	if provider == nil || model == "" {
		return workflow.ReviewedBuilderDraft{}, workflow.ErrConflict
	}
	return service.DraftWorkflowBuilder(ctx, scope, intent, providerBuilderDrafter{provider: provider, model: model})
}

// DraftWorkflow 仅提交规则与目标，拒绝工具调用、不完整的文本流和过长响应。
func (drafter providerBuilderDrafter) DraftWorkflow(ctx context.Context, intent string) ([]byte, error) {
	instructions := drafter.instructions
	if instructions == "" {
		instructions = builderDraftInstructions
	}
	request := ports.ModelRequest{Model: drafter.model, Messages: []ports.Message{
		{Role: "system", Content: instructions},
		{Role: "user", Content: intent},
	}}
	return streamBuilderText(ctx, drafter.provider, request, workflow.BuilderProposalLimit)
}

// streamBuilderText 复用只接受一段完整文本的无工具响应边界。
func streamBuilderText(ctx context.Context, provider ports.Provider, request ports.ModelRequest, limit int) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, builderDraftTimeout)
	defer cancel()
	var text strings.Builder
	var done, rejected bool
	err := provider.Stream(ctx, request, func(event ports.ModelEvent) error {
		if ctx.Err() != nil || rejected || event.ToolCall != nil {
			rejected = true
			return workflow.ErrConflict
		}
		switch event.Kind {
		case ports.UsageEvent:
			return nil
		case ports.TextDelta:
			if !done && len(event.Text) <= limit-text.Len() {
				text.WriteString(event.Text)
				return nil
			}
		case ports.Done:
			if !done && builderDraftCompleted(event.StopReason) {
				done = true
				return nil
			}
		}
		rejected = true
		return workflow.ErrConflict
	})
	if err != nil || ctx.Err() != nil || rejected || !done || text.Len() == 0 {
		return nil, workflow.ErrConflict
	}
	return []byte(text.String()), nil
}

// builderDraftCompleted 仅接受现有提供方的正常完成原因，明确拒绝截断或拦截。
func builderDraftCompleted(reason string) bool {
	switch strings.ToLower(reason) {
	case "stop", "end_turn", "completed":
		return true
	default:
		return false
	}
}
