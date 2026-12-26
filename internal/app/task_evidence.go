// [INPUT]: 依赖 Run Journal 验证事件、冻结验收合同与内容寻址制品存储。
// [OUTPUT]: 从运行证据制品投影可校验证据，供任务完成与只读视图共用。
// [POS]: 证据引用归 Journal；本文件只校验，不改变运行事实或授予权限。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 本文件连接标准级证据制品与任务验收判定。
// Author: fxbin
package app

import (
	"github.com/fxbin/cairn/internal/app/internal/verification"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
)

// acceptanceEvidenceFromRun 将制品读取限制在同一状态根和工作区。
func acceptanceEvidenceFromRun(events []domain.Event, verificationSeq uint64, stateDir, workspaceHash string, acceptance contract.AcceptanceContract) (*contract.AcceptanceEvidence, error) {
	return verification.TaskEvidence(events, verificationSeq, workspaceHash, acceptance, func(ref contract.Ref) ([]byte, error) {
		return readArtifactContent(manifestArtifactRoot(stateDir, workspaceHash), ref)
	})
}

// evaluationFromEvidence 只消费已验证绑定的证据。
func evaluationFromEvidence(acceptance contract.AcceptanceContract, evidence *contract.AcceptanceEvidence) (contract.AcceptanceEvaluation, error) {
	return verification.EvaluateTask(acceptance, evidence)
}
