// [INPUT]: 同一工作区、精确目标交接和一次性的前序记忆审阅请求。
// [OUTPUT]: 下一份已冻结计划与最近已验收前驱之间的逐项证据比对，不带正文。
// [POS]: 只读人工审阅；不生成授权、写记忆、派发或改变模型输入。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"time"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/capabilities/memory"
)

// GoalMemoryEvaluation 是一次退出进程即结束的本地评估；只有存在精确匹配才发出可重新核对的摘要。
type GoalMemoryEvaluation struct {
	Status         string                  `json:"status"`
	CandidateID    string                  `json:"candidate_id,omitempty"`
	ExpiresAt      *time.Time              `json:"expires_at,omitempty"`
	MatchedSources []AcceptedTaskCriterion `json:"matched_sources,omitempty"`
	Digest         string                  `json:"digest,omitempty"`
}

// ReviewGoalNextAdmissionWithMemory 显式把已保存前驱证据对照到下一项；expected 非空时，任何漂移、到期或撤销均拒绝旧摘要。
func (service Service) ReviewGoalNextAdmissionWithMemory(ctx context.Context, input TaskScope, raw []byte, expected string) (GoalNextAdmission, error) {
	scope, hash, err := taskMemoryScope(input)
	if err != nil {
		return GoalNextAdmission{}, err
	}
	scan, err := service.scanGoalHandoff(ctx, scope, raw)
	if err != nil {
		return GoalNextAdmission{}, err
	}
	result, err := goalNextAdmission(scan)
	if err != nil {
		return GoalNextAdmission{}, err
	}
	eval, err := readGoalMemoryEvaluation(ctx, scope, hash, scan)
	if err != nil {
		return GoalNextAdmission{}, err
	}
	if expected != "" && eval.Digest != expected {
		return GoalNextAdmission{}, fmt.Errorf("%w: predecessor memory evidence no longer matches the reviewed digest", ErrTaskConflict)
	}
	result.MemoryEvaluation = &eval
	return result, nil
}

// readGoalMemoryEvaluation 只查看该目标最近已验收项保存的审查 Run，不扫其他候选或回退到更旧前驱。
func readGoalMemoryEvaluation(ctx context.Context, scope TaskScope, hash string, scan goalSequenceScan) (GoalMemoryEvaluation, error) {
	previous := scan.predecessor
	if previous == nil {
		return GoalMemoryEvaluation{Status: "no_accepted_predecessor"}, nil
	}
	if previous.WorkflowBinding.GoalSequenceDigest != scan.preview.SequenceDigest {
		return GoalMemoryEvaluation{Status: "predecessor_bound_to_different_sequence"}, nil
	}
	completion := previous.Completion
	id := memory.CandidateID(hash, string(completion.RunID))
	c, err := readGoalMemoryCandidate(ctx, scope, hash, id)
	if errors.Is(err, memory.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
		return GoalMemoryEvaluation{Status: "no_active_candidate"}, nil
	}
	if err != nil {
		return GoalMemoryEvaluation{}, err
	}
	if c.Status != memory.StatusActive || !c.ExpiresAt.After(time.Now().UTC()) {
		return GoalMemoryEvaluation{Status: "no_active_candidate"}, nil
	}
	if c.WorkspaceHash != hash || c.Kind != memory.KindRunOutcome || c.RunID != string(completion.RunID) || len(c.Evidence) == 0 ||
		c.Evidence[0].EventSeq != completion.Sequence || c.Evidence[0].EventHash != "sha256:"+completion.EventHash {
		return GoalMemoryEvaluation{}, fmt.Errorf("%w: predecessor memory terminal anchor does not match acceptance", ErrStateCorrupt)
	}
	definition, err := readWorkflowDefinitionArtifact(scope.StateDir, hash, scan.admission.Definition)
	if err != nil {
		return GoalMemoryEvaluation{}, err
	}
	from, ok, err := previous.Definition.Contract()
	if err != nil || !ok || definition.Verification == nil || completion.AcceptanceDigest != from.Digest {
		return GoalMemoryEvaluation{}, ErrStateCorrupt
	}
	result := GoalMemoryEvaluation{Status: "no_exact_criterion_match"}
	for _, target := range definition.Verification.Criteria {
		for _, prior := range from.Criteria {
			if target.ID != prior.ID || target.Statement != prior.Statement || target.Required != prior.Required || !slices.Equal(target.Checks, prior.Checks) {
				continue
			}
			if source, found := projectAcceptedTaskCriterion(*previous, prior.ID); found {
				result.MatchedSources = append(result.MatchedSources, source)
			}
			break
		}
	}
	if len(result.MatchedSources) == 0 {
		return result, nil
	}
	result.Status = "aligned_reference_only"
	result.CandidateID = c.ID
	expires := c.ExpiresAt.UTC()
	if !expires.After(time.Now().UTC()) {
		return GoalMemoryEvaluation{Status: "no_active_candidate"}, nil
	}
	result.ExpiresAt = &expires
	digest, err := canonicaljson.Fingerprint("cairn.task.goal-next-memory-review.v1", struct {
		StateDir  string                         `json:"state_dir"`
		Goal      GoalNextTaskPreview            `json:"goal"`
		Admission ReviewedTaskExecutionAdmission `json:"admission"`
		Evidence  GoalMemoryEvaluation           `json:"evidence"`
	}{scope.StateDir, scan.preview, *scan.admission, result})
	if err != nil {
		return GoalMemoryEvaluation{}, err
	}
	result.Digest = digest
	return result, nil
}

// readGoalMemoryCandidate 复用只读 Memory 库的 Journal 与制品完整性校验，不创建数据。
func readGoalMemoryCandidate(ctx context.Context, scope TaskScope, hash, id string) (memory.Candidate, error) {
	store, err := openReadOnlyMemory(scope.StateDir, hash)
	if err != nil {
		return memory.Candidate{}, err
	}
	defer store.Close()
	if err := verifyReadOnlyMemoryStore(ctx, store, scope.StateDir, hash); err != nil {
		return memory.Candidate{}, fmt.Errorf("%w: verify predecessor memory: %v", ErrStateCorrupt, err)
	}
	inspected, err := store.Inspect(ctx, id)
	return inspected.Candidate, err
}
