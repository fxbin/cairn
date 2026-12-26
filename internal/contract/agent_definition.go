// [INPUT]: 宿主角色、能力清单、个人资料类别和版本。
// [OUTPUT]: AgentDefinition 校验定义并生成不含角色正文的稳定身份。
// [POS]: 定义声明所需能力。宿主仍须核对可用范围和授权。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package contract

import (
	"errors"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/fxbin/cairn/internal/canonicaljson"
)

const (
	AgentDefinitionVersion                 = 1
	AgentInstructionsLimit                 = 16 << 10
	CapabilityWorkspace    AgentCapability = "workspace"
	CapabilityHistory      AgentCapability = "conversation_history"
	CapabilityLocalDate    AgentCapability = "local_date"
	CapabilitySnapshot     AgentCapability = "source_snapshot"
	CapabilityMemory       AgentCapability = "memory"
	CapabilityCalendar     AgentCapability = "calendar"
	CapabilityTodo         AgentCapability = "todo"
	CapabilityReminder     AgentCapability = "reminder"
)

var agentIDPattern = regexp.MustCompile("^[a-z][a-z0-9_-]{0,63}$")

// AgentCapability 是宿主能装配的能力名称。声明本身不提供执行端口。
type AgentCapability string

// AgentDefinition 将角色与能力分开。模型、预算和授权仍由运行配置决定。
type AgentDefinition struct {
	Version      int               `json:"version" yaml:"version"`
	ID           string            `json:"id" yaml:"id"`
	Instructions string            `json:"instructions" yaml:"instructions"`
	Capabilities []AgentCapability `json:"capabilities" yaml:"capabilities"`
}

// Has 查询已核验的定义是否请求指定能力。
func (d AgentDefinition) Has(capability AgentCapability) bool {
	return slices.Contains(d.Capabilities, capability)
}

// Resolve 只接收宿主明确提供的能力。排序副本使集合顺序不影响身份。
func (d AgentDefinition) Resolve(available ...AgentCapability) (AgentDefinition, error) {
	if d.Version != AgentDefinitionVersion || !agentIDPattern.MatchString(d.ID) {
		return AgentDefinition{}, errors.New("invalid agent definition version or id")
	}
	if !utf8.ValidString(d.Instructions) || strings.TrimSpace(d.Instructions) == "" || len(d.Instructions) > AgentInstructionsLimit {
		return AgentDefinition{}, errors.New("invalid agent instructions")
	}
	d.Capabilities = slices.Clone(d.Capabilities)
	if d.Capabilities == nil {
		d.Capabilities = []AgentCapability{}
	}
	slices.Sort(d.Capabilities)
	for i, c := range d.Capabilities {
		if !slices.Contains(available, c) || (i > 0 && d.Capabilities[i-1] == c) {
			return AgentDefinition{}, errors.New("unavailable or duplicate agent capability")
		}
	}
	return d, nil
}

// Fingerprint 为已解析定义生成摘要，绑定版本、角色和能力集合。
func (d AgentDefinition) Fingerprint() string {
	digest, err := canonicaljson.Fingerprint("cairn-agent-definition-v1", d)
	if err != nil {
		panic(err)
	}
	return digest
}
