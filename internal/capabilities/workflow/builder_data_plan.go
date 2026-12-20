// [INPUT]: 已冻结的草案形状和操作者逐节点指定的严格、有界文本绑定。
// [OUTPUT]: 可审阅的确定性执行计划、依赖波次及实际数据和人工门状态。
// [POS]: 内置仅处理文本；模型须显式注入窄端口且保持串行，不读项目或调用工具。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package workflow

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/fxbin/cairn/internal/canonicaljson"
)

const (
	// builderDataLimit 同时约束累计文本输入与任何一个节点的输出。
	builderDataLimit = 16 * 1024
	// builderNormalize 用于无依赖的分析节点，对明确输入做空白归一。
	builderNormalize = "normalize_text"
	// builderJoin 用于汇总节点，只按已规范化的依赖顺序合并实际结果。
	builderJoin = "join_text"
	// builderRequire 用于验证节点，只有所有输入都有非空文本才通过。
	builderRequire = "require_nonempty"
)

// BuilderDataBinding 对单个非人审节点选择已知操作；只有根节点能带文本输入。
type BuilderDataBinding struct {
	NodeID    string  `json:"node_id"`
	Operation string  `json:"operation"`
	Text      *string `json:"text,omitempty"`
}

// DecodeBuilderDataBindings 在解释或补写输入前，拒绝重复或非约定字段；
// text 缺省与 null 都保留为 nil，具体节点是否允许留空由原编译器决定。
func DecodeBuilderDataBindings(raw []byte) ([]BuilderDataBinding, error) {
	entries, err := decodeBuilderDataEntries(raw, "bindings")
	if err != nil {
		return nil, err
	}
	bad := fmt.Errorf("%w: expected bounded data bindings with exact member names", ErrConflict)
	bindings := make([]BuilderDataBinding, len(entries))
	for i, entry := range entries {
		var members map[string]json.RawMessage
		if json.Unmarshal(entry, &members) != nil || members["node_id"] == nil || members["operation"] == nil {
			return nil, bad
		}
		for key := range members {
			switch key {
			case "node_id", "operation", "text":
			default:
				return nil, bad
			}
		}
		if json.Unmarshal(entry, &bindings[i]) != nil {
			return nil, bad
		}
	}
	return bindings, nil
}

// decodeBuilderDataEntries 复用有界输入和不歧义的单成员包络。
func decodeBuilderDataEntries(raw []byte, key string) ([]json.RawMessage, error) {
	bad := fmt.Errorf("%w: expected one bounded %s array with exact member names", ErrConflict, key)
	if len(raw) == 0 || len(raw) > builderDataLimit {
		return nil, bad
	}
	normal, err := canonicaljson.NormalizeObjectMembers(raw)
	if err != nil {
		return nil, bad
	}
	var envelope map[string]json.RawMessage
	if json.Unmarshal(normal, &envelope) != nil || len(envelope) != 1 {
		return nil, bad
	}
	var entries []json.RawMessage
	if json.Unmarshal(envelope[key], &entries) != nil || len(entries) == 0 || len(entries) >= builderNodeLimit {
		return nil, bad
	}
	return entries, nil
}

// BuilderDataStep 固定用户绑定的操作和数据来源；不包含草案提示词。
type BuilderDataStep struct {
	BuilderDataBinding
	DependsOn []string `json:"depends_on,omitempty"`
}

// BuilderDataPlan 是可展示的固定计划。创建时已独立于草案意图校验操作和依赖。
type BuilderDataPlan struct {
	steps     []BuilderDataStep
	waveSizes []int
	modelNode bool
}

// ReviewSteps 返回深拷贝的可见计划，不能改变待运行的数据。
func (plan BuilderDataPlan) ReviewSteps() []BuilderDataStep {
	steps := make([]BuilderDataStep, len(plan.steps))
	for index, step := range plan.steps {
		steps[index] = step
		steps[index].DependsOn = append([]string(nil), step.DependsOn...)
		if step.Text != nil {
			text := *step.Text
			steps[index].Text = &text
		}
	}
	return steps
}

// CompileBuilderDataPlan 严格按冻结 DAG 编译选定运算，不接受外部命令、节点伪造或隐式输入。
func CompileBuilderDataPlan(draft BuilderDraft, raw []byte) (BuilderDataPlan, error) {
	return compileBuilderDataPlan(draft, raw, false)
}

// CompileBuilderModelDataPlan 仅在明确的模型模式允许一个独立的汇总节点。
func CompileBuilderModelDataPlan(draft BuilderDraft, raw []byte) (BuilderDataPlan, error) {
	return compileBuilderDataPlan(draft, raw, true)
}

// compileBuilderDataPlan 以同一来源规则核验根数据、拓扑和实际绑定。
func compileBuilderDataPlan(draft BuilderDraft, raw []byte, model bool) (BuilderDataPlan, error) {
	bad := fmt.Errorf("%w: data plan requires one allowed operation per non-human node", ErrConflict)
	if len(draft.Nodes) < 2 || len(draft.Nodes) > builderNodeLimit {
		return BuilderDataPlan{}, bad
	}
	nodes, waves, err := normalizeBuilderGraph(draft.Nodes)
	if err != nil {
		return BuilderDataPlan{}, err
	}
	input, err := DecodeBuilderDataBindings(raw)
	if err != nil {
		return BuilderDataPlan{}, err
	}
	if len(input) != len(nodes)-1 {
		return BuilderDataPlan{}, bad
	}
	bindings := make(map[string]BuilderDataBinding, len(input))
	for _, binding := range input {
		if _, exists := bindings[binding.NodeID]; exists {
			return BuilderDataPlan{}, bad
		}
		bindings[binding.NodeID] = binding
	}
	plan := BuilderDataPlan{steps: make([]BuilderDataStep, 0, len(nodes))}
	for _, wave := range waves {
		plan.waveSizes = append(plan.waveSizes, len(wave))
	}
	for _, node := range nodes {
		binding, exists := bindings[node.ID]
		if node.Kind == "human" {
			if exists {
				return BuilderDataPlan{}, bad
			}
			binding.NodeID = node.ID
		} else if exists && model && binding.Operation == builderModelSummarize &&
			node.Kind == "summarize" && len(node.DependsOn) > 0 && binding.Text == nil {
			if plan.modelNode {
				return BuilderDataPlan{}, bad
			}
			plan.modelNode = true
		} else if !exists || !validBuilderDataBinding(node, binding) {
			return BuilderDataPlan{}, bad
		}
		plan.steps = append(plan.steps, BuilderDataStep{BuilderDataBinding: binding, DependsOn: node.DependsOn})
	}
	if plan.modelNode != model {
		return BuilderDataPlan{}, bad
	}
	return plan, nil
}

// validBuilderDataBinding 禁止自动采用草案目标或周期建议作为运算输入。
func validBuilderDataBinding(node BuilderNode, binding BuilderDataBinding) bool {
	op := builderDataLocalOperation(node)
	return op != "" && op == binding.Operation && ((op == builderNormalize) == (binding.Text != nil))
}

// builderDataLocalOperation 为构造和编译提供同一不含模型的节点形状判定。
func builderDataLocalOperation(node BuilderNode) string {
	switch {
	case node.Kind == "analyse" && len(node.DependsOn) == 0:
		return builderNormalize
	case node.Kind == "summarize" && len(node.DependsOn) > 0:
		return builderJoin
	case node.Kind == "verify" && len(node.DependsOn) > 0:
		return builderRequire
	default:
		return ""
	}
}

// BuilderDataResult 记录真正完成的文本运算，或说明未运行的依赖与人工停点。
type BuilderDataResult struct {
	NodeID    string   `json:"node_id"`
	State     string   `json:"state"`
	Output    *string  `json:"output,omitempty"`
	Digest    string   `json:"output_digest,omitempty"`
	BlockedBy []string `json:"blocked_by,omitempty"`
	Reason    string   `json:"reason,omitempty"`
}

// ExecuteBuilderDataPlan 沿确定的拓扑顺序传递小型实际结果，失败仅阻挡依赖分支；不通过人工节点。
func ExecuteBuilderDataPlan(ctx context.Context, plan BuilderDataPlan) ([]BuilderDataResult, error) {
	if plan.modelNode {
		return nil, ErrConflict
	}
	return executeBuilderDataPlan(ctx, plan, nil)
}

// executeBuilderDataPlan 沿固定拓扑传播实际输出；模型模式使用专用窄端口。
func executeBuilderDataPlan(ctx context.Context, plan BuilderDataPlan, model BuilderModelSummarizer) ([]BuilderDataResult, error) {
	if len(plan.steps) == 0 {
		return nil, ErrConflict
	}
	results := make([]BuilderDataResult, 0, len(plan.steps))
	byID := make(map[string]BuilderDataResult, len(plan.steps))
	for _, step := range plan.steps {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		result, inputs, runnable := prepareBuilderDataStep(step, byID)
		if runnable {
			var output, reason string
			if step.Operation == builderModelSummarize {
				output, reason = summarizeBuilderData(ctx, inputs, model)
				if err := ctx.Err(); err != nil {
					return nil, err
				}
			} else {
				output, reason = runBuilderDataOperation(step, inputs)
			}
			result = completeBuilderDataStep(result, output, reason)
		}
		byID[step.NodeID] = result
		results = append(results, result)
	}
	return results, nil
}

// prepareBuilderDataStep 只从已发布的前序结果复制各节点声明的输入；人工门不交给 Worker。
func prepareBuilderDataStep(step BuilderDataStep, byID map[string]BuilderDataResult) (BuilderDataResult, []string, bool) {
	result := BuilderDataResult{NodeID: step.NodeID}
	inputs := make([]string, 0, len(step.DependsOn))
	for _, id := range step.DependsOn {
		prior := byID[id]
		if prior.Output == nil {
			result.BlockedBy = append(result.BlockedBy, id)
			continue
		}
		inputs = append(inputs, *prior.Output)
	}
	switch {
	case len(result.BlockedBy) != 0:
		result.State = "blocked_by_dependency"
	case step.Operation == "":
		result.State = "waiting_human"
	default:
		return result, inputs, true
	}
	return result, nil, false
}

// completeBuilderDataStep 统一串行和并行的结果状态、内容摘要与失败原因。
func completeBuilderDataStep(result BuilderDataResult, output, reason string) BuilderDataResult {
	if reason != "" {
		result.State, result.Reason = "failed", reason
	} else {
		sum := sha256.Sum256([]byte(output))
		result.State, result.Output, result.Digest = "completed", &output, fmt.Sprintf("sha256:%x", sum)
	}
	return result
}

// runBuilderDataOperation 限定单节点数据体积，并以稳定原因码报告正常校验失败。
func runBuilderDataOperation(step BuilderDataStep, inputs []string) (string, string) {
	if step.Operation == builderNormalize {
		return strings.Join(strings.Fields(*step.Text), " "), ""
	}
	if step.Operation == builderRequire {
		for _, text := range inputs {
			if strings.TrimSpace(text) == "" {
				return "", "empty_input"
			}
		}
	}
	output, ok := JoinBuilderDataText(inputs)
	if !ok {
		return "", "output_limit_exceeded"
	}
	return output, ""
}

// JoinBuilderDataText 按调用者已核定的依赖顺序拼接，使用固定文本运算的同一输出上限。
func JoinBuilderDataText(inputs []string) (string, bool) {
	remaining := builderDataLimit - max(len(inputs)-1, 0)
	for _, text := range inputs {
		if len(text) > remaining {
			return "", false
		}
		remaining -= len(text)
	}
	return strings.Join(inputs, "\n"), true
}
