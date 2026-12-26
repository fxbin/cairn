// [INPUT]: 操作者明确排序的目标清单、审阅锚点与已核进度。
// [OUTPUT]: 严格清单解码、旧检查点核对及逐项只读状态。
// [POS]: 不查库，不认可调用者自行声明的验收。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package goal

import (
	"bytes"
	"encoding/json"
	"fmt"
	"unicode/utf8"

	"github.com/fxbin/cairn/internal/app/internal/taskplan"
	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/capabilities/task"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
)

const (
	// 长期交接容量随目标合同上限；待推进后缀仍保持原单批上限。
	MaxCandidates      = contract.MaxAcceptanceCriteria
	MaxBatchCandidates = 8
	Version            = 1
	Review             = "review_required"
	Blocked            = "blocked"
	ListAccepted       = "listed_tasks_accepted"
)

// Candidate 记录操作者选择的目标标准、任务身份与完整的已审计划锚点。
type Candidate struct {
	TaskID      task.ID               `json:"task_id"`
	CriterionID string                `json:"criterion_id"`
	Plan        taskplan.ReviewAnchor `json:"plan"`
}

// Preview 只说明清单中可复核的位置；不提供绑定或执行所需的授权。
type Preview struct {
	SequenceVersion int     `json:"sequence_version"`
	SequenceDigest  string  `json:"sequence_digest"`
	AcceptedPrefix  int     `json:"accepted_prefix"`
	Total           int     `json:"total"`
	GoalTaskID      task.ID `json:"goal_task_id"`
	GoalRevision    uint64  `json:"goal_revision"`
	Status          string  `json:"status"`
	TaskID          task.ID `json:"task_id,omitempty"`
	CriterionID     string  `json:"criterion_id,omitempty"`
	ReviewOnly      bool    `json:"review_only"`
}

// Item 表示有序清单中的一项；未读取的后续任务不推断实际状态。
type Item struct {
	Position    int      `json:"position"`
	TaskID      task.ID  `json:"task_id"`
	CriterionID string   `json:"criterion_id"`
	Status      string   `json:"status"`
	Blocker     *Blocker `json:"blocker,omitempty"`
}

// Blocker 仅展示首次阻塞项的已观察状态，不是授权、恢复或验收决定。
type Blocker struct {
	Reason     string      `json:"reason"`
	TaskState  task.State  `json:"task_state"`
	WorkflowID string      `json:"workflow_id,omitempty"`
	NextReview *NextReview `json:"next_review,omitempty"`
}

// NextReview 只定位当前工作流的复查入口；不是执行授权、待审批凭据或已验收证据。
type NextReview struct {
	Kind   string       `json:"kind"`
	StepID string       `json:"step_id,omitempty"`
	RunID  domain.RunID `json:"run_id,omitempty"`
}

// Progress 返回精确的预览检查点和各项状态；不宣告目标已验收。
type Progress struct {
	Preview Preview `json:"preview"`
	Items   []Item  `json:"items"`
}

// Project 复用同一次核验结果构造逐项视图，不额外读取工作区。
func Project(preview Preview, candidates []Candidate, blocker *Blocker) Progress {
	result := Progress{Preview: preview, Items: make([]Item, 0, len(candidates))}
	for index, candidate := range candidates {
		item := Item{Position: index + 1, TaskID: candidate.TaskID, CriterionID: candidate.CriterionID, Status: "not_evaluated"}
		switch {
		case index < preview.AcceptedPrefix:
			item.Status = "accepted"
		case index == preview.AcceptedPrefix:
			item.Status = preview.Status
			item.Blocker = blocker
		}
		result.Items = append(result.Items, item)
	}
	return result
}

// DecodeCheckpoint 核对原版本、完整字段和已验收前缀位置。
func DecodeCheckpoint(raw []byte, prior *Preview, version int) error {
	invalid := fmt.Errorf("%w: expected a complete versioned next-preview checkpoint", task.ErrConflict)
	if len(raw) == 0 || len(raw) > taskplan.MaxBytes || !utf8.Valid(raw) {
		return invalid
	}
	canonical, err := canonicaljson.Marshal(json.RawMessage(raw))
	if err != nil || json.Unmarshal(canonical, prior) != nil {
		return invalid
	}
	typed, err := canonicaljson.Marshal(prior)
	if err != nil || !bytes.Equal(canonical, typed) || prior.SequenceVersion != version || !prior.ReviewOnly ||
		!contract.ValidEvidenceDigest(prior.SequenceDigest) || prior.Total < 1 || prior.Total > MaxCandidates ||
		prior.AcceptedPrefix < 0 || prior.AcceptedPrefix > prior.Total {
		return invalid
	}
	if prior.AcceptedPrefix == prior.Total {
		if prior.Status != ListAccepted || prior.TaskID != "" || prior.CriterionID != "" {
			return invalid
		}
	} else if (prior.Status != Blocked && prior.Status != Review) || prior.TaskID == "" || prior.CriterionID == "" {
		return invalid
	}
	return nil
}

// checkAcceptedGoalCandidate 在 GetTask 已重验验收的基础上，用实际绑定的定义制品重算计划证据。
// DecodeCandidates 只接受独立子任务、已列标准和完整审阅锚点。
func DecodeCandidates(raw []byte, goalID task.ID, criteria map[string]bool) ([]Candidate, error) {
	invalid := fmt.Errorf("%w: expected a bounded list of distinct local tasks with reviewed plan anchors and goal criteria", task.ErrConflict)
	if len(raw) == 0 || len(raw) > taskplan.MaxBytes || !utf8.Valid(raw) {
		return nil, invalid
	}
	canonical, err := canonicaljson.Marshal(json.RawMessage(raw))
	if err != nil {
		return nil, invalid
	}
	var input struct {
		Candidates []Candidate `json:"candidates"`
	}
	if err := json.Unmarshal(canonical, &input); err != nil || len(input.Candidates) == 0 {
		return nil, invalid
	}
	if len(input.Candidates) > MaxCandidates {
		return nil, fmt.Errorf("%w: goal sequence exceeds %d total items", task.ErrConflict, MaxCandidates)
	}
	typed, err := canonicaljson.Marshal(input)
	if err != nil || !bytes.Equal(typed, canonical) {
		return nil, invalid
	}
	seen := map[task.ID]bool{goalID: true}
	for _, item := range input.Candidates {
		if !taskplan.TextAllowed(string(item.TaskID)) || seen[item.TaskID] || !criteria[item.CriterionID] ||
			item.Plan.TaskRevision == 0 || item.Plan.DefinitionRevision == 0 || !contract.ValidEvidenceDigest(item.Plan.Digest) {
			return nil, invalid
		}
		seen[item.TaskID] = true
	}
	return input.Candidates, nil
}
