//go:build !server

// [INPUT]: 原生 Studio 编译模式。
// [OUTPUT]: 个人关注清单构建开关。允许通过原生绑定读取目标续批草案。
// [POS]: 不改变公开状态查询或已有执行权限。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package desktop

const nativeGoalDraftEnabled = true

// nativeInitialGoalHandoffEnabled 保证只有原生 Studio 可组建既有任务交接。
const nativeInitialGoalHandoffEnabled = true

// nativeRemainingGoalCheckEnabled 限制后续目标锚点检查仅用于原生绑定。
const nativeRemainingGoalCheckEnabled = true

// nativeAttentionEnabled 限制个人资料只能从原生绑定读取。
const nativeAttentionEnabled = true
