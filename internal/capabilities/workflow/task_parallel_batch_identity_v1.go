// [INPUT]: 显式新批第一项的清单域摘要、制品与该项冻结身份。
// [OUTPUT]: 原保留命名空间内的新独立实例身份，不创建事件或授权。
// [POS]: 旧普通入口按保留前缀拒绝，旧专属 V2 事件不能接受新子域。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package workflow

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
)

const TaskParallelBatchWorkflowIDPrefixV1 = TaskParallelWorkflowIDPrefixV2 + "batch_v1_"

func IsTaskParallelBatchWorkflowIDV1(id ID) bool {
	return strings.HasPrefix(string(id), TaskParallelBatchWorkflowIDPrefixV1)
}

// TaskParallelBatchWorkflowIDV1 首阶段仅第一项，后继来源合同尚未接线。
func TaskParallelBatchWorkflowIDV1(taskID, batchDigest, batchArtifactSHA256 string, ordinal int, planDigest, definitionSHA256, configFingerprint, targetPinDigest string, cap uint64) (ID, error) {
	if !validDefinitionID(taskID) || ordinal != 1 || cap != 9 || !validDefinitionDigest(batchDigest) || !validDefinitionDigest(batchArtifactSHA256) ||
		!validDefinitionDigest(planDigest) || !validDefinitionDigest(definitionSHA256) || !validDefinitionDigest(configFingerprint) || !validDefinitionDigest(targetPinDigest) {
		return "", errors.New("task parallel batch V1 requires the exact first reviewed item")
	}
	material := fmt.Sprintf("cairn-task-parallel-batch-v1\x00%s\x00%s\x00%s\x00%d\x00%s\x00%s\x00%s\x00%s\x00%d", taskID, batchDigest, batchArtifactSHA256, ordinal, planDigest, definitionSHA256, configFingerprint, targetPinDigest, cap)
	return ID(fmt.Sprintf("%s%x", TaskParallelBatchWorkflowIDPrefixV1, sha256.Sum256([]byte(material)))), nil
}
