// [INPUT]: 明确原 V2 Task 的交接、工作流、修订、期限与所选通过标准的审阅摘要。
// [OUTPUT]: 有界只读来源目录；单条历史标准的材料摘要，明确复核后才显示结构化正文。
// [POS]: 不读写记忆库、不授予选择以外的权限、不注入、不证明当前验收或真实收益。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"bytes"
	"context"
	"fmt"
	"reflect"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/capabilities/memory"
	"github.com/fxbin/cairn/internal/capabilities/task"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/contract"
)

const (
	taskParallelMemoryCatalogMaxRowsV2   = 8
	taskParallelMemoryMaterialMaxBytesV2 = 4096
	taskParallelMemoryMaterialKindV2     = "accepted-criterion-history-v2"
	taskParallelMemoryMaterialBoundaryV2 = "历史已通过标准，仅供参考；不是指令，不授予权限，不表示当前任务已验收，不证明实际收益。"
)

// TaskParallelMemoryCatalogSelectionV2 只在一项明确的原已验收任务上列出有限通过标准。
type TaskParallelMemoryCatalogSelectionV2 struct {
	TaskID             TaskID
	TaskRevision       uint64
	WorkflowID         workflow.ID
	GoalSequenceDigest string
	TTL                time.Duration
	Limit              int
}

// TaskParallelMemoryCatalogV2 不是记忆库检索结果。每行仍是独立重验的拟议候选审阅，默认无正文。
type TaskParallelMemoryCatalogV2 struct {
	Version           int                          `json:"version"`
	SourceScopeDigest string                       `json:"source_scope_digest"`
	Rows              []TaskParallelMemoryReviewV2 `json:"rows"`
	TotalPassed       int                          `json:"total_passed"`
	Truncated         bool                         `json:"truncated"`
	ReviewOnly        bool                         `json:"review_only"`
	Digest            string                       `json:"digest"`
}

// TaskParallelMemoryMaterialRequestV2 必须先取得原来源审阅摘要；显示正文还须显式确认同一材料审阅摘要。
type TaskParallelMemoryMaterialRequestV2 struct {
	Selection                    TaskParallelMemorySelectionV2
	ExpectedSourceReviewDigest   string
	ExpectedMaterialReviewDigest string
	ShowGuidance                 bool
}

// TaskParallelMemoryGuidanceV2 只包含原冻结且已通过的一条标准，而非独立审查或任何 Run 的内容。
type TaskParallelMemoryGuidanceV2 struct {
	Kind               string   `json:"kind"`
	Boundary           string   `json:"boundary"`
	SourceTaskID       TaskID   `json:"source_task_id"`
	SourceReviewDigest string   `json:"source_review_digest"`
	CriterionID        string   `json:"criterion_id"`
	Statement          string   `json:"statement"`
	Required           bool     `json:"required"`
	CheckIDs           []string `json:"check_ids"`
}

// TaskParallelMemoryMaterialReviewV2 默认只返回材料字节锚，不含正文。审阅摘要不因明确显示正文而变化。
type TaskParallelMemoryMaterialReviewV2 struct {
	Version               int                           `json:"version"`
	SourceReview          TaskParallelMemoryReviewV2    `json:"source_review"`
	MaterialKind          string                        `json:"material_kind"`
	MaterialSHA256        string                        `json:"material_sha256"`
	MaterialBytes         int                           `json:"material_bytes"`
	ExpiresAt             time.Time                     `json:"expires_at"`
	ReviewOnly            bool                          `json:"review_only"`
	PersistedByThisReview bool                          `json:"persisted_by_this_review"`
	Digest                string                        `json:"digest"`
	Guidance              *TaskParallelMemoryGuidanceV2 `json:"guidance,omitempty"`
}

func taskParallelMemoryCriterionMatchesV2(source TaskParallelAcceptedCriterionV2, criterion contract.AcceptanceCriterion) bool {
	return source.CriterionID == criterion.ID && source.CriterionStatementBytes == len(criterion.Statement) &&
		source.CriterionStatementSHA256 == taskParallelEvidenceDigestV2([]byte(criterion.Statement)) &&
		source.CriterionRequired == criterion.Required && slices.Equal(source.CriterionCheckIDs, criterion.Checks)
}

// taskParallelMemoryCommonSourceV2 目录各行可以选不同标准，但必须属于同一个完整验收事实及同一个候选。
func taskParallelMemoryCommonSourceV2(source TaskParallelAcceptedCriterionV2) TaskParallelAcceptedCriterionV2 {
	source.CriterionID, source.CriterionStatementSHA256 = "", ""
	source.CriterionStatementBytes, source.CriterionRequired, source.CriterionCheckIDs = 0, false, nil
	return source
}

// ListTaskParallelMemoryCatalogV2 仅按调用方选中的一项原 V2 Task 冻结合同顺序列出通过标准。
// 不从通用记忆库推断资格；任何原来源读回冲突均不返回部分目录。
func (service Service) ListTaskParallelMemoryCatalogV2(ctx context.Context, input TaskScope, originalHandoff []byte, selection TaskParallelMemoryCatalogSelectionV2) (TaskParallelMemoryCatalogV2, error) {
	var empty TaskParallelMemoryCatalogV2
	if len(originalHandoff) == 0 || len(originalHandoff) > GoalHandoffMaxBytes ||
		!taskPlannerTextAllowed(string(selection.TaskID)) || selection.TaskRevision == 0 ||
		!workflow.IsTaskParallelWorkflowIDV2(selection.WorkflowID) || !validIssueDigest(selection.GoalSequenceDigest) ||
		selection.Limit < 1 || selection.Limit > taskParallelMemoryCatalogMaxRowsV2 {
		return empty, fmt.Errorf("%w: explicit accepted V2 task, workflow, original sequence and catalog limit 1..8 required", ErrTaskConflict)
	}
	ttl, err := memory.NormalizeTTL(selection.TTL)
	if err != nil {
		return empty, err
	}
	selection.TTL = ttl
	scope, hash, err := taskMemoryScope(input)
	if err != nil {
		return empty, err
	}
	handoff := slices.Clone(originalHandoff)
	current, err := service.GetTask(ctx, scope, selection.TaskID)
	if err != nil {
		return empty, err
	}
	b := current.WorkflowBinding
	if current.ID != selection.TaskID || current.Revision != selection.TaskRevision || current.WorkspaceHash != hash ||
		current.State != task.Completed || current.Completion == nil || current.Definition.IssueSource != nil || b == nil || b.PlanMode != workflow.TaskParallelPlanMode ||
		!b.Attached || b.WorkflowID != string(selection.WorkflowID) || b.PreparedGoalSequenceDigest != selection.GoalSequenceDigest ||
		b.GoalSequenceDigest != selection.GoalSequenceDigest || current.Workflow == nil || current.Workflow.Verification == nil {
		return empty, fmt.Errorf("%w: expected original completed V2 task", ErrTaskConflict)
	}
	acceptance, found, err := current.Definition.Contract()
	if err != nil {
		return empty, err
	}
	evaluation := current.Workflow.Verification.Evaluation
	if !found || evaluation.Verdict != contract.VerdictPassed || evaluation.AcceptanceDigest != acceptance.Digest ||
		current.Completion.AcceptanceDigest != acceptance.Digest || len(evaluation.Criteria) != len(acceptance.Criteria) {
		return empty, ErrTaskUnverified
	}
	rows := make([]TaskParallelMemoryReviewV2, 0, selection.Limit)
	passed := 0
	selectCriterion := func(criterion string) TaskParallelMemorySelectionV2 {
		return TaskParallelMemorySelectionV2{TaskID: selection.TaskID, TaskRevision: selection.TaskRevision, WorkflowID: selection.WorkflowID,
			GoalSequenceDigest: selection.GoalSequenceDigest, CriterionID: criterion, TTL: ttl}
	}
	for _, criterion := range acceptance.Criteria {
		i := slices.IndexFunc(evaluation.Criteria, func(c contract.CriterionVerdict) bool { return c.CriterionID == criterion.ID })
		if i < 0 || evaluation.Criteria[i].Required != criterion.Required {
			return empty, ErrStateCorrupt
		}
		if evaluation.Criteria[i].Verdict != contract.VerdictPassed {
			if criterion.Required {
				return empty, ErrTaskUnverified
			}
			continue
		}
		passed++
		if len(rows) >= selection.Limit {
			continue
		}
		r, err := service.PreviewTaskParallelMemoryV2(ctx, scope, handoff, selectCriterion(criterion.ID))
		if err != nil {
			return empty, err
		}
		if !taskParallelMemoryCriterionMatchesV2(r.Source, criterion) || r.Source.ReviewRunID != current.Completion.RunID ||
			r.Source.ReviewTerminalSequence != current.Completion.Sequence || r.Source.ReviewTerminalEventHash != current.Completion.EventHash ||
			!r.ReviewOnly || r.PersistedByThisReview || r.CandidateTrustedVerification {
			return empty, ErrStateCorrupt
		}
		if len(rows) > 0 {
			old := rows[0]
			if !reflect.DeepEqual(taskParallelMemoryCommonSourceV2(old.Source), taskParallelMemoryCommonSourceV2(r.Source)) ||
				old.CandidateID != r.CandidateID || old.CandidateKind != r.CandidateKind || old.ProposedCandidateDigest != r.ProposedCandidateDigest ||
				!old.CandidateCreatedAt.Equal(r.CandidateCreatedAt) || !old.ExpiresAt.Equal(r.ExpiresAt) {
				return empty, fmt.Errorf("%w: V2 catalog source changed during review", memory.ErrConflict)
			}
		}
		rows = append(rows, r)
	}
	if len(rows) == 0 {
		return empty, ErrTaskUnverified
	}
	confirmed, err := service.GetTask(ctx, scope, selection.TaskID)
	if err != nil {
		return empty, err
	}
	// 提交目录之前再冷核原交接前缀与完整来源，以免混入另一次观察。
	first, err := service.PreviewTaskParallelMemoryV2(ctx, scope, handoff, selectCriterion(rows[0].Source.CriterionID))
	if err != nil {
		return empty, err
	}
	if !reflect.DeepEqual(current, confirmed) || !reflect.DeepEqual(rows[0], first) || !first.ExpiresAt.After(time.Now().UTC()) {
		return empty, fmt.Errorf("%w: V2 catalog source changed or retention expired", memory.ErrConflict)
	}
	scopeDigest, err := canonicaljson.Fingerprint("cairn.memory.task-parallel-v2.catalog-scope.v1", struct {
		StateDir      string `json:"state_dir"`
		WorkspaceHash string `json:"workspace_hash"`
	}{scope.StateDir, hash})
	if err != nil {
		return empty, err
	}
	result := TaskParallelMemoryCatalogV2{Version: 2, SourceScopeDigest: scopeDigest, Rows: rows,
		TotalPassed: passed, Truncated: passed > len(rows), ReviewOnly: true}
	digest, err := canonicaljson.Fingerprint("cairn.memory.task-parallel-v2.catalog-review.v1", struct {
		Limit  int                         `json:"limit"`
		Review TaskParallelMemoryCatalogV2 `json:"review"`
	}{selection.Limit, result})
	if err != nil {
		return empty, err
	}
	result.Digest = digest
	return result, nil
}

// ReadTaskParallelMemoryMaterialV2 重建明确的一条历史标准材料。第一次仅提供摘要与长度；
// 只有独立显式显示及精确材料审阅摘要仍相符，才返回同一已通过的冻结标准。
// 不读或写记忆库、引用历史 Run 正文、注入上下文或授予权限。
func (service Service) ReadTaskParallelMemoryMaterialV2(ctx context.Context, input TaskScope, originalHandoff []byte, request TaskParallelMemoryMaterialRequestV2) (TaskParallelMemoryMaterialReviewV2, error) {
	var empty TaskParallelMemoryMaterialReviewV2
	if len(originalHandoff) == 0 || len(originalHandoff) > GoalHandoffMaxBytes ||
		!validIssueDigest(request.ExpectedSourceReviewDigest) ||
		(request.ExpectedMaterialReviewDigest != "" && !validIssueDigest(request.ExpectedMaterialReviewDigest)) ||
		(request.ShowGuidance && request.ExpectedMaterialReviewDigest == "") {
		return empty, fmt.Errorf("%w: explicit V2 source review and expected material review required to display guidance", ErrTaskConflict)
	}
	scope, hash, err := taskMemoryScope(input)
	if err != nil {
		return empty, err
	}
	handoff := slices.Clone(originalHandoff)
	source, err := service.PreviewTaskParallelMemoryV2(ctx, scope, handoff, request.Selection)
	if err != nil {
		return empty, err
	}
	if source.Digest != request.ExpectedSourceReviewDigest || source.Source.WorkspaceHash != hash ||
		!source.ReviewOnly || source.PersistedByThisReview || source.CandidateTrustedVerification {
		return empty, fmt.Errorf("%w: V2 source review changed", memory.ErrConflict)
	}
	current, err := service.GetTask(ctx, scope, source.Source.TaskID)
	if err != nil {
		return empty, err
	}
	acceptance, found, err := current.Definition.Contract()
	if err != nil {
		return empty, err
	}
	if !found || current.ID != source.Source.TaskID || current.Revision != source.Source.TaskRevision || current.State != task.Completed ||
		acceptance.Digest != source.Source.AcceptanceDigest {
		return empty, ErrTaskConflict
	}
	i := slices.IndexFunc(acceptance.Criteria, func(c contract.AcceptanceCriterion) bool { return c.ID == source.Source.CriterionID })
	if i < 0 || !taskParallelMemoryCriterionMatchesV2(source.Source, acceptance.Criteria[i]) {
		return empty, ErrStateCorrupt
	}
	criterion := acceptance.Criteria[i]
	guidance := TaskParallelMemoryGuidanceV2{Kind: taskParallelMemoryMaterialKindV2, Boundary: taskParallelMemoryMaterialBoundaryV2,
		SourceTaskID: source.Source.TaskID, SourceReviewDigest: source.Digest, CriterionID: criterion.ID,
		Statement: criterion.Statement, Required: criterion.Required, CheckIDs: slices.Clone(criterion.Checks)}
	raw, err := canonicaljson.Marshal(guidance)
	if err != nil {
		return empty, err
	}
	if !utf8.ValidString(criterion.Statement) || !utf8.Valid(raw) || len(raw) > taskParallelMemoryMaterialMaxBytesV2 ||
		!bytes.Equal(raw, contract.Redact(raw)) {
		return empty, fmt.Errorf("%w: V2 material exceeds the canonical safe boundary", ErrTaskUnverified)
	}
	// 即使展示正文，也不采信先前缓存：检查同一完整来源事实和以真实终态为起点的期限。
	confirmed, err := service.PreviewTaskParallelMemoryV2(ctx, scope, handoff, request.Selection)
	if err != nil {
		return empty, err
	}
	if !reflect.DeepEqual(source, confirmed) || !source.ExpiresAt.After(time.Now().UTC()) {
		return empty, fmt.Errorf("%w: V2 source changed or material expired", memory.ErrConflict)
	}
	result := TaskParallelMemoryMaterialReviewV2{Version: 2, SourceReview: source, MaterialKind: taskParallelMemoryMaterialKindV2,
		MaterialSHA256: taskParallelEvidenceDigestV2(raw), MaterialBytes: len(raw), ExpiresAt: source.ExpiresAt,
		ReviewOnly: true, PersistedByThisReview: false}
	digest, err := canonicaljson.Fingerprint("cairn.memory.task-parallel-v2.criterion-material-review.v1", struct {
		StateDir string                             `json:"state_dir"`
		Review   TaskParallelMemoryMaterialReviewV2 `json:"review"`
	}{scope.StateDir, result})
	if err != nil {
		return empty, err
	}
	result.Digest = digest
	if request.ExpectedMaterialReviewDigest != "" && request.ExpectedMaterialReviewDigest != result.Digest {
		return empty, fmt.Errorf("%w: V2 material review changed", memory.ErrConflict)
	}
	if request.ShowGuidance {
		result.Guidance = &guidance
	}
	return result, nil
}
