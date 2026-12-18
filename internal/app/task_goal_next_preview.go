// [INPUT]: 同一显式工作区的目标任务修订，以及操作者明确排序的本地计划清单，可选上次预览。
// [OUTPUT]: 可跨进程重核的清单指纹、已验收前缀及下一人工复核位置。
// [POS]: 仅查询现有任务和工作流证据，不建立父子关系、不创建或派发任何任务。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"unicode/utf8"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/capabilities/task"
)

const (
	goalNextMaxCandidates = 8
	goalSequenceVersion   = 1
	goalNextReview        = "review_required"
	goalNextBlocked       = "blocked"
	goalNextListAccepted  = "listed_tasks_accepted"
)

// goalNextCandidate 记录操作者选择的目标标准、任务身份与完整的已审计划锚点。
type goalNextCandidate struct {
	TaskID      TaskID               `json:"task_id"`
	CriterionID string               `json:"criterion_id"`
	Plan        TaskPlanReviewAnchor `json:"plan"`
}

// GoalNextTaskPreview 只说明清单中可复核的位置；不提供绑定或执行所需的授权。
type GoalNextTaskPreview struct {
	SequenceVersion int    `json:"sequence_version"`
	SequenceDigest  string `json:"sequence_digest"`
	AcceptedPrefix  int    `json:"accepted_prefix"`
	Total           int    `json:"total"`
	GoalTaskID      TaskID `json:"goal_task_id"`
	GoalRevision    uint64 `json:"goal_revision"`
	Status          string `json:"status"`
	TaskID          TaskID `json:"task_id,omitempty"`
	CriterionID     string `json:"criterion_id,omitempty"`
	ReviewOnly      bool   `json:"review_only"`
}

// PreviewGoalNextTask 按操作者提供的顺序读取同一工作区；不会跳过尚待对账、暂停或未按锚点验收的任务。
// 目标标准映射是输入声明，不是对目标达成或任务层次关系的证明。
func (service Service) PreviewGoalNextTask(ctx context.Context, scope TaskScope, goalID TaskID, revision uint64, raw []byte) (GoalNextTaskPreview, error) {
	return service.previewGoalNextTask(ctx, scope, goalID, revision, raw, nil)
}

// ResumeGoalNextTask 读取操作者留存的完整版本化预览。历史前缀只用于发现回退，不代替本次证据。
func (service Service) ResumeGoalNextTask(ctx context.Context, scope TaskScope, goalID TaskID, revision uint64, raw, previous []byte) (GoalNextTaskPreview, error) {
	var prior GoalNextTaskPreview
	if err := decodeGoalPreviewCheckpoint(previous, &prior); err != nil {
		return GoalNextTaskPreview{}, err
	}
	return service.previewGoalNextTask(ctx, scope, goalID, revision, raw, &prior)
}

func (service Service) previewGoalNextTask(ctx context.Context, scope TaskScope, goalID TaskID, revision uint64, raw []byte, prior *GoalNextTaskPreview) (GoalNextTaskPreview, error) {
	if !taskPlannerTextAllowed(string(goalID)) || revision == 0 {
		return GoalNextTaskPreview{}, ErrTaskConflict
	}
	scope, hash, err := scope.resolve()
	if err != nil {
		return GoalNextTaskPreview{}, err
	}
	goal, err := service.GetTask(ctx, scope, goalID)
	if err != nil {
		return GoalNextTaskPreview{}, err
	}
	if goal.Revision != revision || goal.State != task.Active || goal.Definition.IssueSource != nil {
		return GoalNextTaskPreview{}, ErrTaskConflict
	}
	acceptance, structured, err := goal.Definition.Contract()
	if err != nil {
		return GoalNextTaskPreview{}, err
	}
	if !structured {
		return GoalNextTaskPreview{}, fmt.Errorf("%w: a structured local goal is required", ErrTaskConflict)
	}
	criteria := make(map[string]bool, len(acceptance.Criteria))
	for _, criterion := range acceptance.Criteria {
		criteria[criterion.ID] = true
	}
	candidates, err := decodeGoalNextCandidates(raw, goalID, criteria)
	if err != nil {
		return GoalNextTaskPreview{}, err
	}

	// 指纹固定清单身份而非实时状态；对象键顺序及空白不影响跨进程复核。
	digest, err := canonicaljson.Fingerprint("cairn.task.goal-sequence.v1", struct {
		WorkspaceHash string              `json:"workspace_hash"`
		GoalID        TaskID              `json:"goal_id"`
		GoalRevision  uint64              `json:"goal_revision"`
		Candidates    []goalNextCandidate `json:"candidates"`
	}{hash, goalID, revision, candidates})
	if err != nil {
		return GoalNextTaskPreview{}, err
	}
	if prior != nil {
		if prior.GoalTaskID != goalID || prior.GoalRevision != revision || prior.SequenceDigest != digest || prior.Total != len(candidates) {
			return GoalNextTaskPreview{}, fmt.Errorf("%w: prior preview does not match this goal sequence", ErrTaskConflict)
		}
		if prior.AcceptedPrefix < prior.Total {
			previousItem := candidates[prior.AcceptedPrefix]
			if prior.TaskID != previousItem.TaskID || prior.CriterionID != previousItem.CriterionID {
				return GoalNextTaskPreview{}, fmt.Errorf("%w: prior preview position does not match the sequence", ErrTaskConflict)
			}
		}
	}
	result := GoalNextTaskPreview{SequenceVersion: goalSequenceVersion, SequenceDigest: digest, Total: len(candidates), GoalTaskID: goalID, GoalRevision: revision, Status: goalNextListAccepted, ReviewOnly: true}
	for _, candidate := range candidates {
		current, err := service.GetTask(ctx, scope, candidate.TaskID)
		if err != nil {
			return GoalNextTaskPreview{}, err
		}
		accepted, err := checkAcceptedGoalCandidate(current, candidate.Plan, scope.StateDir, hash)
		if err != nil {
			return GoalNextTaskPreview{}, err
		}
		if accepted {
			result.AcceptedPrefix++
			continue
		}
		result.TaskID, result.CriterionID, result.Status = candidate.TaskID, candidate.CriterionID, goalNextBlocked
		if current.Definition.IssueSource == nil && current.State == task.Active &&
			current.WorkflowBinding == nil && current.Workflow == nil && len(current.Assignments) == 0 {
			if _, err := service.CheckSingleTaskPlanAdmission(ctx, scope, candidate.TaskID, candidate.Plan); err != nil {
				return GoalNextTaskPreview{}, err
			}
			result.Status = goalNextReview
		}
		break
	}
	latest, err := service.GetTask(ctx, scope, goalID)
	if err != nil {
		return GoalNextTaskPreview{}, err
	}
	if latest.Revision != revision {
		return GoalNextTaskPreview{}, ErrTaskConflict
	}
	if prior != nil && result.AcceptedPrefix < prior.AcceptedPrefix {
		return GoalNextTaskPreview{}, fmt.Errorf("%w: previously accepted prefix no longer revalidates", ErrTaskConflict)
	}
	return result, nil
}

// decodeGoalPreviewCheckpoint 只接受当前预览的完整字段及合法位置；不信任调用者提供的验收事实。
func decodeGoalPreviewCheckpoint(raw []byte, prior *GoalNextTaskPreview) error {
	invalid := fmt.Errorf("%w: expected a complete versioned next-preview checkpoint", ErrTaskConflict)
	if len(raw) == 0 || len(raw) > TaskPlannerCandidateMaxBytes || !utf8.Valid(raw) {
		return invalid
	}
	canonical, err := canonicaljson.Marshal(json.RawMessage(raw))
	if err != nil || json.Unmarshal(canonical, prior) != nil {
		return invalid
	}
	typed, err := canonicaljson.Marshal(prior)
	if err != nil || !bytes.Equal(canonical, typed) || prior.SequenceVersion != goalSequenceVersion || !prior.ReviewOnly ||
		!validIssueDigest(prior.SequenceDigest) || prior.Total < 1 || prior.Total > goalNextMaxCandidates ||
		prior.AcceptedPrefix < 0 || prior.AcceptedPrefix > prior.Total {
		return invalid
	}
	if prior.AcceptedPrefix == prior.Total {
		if prior.Status != goalNextListAccepted || prior.TaskID != "" || prior.CriterionID != "" {
			return invalid
		}
	} else if (prior.Status != goalNextBlocked && prior.Status != goalNextReview) || prior.TaskID == "" || prior.CriterionID == "" {
		return invalid
	}
	return nil
}

// checkAcceptedGoalCandidate 在 GetTask 已重验验收的基础上，用实际绑定的定义制品重算计划证据。
func checkAcceptedGoalCandidate(current TaskView, anchor TaskPlanReviewAnchor, stateDir, hash string) (bool, error) {
	binding := current.WorkflowBinding
	if current.Definition.IssueSource != nil || current.State != task.Completed || current.Completion == nil || binding == nil ||
		binding.AuthorizedRevision != anchor.TaskRevision || binding.DefinitionRevision != anchor.DefinitionRevision ||
		binding.ReviewedPlanDigest != anchor.Digest {
		return false, nil
	}
	definition, err := readWorkflowDefinitionArtifact(stateDir, hash, taskWorkflowDefinitionRef(*binding))
	if err != nil {
		return false, err
	}
	if err := validateDeliveryPlan(current.Task, &definition); err != nil {
		return false, err
	}
	return true, nil
}

// decodeGoalNextCandidates 只接受有界顺序清单，拒绝成员别名、重复任务、自引用、未知标准和缺失审阅锚点。
func decodeGoalNextCandidates(raw []byte, goalID TaskID, criteria map[string]bool) ([]goalNextCandidate, error) {
	invalid := fmt.Errorf("%w: expected a bounded list of distinct local tasks with reviewed plan anchors and goal criteria", ErrTaskConflict)
	if len(raw) == 0 || len(raw) > TaskPlannerCandidateMaxBytes || !utf8.Valid(raw) {
		return nil, invalid
	}
	canonical, err := canonicaljson.Marshal(json.RawMessage(raw))
	if err != nil {
		return nil, invalid
	}
	var input struct {
		Candidates []goalNextCandidate `json:"candidates"`
	}
	if err := json.Unmarshal(canonical, &input); err != nil || len(input.Candidates) == 0 || len(input.Candidates) > goalNextMaxCandidates {
		return nil, invalid
	}
	typed, err := canonicaljson.Marshal(input)
	if err != nil || !bytes.Equal(typed, canonical) {
		return nil, invalid
	}
	seen := map[TaskID]bool{goalID: true}
	for _, item := range input.Candidates {
		if !taskPlannerTextAllowed(string(item.TaskID)) || seen[item.TaskID] || !criteria[item.CriterionID] ||
			item.Plan.TaskRevision == 0 || item.Plan.DefinitionRevision == 0 || !validIssueDigest(item.Plan.Digest) {
			return nil, invalid
		}
		seen[item.TaskID] = true
	}
	return input.Candidates, nil
}
