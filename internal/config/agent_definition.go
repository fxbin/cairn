// [INPUT]: 用户显式指定的单份 YAML 定义和封闭能力范围。
// [OUTPUT]: 有界解码角色和能力。拒绝未知字段和多份文档。
// [POS]: 与模型连接配置分开解析。定义不改变凭据或权限。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package config

import (
	"bytes"
	"errors"
	"io"
	"os"

	"github.com/fxbin/cairn/internal/contract"
	"gopkg.in/yaml.v3"
)

const maxDefinitionBytes = 32 << 10

// LoadAgentDefinition 只打开用户指定的普通文件。解析错误不回显正文。
func LoadAgentDefinition(path string) (contract.AgentDefinition, error) {
	var d contract.AgentDefinition
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxDefinitionBytes {
		return d, errors.New("agent definition must be a readable file of at most 32 KiB")
	}
	file, err := os.Open(path)
	if err != nil {
		return d, err
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, maxDefinitionBytes+1))
	if err != nil || len(raw) > maxDefinitionBytes {
		return d, errors.New("cannot read agent definition")
	}
	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	decoder.KnownFields(true)
	if decoder.Decode(&d) != nil || decoder.Decode(&yaml.Node{}) != io.EOF {
		return contract.AgentDefinition{}, errors.New("expected one agent definition with version, id, instructions and capabilities")
	}
	return d, nil
}

// ResolveAssistantDefinition 为预览、运行和配置复核提供同一份宿主能力范围。
func ResolveAssistantDefinition(d contract.AgentDefinition) (contract.AgentDefinition, error) {
	if string(contract.Redact([]byte(d.Instructions))) != d.Instructions || string(contract.Redact([]byte(d.ID))) != d.ID {
		return contract.AgentDefinition{}, errors.New("remove credentials from agent instructions")
	}
	return d.Resolve(contract.CapabilityHistory, contract.CapabilityLocalDate)
}

// ToolFreePreset 限定不能构造工作区工具的宿主。
func ToolFreePreset(preset string) bool {
	return preset == PresetSideSession || preset == PresetAssistant
}
