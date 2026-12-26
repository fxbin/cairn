// [INPUT]: 内置工作台角色与用户原生目录中的定义。
// [OUTPUT]: 只读角色目录及按名称选择的有效定义。
// [POS]: 只在发现或命名选择时查找角色。默认入口保持原有定义。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"errors"

	"github.com/fxbin/cairn/internal/capabilities/workbench/assistant"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/contract"
)

// AssistantRole 只公开名称、来源、声明能力和摘要。正文由 describe 显式展示。
type AssistantRole struct {
	ID           string                     `json:"id"`
	Source       string                     `json:"source"`
	Capabilities []contract.AgentCapability `json:"capabilities"`
	Digest       string                     `json:"digest"`
	definition   contract.AgentDefinition
}

// AssistantRoles 统一校验内置角色与用户角色。命名冲突时拒绝覆盖。
func AssistantRoles() ([]AssistantRole, error) {
	builtin := assistant.Roles()
	user, err := config.UserAgentDefinitions()
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool)
	var roles []AssistantRole
	for i, d := range append(builtin, user...) {
		resolved, err := config.ResolveAssistantDefinition(d)
		if err != nil {
			return nil, err
		}
		if seen[d.ID] {
			return nil, errors.New("duplicate assistant id")
		}
		seen[d.ID] = true
		source := "builtin"
		if i >= len(builtin) {
			source = "user"
		}
		roles = append(roles, AssistantRole{ID: d.ID, Source: source, Capabilities: resolved.Capabilities, Digest: resolved.Fingerprint(), definition: resolved})
	}
	return roles, nil
}

// SelectAssistant 拒绝隐式回退和多重选择。显式文件与注册目录互斥。
func SelectAssistant(id, path string) (contract.AgentDefinition, error) {
	if path != "" {
		if id != "" {
			return contract.AgentDefinition{}, errors.New("--agent 与 --definition 只能选择一个")
		}
		d, err := config.LoadAgentDefinition(path)
		if err != nil {
			return contract.AgentDefinition{}, err
		}
		return config.ResolveAssistantDefinition(d)
	}
	if id == "" {
		return PersonalAssistant(), nil
	}
	roles, err := AssistantRoles()
	if err != nil {
		return contract.AgentDefinition{}, err
	}
	for _, role := range roles {
		if role.ID == id {
			return role.definition, nil
		}
	}
	return contract.AgentDefinition{}, errors.New("角色不存在，请先查看 cairn assistant agents")
}
