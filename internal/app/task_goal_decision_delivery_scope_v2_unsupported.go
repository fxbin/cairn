//go:build !darwin

// [INPUT]: 非 Darwin 平台新模式请求。
// [OUTPUT]: 明确不可用，不处理路径、状态、凭据。
// [POS]: 不改变任何已有 schema5 支持或默认行为。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package app

// workerDecisionDeliveryScopeV2 新模式需原 Darwin Seatbelt，非该平台失败关闭。
func workerDecisionDeliveryScopeV2(TaskScope, TaskParallelModelPilotProviderReviewV1, bool) (TaskScope, string, string, error) {
	return TaskScope{}, "", "", ErrDecisionDeliveryThroughReviewPlatformUnavailableV2
}
