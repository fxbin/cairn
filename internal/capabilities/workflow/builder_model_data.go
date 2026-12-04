// [INPUT]: 明确模型模式、一个获准汇总节点及已成功的依赖输出。
// [OUTPUT]: 有界文本产出，沿原 DAG 流向下游；失败仅阻断依赖。
// [POS]: 无 Provider 身份、文件、工具、重试或持久授权；具体调用由 App 接入。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package workflow

import (
	"context"
	"strings"
	"unicode/utf8"
)

// builderModelSummarize 只能消费显式依赖的输出，不接收草案目标或独立输入。
const builderModelSummarize = "summarize_with_model"

// BuilderModelSummarizer 只接收待汇总的数据；不接收图、提示词或工作区。
type BuilderModelSummarizer func(context.Context, []string) (string, error)

// ExecuteBuilderModelDataPlan 要求此前独立编译的恰好一个模型节点和显式端口。
func ExecuteBuilderModelDataPlan(ctx context.Context, plan BuilderDataPlan, summarize BuilderModelSummarizer) ([]BuilderDataResult, error) {
	if !plan.modelNode || summarize == nil {
		return nil, ErrConflict
	}
	return executeBuilderDataPlan(ctx, plan, summarize)
}

// summarizeBuilderData 保持调用前后大小边界；不泄漏模型错误或自动重试。
func summarizeBuilderData(ctx context.Context, inputs []string, summarize BuilderModelSummarizer) (string, string) {
	size := len(inputs) - 1
	for _, input := range inputs {
		size += len(input)
		if size > builderDataLimit {
			return "", "model_input_limit_exceeded"
		}
	}
	if summarize == nil || len(inputs) == 0 {
		return "", "model_step_unavailable"
	}
	output, err := summarize(ctx, append([]string(nil), inputs...))
	if err != nil {
		return "", "model_step_failed"
	}
	if len(output) > builderDataLimit || !utf8.ValidString(output) || strings.TrimSpace(output) == "" {
		return "", "model_output_invalid"
	}
	return output, ""
}

// PreviewBuilderModelInputs 只计算模型前序的本地文本，不构造或请求模型。
func PreviewBuilderModelInputs(ctx context.Context, plan BuilderDataPlan) ([]string, error) {
	if !plan.modelNode {
		return nil, ErrConflict
	}
	var inputs []string
	_, err := executeBuilderDataPlan(ctx, plan, func(_ context.Context, arguments []string) (string, error) {
		inputs = arguments
		// 预览禁止把替代值传播为实际模型结果。
		return "", ErrConflict
	})
	if err != nil {
		return nil, err
	}
	if len(inputs) == 0 {
		return nil, ErrConflict
	}
	return inputs, nil
}
