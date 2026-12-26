// [INPUT]: 明确的已准备目标、完整上一批或只重排末项前的交接、选定标准、独立历史参考摘要和原首启确认。
// [OUTPUT]: 非授权参考审阅摘要；一项实际首启 Worker 的内容寻址历史参考。
// [POS]: 旧准备及首启均保留原门，绑定前与 Run 创建时重验；不新增记忆、审批、执行权限或自动续用。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/contract"
)

// goalWorkerMemoryMaxBytes 限制单条明确选择的历史参考制品，不携带模型日志或其它候选内容。
const goalWorkerMemoryMaxBytes = 16 * 1024

// GoalWorkerMemoryReference 钉住本次原准备实例及精确已验收来源，不是执行或验收授权。
type GoalWorkerMemoryReference struct {
	Digest                  string                `json:"digest,omitempty"`
	Lineage                 GoalMemoryLineage     `json:"lineage"`
	Source                  AcceptedTaskCriterion `json:"source"`
	CandidateID             string                `json:"candidate_id"`
	ExpiresAt               time.Time             `json:"expires_at"`
	SourceReferenceDigest   string                `json:"source_reference_digest"`
	CriterionID             string                `json:"criterion_id"`
	StatementSHA256         string                `json:"statement_sha256"`
	TargetTaskID            TaskID                `json:"target_task_id"`
	TargetPreparedRevision  uint64                `json:"target_prepared_revision"`
	TargetWorkflowID        workflow.ID           `json:"target_workflow_id"`
	TargetPlan              TaskPlanReviewAnchor  `json:"target_plan"`
	TargetDefinitionSHA256  string                `json:"target_definition_sha256"`
	TargetAcceptanceDigest  string                `json:"target_acceptance_digest"`
	TargetConfigFingerprint string                `json:"target_config_fingerprint"`
}

// GoalWorkerMemoryApplicationReview 返回所选材料摘要及非授权参考锚，不读出正文或代替首启选择。
type GoalWorkerMemoryApplicationReview struct {
	Reference      GoalWorkerMemoryReference `json:"reference"`
	MaterialSHA256 string                    `json:"material_sha256"`
}

// goalWorkerMemoryMaterial 是进入首次 Worker 已有前情通道的唯一选中标准。
type goalWorkerMemoryMaterial struct {
	Kind      string                    `json:"kind"`
	Boundary  string                    `json:"boundary"`
	Reference GoalWorkerMemoryReference `json:"reference"`
	Guidance  GoalMemoryGuidance        `json:"guidance"`
}

// goalWorkerMemoryRequest 仅在本次显式首启的 Service 值副本中传递操作者的精确选择。
type goalWorkerMemoryRequest struct {
	handoff, previous              []byte
	replanned                      bool
	criterion, digest, materialSHA string
	taskID                         TaskID
	workflowID                     workflow.ID
}

// ReviewPreparedGoalWorkerMemory 只核验尚未首次挂接的原准备实例及明确选中的历史参考。
func (service Service) ReviewPreparedGoalWorkerMemory(ctx context.Context, scope TaskScope, handoff, previous []byte, criterionID string) (GoalWorkerMemoryApplicationReview, error) {
	review, _, err := service.reviewPreparedGoalWorkerMemory(ctx, scope, handoff, previous, criterionID, false, false)
	return review, err
}

// ReviewReplannedGoalWorkerMemory 只审阅单个末项替换前已验收的最近标准。
func (service Service) ReviewReplannedGoalWorkerMemory(ctx context.Context, scope TaskScope, handoff, previous []byte, criterionID string) (GoalWorkerMemoryApplicationReview, error) {
	review, _, err := service.reviewPreparedGoalWorkerMemory(ctx, scope, handoff, previous, criterionID, false, true)
	return review, err
}

// reviewPreparedGoalWorkerMemory 在严格的准备身份和原批次前缀上重建一条精确参考；attached 仅供本次首启内的创建阶段重验。
func (service Service) reviewPreparedGoalWorkerMemory(ctx context.Context, input TaskScope, handoff, previous []byte, criterionID string, attached, replanned bool) (GoalWorkerMemoryApplicationReview, string, error) {
	var zero GoalWorkerMemoryApplicationReview
	if !contract.ValidAcceptanceIdentifier(criterionID) || len(previous) == 0 {
		return zero, "", fmt.Errorf("%w: explicit historical criterion and previous handoff required", ErrTaskConflict)
	}
	scope, hash, err := taskMemoryScope(input)
	if err != nil {
		return zero, "", err
	}
	scan, err := service.scanGoalHandoff(ctx, scope, handoff)
	if err != nil {
		return zero, "", err
	}
	loc, err := service.LocatePreparedGoalNext(ctx, scope, handoff)
	if err != nil {
		return zero, "", err
	}
	if scan.preview.Status != goalNextBlocked || scan.preview.TaskID != loc.TaskID || scan.preview.SequenceDigest != loc.SequenceDigest ||
		scan.preview.AcceptedPrefix >= len(scan.candidates) || loc.Plan != scan.candidates[scan.preview.AcceptedPrefix].Plan ||
		loc.ConfigFingerprint != scope.Config.Fingerprint() || loc.AttachedBeforeDispatch != attached {
		return zero, "", ErrTaskConflict
	}
	// 此处已独立验证原准备或本次刚挂接的首派发入口，原只读 review_required 合同不变。
	var lineage GoalMemoryLineage
	if replanned {
		old, readErr := service.scanGoalHandoff(ctx, scope, previous)
		if readErr != nil {
			return zero, "", readErr
		}
		lineage, err = goalReplannedMemoryLineage(old, scan)
	} else {
		lineage, err = service.verifyGoalMemoryLineageAtStatus(ctx, scope, scan, previous, goalNextBlocked)
	}
	if err != nil {
		return zero, "", err
	}
	current, err := service.GetTask(ctx, scope, loc.TaskID)
	if err != nil {
		return zero, "", err
	}
	binding := current.WorkflowBinding
	if binding == nil || binding.Attached != attached || binding.WorkflowID != loc.WorkflowID || binding.AuthorizedRevision != loc.Plan.TaskRevision ||
		binding.DefinitionRevision != loc.Plan.DefinitionRevision || binding.ReviewedPlanDigest != loc.Plan.Digest ||
		binding.ConfigFingerprint != loc.ConfigFingerprint || current.Definition.AcceptanceDigest == "" {
		return zero, "", ErrTaskConflict
	}
	definition, err := readWorkflowDefinitionArtifact(scope.StateDir, hash, taskWorkflowDefinitionRef(*binding))
	if err != nil {
		return zero, "", err
	}
	if definition.Verification == nil || definition.Verification.Digest != current.Definition.AcceptanceDigest {
		return zero, "", ErrStateCorrupt
	}
	historical, err := service.ReviewTaskMemoryReference(ctx, scope, lineage.Predecessor.TaskID, lineage.Predecessor.TaskRevision, criterionID, "", false)
	if err != nil {
		return zero, "", err
	}
	// 完整的实际来源必须正是本次扫描的最近已验收前驱，不能由调用方提供任意来源。
	source, ok := projectAcceptedTaskCriterion(*scan.predecessor, criterionID)
	if !ok || source != historical.Source {
		return zero, "", ErrTaskConflict
	}
	exact, err := service.ReviewTaskMemoryReference(ctx, scope, source.TaskID, source.TaskRevision, criterionID, historical.Digest, true)
	if err != nil {
		return zero, "", err
	}
	if exact.Guidance == nil || exact.Source != source || exact.CandidateID != historical.CandidateID || !exact.ExpiresAt.Equal(historical.ExpiresAt) {
		return zero, "", ErrTaskConflict
	}
	guidance := *exact.Guidance
	index := slices.IndexFunc(definition.Verification.Criteria, func(c contract.AcceptanceCriterion) bool { return c.ID == criterionID })
	if index < 0 || len(goalMemoryCriterionDifferences(contract.AcceptanceCriterion{ID: guidance.CriterionID, Statement: guidance.Statement, Required: guidance.Required, Checks: guidance.CheckIDs}, definition.Verification.Criteria[index])) != 0 {
		return zero, "", fmt.Errorf("%w: historical criterion differs from the frozen next plan", ErrTaskConflict)
	}
	if !exact.ExpiresAt.After(time.Now().UTC()) {
		return zero, "", ErrTaskConflict
	}
	ref := GoalWorkerMemoryReference{Lineage: lineage, Source: source, CandidateID: exact.CandidateID, ExpiresAt: exact.ExpiresAt.UTC(),
		SourceReferenceDigest: exact.Digest, CriterionID: criterionID, StatementSHA256: fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(guidance.Statement))),
		TargetTaskID: loc.TaskID, TargetPreparedRevision: loc.TaskRevision, TargetWorkflowID: workflow.ID(loc.WorkflowID), TargetPlan: loc.Plan,
		TargetDefinitionSHA256: binding.DefinitionArtifact.SHA256, TargetAcceptanceDigest: current.Definition.AcceptanceDigest, TargetConfigFingerprint: loc.ConfigFingerprint}
	digest, err := canonicaljson.Fingerprint("cairn.task.goal-worker-memory-reference.v1", struct {
		StateDir  string                    `json:"state_dir"`
		Reference GoalWorkerMemoryReference `json:"reference"`
		Guidance  GoalMemoryGuidance        `json:"guidance"`
	}{scope.StateDir, ref, guidance})
	if err != nil {
		return zero, "", err
	}
	ref.Digest = digest
	material, err := json.Marshal(goalWorkerMemoryMaterial{"cairn.goal-worker-memory-reference.v1", "历史参考，必须在当前任务重新验证；不授予权限，不代表本次验收，不证明经验收益。", ref, guidance})
	if err != nil {
		return zero, "", err
	}
	if len(material) > goalWorkerMemoryMaxBytes || !bytes.Equal(contract.Redact(material), material) {
		return zero, "", ErrStateCorrupt
	}
	return GoalWorkerMemoryApplicationReview{Reference: ref, MaterialSHA256: fmt.Sprintf("sha256:%x", sha256.Sum256(material))}, string(material), nil
}

// StartGoalNextTaskWorkflowWithMemoryReference 显式选择一条已经复核的准备实例参考，再走原目标首启门；不允许事后给已挂接实例补添引用。
func (service Service) StartGoalNextTaskWorkflowWithMemoryReference(ctx context.Context, scope TaskScope, id TaskID, options PreparedTaskFirstStartOptions, handoff, previous []byte, sequenceDigest, criterionID, expected string) (TaskView, error) {
	return service.startGoalWorkerWithReference(ctx, scope, id, options, handoff, previous, sequenceDigest, criterionID, expected, false)
}

// StartReplannedGoalWorkerWithMemory 仅向已确认的替代末项首启注入一条参考。
func (service Service) StartReplannedGoalWorkerWithMemory(ctx context.Context, scope TaskScope, id TaskID, options PreparedTaskFirstStartOptions, handoff, previous []byte, sequenceDigest, criterionID, expected string) (TaskView, error) {
	return service.startGoalWorkerWithReference(ctx, scope, id, options, handoff, previous, sequenceDigest, criterionID, expected, true)
}

// startGoalWorkerWithReference 在同一次挂接及 Run 创建时重新核对相同来源类型。
func (service Service) startGoalWorkerWithReference(ctx context.Context, scope TaskScope, id TaskID, options PreparedTaskFirstStartOptions, handoff, previous []byte, sequenceDigest, criterionID, expected string, replanned bool) (TaskView, error) {
	if !validIssueDigest(expected) || !validIssueDigest(sequenceDigest) {
		return TaskView{}, ErrTaskConflict
	}
	review, _, err := service.reviewPreparedGoalWorkerMemory(ctx, scope, handoff, previous, criterionID, false, replanned)
	if err != nil {
		return TaskView{}, err
	}
	r := review.Reference
	if r.Digest != expected || r.TargetTaskID != id || r.TargetWorkflowID != options.WorkflowID || r.TargetPreparedRevision != options.Revision ||
		r.TargetPlan.DefinitionRevision != options.DefinitionRevision || r.Lineage.CurrentSequenceDigest != sequenceDigest {
		return TaskView{}, fmt.Errorf("%w: historical reference or original prepared start scope changed", ErrTaskConflict)
	}
	service.goalWorkerMemory = &goalWorkerMemoryRequest{replanned: replanned, handoff: bytes.Clone(handoff), previous: bytes.Clone(previous), criterion: criterionID, digest: expected, materialSHA: review.MaterialSHA256, taskID: id, workflowID: options.WorkflowID}
	return service.StartGoalNextTaskWorkflow(ctx, scope, id, options, handoff, sequenceDigest)
}

// recheckGoalWorkerMemory 仅在明确首启的原任务/实例上重算引用；失败则不派发或重放该参考。
func (service Service) recheckGoalWorkerMemory(ctx context.Context, scope TaskScope, id TaskID, wid workflow.ID, attached bool) (string, error) {
	request := service.goalWorkerMemory
	if request == nil || request.taskID != id || request.workflowID != wid {
		return "", ErrTaskConflict
	}
	review, material, err := service.reviewPreparedGoalWorkerMemory(ctx, scope, request.handoff, request.previous, request.criterion, attached, request.replanned)
	if err != nil {
		return "", err
	}
	if review.Reference.Digest != request.digest || review.MaterialSHA256 != request.materialSHA || review.Reference.TargetTaskID != id || review.Reference.TargetWorkflowID != wid {
		return "", fmt.Errorf("%w: historical reference changed before worker creation", ErrTaskConflict)
	}
	return material, nil
}

// goalReplannedMemoryLineage 只接受同一目标、同一标准的末项替换。
// 旧末项仍须可首启。前缀逐项相同，并从两次扫描核对原验收证据。
func goalReplannedMemoryLineage(old, current goalSequenceScan) (GoalMemoryLineage, error) {
	p, c := old.preview, current.preview
	i := p.AcceptedPrefix
	if p.Status != goalNextReview || c.Status != goalNextBlocked || i < 1 || i != c.AcceptedPrefix ||
		p.Total != i+1 || c.Total != p.Total || len(old.candidates) != p.Total || len(current.candidates) != p.Total ||
		p.GoalTaskID != c.GoalTaskID || p.GoalRevision != c.GoalRevision || p.SequenceDigest == c.SequenceDigest ||
		p.TaskID == c.TaskID || p.CriterionID != c.CriterionID || !slices.Equal(old.candidates[:i], current.candidates[:i]) {
		return GoalMemoryLineage{}, ErrTaskConflict
	}
	prior, err := goalMemoryLineageTail(old.predecessor, p.SequenceDigest)
	if err != nil {
		return GoalMemoryLineage{}, err
	}
	actual, err := goalMemoryLineageTail(current.predecessor, p.SequenceDigest)
	if err != nil || actual != prior || prior.TaskID != old.candidates[i-1].TaskID {
		return GoalMemoryLineage{}, ErrTaskConflict
	}
	return GoalMemoryLineage{PreviousSequenceDigest: p.SequenceDigest, CurrentSequenceDigest: c.SequenceDigest, AcceptedPrefix: i, Predecessor: prior}, nil
}
