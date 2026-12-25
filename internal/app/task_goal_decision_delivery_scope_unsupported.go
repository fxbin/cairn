//go:build !darwin && !linux

// [INPUT]: 未实现该专属本机私有边界的平台请求。
// [OUTPUT]: 稳定的明确不支持错误，绝不尝试其它目录或身份。
// [POS]: 不解析路径、不接本地私库、Provider、宿主或执行。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package app

// workerDecisionDeliveryPlatformSupportedV1 拒绝没有原私有状态和宿主边界的系统。
func workerDecisionDeliveryPlatformSupportedV1() bool { return false }

// workerDecisionDeliveryScopeV1 在处理任何配置或文件前失败关闭。
func workerDecisionDeliveryScopeV1(TaskScope, TaskParallelModelPilotProviderReviewV1) (TaskScope, string, string, error) {
	return TaskScope{}, "", "", ErrWorkerDecisionDeliveryPlatformUnavailable
}
