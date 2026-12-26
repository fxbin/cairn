// [INPUT]: 宿主提供的执行范围，或文件验证器的完整观察视图。
// [OUTPUT]: EnvironmentObserver，复用既有工作区观察签名。
// [POS]: 只提供状态摘要。权限与可信验证仍由原判定链给出。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// workspace_observation.go 定义 verifier 视图的工作区观察窄端口。
// 观察值是绑定命令审批与续跑漂移检测的内容摘要；实现必须覆盖每个非敏感、
// 非 volatile 路径，不得以工具视图的忽略规则缩小 verifier 的观察范围。
// Author: fxbin
package ports

// EnvironmentObserver 为执行、恢复和进展检测提供同一作用域的稳定摘要。
type EnvironmentObserver interface {
	// Observation 返回当前执行环境的稳定摘要；观察失败必须返回错误，
	// 不得以空摘要冒充成功。
	Observation() (string, error)
}

// WorkspaceObserver 保持文件宿主原接口。实现仍须覆盖验证器完整视图。
type WorkspaceObserver = EnvironmentObserver
