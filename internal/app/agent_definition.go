// [INPUT]: 运行预设、内置工作台角色或用户显式选择的助手定义。
// [OUTPUT]: 引擎角色、助手显式授权及受配置约束的只读工具预算。
// [POS]: App 选择可用端口。配置正文不决定权限和凭据来源。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"slices"

	"github.com/fxbin/cairn/internal/capabilities/workbench/assistant"
	"github.com/fxbin/cairn/internal/capabilities/workbench/coding"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/runtime/credential"
)

// engineDefinition 将旧预设适配为统一定义。只有内置编码工作台接入工作区。
func engineDefinition(cfg config.Config) contract.AgentDefinition {
	switch cfg.Preset {
	case config.PresetAssistant:
		return *cfg.Agent
	case config.PresetSideSession:
		return contract.AgentDefinition{Version: contract.AgentDefinitionVersion, ID: config.PresetSideSession,
			Instructions: cfg.Prompt.Resolved, Capabilities: []contract.AgentCapability{contract.CapabilitySnapshot}}
	default:
		return contract.AgentDefinition{Version: contract.AgentDefinitionVersion, ID: coding.WorkbenchID,
			Instructions: coding.SystemPrompt(cfg.Prompt.Resolved), Capabilities: []contract.AgentCapability{contract.CapabilityWorkspace}}
	}
}

// PersonalAssistant 向交互入口提供个人助手工作台的独立定义。
func PersonalAssistant() contract.AgentDefinition { return assistant.Definition() }

// AssistantConfig 在任何状态写入前核对角色及能力，隔离工作区配置。
func AssistantConfig(base config.Config, definition contract.AgentDefinition) (config.Config, error) {
	return AssistantConfigWithAccess(base, definition, nil)
}

// AssistantConfigWithAccess 每类显式授权的只读工具最多增加一个总调用名额。用户预算优先。
func AssistantConfigWithAccess(base config.Config, definition contract.AgentDefinition, access []contract.AgentCapability) (config.Config, error) {
	d, err := config.ResolveAssistantDefinition(definition)
	if err != nil {
		return config.Config{}, err
	}
	cfg, err := textRunConfig(base)
	if err != nil {
		return config.Config{}, err
	}
	cfg.Preset = config.PresetAssistant
	cfg.Agent = &d
	cfg.AssistantAccess = slices.Clone(access)
	count := len(access)
	if slices.Contains(access, contract.CapabilityMemory) {
		count--
	}
	cfg.Budget.MaxToolCalls = min(base.Budget.MaxToolCalls, max(1, count))
	cfg.Prompt.Resolved = d.Instructions
	cfg.Context.MaxPromptTokens = min(base.Context.MaxPromptTokens, cfg.Context.MaxPromptTokens, cfg.Budget.MaxInputTokens)
	if err = config.Validate(cfg); err != nil {
		return config.Config{}, err
	}
	if _, err = resolveProviderCard(cfg); err != nil {
		return config.Config{}, err
	}
	return cfg, nil
}

// assistantCredential 跳过当前目录，只允许环境和受限的用户凭据文件。
func assistantCredential(name string) (string, error) {
	path, err := credential.UserKeysPath()
	if err != nil {
		return "", err
	}
	return credential.ResolveEnv(name, path)
}

// assistantObservation 不扫描状态目录，也不向模型提供工作区信息。
type assistantObservation struct{}

// Observation 为文本环境返回稳定的观察标记。
func (assistantObservation) Observation() (string, error) {
	return contract.ProjectInstructionDigest([]byte("cairn:assistant:no-workspace-observation:v1")), nil
}
