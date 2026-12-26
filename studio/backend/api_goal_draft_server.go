//go:build server

// [INPUT]: Studio HTTP 服务编译模式。
// [OUTPUT]: 个人关注清单构建开关。在后端禁用原生专属草案查询。
// [POS]: 不依赖前端隐藏控件防止 HTTP 调用。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package desktop

const nativeGoalDraftEnabled = false

// nativeInitialGoalHandoffEnabled 保证只有原生 Studio 可组建既有任务交接。
const nativeInitialGoalHandoffEnabled = false

// nativeRemainingGoalCheckEnabled 限制后续目标锚点检查仅用于原生绑定。
const nativeRemainingGoalCheckEnabled = false

// nativeAttentionEnabled 限制个人资料只能从原生绑定读取。
const nativeAttentionEnabled = false
