// [INPUT]: 操作者明确选择的同一工作区任务。
// [OUTPUT]: 当前可捕获标准、审查 Run 出处、已有候选的有效状态及显式复核的一条历史参考。
// [POS]: 独立只读旧模式入口；并行 V2 与专属 Batch 不具备旧记忆资格，不创建数据库、不续期、不注入。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"time"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/capabilities/memory"
	"github.com/fxbin/cairn/internal/capabilities/task"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
)

const (
	// TaskMemoryNotEligible 表示当前任务没有符合条件的已验收审查 Run。
	TaskMemoryNotEligible = "not_eligible"
	// TaskMemoryUncaptured 表示已有验收来源，但未发现对应候选。
	TaskMemoryUncaptured = "uncaptured"
	// TaskMemoryExpired 表示候选原为 active，但已超过复用时限。
	TaskMemoryExpired = "expired"
)

// TaskMemoryStatusView 由当前已核验任务和本地库投影；过期是读取时的有效性，不覆写存储状态。
type TaskMemoryStatusView struct {
	TaskID             TaskID       `json:"task_id"`
	TaskRevision       uint64       `json:"task_revision"`
	Status             string       `json:"status"`
	ReviewRunID        domain.RunID `json:"review_run_id,omitempty"`
	PassedCriterionIDs []string     `json:"passed_criterion_ids,omitempty"`
	CandidateID        string       `json:"candidate_id,omitempty"`
	ExpiresAt          *time.Time   `json:"expires_at,omitempty"`
}

// ReadTaskMemoryStatus 让操作者从任务定位已存记录或可审来源，不要求先猜测候选 ID。
func (service Service) ReadTaskMemoryStatus(ctx context.Context, input TaskScope, id TaskID) (TaskMemoryStatusView, error) {
	scope, hash, err := taskMemoryScope(input)
	if err != nil {
		return TaskMemoryStatusView{}, err
	}
	current, err := service.GetTask(ctx, scope, id)
	if err != nil {
		return TaskMemoryStatusView{}, err
	}
	return projectTaskMemoryStatus(ctx, scope, hash, current)
}

// projectTaskMemoryStatus 按给定已核验快照冷读候选，避免人工复用时混合不同任务修订。
func projectTaskMemoryStatus(ctx context.Context, scope TaskScope, hash string, current TaskView) (TaskMemoryStatusView, error) {
	view := TaskMemoryStatusView{TaskID: current.ID, TaskRevision: current.Revision, Status: TaskMemoryNotEligible}
	// 与旧通用来源审阅保持同一资格边界；专属并行来源不显示旧捕获或引用入口。
	if legacyTaskMemorySourceExcluded(current.WorkflowBinding) {
		return view, nil
	}
	if current.State != task.Completed || current.Workflow == nil || current.Workflow.Verification == nil || current.Completion == nil || current.Completion.EvidenceRef == nil {
		return view, nil
	}
	for _, criterion := range current.Workflow.Verification.Evaluation.Criteria {
		if criterion.Verdict == contract.VerdictPassed {
			view.PassedCriterionIDs = append(view.PassedCriterionIDs, criterion.CriterionID)
		}
	}
	if len(view.PassedCriterionIDs) == 0 {
		return view, nil
	}
	source := current.Completion
	view.ReviewRunID = source.RunID
	candidate, err := readVerifiedRunMemoryCandidate(ctx, scope, hash, memory.CandidateID(hash, string(source.RunID)))
	if errors.Is(err, memory.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
		view.Status = TaskMemoryUncaptured
		return view, nil
	}
	if err != nil {
		return TaskMemoryStatusView{}, err
	}
	if !matchesAcceptedRunMemory(candidate, hash, string(source.RunID), source.Sequence, source.EventHash) {
		return TaskMemoryStatusView{}, fmt.Errorf("%w: memory candidate does not match accepted review evidence", ErrStateCorrupt)
	}
	view.CandidateID, view.Status = candidate.ID, candidate.Status
	expires := candidate.ExpiresAt.UTC()
	view.ExpiresAt = &expires
	if candidate.Status == memory.StatusActive && !expires.After(time.Now().UTC()) {
		view.Status = TaskMemoryExpired
	}
	return view, nil
}

// matchesAcceptedRunMemory 重核候选与任务锚定的已验收独立审查 Run 同源且已终结成功。
func matchesAcceptedRunMemory(c memory.Candidate, hash, runID string, seq uint64, eventHash string) bool {
	return c.WorkspaceHash == hash && c.Kind == memory.KindRunOutcome && c.RunID == runID && c.Outcome == string(domain.RunCompleted) &&
		len(c.Evidence) > 0 && c.Evidence[0].EventSeq == seq && c.Evidence[0].EventHash == "sha256:"+eventHash
}

// readVerifiedRunMemoryCandidate 复用只读 Memory 库的 Journal 与制品完整性校验，不创建数据。
func readVerifiedRunMemoryCandidate(ctx context.Context, scope TaskScope, hash, id string) (memory.Candidate, error) {
	store, err := openReadOnlyMemory(scope.StateDir, hash)
	if err != nil {
		return memory.Candidate{}, err
	}
	defer store.Close()
	if err := verifyReadOnlyMemoryStore(ctx, store, scope.StateDir, hash); err != nil {
		return memory.Candidate{}, fmt.Errorf("%w: verify memory source: %v", ErrStateCorrupt, err)
	}
	inspected, err := store.Inspect(ctx, id)
	return inspected.Candidate, err
}

// TaskMemoryReference 只描述一项已验收任务的历史标准，不代表适用于新任务或取得执行权限。
type TaskMemoryReference struct {
	Source      AcceptedTaskCriterion `json:"source"`
	CandidateID string                `json:"candidate_id"`
	ExpiresAt   time.Time             `json:"expires_at"`
	Digest      string                `json:"digest"`
	Guidance    *GoalMemoryGuidance   `json:"guidance,omitempty"`
}

// ReviewTaskMemoryReference 冷读所选历史标准；只校验摘要时不生成正文，展示另须相同摘要与显式选择，不产生模型输入。
func (service Service) ReviewTaskMemoryReference(ctx context.Context, input TaskScope, id TaskID, revision uint64, criterion, expected string, showGuidance bool) (TaskMemoryReference, error) {
	if revision == 0 || !contract.ValidAcceptanceIdentifier(criterion) || ((expected != "" || showGuidance) && !validIssueDigest(expected)) {
		return TaskMemoryReference{}, fmt.Errorf("%w: select an exact task revision, criterion and valid review digest", ErrTaskConflict)
	}
	scope, hash, err := taskMemoryScope(input)
	if err != nil {
		return TaskMemoryReference{}, err
	}
	current, err := service.GetTask(ctx, scope, id)
	if err != nil {
		return TaskMemoryReference{}, err
	}
	source, ok := projectAcceptedTaskCriterion(current, criterion)
	if !ok || current.Revision != revision {
		return TaskMemoryReference{}, fmt.Errorf("%w: selected criterion has not passed this exact task revision", ErrTaskConflict)
	}
	status, err := projectTaskMemoryStatus(ctx, scope, hash, current)
	if err != nil {
		return TaskMemoryReference{}, err
	}
	if status.Status != memory.StatusActive || status.ExpiresAt == nil {
		return TaskMemoryReference{}, fmt.Errorf("%w: no active memory for the accepted task", ErrTaskConflict)
	}
	view := TaskMemoryReference{Source: source, CandidateID: status.CandidateID, ExpiresAt: *status.ExpiresAt}
	digest, err := canonicaljson.Fingerprint("cairn.memory.task-reference.v1", struct {
		StateDir  string              `json:"state_dir"`
		Reference TaskMemoryReference `json:"reference"`
	}{scope.StateDir, view})
	if err != nil {
		return TaskMemoryReference{}, err
	}
	view.Digest = digest
	if expected != "" && digest != expected {
		return TaskMemoryReference{}, fmt.Errorf("%w: historical reference no longer matches its reviewed digest", ErrTaskConflict)
	}
	if showGuidance {
		guidance, err := projectGoalMemoryGuidance(&current, []AcceptedTaskCriterion{source})
		if err != nil {
			return TaskMemoryReference{}, err
		}
		view.Guidance = &guidance[0]
	}
	if !view.ExpiresAt.After(time.Now().UTC()) {
		return TaskMemoryReference{}, fmt.Errorf("%w: historical reference expired", ErrTaskConflict)
	}
	return view, nil
}
