// [INPUT]: 同一工作区、精确目标交接和一次性的前序记忆审阅请求；另一个明确已验收前缀交接仅供只读核验。
// [OUTPUT]: 下一份已冻结计划与最近已验收前驱之间的逐项证据比对；可显式查看单项差异；仅经摘要复核时输出精确匹配标准。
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
	"github.com/fxbin/cairn/internal/contract"
)

// GoalMemoryEvaluation 是一次退出进程即结束的本地评估；只有存在精确匹配才发出可重新核对的摘要。
type GoalMemoryEvaluation struct {
	Status         string                  `json:"status"`
	CandidateID    string                  `json:"candidate_id,omitempty"`
	ExpiresAt      *time.Time              `json:"expires_at,omitempty"`
	MatchedSources []AcceptedTaskCriterion `json:"matched_sources,omitempty"`
	Digest         string                  `json:"digest,omitempty"`
	Lineage        *GoalMemoryLineage      `json:"lineage,omitempty"`
}

// ReviewGoalNextAdmissionWithMemory 显式把已保存前驱证据对照到下一项；expected 非空时，任何漂移、到期或撤销均拒绝旧摘要。
func (service Service) ReviewGoalNextAdmissionWithMemory(ctx context.Context, input TaskScope, raw []byte, expected string) (GoalNextAdmission, error) {
	return service.reviewGoalNextMemory(ctx, input, raw, expected, false, nil)
}

// GoalMemoryGuidance 只代表下一项仍需复验的历史标准，不能当作当前验收结果。
type GoalMemoryGuidance struct {
	CriterionID string   `json:"criterion_id"`
	Statement   string   `json:"statement"`
	CheckIDs    []string `json:"check_ids"`
	Required    bool     `json:"required"`
}

// ReadGoalNextMemoryGuidance 仅在显式给出上次审阅摘要且当前证据仍相符时展示原文。
func (service Service) ReadGoalNextMemoryGuidance(ctx context.Context, input TaskScope, raw []byte, expected string) (GoalNextAdmission, error) {
	if !validIssueDigest(expected) {
		return GoalNextAdmission{}, fmt.Errorf("%w: exact previous memory review digest is required to show guidance", ErrTaskConflict)
	}
	return service.reviewGoalNextMemory(ctx, input, raw, expected, true, nil)
}

// GoalMemoryCriterionReview 说明下一项选中标准是否能够引用前驱证据；差异只以固定原因码表达。
type GoalMemoryCriterionReview struct {
	CriterionID string   `json:"criterion_id"`
	Status      string   `json:"status"`
	Differences []string `json:"differences,omitempty"`
}

// ReviewGoalNextMemoryCriterion 限定人工检查对象，不改变原审阅摘要。请求正文仍需满足当前已审摘要。
func (service Service) ReviewGoalNextMemoryCriterion(ctx context.Context, input TaskScope, raw []byte, expected, criterionID string, showGuidance bool) (GoalNextAdmission, error) {
	if !contract.ValidAcceptanceIdentifier(criterionID) || (showGuidance && !validIssueDigest(expected)) {
		return GoalNextAdmission{}, fmt.Errorf("%w: select a valid criterion ID and pin the previous review to display guidance", ErrTaskConflict)
	}
	return service.reviewGoalNextMemory(ctx, input, raw, expected, showGuidance, &GoalMemoryCriterionReview{CriterionID: criterionID})
}

// reviewGoalNextMemory 以同一次任务扫描验证来源、摘要和需要展示的内容。
func (service Service) reviewGoalNextMemory(ctx context.Context, input TaskScope, raw []byte, expected string, showGuidance bool, selected *GoalMemoryCriterionReview) (GoalNextAdmission, error) {
	return service.reviewGoalNextMemoryWithLineage(ctx, input, raw, nil, expected, showGuidance, selected)
}

// reviewGoalNextMemoryWithLineage 仅在显式只读支路核验另一个交接，普通同序列审阅保持原摘要。
func (service Service) reviewGoalNextMemoryWithLineage(ctx context.Context, input TaskScope, raw, previous []byte, expected string, showGuidance bool, selected *GoalMemoryCriterionReview) (GoalNextAdmission, error) {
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
	var lineage *GoalMemoryLineage
	if previous != nil {
		verified, err := service.verifyGoalMemoryLineage(ctx, scope, scan, previous)
		if err != nil {
			return GoalNextAdmission{}, err
		}
		lineage = &verified
	}
	eval, err := readGoalMemorySelectionWithLineage(ctx, scope, hash, scan, selected, lineage)
	if err != nil {
		return GoalNextAdmission{}, err
	}
	if lineage != nil {
		fresh, err := service.scanGoalHandoff(ctx, scope, raw)
		if err != nil {
			return GoalNextAdmission{}, err
		}
		verified, err := service.verifyGoalMemoryLineage(ctx, scope, fresh, previous)
		if err != nil {
			return GoalNextAdmission{}, err
		}
		if verified != *lineage || fresh.preview != scan.preview || fresh.admission == nil ||
			fresh.admission.Anchor != scan.admission.Anchor || fresh.admission.ConfigFingerprint != scan.admission.ConfigFingerprint {
			return GoalNextAdmission{}, fmt.Errorf("%w: cross-batch evidence changed during review", ErrTaskConflict)
		}
		// 重新核验记忆来源的有效期与撤销状态，避免前缀双重核对期间沿用失效的候选。
		confirmed, err := readGoalMemorySelectionWithLineage(ctx, scope, hash, fresh, nil, &verified)
		if err != nil {
			return GoalNextAdmission{}, err
		}
		if confirmed.Status != eval.Status || confirmed.Digest != eval.Digest {
			return GoalNextAdmission{}, fmt.Errorf("%w: cross-batch memory changed during review", ErrTaskConflict)
		}
	}
	if expected != "" && eval.Digest != expected {
		return GoalNextAdmission{}, fmt.Errorf("%w: predecessor memory evidence no longer matches the reviewed digest", ErrTaskConflict)
	}
	result.MemoryEvaluation = &eval
	sources := eval.MatchedSources
	if selected != nil {
		if selected.Status == "" {
			selected.Status = eval.Status
		}
		result.MemoryCriterion = selected
		if showGuidance {
			index := slices.IndexFunc(sources, func(source AcceptedTaskCriterion) bool { return source.CriterionID == selected.CriterionID })
			if selected.Status != "aligned_reference_only" || index < 0 {
				return GoalNextAdmission{}, fmt.Errorf("%w: selected criterion has no current matching evidence", ErrTaskConflict)
			}
			sources = sources[index : index+1]
		}
	}
	if showGuidance {
		result.MemoryGuidance, err = projectGoalMemoryGuidance(scan.predecessor, sources)
		if err != nil {
			return GoalNextAdmission{}, err
		}
	}
	return result, nil
}

// projectGoalMemoryGuidance 只从同一快照的冻结验收合同投影已匹配标准，不读取任何模型消息、日志正文或工具数据。
func projectGoalMemoryGuidance(previous *TaskView, sources []AcceptedTaskCriterion) ([]GoalMemoryGuidance, error) {
	if previous == nil || len(sources) == 0 {
		return nil, ErrStateCorrupt
	}
	acceptance, ok, err := previous.Definition.Contract()
	if err != nil || !ok {
		return nil, ErrStateCorrupt
	}
	result := make([]GoalMemoryGuidance, 0, len(sources))
	for _, source := range sources {
		if source.TaskID != previous.ID || source.TaskRevision != previous.Revision || source.AcceptanceDigest != acceptance.Digest {
			return nil, ErrStateCorrupt
		}
		idx := slices.IndexFunc(acceptance.Criteria, func(c contract.AcceptanceCriterion) bool { return c.ID == source.CriterionID })
		if idx < 0 {
			return nil, ErrStateCorrupt
		}
		c := acceptance.Criteria[idx]
		result = append(result, GoalMemoryGuidance{CriterionID: c.ID, Statement: c.Statement, CheckIDs: slices.Clone(c.Checks), Required: c.Required})
	}
	return result, nil
}

// readGoalMemoryEvaluation 供准备护栏复用原整计划核验；不挑选标准，也不读取正文输出。
func readGoalMemoryEvaluation(ctx context.Context, scope TaskScope, hash string, scan goalSequenceScan) (GoalMemoryEvaluation, error) {
	return readGoalMemorySelection(ctx, scope, hash, scan, nil)
}

// readGoalMemorySelection 只查看最近已验收前驱；如果选择标准，核对目标存在并投影单项原因。
func readGoalMemorySelection(ctx context.Context, scope TaskScope, hash string, scan goalSequenceScan, selected *GoalMemoryCriterionReview) (GoalMemoryEvaluation, error) {
	return readGoalMemorySelectionWithLineage(ctx, scope, hash, scan, selected, nil)
}

// readGoalMemorySelectionWithLineage 仅接受当前读取支路独立核验的旧序列尾锚；准备护栏始终调用 nil 支路。
func readGoalMemorySelectionWithLineage(ctx context.Context, scope TaskScope, hash string, scan goalSequenceScan, selected *GoalMemoryCriterionReview, lineage *GoalMemoryLineage) (GoalMemoryEvaluation, error) {
	empty := func(status string) GoalMemoryEvaluation {
		return GoalMemoryEvaluation{Status: status, Lineage: lineage}
	}
	var verification *contract.AcceptanceContract
	if selected != nil {
		acceptance, err := readNextPlanMemoryContract(scope, hash, scan)
		if err != nil {
			return GoalMemoryEvaluation{}, err
		}
		if !slices.ContainsFunc(acceptance.Criteria, func(c contract.AcceptanceCriterion) bool { return c.ID == selected.CriterionID }) {
			return GoalMemoryEvaluation{}, fmt.Errorf("%w: selected criterion is not in the reviewed next plan", ErrTaskConflict)
		}
		verification = acceptance
	}
	previous := scan.predecessor
	if previous == nil {
		return empty("no_accepted_predecessor"), nil
	}
	origin := scan.preview.SequenceDigest
	if lineage != nil {
		origin = lineage.PreviousSequenceDigest
	}
	if previous.WorkflowBinding.GoalSequenceDigest != origin {
		return empty("predecessor_bound_to_different_sequence"), nil
	}
	completion := previous.Completion
	id := memory.CandidateID(hash, string(completion.RunID))
	c, err := readVerifiedRunMemoryCandidate(ctx, scope, hash, id)
	if errors.Is(err, memory.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
		return empty("no_active_candidate"), nil
	}
	if err != nil {
		return GoalMemoryEvaluation{}, err
	}
	if c.Status != memory.StatusActive || !c.ExpiresAt.After(time.Now().UTC()) {
		return empty("no_active_candidate"), nil
	}
	if !matchesAcceptedRunMemory(c, hash, string(completion.RunID), completion.Sequence, completion.EventHash) {
		return GoalMemoryEvaluation{}, fmt.Errorf("%w: predecessor memory terminal anchor does not match acceptance", ErrStateCorrupt)
	}
	if verification == nil {
		var err error
		verification, err = readNextPlanMemoryContract(scope, hash, scan)
		if err != nil {
			return GoalMemoryEvaluation{}, err
		}
	}
	from, ok, err := previous.Definition.Contract()
	if err != nil || !ok || completion.AcceptanceDigest != from.Digest {
		return GoalMemoryEvaluation{}, ErrStateCorrupt
	}
	result := empty("no_exact_criterion_match")
	for _, target := range verification.Criteria {
		focused := selected != nil && selected.CriterionID == target.ID
		if focused {
			selected.Status = "criterion_not_in_predecessor"
		}
		for _, prior := range from.Criteria {
			if prior.ID != target.ID {
				continue
			}
			differences := goalMemoryCriterionDifferences(prior, target)
			if len(differences) != 0 {
				if focused {
					selected.Status = "criterion_changed"
					selected.Differences = differences
				}
				break
			}
			if source, found := projectAcceptedTaskCriterion(*previous, prior.ID); found {
				result.MatchedSources = append(result.MatchedSources, source)
				if focused {
					selected.Status = "aligned_reference_only"
				}
			} else if focused {
				selected.Status = "predecessor_criterion_not_passed"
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
		if selected != nil {
			selected.Status = ""
			selected.Differences = nil
		}
		return empty("no_active_candidate"), nil
	}
	result.ExpiresAt = &expires
	domain := "cairn.task.goal-next-memory-review.v1"
	if lineage != nil {
		domain = "cairn.task.goal-next-memory-review.v2"
	}
	digest, err := canonicaljson.Fingerprint(domain, struct {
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

// readNextPlanMemoryContract 只打开已准入的冻结计划；不从调用方选择其它文件。
func readNextPlanMemoryContract(scope TaskScope, hash string, scan goalSequenceScan) (*contract.AcceptanceContract, error) {
	definition, err := readWorkflowDefinitionArtifact(scope.StateDir, hash, scan.admission.Definition)
	if err != nil {
		return nil, err
	}
	if definition.Verification == nil {
		return nil, ErrStateCorrupt
	}
	return definition.Verification, nil
}

// goalMemoryCriterionDifferences 只返回差异类型，不暴露原句、命令或检查标识值。
func goalMemoryCriterionDifferences(prior, target contract.AcceptanceCriterion) []string {
	var differences []string
	if prior.Statement != target.Statement {
		differences = append(differences, "statement_changed")
	}
	if prior.Required != target.Required {
		differences = append(differences, "required_changed")
	}
	if !slices.Equal(prior.Checks, target.Checks) {
		differences = append(differences, "checks_changed")
	}
	return differences
}
