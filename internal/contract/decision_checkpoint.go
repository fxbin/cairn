// [INPUT]: 宿主指定的工具身份和固定提醒。
// [OUTPUT]: DecisionCheckpoint 及历史去重的稳定前缀。
// [POS]: 纯数据声明，不携带回调或权限。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package contract

const DecisionCheckpointPrefix = "[决策检查点]"

// DecisionCheckpoint 在 EvidenceTool 成功且 StopTool 尚未提议时提示模型。
type DecisionCheckpoint struct {
	EvidenceTool string
	StopTool     string
	Message      string
}
