// [INPUT]: 唯一工作区、既有状态目录、精确草案三元组和一个双角色槽。
// [OUTPUT]: 已核草案的职责与依赖，以及受限 Agent 文件面的静态上限。
// [POS]: 不能证明来源、运行权限或预算，不装配模型、不打开执行状态或写入。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/runtime/tools"
)

// BuilderCaseRoleView 仅展示冻结职责与假设采用独立确认的标准 Agent Worker 时的静态约束。
type BuilderCaseRoleView struct {
	DraftID                 string   `json:"draft_id"`
	Revision                uint64   `json:"revision"`
	RoleID                  string   `json:"role_id"`
	Objective               string   `json:"objective"`
	Name                    string   `json:"name"`
	Responsibility          string   `json:"responsibility"`
	Deliverable             string   `json:"deliverable"`
	DependsOn               []string `json:"depends_on"`
	StaticReadOnlyTools     []string `json:"static_read_only_tools"`
	MaxWorkflowAttempts     int      `json:"max_workflow_attempts"`
	DelegationAllowed       bool     `json:"delegation_allowed"`
	Provenance              string   `json:"provenance"`
	RuntimeToolAvailability string   `json:"runtime_tool_availability"`
	RuntimeBudget           string   `json:"runtime_budget"`
	ReviewOnly              bool     `json:"review_only"`
}

// InspectBuilderCaseRole 只核对已保存的精确版本；旧普通读取及 Agent 启动审阅不复用此投影。
func (service Service) InspectBuilderCaseRole(ctx context.Context, scope WorkflowScope, id string, revision uint64, draftDigest, roleID string) (BuilderCaseRoleView, error) {
	var empty BuilderCaseRoleView
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	if !builderCaseExplicitScope(scope) || !workflow.DefinitionID(id).Valid() || revision == 0 || revision > math.MaxInt64 ||
		!validBuilderCaseRoleDraftDigest(draftDigest) || (roleID != "role-a" && roleID != "role-b") {
		return empty, fmt.Errorf("%w: exact saved case draft and role-a or role-b required", workflow.ErrConflict)
	}
	version, err := service.ReadWorkflowBuilderVersion(ctx, scope, id, revision)
	if err != nil {
		return empty, err
	}
	if version.ID != id || version.Revision != revision || version.Review.Digest != draftDigest {
		return empty, fmt.Errorf("%w: frozen case draft identity does not match", workflow.ErrConflict)
	}
	intent, roles, ok := matchFrozenBuilderCase(version.Review)
	if !ok {
		return empty, fmt.Errorf("%w: unsupported frozen case assignment shape", workflow.ErrConflict)
	}
	nodes, err := builderAgentNodes(version.Review.Draft.Nodes)
	if err != nil {
		return empty, err
	}
	index := 0
	if roleID == "role-b" {
		index = 1
	}
	node := nodes[index]
	if node.ID != roleID || node.Kind != workflow.StepKindExecute || !node.ReadOnly || node.MaxAttempts != 1 {
		return empty, workflow.ErrConflict
	}

	// 仅取 verifier 文件预设的静态规格，不创建 Registry、运行或读取实际工具与配置。
	fileTools := presetToolsWithWeb(tools.Workspace{}, tools.ExecCommand{}, config.PresetReadOnly, config.ToolsConfig{VerificationFilesOnly: true})
	staticNames := make([]string, 0, len(fileTools))
	for _, fileTool := range fileTools {
		staticNames = append(staticNames, fileTool.Spec().Name)
	}
	if !slices.Equal(staticNames, []string{"list_files", "read_file", "search_text"}) {
		return empty, fmt.Errorf("%w: unsupported static Agent file tool scope", workflow.ErrConflict)
	}
	role := roles[index]
	return BuilderCaseRoleView{
		DraftID: id, Revision: revision, RoleID: roleID, Objective: intent,
		Name: role.Name, Responsibility: role.Responsibility, Deliverable: role.Deliverable,
		DependsOn: append([]string{}, node.Inputs...), StaticReadOnlyTools: staticNames,
		MaxWorkflowAttempts: node.MaxAttempts, DelegationAllowed: false, ReviewOnly: true,
		Provenance: "unverified", RuntimeToolAvailability: "not_inspected", RuntimeBudget: "unbound",
	}, nil
}

// validBuilderCaseRoleDraftDigest 在打开存储前拒绝不规范的冻结摘要。
func validBuilderCaseRoleDraftDigest(value string) bool {
	hexValue, ok := strings.CutPrefix(value, "sha256:")
	if !ok || len(hexValue) != sha256.Size*2 || strings.ToLower(hexValue) != hexValue {
		return false
	}
	_, err := hex.DecodeString(hexValue)
	return err == nil
}

// matchFrozenBuilderCase 只识别共同模板及审阅意图，不把形状当作工厂来源证明。
func matchFrozenBuilderCase(review workflow.ReviewedBuilderDraft) (string, [2]builderCaseRole, bool) {
	var roles [2]builderCaseRole
	draft := review.Draft
	if !review.ReviewOnly || len(draft.Nodes) != 4 || draft.SuggestedIntervalMinutes != 0 {
		return "", roles, false
	}
	goals := [2]string{draft.Nodes[0].Goal, draft.Nodes[1].Goal}
	expected := builderCaseAssignmentDraft(goals)
	if draft.Name != expected.Name || !slices.EqualFunc(draft.Nodes, expected.Nodes, func(a, b workflow.BuilderNode) bool {
		return a.ID == b.ID && a.Kind == b.Kind && a.Goal == b.Goal && slices.Equal(a.DependsOn, b.DependsOn)
	}) {
		return "", roles, false
	}
	var intent string
	for i, goal := range goals {
		var parsed string
		role := &roles[i]
		if _, err := fmt.Sscanf(goal, builderCaseGoalFormat, &parsed, &role.Name, &role.Responsibility, &role.Deliverable); err != nil ||
			fmt.Sprintf(builderCaseGoalFormat, parsed, role.Name, role.Responsibility, role.Deliverable) != goal ||
			!validFrozenCaseRoleText(parsed, workflow.BuilderIntentLimit) ||
			!validFrozenCaseRoleText(role.Name, builderCaseRoleNameLimit) ||
			!validFrozenCaseRoleText(role.Responsibility, builderCaseResponsibilityLimit) ||
			!validFrozenCaseRoleText(role.Deliverable, builderCaseDeliverableLimit) ||
			(i != 0 && parsed != intent) {
			return "", roles, false
		}
		intent = parsed
	}
	if fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(intent))) != review.IntentDigest || !distinctBuilderCaseRoles(roles) {
		return "", roles, false
	}
	return intent, roles, true
}

// validFrozenCaseRoleText 按生成器相同的单行、限长和非敏感要求核对已解引号的字段。
func validFrozenCaseRoleText(value string, limit int) bool {
	normalized, err := workflow.ValidateBuilderIntent(value)
	return err == nil && normalized == value && len(value) <= limit && builderCaseSingleLine(value)
}
