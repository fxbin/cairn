// [INPUT]: 编码工具身份与原始中文提示。
// [OUTPUT]: 编码决策检查点和历史摘要前缀。
// [POS]: 组合根显式注入，工作台不读取 Journal。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package coding

import "github.com/fxbin/cairn/internal/contract"

// ContextCheckpointPrefix 区分历史成功范围与当前完整原文，要求依据具体缺口推进，
// 避免把局部读取当作整文件完成，也避免压缩后无目的泛读或重构补丁旧文本。
const ContextCheckpointPrefix = "此前对话已压缩；任务与权限不变。清单仅含成功回执的历史范围，非完整当前文件。依据具体缺口推进，必要时定向读取精确原文，勿泛读或从摘要重构补丁旧文本。\n"

// decisionCheckpointPrompt 是插入模型上下文的反馈正文。措辞刻意开放：
// 允许回答“证据不足”，不要求也不暗示必须立刻补丁。
const decisionCheckpointPrompt = `[决策检查点] 尚未见 apply_patch 提议。请保持原始任务范围，仅基于已读事实收敛下一步（可答“证据不足”）：
1) 已确认的代码路径与定位；
2) 若任务需要修改，最小可验证的修改假设；若原任务只读，继续保持只读；
3) 真正仍缺的证据，不要仅为罗列所有相关文件继续泛读；
4) 下一步具体动作及工具、目标路径或读取范围。
已有事实足够时，选择与原任务一致的局部动作；证据不足时只定向读取该缺口。
这不是任务完成确认，不得仅因收到检查点而宣布完成或写入。不要猜测未读内容，也不要重构原文空白后提交未经确认的补丁。`

// DecisionCheckpoint 声明编码探索的提醒条件，不扩大工具权限。
func DecisionCheckpoint() contract.DecisionCheckpoint {
	return contract.DecisionCheckpoint{EvidenceTool: "read_file", StopTool: "apply_patch", Message: decisionCheckpointPrompt}
}
