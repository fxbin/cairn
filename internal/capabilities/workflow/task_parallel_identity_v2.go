// [INPUT]: 独立 V2 已审计划摘要、冻结定义制品、有效配置指纹和总请求上限。
// [OUTPUT]: 仅适用于 V2 的确定实例身份；不生成领取、派发或审批凭证。
// [POS]: 任务准备、版本化事件与 Host 应共同复核此身份，不借用 V1 限额实例。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package workflow

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
)

const TaskParallelWorkflowIDPrefixV2 = "wf_task_parallel_v2_"

// TaskParallelWorkflowIDV2 以独立域固定已审计划和运行范围，不能与普通或周期实例互换。
func TaskParallelWorkflowIDV2(reviewedPlanDigest, artifactSHA256, configFingerprint string, total uint64) (ID, error) {
	if !validDefinitionDigest(reviewedPlanDigest) || !validDefinitionDigest(artifactSHA256) || !validDefinitionDigest(configFingerprint) || total == 0 {
		return "", errors.New("task parallel V2 workflow identity requires precise reviewed digests and finite budget")
	}
	material := fmt.Sprintf("cairn-task-parallel-v2\x00%s\x00%s\x00%s\x00%d", reviewedPlanDigest, artifactSHA256, configFingerprint, total)
	return ID(fmt.Sprintf("%s%x", TaskParallelWorkflowIDPrefixV2, sha256.Sum256([]byte(material)))), nil
}

// IsTaskParallelWorkflowIDV2 只用于识别需经专用入口核验的保留前缀。
func IsTaskParallelWorkflowIDV2(id ID) bool {
	return strings.HasPrefix(string(id), TaskParallelWorkflowIDPrefixV2)
}
