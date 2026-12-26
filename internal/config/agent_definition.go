// [INPUT]: 用户角色目录、单份 YAML 定义和封闭能力范围。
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
	"path/filepath"
	"slices"
	"strings"

	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/runtime/userdir"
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
	return d.Resolve(contract.CapabilityHistory, contract.CapabilityLocalDate, contract.CapabilityMemory, contract.CapabilityCalendar, contract.CapabilityTodo, contract.CapabilityReminder)
}

// IsolatedPreset 限定不能构造工作区工具的宿主。
func IsolatedPreset(preset string) bool {
	return preset == PresetSideSession || preset == PresetAssistant
}

// ValidateAssistantAccess 核验已排序的显式授权。角色只能收窄可选范围。
func ValidateAssistantAccess(d contract.AgentDefinition, access []contract.AgentCapability) error {
	for i, c := range access {
		switch c {
		case contract.CapabilityMemory, contract.CapabilityTodo, contract.CapabilityCalendar, contract.CapabilityReminder:
		default:
			return errors.New("unknown personal access")
		}
		if !d.Has(c) || i > 0 && access[i-1] >= c {
			return errors.New("personal access must be declared, unique and sorted")
		}
	}
	return nil
}

const maxUserAgents = 64

// UserAgentDefinitions 只发现用户目录第一层的命名 YAML 文件。文件名必须与角色一致。
func UserAgentDefinitions() ([]contract.AgentDefinition, error) {
	dir, err := userdir.Path("agents")
	if err != nil {
		return nil, err
	}
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil || !info.IsDir() {
		return nil, errors.New("invalid user agents directory")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []contract.AgentDefinition
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".yaml") {
			continue
		}
		if !entry.Type().IsRegular() || len(out) >= maxUserAgents {
			return nil, errors.New("expected at most 64 regular agent definitions")
		}
		d, err := LoadAgentDefinition(filepath.Join(dir, name))
		if err != nil {
			return nil, err
		}
		d, err = ResolveAssistantDefinition(d)
		if err != nil {
			return nil, err
		}
		if d.ID+".yaml" != name {
			return nil, errors.New("agent filename must match its id")
		}
		out = append(out, d)
	}
	return out, nil
}

// ParseAssistantAccess 只解析主动选择的类别。拒绝重复、通配符和角色未声明的授权。
func ParseAssistantAccess(d contract.AgentDefinition, raw string) ([]contract.AgentCapability, error) {
	if raw == "" {
		return nil, nil
	}
	parts := strings.Split(raw, ",")
	grants := make([]contract.AgentCapability, len(parts))
	for i, item := range parts {
		grants[i] = contract.AgentCapability(strings.TrimSpace(item))
	}
	slices.Sort(grants)
	if err := ValidateAssistantAccess(d, grants); err != nil {
		return nil, err
	}
	return grants, nil
}
