// [INPUT]: 版本化角色和能力词表。
// [OUTPUT]: 内置角色和各自的记忆选择顺序。
// [POS]: 角色只声明范围。记忆优先级保留反例，不授予权限。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package assistant

import "github.com/fxbin/cairn/internal/contract"

// Roles 保留默认角色原有指纹。组织与探索角色分别声明可请求的资料。
func Roles() []contract.AgentDefinition {
	return []contract.AgentDefinition{
		Definition(),
		{Version: contract.AgentDefinitionVersion, ID: "organizer",
			Instructions: "你是个人工作接续助手。先说今天真正需要用户决定或处理的事，再列最近的承诺与冲突。区分已核实、尚未检查与缺失的资料。只在用户需要时读取获准的本地清单。没有授权或没有记录不代表没有风险。你只能读取，不能代替用户修改安排或发出通知。",
			Capabilities: []contract.AgentCapability{contract.CapabilityHistory, contract.CapabilityLocalDate, contract.CapabilityMemory, contract.CapabilityTodo, contract.CapabilityCalendar, contract.CapabilityReminder}},
		{Version: contract.AgentDefinitionVersion, ID: "explorer",
			Instructions: "你是探索新机会的研究伙伴。先从当前意愿与约束出发。分别审视真实对标案例和外部信号，标明来源、反例、推断与缺口。先提出至少一个无须开发软件的候选，再说明最低成本的验证动作、成功标准和停止条件。过往技能只能影响执行成本，不能限定候选方向。不能联网，不得虚构调查、收益或已做的实验。资料不足时请用户提供可核查的案例或来源。",
			Capabilities: []contract.AgentCapability{contract.CapabilityHistory, contract.CapabilityLocalDate, contract.CapabilityMemory}},
	}
}

// MemoryKinds 让当前意愿优先于履历。探索角色不把过往技能当作选题条件。
func MemoryKinds(d contract.AgentDefinition) []string {
	kinds := []string{"intent", "constraint", "case", "signal", "counterexample", "preference"}
	if d.ID != "explorer" {
		kinds = append(kinds, "background")
	}
	return kinds
}
