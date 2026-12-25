// [INPUT]: 明确选择的已验收任务、修订、通过标准及本地候选保留期。
// [OUTPUT]: 通过标准的共享来源锚与精确审阅凭据；显式确认后仅保存审查 Run 的结构化结果。
// [POS]: 复用旧模式记忆候选与撤销机制；并行 V2 与专属 Batch 来源不进入旧资格，不驱动模型或晋升。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/memory"
	"github.com/fxbin/cairn/internal/capabilities/task"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
)

// AcceptedTaskCriterion 锚定通过的标准与独立审查证据，不能用来证明经验收益。
type AcceptedTaskCriterion struct {
	WorkspaceHash    string `json:"workspace_hash"`
	TaskID           TaskID `json:"task_id"`
	TaskRevision     uint64 `json:"task_revision"`
	CriterionID      string `json:"criterion_id"`
	ReviewRunID      string `json:"review_run_id"`
	ReviewSequence   uint64 `json:"review_sequence"`
	ReviewEventHash  string `json:"review_event_hash"`
	AcceptanceDigest string `json:"acceptance_digest"`
	EvidenceSHA256   string `json:"evidence_sha256"`
}

// ReadAcceptedTaskCriterion 在同一任务快照上核验工作流、独立审查、制品和所选标准。
func (service Service) ReadAcceptedTaskCriterion(ctx context.Context, scope TaskScope, id TaskID, revision uint64, criterionID string) (AcceptedTaskCriterion, TaskDefinition, error) {
	if strings.TrimSpace(string(id)) == "" || revision == 0 || strings.TrimSpace(criterionID) == "" {
		return AcceptedTaskCriterion{}, TaskDefinition{}, errors.New("task, task revision and criterion are required")
	}
	view, err := service.GetTask(ctx, scope, id)
	if err != nil {
		return AcceptedTaskCriterion{}, TaskDefinition{}, fmt.Errorf("load accepted task source: %w", err)
	}
	if view.ID != id || view.Revision != revision {
		return AcceptedTaskCriterion{}, TaskDefinition{}, errors.New("comparison source does not match an accepted workflow")
	}
	source, found := projectAcceptedTaskCriterion(view, criterionID)
	if !found {
		return AcceptedTaskCriterion{}, TaskDefinition{}, errors.New("comparison source criterion was not passed by an accepted workflow")
	}
	return source, view.Definition, nil
}

// legacyTaskMemorySourceExcluded 封闭旧通用任务记忆资格；并行 V2 来源与新 Batch 来源不相互转换。
// 即使遗失 mode，专属 Batch/决策交付字段或保留实例命名空间也不能回退旧资格。
func legacyTaskMemorySourceExcluded(binding *task.WorkflowBinding) bool {
	return binding != nil && (binding.PlanMode == workflow.TaskParallelPlanMode ||
		binding.HasGoalParallelBatchV1() || workflow.IsTaskParallelBatchWorkflowIDV1(workflow.ID(binding.WorkflowID)) ||
		binding.PlanMode == workflow.TaskParallelDecisionDeliveryModeV1 || binding.DecisionDelivery != nil || isDecisionDeliveryGenericExcludedWorkflowV1(workflow.ID(binding.WorkflowID)) || isDecisionThroughReviewGenericExcludedBindingV2(binding))
}

// projectAcceptedTaskCriterion 复用从 GetTask 读到的已核验快照，挑选独立审查已通过的一条标准。
func projectAcceptedTaskCriterion(view TaskView, criterionID string) (AcceptedTaskCriterion, bool) {
	// 专属并行完成投影不授予旧记忆来源资格；不同版本各须独立准入。
	if legacyTaskMemorySourceExcluded(view.WorkflowBinding) {
		return AcceptedTaskCriterion{}, false
	}
	c := view.Completion
	if view.State != task.Completed || view.Workflow == nil || view.Workflow.Verification == nil || c == nil || c.EvidenceRef == nil {
		return AcceptedTaskCriterion{}, false
	}
	for _, criterion := range view.Workflow.Verification.Evaluation.Criteria {
		if criterion.CriterionID == criterionID && criterion.Verdict == contract.VerdictPassed {
			return AcceptedTaskCriterion{WorkspaceHash: view.WorkspaceHash, TaskID: view.ID, TaskRevision: view.Revision, CriterionID: criterionID, ReviewRunID: string(c.RunID), ReviewSequence: c.Sequence, ReviewEventHash: c.EventHash, AcceptanceDigest: c.AcceptanceDigest, EvidenceSHA256: c.EvidenceRef.SHA256}, true
		}
	}
	return AcceptedTaskCriterion{}, false
}

// TaskMemorySelection 不接受自由文本或调用方指定的来源 Run。
type TaskMemorySelection struct {
	TaskID      TaskID
	Revision    uint64
	CriterionID string
	TTL         time.Duration
}

// TaskMemoryReview 将已验收标准映射到既有审查 Run 候选；同一 Run 不按标准重复建档。
type TaskMemoryReview struct {
	Source      AcceptedTaskCriterion `json:"source"`
	CandidateID string                `json:"candidate_id"`
	ExpiresAt   time.Time             `json:"expires_at"`
	Digest      string                `json:"digest"`
}

// taskMemoryScope 只接受既有且位于工作区外的状态目录，将确认绑定到规范化的目标位置。
func taskMemoryScope(input TaskScope) (TaskScope, string, error) {
	scope, hash, err := input.resolve()
	if err != nil {
		return TaskScope{}, "", err
	}
	scope.StateDir, err = filepath.EvalSymlinks(scope.StateDir)
	if err != nil {
		return TaskScope{}, "", err
	}
	if err := requireStateOutsideWorkspace(scope.Workspace, scope.StateDir, "task memory state must be outside the workspace"); err != nil {
		return TaskScope{}, "", err
	}
	return scope, hash, nil
}

// reviewTaskMemory 重新提取事实及候选，不写记忆；摘要亦绑定本次写入的目的状态目录。
func (service Service) reviewTaskMemory(ctx context.Context, scope TaskScope, hash string, selection TaskMemorySelection) (TaskMemoryReview, memory.Candidate, error) {
	ttl, err := memory.NormalizeTTL(selection.TTL)
	if err != nil {
		return TaskMemoryReview{}, memory.Candidate{}, err
	}
	source, _, err := service.ReadAcceptedTaskCriterion(ctx, scope, selection.TaskID, selection.Revision, selection.CriterionID)
	if err != nil {
		return TaskMemoryReview{}, memory.Candidate{}, err
	}
	candidate, err := readRunMemoryCandidate(ctx, MemoryCaptureOptions{StateDir: scope.StateDir, RunID: domain.RunID(source.ReviewRunID)}, hash, ttl)
	if err != nil {
		return TaskMemoryReview{}, memory.Candidate{}, err
	}
	if !matchesAcceptedRunMemory(candidate, hash, source.ReviewRunID, source.ReviewSequence, source.ReviewEventHash) {
		return TaskMemoryReview{}, memory.Candidate{}, fmt.Errorf("%w: review terminal anchor does not match memory candidate", ErrStateCorrupt)
	}
	view := TaskMemoryReview{Source: source, CandidateID: candidate.ID, ExpiresAt: candidate.ExpiresAt}
	raw, err := json.Marshal(struct {
		Domain, StateDir string
		Review           TaskMemoryReview
	}{"cairn-accepted-task-run-memory-v1", scope.StateDir, view})
	if err != nil {
		return TaskMemoryReview{}, memory.Candidate{}, err
	}
	view.Digest = fmt.Sprintf("sha256:%x", sha256.Sum256(raw))
	return view, candidate, nil
}

// PreviewTaskMemory 在不创建数据库或获取写锁的条件下说明选择及保留期限。
func (service Service) PreviewTaskMemory(ctx context.Context, scope TaskScope, selection TaskMemorySelection) (TaskMemoryReview, error) {
	scope, hash, err := taskMemoryScope(scope)
	if err != nil {
		return TaskMemoryReview{}, err
	}
	review, _, err := service.reviewTaskMemory(ctx, scope, hash, selection)
	return review, err
}

// CaptureTaskMemory 在工作区锁内重验选择、证据与期限；旧候选不会被重新激活。
func (service Service) CaptureTaskMemory(ctx context.Context, scope TaskScope, selection TaskMemorySelection, expected string) (memory.Candidate, error) {
	if expected == "" {
		return memory.Candidate{}, errors.New("task memory confirmation is required")
	}
	scope, hash, err := taskMemoryScope(scope)
	if err != nil {
		return memory.Candidate{}, err
	}
	lock, err := acquireWorkspaceLock(scope.StateDir, hash)
	if err != nil {
		return memory.Candidate{}, err
	}
	defer lock.Release()
	review, candidate, err := service.reviewTaskMemory(ctx, scope, hash, selection)
	if err != nil {
		return memory.Candidate{}, err
	}
	if review.Digest != expected || !candidate.ExpiresAt.After(time.Now().UTC()) {
		return memory.Candidate{}, fmt.Errorf("%w: stale task memory review or expired retention", memory.ErrConflict)
	}
	return storeRunMemoryCandidate(ctx, scope.StateDir, candidate)
}
