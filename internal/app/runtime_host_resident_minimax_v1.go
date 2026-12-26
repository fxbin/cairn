// [INPUT]: 专属居留试点冻结选择、Provider 审阅、准入及私有状态。
// [OUTPUT]: 含准入用量绑定的单次非授权证据、普通控制的失败关闭边界。
// [POS]: 仅版本化试点，普通 Provider 与历史工作流默认行为不变。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

const (
	// ResidentMiniMaxPilotGoalV1 是本次无工具合成 Worker 唯一目标。
	ResidentMiniMaxPilotGoalV1 = "Synthetic resident pilot: return exactly resident-runtime-ok. Do not use tools, read or write files, or run commands."
	// ResidentMiniMaxPilotCriterionV1 只描述冻结的合成结果；本入口不执行验证或接受任务。
	ResidentMiniMaxPilotCriterionV1 = "Return resident-runtime-ok in the Worker response."
	residentMiniMaxAnswerV1         = "resident-runtime-ok"
	residentMiniMaxSystemV1         = "This is an isolated synthetic runtime verification. Respond with exactly resident-runtime-ok, no markdown and no tools."
	residentMiniMaxCasePrefixV1     = "resident-minimax-v1-"
	residentMiniMaxReservationV1    = "resident-minimax-reservation-v1.json"
	residentMiniMaxWorkerV1         = "resident-minimax-worker-v1.json"
	residentMiniMaxSendV1           = "resident-minimax-send-v1.json"
	residentMiniMaxPhysicalV1       = "resident-minimax-physical-v1.json"
	residentMiniMaxSemanticV1       = "resident-minimax-semantic-v1.json"
	residentMiniMaxReceiptMaxV1     = 8192
	residentMiniMaxRequestCapV1     = uint64(1)
)

// ResidentMiniMaxPilotReviewV1 冻结真实选定任务、Provider 与原准入链头；凭据只记录引用及实体摘要，不读取正文。
type ResidentMiniMaxPilotReviewV1 struct {
	Version              int                                    `json:"version"`
	Provider             TaskParallelModelPilotProviderReviewV1 `json:"provider"`
	Selection            RuntimeHostSelectedTask                `json:"selection"`
	DefinitionSHA256     string                                 `json:"definition_sha256"`
	PlanDigest           string                                 `json:"plan_digest"`
	PromptSHA256         string                                 `json:"prompt_sha256"`
	AdmissionDecision    string                                 `json:"admission_decision"`
	AdmissionEvidence    string                                 `json:"admission_evidence"`
	WorkspaceIdentity    string                                 `json:"workspace_identity"`
	StateIdentity        string                                 `json:"state_identity"`
	CredentialPathSHA256 string                                 `json:"credential_path_sha256"`
	CredentialIdentity   string                                 `json:"credential_identity"`
	ProbeReceiptSHA256   string                                 `json:"probe_receipt_sha256"`
	ProbeOutputTokens    int                                    `json:"probe_output_tokens"`
	BusinessRequestCap   uint64                                 `json:"business_request_cap"`
	Digest               string                                 `json:"digest"`
}

// residentMiniMaxMutationPermitV1 仅同进程私有 App 首次 Worker 执行器持有；不接收用户序列化输入。
type residentMiniMaxMutationPermitV1 struct {
	review        ResidentMiniMaxPilotReviewV1
	stateDir      string
	stateInfo     os.FileInfo
	workspace     string
	workspaceInfo os.FileInfo
}

// residentMiniMaxTaggedStateV1 识别专属固定目录标签；实际入口还校验实体、审阅和持久声明。
func residentMiniMaxTaggedStateV1(path string) bool {
	if path == "" {
		return false
	}
	path = filepath.Clean(path)
	caseDir := filepath.Dir(path)
	return filepath.Base(path) == "state" && strings.HasPrefix(filepath.Base(caseDir), residentMiniMaxCasePrefixV1) &&
		filepath.Base(filepath.Dir(caseDir)) == "task-parallel-v2-proof" && filepath.Base(filepath.Dir(filepath.Dir(caseDir))) == ".vidt"
}

// residentMiniMaxScopeRequiredV1 对专属路径（包括符号链接别名）和存在的原保留声明进行识别；不可借缺失声明降级。
func residentMiniMaxScopeRequiredV1(stateDir string) bool {
	if stateDir == "" {
		return false
	}
	abs, err := filepath.Abs(stateDir)
	if err != nil {
		return residentMiniMaxTaggedStateV1(stateDir)
	}
	if residentMiniMaxTaggedStateV1(abs) {
		return true
	}
	if actual, err := filepath.EvalSymlinks(abs); err == nil && residentMiniMaxTaggedStateV1(actual) {
		return true
	}
	_, err = os.Lstat(filepath.Join(abs, residentMiniMaxReservationV1))
	return err == nil || !errors.Is(err, os.ErrNotExist)
}

// requireResidentMiniMaxMutation 在普通执行器与私有首次派发共用的锁内核对原保留。
// 非试点范围不改变原执行合同；试点缺失、损坏和未知都拒绝。
func (service Service) requireResidentMiniMaxMutation(stateDir, hash, workflowID string) error {
	if !residentMiniMaxScopeRequiredV1(stateDir) {
		if service.residentMiniMaxPermit != nil {
			return ErrWorkflowRunControlled
		}
		return nil
	}
	p := service.residentMiniMaxPermit
	if p == nil || p.review.Provider.WorkspaceHash != hash || p.review.Selection.Workflow != workflowID || p.stateDir != stateDir {
		return ErrWorkflowRunControlled
	}
	return p.validateResidentMiniMaxMutationV1()
}

// rejectResidentMiniMaxGenericRun 拒绝普通 Run/续跑进入专属工作区；专属首启只接原绑定 Worker。
func (service Service) rejectResidentMiniMaxGenericRun(options RunOptions) error {
	state := options.StateDir
	if state == "" {
		state = DefaultStateDir()
	}
	abs, err := filepath.Abs(state)
	if err != nil {
		return err
	}
	if !residentMiniMaxScopeRequiredV1(abs) && service.residentMiniMaxPermit == nil {
		return nil
	}
	if options.workflowLink == nil || options.workflowLink.StepID != taskWorkerStepID || options.workflowLink.MaxModelRequests != residentMiniMaxRequestCapV1 || service.residentMiniMaxPermit == nil ||
		options.Workspace != service.residentMiniMaxPermit.workspace {
		return ErrWorkflowRunControlled
	}
	return service.requireResidentMiniMaxMutation(abs, service.residentMiniMaxPermit.review.Provider.WorkspaceHash, options.workflowLink.WorkflowID)
}

// rejectResidentMiniMaxControlV1 禁止普通执行或恢复入口进入专属试点范围。
func rejectResidentMiniMaxControlV1(stateDir string) error {
	if stateDir == "" {
		stateDir = DefaultStateDir()
	}
	if residentMiniMaxScopeRequiredV1(stateDir) {
		return ErrWorkflowRunControlled
	}
	return nil
}

// rejectResidentMiniMaxReservedMutationV1 允许初始本地任务准备，拒绝修改已保留或不可读的声明。
func rejectResidentMiniMaxReservedMutationV1(stateDir string) error {
	if stateDir == "" {
		stateDir = DefaultStateDir()
	}
	_, err := os.Lstat(filepath.Join(stateDir, residentMiniMaxReservationV1))
	if err == nil || !errors.Is(err, os.ErrNotExist) {
		return ErrWorkflowRunControlled
	}
	return nil
}
