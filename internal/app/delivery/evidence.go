// [INPUT]: 本地 Git 候选、持久任务的冻结来源及运行标识。
// [OUTPUT]: 交付样本和稳定的来源摘要。
// [POS]: 计划与 PR 审阅共用同一字段顺序。此包不读取工作区和网络。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Package delivery 提供只读交付合同。
// Author: fxbin
package delivery

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"

	"github.com/fxbin/cairn/internal/capabilities/task"
	"github.com/fxbin/cairn/internal/domain"
	"github.com/fxbin/cairn/internal/runtime/tools"
)

// TaskDeliveryCheck 绑定本地候选与原有验证证据；不承诺验证时的 HEAD、仓库历史或跨平台权限。
type TaskDeliveryCheck struct {
	tools.LocalGitDelivery
	TaskID                task.ID      `json:"task_id"`
	TaskRevision          uint64       `json:"task_revision"`
	WorkflowID            string       `json:"workflow_id"`
	Sequence              uint64       `json:"sequence"`
	Phase                 string       `json:"phase"`
	WorkspaceHash         string       `json:"workspace_hash"`
	ConfigFingerprint     string       `json:"config_fingerprint"`
	RecurringSeriesID     string       `json:"recurring_series_id,omitempty"`
	RecurringSlotIndex    int          `json:"recurring_slot_index,omitempty"`
	ReworkAttemptsUsed    int          `json:"rework_attempts_used,omitempty"`
	IssueSourceDigest     string       `json:"issue_source_digest,omitempty"`
	ReviewedPlanDigest    string       `json:"reviewed_plan_digest"`
	DefinitionSHA256      string       `json:"definition_sha256"`
	WorkerRunID           domain.RunID `json:"worker_run_id"`
	ProgramRunID          domain.RunID `json:"program_run_id"`
	ReviewRunID           domain.RunID `json:"review_run_id"`
	ProgramEvidenceSHA256 string       `json:"program_evidence_sha256"`
	ReviewEvidenceSHA256  string       `json:"review_evidence_sha256"`
	VerificationDigest    string       `json:"verification_digest"`
}

// IssueDigest 仅绑定任务创建时的结构化来源，不读取 Issue 正文或补查当前远端。
func IssueDigest(source *task.IssueSource) (string, error) {
	if source == nil {
		return "", nil
	}
	if err := source.Validate(); err != nil {
		return "", err
	}
	body, err := json.Marshal(source)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("sha256:%x", sha256.Sum256(append([]byte("cairn-task-plan-issue-v1\x00"), body...))), nil
}
