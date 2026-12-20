// [INPUT]: 唯一工作区、单一事项目标及操作者明确指定的两份临时角色职责。
// [OUTPUT]: 可独立确认冻结的普通只读 Agent 草案；不产生团队、执行定义或批准。
// [POS]: 只读取调用参数，不读取工作区正文、保存角色或调用 Worker/Provider。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

// BuilderAgentCaseAssignmentInputLimit 同时约束命令读取与应用解码的角色文件。
const BuilderAgentCaseAssignmentInputLimit = 4 * 1024

type builderCaseRole struct {
	Name           string `json:"name"`
	Responsibility string `json:"responsibility"`
	Deliverable    string `json:"deliverable"`
}

// BuilderAgentCaseAssignment 是待复核分工的值；只能通过同一只读编译器构造。
type BuilderAgentCaseAssignment struct {
	intent string
	draft  workflow.BuilderDraft
}

// AssignBuilderAgentDraftCandidate 仅把该事项的角色分工编成四节点待审阅草案。
func (service Service) AssignBuilderAgentDraftCandidate(ctx context.Context, scope WorkflowScope, intent string, raw []byte) (BuilderAgentDraftCandidate, error) {
	if err := ctx.Err(); err != nil {
		return BuilderAgentDraftCandidate{}, err
	}
	if !builderCaseExplicitScope(scope) {
		return BuilderAgentDraftCandidate{}, fmt.Errorf("%w: explicit workspace and state directory are required for case assignment", workflow.ErrConflict)
	}
	assignment, err := CompileBuilderAgentCaseAssignment(intent, raw)
	if err != nil {
		return BuilderAgentDraftCandidate{}, err
	}
	return service.PreviewBuilderAgentCaseAssignment(ctx, scope, assignment)
}

// CompileBuilderAgentCaseAssignment 在宿主解析工作区或加载配置前完成输入校验，不访问环境。
func CompileBuilderAgentCaseAssignment(intent string, raw []byte) (BuilderAgentCaseAssignment, error) {
	if !builderCaseSingleLine(intent) {
		return BuilderAgentCaseAssignment{}, fmt.Errorf("%w: case objective must be a single line", workflow.ErrConflict)
	}
	intent, err := workflow.ValidateBuilderIntent(intent)
	if err != nil {
		return BuilderAgentCaseAssignment{}, fmt.Errorf("%w: case objective must be a bounded non-sensitive single line", workflow.ErrConflict)
	}
	roles, err := decodeBuilderCaseRoles(raw)
	if err != nil {
		return BuilderAgentCaseAssignment{}, err
	}
	draft := workflow.BuilderDraft{Name: "单事项双角色分工"}
	ids := [2]string{"role-a", "role-b"}
	for i, role := range roles {
		// 引号保留字段边界，不把文本中的分隔符误当作另一字段。
		goal := fmt.Sprintf("事项：%q；角色：%q；职责：%q；交付：%q", intent, role.Name, role.Responsibility, role.Deliverable)
		if len(goal) > workflow.BuilderNodeTextLimit {
			return BuilderAgentCaseAssignment{}, fmt.Errorf("%w: case objective and role %d together must fit %d UTF-8 bytes; shorten and preview again", workflow.ErrConflict, i+1, workflow.BuilderNodeTextLimit)
		}
		draft.Nodes = append(draft.Nodes, workflow.BuilderNode{ID: ids[i], Kind: "analyse", Goal: goal})
	}
	draft.Nodes = append(draft.Nodes,
		workflow.BuilderNode{ID: "summary", Kind: "summarize", Goal: "分别列出两个角色的交付，指出相符、冲突和缺失项，不替角色补造结论。", DependsOn: ids[:]},
		workflow.BuilderNode{ID: "review", Kind: "human", Goal: "按本事项核对两份交付及未决项，由人工决定是否接受。", DependsOn: []string{"summary"}},
	)
	return BuilderAgentCaseAssignment{intent: intent, draft: draft}, nil
}

// PreviewBuilderAgentCaseAssignment 复用同一工作区审阅，不保存角色或返回执行权。
func (service Service) PreviewBuilderAgentCaseAssignment(ctx context.Context, scope WorkflowScope, assignment BuilderAgentCaseAssignment) (BuilderAgentDraftCandidate, error) {
	if !builderCaseExplicitScope(scope) || assignment.intent == "" {
		return BuilderAgentDraftCandidate{}, workflow.ErrConflict
	}
	return service.previewBuilderAgentDraft(ctx, scope, assignment.intent, assignment.draft)
}

func builderCaseExplicitScope(scope WorkflowScope) bool {
	return strings.TrimSpace(scope.Workspace) != "" && strings.TrimSpace(scope.StateDir) != ""
}

// decodeBuilderCaseRoles 不推断人员、补写空职责或接收工具、配置及调度字段。
func decodeBuilderCaseRoles(raw []byte) ([2]builderCaseRole, error) {
	var roles [2]builderCaseRole
	bad := fmt.Errorf("%w: expected two distinct roles with exact name, responsibility and deliverable fields", workflow.ErrConflict)
	if len(raw) == 0 || len(raw) > BuilderAgentCaseAssignmentInputLimit || !utf8.Valid(raw) {
		return roles, bad
	}
	normalized, err := canonicaljson.NormalizeObjectMembers(raw)
	if err != nil {
		return roles, bad
	}
	var envelope map[string]json.RawMessage
	var entries []map[string]json.RawMessage
	if json.Unmarshal(normalized, &envelope) != nil || len(envelope) != 1 ||
		json.Unmarshal(envelope["roles"], &entries) != nil || len(entries) != len(roles) {
		return roles, bad
	}
	for i, entry := range entries {
		if len(entry) != 3 {
			return roles, bad
		}
		for _, field := range []struct {
			name  string
			dest  *string
			limit int
		}{
			{"name", &roles[i].Name, 64},
			{"responsibility", &roles[i].Responsibility, 160},
			{"deliverable", &roles[i].Deliverable, 120},
		} {
			if json.Unmarshal(entry[field.name], field.dest) != nil {
				return roles, bad
			}
			value, err := workflow.ValidateBuilderIntent(*field.dest)
			if err != nil || len(*field.dest) > field.limit || !builderCaseSingleLine(*field.dest) {
				return roles, bad
			}
			*field.dest = value
		}
	}
	normalize := func(value string) string { return strings.Join(strings.Fields(value), " ") }
	if strings.EqualFold(normalize(roles[0].Name), normalize(roles[1].Name)) ||
		strings.EqualFold(normalize(roles[0].Responsibility), normalize(roles[1].Responsibility)) {
		return roles, bad
	}
	return roles, nil
}

// builderCaseSingleLine 让普通换行、段落分隔符与控制符遵守同一声明。
func builderCaseSingleLine(value string) bool {
	return !strings.ContainsFunc(value, func(r rune) bool {
		return unicode.IsControl(r) || r == '\u2028' || r == '\u2029'
	})
}
