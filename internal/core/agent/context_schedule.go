// [INPUT]: 当前 Run 的已提交压缩意图、配置和安全点的输入估算。
// [OUTPUT]: 单一确定性选择；计算本身不加载制品、不写日志或调用模型。
// [POS]: 保持手动范围优先，自动计划不越过已保护的中段。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 安全点的确定性上下文调度决策。
// Author: fxbin
package agent

import "github.com/fxbin/cairn/internal/domain"

type contextScheduleAction uint8

const (
	contextKeep contextScheduleAction = iota
	contextApplyMiddleRange
	contextRecordSkip
	contextApplySelectedPrefix
	contextConsiderPrefix
)

// planContextCompaction 按固定顺序解释显式请求和已存在的保护范围。
// 自动决策只产生候选，真正预算与净收益仍依据下一输入进行。
func planContextCompaction(projection *domain.RunProjection, automatic bool, maxPromptTokens int) contextScheduleAction {
	pending := projection.PendingManualCompactionSeq != 0
	if maxPromptTokens <= 0 || (!pending && !automatic) {
		return contextKeep
	}
	if pending && projection.PendingContextCompactionRange.First.CloseSeq != 0 {
		return contextApplyMiddleRange
	}
	cut := projection.PendingManualCompactionAnchor.ThroughSeq
	if projection.ContextRangeStart != 0 && (!pending || cut == 0 || cut >= projection.ContextRangeStart) {
		if pending {
			return contextRecordSkip
		}
		return contextKeep
	}
	if pending && cut != 0 {
		return contextApplySelectedPrefix
	}
	return contextConsiderPrefix
}

// needsContextPrefixCompaction 判断是否达到严格超过软阈值的条件，显式请求仍保留。
func needsContextPrefixCompaction(manual bool, currentEstimate, threshold int) bool {
	return manual || currentEstimate > threshold
}
