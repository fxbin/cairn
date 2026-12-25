// [INPUT]: 原批0/2交接、原双配置、实际第一项验收及第二项独立来源审阅。
// [OUTPUT]: 原锁内真实重核后两个有界来源制品的专属 Task 准备 CAS 和只读定位。
// [POS]: 裸任务先核原角色再投影；历史四制品核验不代替严格准备定位、不授予挂接或执行权限；孤立制品不授权。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"time"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/capabilities/task"
	tasksqlite "github.com/fxbin/cairn/internal/capabilities/task/sqlite"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/runtime/artifact"
)

// GoalParallelBatchSecondPreparationReviewV2 只描述真实 B1 来源和拟准备身份。
// ProposedWorkflowID 不表示已创建实例或实际来源制品。
type GoalParallelBatchSecondPreparationReviewV2 struct {
	Selection              GoalParallelBatchPredecessorSelectionV1 `json:"selection"`
	Predecessor            GoalParallelBatchPredecessorReviewV1    `json:"predecessor"`
	ProposedWorkflowID     workflow.ID                             `json:"proposed_workflow_id"`
	ExpectedAcceptedPrefix int                                     `json:"expected_accepted_prefix"`
	Ordinal                int                                     `json:"ordinal"`
	TaskRevision           uint64                                  `json:"task_revision"`
	ReviewOnly             bool                                    `json:"review_only"`
	ExecutionAvailable     bool                                    `json:"execution_available"`
}

// GoalParallelBatchSecondPreparedLocationV2 只定位真实已保存的原第二项准备。
// 当前无实例、挂接、首启或恢复权限。
type GoalParallelBatchSecondPreparedLocationV2 struct {
	PlanMode           string                                      `json:"plan_mode"`
	BatchDigest        string                                      `json:"batch_digest"`
	BatchPlanRef       contract.Ref                                `json:"batch_plan_ref"`
	Ordinal            int                                         `json:"ordinal"`
	AcceptedPrefix     int                                         `json:"accepted_prefix"`
	Total              int                                         `json:"total"`
	TaskID             TaskID                                      `json:"task_id"`
	TaskRevision       uint64                                      `json:"task_revision"`
	WorkflowID         workflow.ID                                 `json:"workflow_id"`
	DefinitionRevision uint64                                      `json:"definition_revision"`
	ConfigFingerprint  string                                      `json:"config_fingerprint"`
	ConfigFingerprints [2]string                                   `json:"config_fingerprints"`
	TargetPinDigest    string                                      `json:"target_pin_digest"`
	SecondSource       task.GoalParallelBatchSecondSourceBindingV1 `json:"second_source"`
	Attached           bool                                        `json:"attached"`
	InstanceObserved   bool                                        `json:"instance_observed"`
	ExecutionAvailable bool                                        `json:"execution_available"`
	ReviewOnly         bool                                        `json:"review_only"`
}

// goalParallelBatchSecondPreparationCandidateV2 只在本次内存持有预期引用和真实推导正文。
type goalParallelBatchSecondPreparationCandidateV2 struct {
	review      GoalParallelBatchSecondPreparationReviewV2
	scopes      [2]TaskScope
	hash        string
	draft       task.Task
	binding     task.WorkflowBinding
	receiptRaw  []byte
	materialRaw []byte
}

// goalParallelBatchSecondPreparedArtifactsV2 只包含已存限定制品及实际第一项历史验收。
type goalParallelBatchSecondPreparedArtifactsV2 struct {
	plan          GoalParallelBatchPlanV1
	planRaw       []byte
	definition    WorkflowDefinition
	definitionRaw []byte
	receipt       GoalParallelBatchPredecessorSourceReceiptV1
	receiptRaw    []byte
	materialRaw   []byte
	accepted      taskParallelBatchCompletionProofV1
}

// goalParallelBatchSecondIdentityPinsV2 将 Task 冻结坐标映射到唯一 workflow 身份合同。
// 不计算另一个摘要，未持久化候选允许尚无实例名，实际 Task 另核绑定和派生身份。
func goalParallelBatchSecondIdentityPinsV2(current task.Task, binding task.WorkflowBinding) (workflow.TaskParallelBatchSecondIdentityV2, error) {
	var empty workflow.TaskParallelBatchSecondIdentityV2
	if binding.GoalParallelBatch == nil || binding.GoalParallelBatch.SecondSource == nil {
		return empty, ErrTaskConflict
	}
	b, s := binding.GoalParallelBatch, binding.GoalParallelBatch.SecondSource
	if current.ID == s.SourceTaskID || current.ID == s.GoalTaskID {
		return empty, ErrTaskConflict
	}
	return workflow.TaskParallelBatchSecondIdentityV2{WorkspaceHash: current.WorkspaceHash, TaskID: string(current.ID), AuthorizedRevision: binding.AuthorizedRevision, BatchPlanRef: b.BatchPlanRef, BatchPlanDomainDigest: b.BatchPlanDomainDigest, Ordinal: b.Ordinal, ReviewedPlanDigest: binding.ReviewedPlanDigest, Definition: taskWorkflowDefinitionRef(binding), ConfigFingerprint: binding.ConfigFingerprint, TargetPinDigest: b.TargetPinDigest, RowCap: binding.MaxModelRequests, TotalCap: 18,
		Source: workflow.TaskParallelBatchSecondSourceBindingV1{Version: s.Version, GoalTaskID: string(s.GoalTaskID), GoalRevision: s.GoalRevision, SourceTaskID: string(s.SourceTaskID), SourceTaskRevision: s.SourceTaskRevision, SourceWorkflowID: workflow.ID(s.SourceWorkflowID), SourceReceiptRef: s.SourceReceiptRef, SourceReviewDomainDigest: s.SourceReviewDomainDigest, AcceptedProofDigest: s.AcceptedProofDigest, MaterialRef: s.MaterialRef, MaterialDomainDigest: s.MaterialDomainDigest, Recipient: s.Recipient, RecipientPromptSHA256: s.RecipientPromptSHA256}}, nil
}

// validTaskParallelBatchSecondIdentityV2 只在完整实际 Task 坐标下重算 B 绑定身份。
func validTaskParallelBatchSecondIdentityV2(current task.Task) bool {
	b := current.WorkflowBinding
	if b == nil || current.ValidateSchema() != nil {
		return false
	}
	if b.Attached {
		if b.ValidateGoalParallelBatchSecondAttachedV2() != nil {
			return false
		}
	} else if b.ValidateGoalParallelBatchSecondV2() != nil {
		return false
	}
	id, err := goalParallelBatchSecondIdentityPinsV2(current, *b)
	if err != nil {
		return false
	}
	wid, err := workflow.TaskParallelBatchSecondWorkflowIDV2(id)
	return err == nil && string(wid) == current.WorkflowBinding.WorkflowID
}

// goalParallelBatchSecondPreparationRefsV2 从冷审正文得到仅供内存核验的预期坐标。
// 未调用 Put，不把预期引用作为已保存事实返回。
func goalParallelBatchSecondPreparationRefsV2(review GoalParallelBatchPredecessorReviewV1, receiptRaw, materialRaw []byte) (contract.Ref, contract.Ref, error) {
	var empty contract.Ref
	r := review.SourceReceipt
	if review.Version != GoalParallelBatchPredecessorVersionV1 || !review.ReviewOnly || review.ExecutionAvailable || review.PersistedByThisReview || !r.ReviewOnly || r.ExecutionAvailable || r.PersistedByThisReview ||
		!validIssueDigest(review.SourceReviewDomainDigest) || len(receiptRaw) == 0 || len(receiptRaw) > goalParallelBatchPredecessorReceiptMaxV1 || uint64(len(receiptRaw)) != review.SourceReceiptBytes ||
		len(materialRaw) == 0 || len(materialRaw) > goalParallelBatchPredecessorMaterialMaxV1 || uint64(len(materialRaw)) != r.MaterialBytes ||
		taskParallelEvidenceDigestV2(receiptRaw) != review.SourceReceiptSHA256 || taskParallelEvidenceDigestV2(materialRaw) != r.MaterialSHA256 ||
		!bytes.Equal(contract.RedactJSON(receiptRaw), receiptRaw) || !bytes.Equal(contract.RedactJSON(materialRaw), materialRaw) {
		return empty, empty, ErrTaskConflict
	}
	return contract.Ref{SHA256: review.SourceReceiptSHA256, Bytes: int64(review.SourceReceiptBytes), MediaType: "application/json"}, contract.Ref{SHA256: r.MaterialSHA256, Bytes: int64(r.MaterialBytes), MediaType: "application/json"}, nil
}

// requireGoalParallelBatchSecondUncreatedV2 只允许固定原批 A 实例及尚未创建的 B。
// 未知或实际 B 创建均不作为补建依据。
func requireGoalParallelBatchSecondUncreatedV2(ctx context.Context, stateDir, hash string, a, b workflow.ID) error {
	if !workflow.IsTaskParallelBatchWorkflowIDV1(a) || !workflow.IsTaskParallelBatchSecondWorkflowIDV2(b) || a == b {
		return ErrTaskConflict
	}
	store, err := openWorkflowStoreReadOnly(stateDir, hash)
	if err != nil {
		return err
	}
	defer store.Close()
	events, err := store.Load(ctx, b)
	if err != nil {
		return err
	}
	if len(events) != 0 {
		return ErrTaskConflict
	}
	ids, err := store.ListInstances(ctx, hash)
	if err != nil {
		return err
	}
	if len(ids) != 1 || ids[0] != a {
		return ErrTaskConflict
	}
	return ctx.Err()
}

// deriveGoalParallelBatchSecondPreparationV2 从实际未绑定 B 的 B1 双轮审阅推导只读候选。
// 独立准备必须在原锁内再次调用。
func (service Service) deriveGoalParallelBatchSecondPreparationV2(ctx context.Context, input GoalParallelBatchScopeV1, raw []byte, selection GoalParallelBatchPredecessorSelectionV1, expected string) (goalParallelBatchSecondPreparationCandidateV2, error) {
	var empty goalParallelBatchSecondPreparationCandidateV2
	if selection.ExpectedAcceptedPrefix != 1 || selection.DestinationOrdinal != 2 || selection.SourceTaskRevision != 4 || selection.DestinationTaskRevision != 1 || !validIssueDigest(expected) {
		return empty, ErrTaskConflict
	}
	h, err := readGoalParallelBatchAnchorHandoffV1(raw)
	if err != nil {
		return empty, err
	}
	p := h.Review.Plan
	if p.GoalRevision != 1 || p.Items[0].Plan.TaskRevision != 1 || p.Items[1].Plan.TaskRevision != 1 {
		return empty, ErrTaskConflict
	}
	scopes, hash, err := goalParallelBatchExecutionScopesV1(input, p)
	if err != nil {
		return empty, err
	}
	review, receiptRaw, materialRaw, err := service.deriveGoalParallelBatchPredecessorV1(ctx, input, raw, selection)
	if err != nil {
		return empty, err
	}
	if review.SourceReviewDomainDigest != expected {
		return empty, ErrTaskConflict
	}
	r, b := review.SourceReceipt, p.Items[1]
	if !reflect.DeepEqual(r.Destination, b) || r.BatchPlanDomainDigest != h.Review.Digest || r.GoalTaskID != p.GoalTaskID || r.GoalRevision != p.GoalRevision || r.AcceptedPrefix != 1 || r.SourceOrdinal != 1 || r.DestinationOrdinal != 2 {
		return empty, ErrTaskConflict
	}
	receiptRef, materialRef, err := goalParallelBatchSecondPreparationRefsV2(review, receiptRaw, materialRaw)
	if err != nil {
		return empty, err
	}
	current, err := service.GetTask(ctx, scopes[1], b.TaskID)
	if err != nil {
		return empty, err
	}
	if !goalParallelBatchUnstartedV1(current) || current.Revision != 1 || current.WorkspaceHash != hash {
		return empty, ErrTaskConflict
	}
	def, defRaw, err := taskParallelDefinitionBodyV2(scopes[1].StateDir, hash, b.Definition)
	if err != nil {
		return empty, err
	}
	planRaw, err := (&artifact.Store{Root: manifestArtifactRoot(scopes[1].StateDir, hash)}).OpenBounded(r.BatchPlanRef, TaskPlannerCandidateMaxBytes)
	if err != nil {
		return empty, err
	}
	source := &task.GoalParallelBatchSecondSourceBindingV1{Version: 1, GoalTaskID: r.GoalTaskID, GoalRevision: r.GoalRevision, SourceTaskID: r.AcceptedA.Anchor.TaskID, SourceTaskRevision: r.AcceptedA.Anchor.TaskRevision, SourceWorkflowID: string(r.AcceptedA.Anchor.WorkflowID), SourceReceiptRef: receiptRef, SourceReviewDomainDigest: review.SourceReviewDomainDigest, AcceptedProofDigest: r.AcceptedProofDigest, MaterialRef: materialRef, MaterialDomainDigest: r.MaterialDigest, Recipient: r.Recipient, RecipientPromptSHA256: r.RecipientPromptSHA256}
	binding := task.WorkflowBinding{PlanMode: task.GoalParallelBatchSecondBindingModeV2, PreparedGoalSequenceDigest: h.Review.Digest, DefinitionID: string(b.Definition.ID), DefinitionRevision: b.Definition.Revision, DefinitionArtifact: b.Definition.Artifact, ConfigFingerprint: b.ConfigFingerprint, AuthorizedRevision: 1, ReviewedPlanDigest: b.Plan.Digest, MaxModelRequests: 9, GoalParallelBatch: &task.GoalParallelBatchBindingV1{Version: 2, BatchPlanRef: r.BatchPlanRef, BatchPlanDomainDigest: h.Review.Digest, Ordinal: 2, TargetPinDigest: b.TargetPinDigest, SecondSource: source}}
	id, err := goalParallelBatchSecondIdentityPinsV2(current.Task, binding)
	if err != nil {
		return empty, err
	}
	wid, err := workflow.TaskParallelBatchSecondWorkflowIDV2(id)
	if err != nil {
		return empty, err
	}
	binding.WorkflowID = string(wid)
	if err := workflow.ValidateTaskParallelBatchSecondPreparedArtifactsV2(id, defRaw, planRaw, receiptRaw, materialRaw); err != nil {
		return empty, err
	}
	prospective := current.Task
	if err := prospective.PrepareGoalParallelBatchSecondWorkflowV2(binding); err != nil {
		return empty, err
	}
	prospective.Revision++
	if err := validateTaskWorkflowBinding(prospective); err != nil {
		return empty, err
	}
	if err := validateTaskWorkflowDefinition(prospective, &def); err != nil {
		return empty, err
	}
	if err := requireGoalParallelBatchSecondUncreatedV2(ctx, scopes[1].StateDir, hash, r.AcceptedA.Anchor.WorkflowID, wid); err != nil {
		return empty, err
	}
	choice := GoalParallelBatchSecondPreparationReviewV2{Selection: selection, Predecessor: review, ProposedWorkflowID: wid, ExpectedAcceptedPrefix: 1, Ordinal: 2, TaskRevision: 1, ReviewOnly: true}
	return goalParallelBatchSecondPreparationCandidateV2{review: choice, scopes: scopes, hash: hash, draft: current.Task, binding: binding, receiptRaw: receiptRaw, materialRaw: materialRaw}, nil
}

// requireGoalParallelBatchSecondArtifactsAbsentV2 首次只接受两项明确未保存。
// 孤立或损坏的旧制品不能被解释为准备权。
func requireGoalParallelBatchSecondArtifactsAbsentV2(c goalParallelBatchSecondPreparationCandidateV2) error {
	s := c.binding.GoalParallelBatch.SecondSource
	store := artifact.Store{Root: manifestArtifactRoot(c.scopes[1].StateDir, c.hash)}
	for _, v := range []struct {
		ref contract.Ref
		max int64
	}{{s.SourceReceiptRef, goalParallelBatchPredecessorReceiptMaxV1}, {s.MaterialRef, goalParallelBatchPredecessorMaterialMaxV1}} {
		if _, err := store.OpenBounded(v.ref, v.max); !errors.Is(err, os.ErrNotExist) {
			if err != nil {
				return err
			}
			return fmt.Errorf("%w: existing second-task source artifact is not preparation authority", ErrTaskConflict)
		}
	}
	return nil
}

// ReviewGoalParallelBatchSecondPreparationV2 明确核原 B1 审阅摘要后只返回真实准备选择。
// 不创建制品、绑定、实例或执行权限。
func (service Service) ReviewGoalParallelBatchSecondPreparationV2(ctx context.Context, input GoalParallelBatchScopeV1, raw []byte, selection GoalParallelBatchPredecessorSelectionV1, expectedSourceReviewDomainDigest string) (GoalParallelBatchSecondPreparationReviewV2, error) {
	c, err := service.deriveGoalParallelBatchSecondPreparationV2(ctx, input, raw, selection, expectedSourceReviewDomainDigest)
	if err != nil {
		return GoalParallelBatchSecondPreparationReviewV2{}, err
	}
	if err := requireGoalParallelBatchSecondArtifactsAbsentV2(c); err != nil {
		return GoalParallelBatchSecondPreparationReviewV2{}, err
	}
	return c.review, nil
}

// putGoalParallelBatchSecondArtifactV2 仅存已确认规范字节，按实际 Ref 完整冷读。
// 尚未被 Task CAS 引用的制品不能提供授权。
func putGoalParallelBatchSecondArtifactV2(root string, body []byte, expected contract.Ref, max int64) error {
	if int64(len(body)) != expected.Bytes || int64(len(body)) > max || taskParallelEvidenceDigestV2(body) != expected.SHA256 || !bytes.Equal(contract.RedactJSON(body), body) {
		return ErrTaskConflict
	}
	store := artifact.Store{Root: root, MaxBytes: int(max)}
	ref, err := store.Put(body, "application/json")
	if err != nil {
		return err
	}
	ref.TruncatedPreview = ""
	if ref != expected {
		return ErrStateCorrupt
	}
	actual, err := store.OpenBounded(expected, max)
	if err != nil || !bytes.Equal(actual, body) {
		return errors.Join(ErrStateCorrupt, err)
	}
	return nil
}

// PrepareGoalParallelBatchSecondTaskV2 在原锁内重新派生实际来源及 B 冻身份，
// 只有明确原只读选择一致时才保存限定制品与独立 Task CAS，不执行。
func (service Service) PrepareGoalParallelBatchSecondTaskV2(ctx context.Context, input GoalParallelBatchScopeV1, raw []byte, choice GoalParallelBatchSecondPreparationReviewV2) (TaskView, error) {
	if !choice.ReviewOnly || choice.ExecutionAvailable || choice.ExpectedAcceptedPrefix != 1 || choice.Ordinal != 2 || choice.TaskRevision != 1 || !workflow.IsTaskParallelBatchSecondWorkflowIDV2(choice.ProposedWorkflowID) {
		return TaskView{}, ErrTaskConflict
	}
	h, err := readGoalParallelBatchAnchorHandoffV1(raw)
	if err != nil {
		return TaskView{}, err
	}
	scopes, hash, err := goalParallelBatchExecutionScopesV1(input, h.Review.Plan)
	if err != nil {
		return TaskView{}, err
	}
	lease, err := acquireWorkspaceLock(scopes[1].StateDir, hash)
	if err != nil {
		return TaskView{}, err
	}
	defer lease.Release()
	c, err := service.deriveGoalParallelBatchSecondPreparationV2(ctx, input, raw, choice.Selection, choice.Predecessor.SourceReviewDomainDigest)
	if err != nil {
		return TaskView{}, err
	}
	if !reflect.DeepEqual(c.review, choice) || c.hash != hash || c.scopes[1].StateDir != scopes[1].StateDir || c.scopes[1].Workspace != scopes[1].Workspace {
		return TaskView{}, ErrTaskConflict
	}
	if err := requireGoalParallelBatchSecondArtifactsAbsentV2(c); err != nil {
		return TaskView{}, err
	}
	if err := ctx.Err(); err != nil {
		return TaskView{}, err
	}
	s := c.binding.GoalParallelBatch.SecondSource
	root := manifestArtifactRoot(scopes[1].StateDir, hash)
	if err := putGoalParallelBatchSecondArtifactV2(root, c.receiptRaw, s.SourceReceiptRef, goalParallelBatchPredecessorReceiptMaxV1); err != nil {
		return TaskView{}, fmt.Errorf("second-task source artifact write not confirmed; no Task CAS: %w", err)
	}
	if err := putGoalParallelBatchSecondArtifactV2(root, c.materialRaw, s.MaterialRef, goalParallelBatchPredecessorMaterialMaxV1); err != nil {
		return TaskView{}, fmt.Errorf("second-task source artifacts may remain unbound; no Task CAS: %w", err)
	}
	// 制品与 Task CAS 非原子。失败只保留现场，不删除、不恢复或重派。
	again, err := service.deriveGoalParallelBatchSecondPreparationV2(ctx, input, raw, choice.Selection, choice.Predecessor.SourceReviewDomainDigest)
	if err != nil || !reflect.DeepEqual(c.review, again.review) || !reflect.DeepEqual(c.binding, again.binding) || !reflect.DeepEqual(c.draft, again.draft) || !bytes.Equal(c.receiptRaw, again.receiptRaw) || !bytes.Equal(c.materialRaw, again.materialRaw) {
		return TaskView{}, fmt.Errorf("second-task source artifacts remain unbound; no Task CAS: %w", errors.Join(ErrTaskConflict, err))
	}
	store, err := tasksqlite.Open(ctx, scopes[1].databasePath(hash), false)
	if err != nil {
		return TaskView{}, fmt.Errorf("second-task source artifacts remain unbound; no Task CAS: %w", err)
	}
	defer store.Close()
	current, as, err := store.Read(ctx, c.draft.ID)
	if err != nil || len(as) != 0 || !reflect.DeepEqual(current, c.draft) {
		return TaskView{}, fmt.Errorf("second-task source artifacts remain unbound; no Task CAS: %w", errors.Join(ErrTaskConflict, err))
	}
	if err := current.PrepareGoalParallelBatchSecondWorkflowV2(c.binding); err != nil {
		return TaskView{}, err
	}
	current.UpdatedAt = time.Now().UTC()
	if err := store.CommitGoalParallelBatchSecondPreparationV2(ctx, current); err != nil {
		return TaskView{}, fmt.Errorf("second-task preparation CAS not confirmed; inspect original Task and artifacts, do not retry: %w", err)
	}
	current.Revision++
	actual, err := readTaskView(ctx, store, scopes[1].StateDir, hash, current.ID)
	if err != nil {
		return TaskView{}, fmt.Errorf("second-task preparation readback not confirmed; do not retry: %w", err)
	}
	if !reflect.DeepEqual(actual.Task, current) || len(actual.Assignments) != 0 || actual.Workflow != nil {
		return TaskView{}, ErrStateCorrupt
	}
	loc, err := service.LocatePreparedGoalParallelBatchSecondV2(ctx, input, raw)
	if err != nil || loc.WorkflowID != choice.ProposedWorkflowID || loc.TaskRevision != 2 || loc.ExecutionAvailable || loc.Attached || loc.InstanceObserved || !loc.ReviewOnly || loc.SecondSource != *s {
		return TaskView{}, fmt.Errorf("second-task preparation readback not confirmed; do not retry: %w", errors.Join(ErrStateCorrupt, err))
	}
	return actual, nil
}

// validateGoalParallelBatchSecondHistoricalRolesV2 在投影前按原角色检查裸任务快照。
// 不允许第二项绑定通过来源或 Goal 指针递归进入同一投影。
func validateGoalParallelBatchSecondHistoricalRolesV2(hash string, p GoalParallelBatchPlanV1, s task.GoalParallelBatchSecondSourceBindingV1, goal, a task.Task, goalAssignments, aAssignments []task.Assignment) error {
	if len(p.Items) != 2 || p.WorkspaceHash != hash ||
		goal.ID != p.GoalTaskID || goal.ID != s.GoalTaskID || goal.WorkspaceHash != hash ||
		goal.Revision != 1 || goal.Revision != p.GoalRevision || goal.Revision != s.GoalRevision ||
		goal.ValidateSchema() != nil || !goalParallelBatchUnstartedV1(TaskView{Task: goal}) || len(goalAssignments) != 0 ||
		a.ID != p.Items[0].TaskID || a.ID != s.SourceTaskID || a.WorkspaceHash != hash ||
		a.State != task.Completed || a.Revision != 4 || a.Revision != s.SourceTaskRevision ||
		a.Completion == nil || a.WorkflowBinding == nil || !a.WorkflowBinding.Attached ||
		a.WorkflowBinding.PlanMode != task.GoalParallelBatchBindingModeV1 || a.WorkflowBinding.WorkflowID != s.SourceWorkflowID ||
		!workflow.IsTaskParallelBatchWorkflowIDV1(workflow.ID(a.WorkflowBinding.WorkflowID)) ||
		a.ValidateSchema() != nil || a.WorkflowBinding.ValidateGoalParallelBatchV1() != nil || len(aAssignments) != 0 {
		return ErrTaskUnverified
	}
	return nil
}

// readGoalParallelBatchSecondFrozenArtifactsV2 只读重核原四制品、实际 B 裸快照、原角色和真实历史 A。
// 可重核领域合法的 rev2/3/4，不要求 B 无实例，也不把旧工作区观察当作当下运行许可或 B 验收。
func readGoalParallelBatchSecondFrozenArtifactsV2(ctx context.Context, stateDir, hash string, current task.Task) (goalParallelBatchSecondPreparedArtifactsV2, error) {
	var empty goalParallelBatchSecondPreparedArtifactsV2
	b := current.WorkflowBinding
	if b == nil || current.WorkspaceHash != hash || b.PlanMode != task.GoalParallelBatchSecondBindingModeV2 || validateTaskWorkflowBinding(current) != nil {
		return empty, ErrStateCorrupt
	}
	q, s := b.GoalParallelBatch, b.GoalParallelBatch.SecondSource
	store := artifact.Store{Root: manifestArtifactRoot(stateDir, hash)}
	planRaw, err := store.OpenBounded(q.BatchPlanRef, TaskPlannerCandidateMaxBytes)
	if err != nil {
		return empty, err
	}
	receiptRaw, err := store.OpenBounded(s.SourceReceiptRef, goalParallelBatchPredecessorReceiptMaxV1)
	if err != nil {
		return empty, err
	}
	materialRaw, err := store.OpenBounded(s.MaterialRef, goalParallelBatchPredecessorMaterialMaxV1)
	if err != nil {
		return empty, err
	}
	def, defRaw, err := taskParallelDefinitionBodyV2(stateDir, hash, taskWorkflowDefinitionRef(*b))
	if err != nil {
		return empty, err
	}
	id, err := goalParallelBatchSecondIdentityPinsV2(current, *b)
	if err != nil {
		return empty, err
	}
	if err := workflow.ValidateTaskParallelBatchSecondPreparedArtifactsV2(id, defRaw, planRaw, receiptRaw, materialRaw); err != nil {
		return empty, err
	}
	if err := validateTaskWorkflowDefinition(current, &def); err != nil {
		return empty, err
	}
	var p GoalParallelBatchPlanV1
	if decodeGoalParallelBatchJSONV1(planRaw, &p) != nil || validateGoalParallelBatchFrozenPlanV1(p) != nil {
		return empty, ErrStateCorrupt
	}
	var r GoalParallelBatchPredecessorSourceReceiptV1
	if decodeGoalParallelBatchJSONV1(receiptRaw, &r) != nil {
		return empty, ErrStateCorrupt
	}
	rr, rd, err := encodeGoalParallelBatchPredecessorReceiptV1(r)
	if err != nil || rd != s.SourceReviewDomainDigest || !bytes.Equal(rr, receiptRaw) {
		return empty, ErrStateCorrupt
	}
	tasks, err := tasksqlite.Open(ctx, (TaskScope{StateDir: stateDir}).databasePath(hash), true)
	if err != nil {
		return empty, err
	}
	defer tasks.Close()
	rawB, bAssignments, err := tasks.Read(ctx, current.ID)
	if err != nil {
		return empty, err
	}
	if !reflect.DeepEqual(rawB, current) || len(bAssignments) != 0 {
		return empty, ErrTaskConflict
	}
	rawGoal, goalAssignments, err := tasks.Read(ctx, p.GoalTaskID)
	if err != nil {
		return empty, err
	}
	rawA, aAssignments, err := tasks.Read(ctx, p.Items[0].TaskID)
	if err != nil {
		return empty, err
	}
	if err := validateGoalParallelBatchSecondHistoricalRolesV2(hash, p, *s, rawGoal, rawA, goalAssignments, aAssignments); err != nil {
		return empty, err
	}
	// 只投影已核角色的原快照；不再次读取可能已变化的任务，也无需普通分配 Journal。
	goal, err := projectTaskView(ctx, rawGoal, goalAssignments, nil, stateDir, hash)
	if err != nil {
		return empty, err
	}
	a, err := projectTaskView(ctx, rawA, aAssignments, nil, stateDir, hash)
	if err != nil {
		return empty, err
	}
	if !reflect.DeepEqual(goal.Task, rawGoal) || !reflect.DeepEqual(a.Task, rawA) || !goalParallelBatchUnstartedV1(goal) || len(a.Assignments) != 0 {
		return empty, ErrTaskUnverified
	}
	frozen, err := readGoalParallelBatchPreparedPlanV1(stateDir, hash, a.Task)
	if err != nil || !reflect.DeepEqual(frozen, p) {
		return empty, ErrStateCorrupt
	}
	proof, err := readTaskParallelBatchCompletionProofV1(ctx, stateDir, hash, a)
	if err != nil {
		return empty, err
	}
	if !a.Completion.Equal(proof.choice.Evidence) || !reflect.DeepEqual(proof.choice, r.AcceptedA) {
		return empty, ErrTaskUnverified
	}
	ad, err := canonicaljson.Fingerprint(goalParallelBatchAcceptedProofDomainV1, proof.choice)
	if err != nil || ad != s.AcceptedProofDigest || ad != r.AcceptedProofDigest {
		return empty, ErrTaskUnverified
	}
	criteria, err := goalParallelBatchPredecessorCriteriaV1(p, goal, a, TaskView{Task: current})
	if err != nil || criteria[0].ID != r.SourceTaskCriterionID || criteria[1].ID != r.DestinationTaskCriterionID {
		return empty, ErrTaskUnverified
	}
	_, _, _, read, err := taskParallelBatchOwnedReadV1(ctx, stateDir, hash, a.Task)
	if err != nil {
		return empty, err
	}
	usage, total, err := goalParallelBatchPredecessorUsageV1(read.Snapshot, proof.choice)
	if err != nil || !reflect.DeepEqual(usage, r.SourceNodeUsage) || total != r.SourceActualModelRequests {
		return empty, ErrTaskUnverified
	}
	material, err := goalParallelBatchPredecessorMaterialFromReportV1(r, criteria[0], proof.report)
	if err != nil {
		return empty, err
	}
	mr, md, err := encodeGoalParallelBatchPredecessorMaterialV1(material)
	if err != nil || md != s.MaterialDomainDigest || !bytes.Equal(mr, materialRaw) {
		return empty, ErrTaskUnverified
	}
	return goalParallelBatchSecondPreparedArtifactsV2{plan: p, planRaw: planRaw, definition: def, definitionRaw: defRaw, receipt: r, receiptRaw: receiptRaw, materialRaw: materialRaw, accepted: proof}, nil
}

// readGoalParallelBatchSecondPreparedArtifactsV2 保持 rev2 原准备、无实例的严格只读路径。
// 实际 Created 或挂接必须由专属入口核验，不得在旧准备定位中重入或恢复。
func readGoalParallelBatchSecondPreparedArtifactsV2(ctx context.Context, stateDir, hash string, current task.Task) (goalParallelBatchSecondPreparedArtifactsV2, error) {
	var empty goalParallelBatchSecondPreparedArtifactsV2
	b := current.WorkflowBinding
	if b == nil || b.Attached || current.Revision != 2 || current.State != task.Active || current.Completion != nil {
		return empty, ErrStateCorrupt
	}
	frozen, err := readGoalParallelBatchSecondFrozenArtifactsV2(ctx, stateDir, hash, current)
	if err != nil {
		return empty, err
	}
	if err := requireGoalParallelBatchSecondUncreatedV2(ctx, stateDir, hash, workflow.ID(b.GoalParallelBatch.SecondSource.SourceWorkflowID), workflow.ID(b.WorkflowID)); err != nil {
		return empty, err
	}
	return frozen, nil
}

// checkGoalParallelBatchSecondInitialObservationV2 只在首启边界按原双配置重核 A 原物理观察及 B 缺失目标。
// 历史来源投影本身不调用此检查，B 实际写入后不能拿过时的 A 整工作区观察充当仍有效的验收。
func (service Service) checkGoalParallelBatchSecondInitialObservationV2(ctx context.Context, scopes [2]TaskScope, cold goalParallelBatchSecondPreparedArtifactsV2) error {
	p := cold.plan
	if len(p.Items) != 2 {
		return ErrTaskConflict
	}
	if err := requireTaskParallelBatchMarkerV1(scopes[0], workflow.TaskParallelBatchTargetPinV1(p.Items[0].Target)); err != nil {
		return err
	}
	if err := requireCurrentWorkflowVerification(scopes[0].Workspace, scopes[0].Config, cold.accepted.report); err != nil {
		return err
	}
	if err := checkGoalParallelBatchTargetAbsentV1(scopes[1], p.Items[1].Target); err != nil {
		return err
	}
	active, err := service.ListActiveRuns(ctx, scopes[0].Workspace, scopes[0].StateDir, scopes[0].Config)
	if err != nil {
		return err
	}
	if len(active) != 0 {
		return ErrActiveRun
	}
	def, ref, err := service.ReadWorkflowDefinitionSnapshot(ctx, WorkflowScope(scopes[1]), p.Items[1].Definition.ID, 0)
	if err != nil {
		return err
	}
	ref.Artifact.TruncatedPreview = ""
	if ref != p.Items[1].Definition || !reflect.DeepEqual(def, cold.definition) {
		return ErrTaskConflict
	}
	return nil
}

// observePreparedGoalParallelBatchSecondV2 在两份原配置下重核当前 A 物理验收、B 缺失目标及已存来源。
func (service Service) observePreparedGoalParallelBatchSecondV2(ctx context.Context, input GoalParallelBatchScopeV1, raw []byte) (GoalParallelBatchSecondPreparedLocationV2, error) {
	var empty GoalParallelBatchSecondPreparedLocationV2
	h, err := readGoalParallelBatchAnchorHandoffV1(raw)
	if err != nil {
		return empty, err
	}
	p := h.Review.Plan
	scopes, hash, err := goalParallelBatchExecutionScopesV1(input, p)
	if err != nil {
		return empty, err
	}
	current, err := service.GetTask(ctx, scopes[1], p.Items[1].TaskID)
	if err != nil {
		return empty, err
	}
	b := current.WorkflowBinding
	if b == nil || b.PlanMode != task.GoalParallelBatchSecondBindingModeV2 || b.Attached || current.Workflow != nil || len(current.Assignments) != 0 {
		return empty, ErrTaskConflict
	}
	cold, err := readGoalParallelBatchSecondPreparedArtifactsV2(ctx, scopes[1].StateDir, hash, current.Task)
	if err != nil {
		return empty, err
	}
	if !reflect.DeepEqual(cold.plan, p) || cold.receipt.BatchPlanDomainDigest != h.Review.Digest {
		return empty, ErrTaskConflict
	}
	if err := service.checkGoalParallelBatchSecondInitialObservationV2(ctx, scopes, cold); err != nil {
		return empty, err
	}
	return GoalParallelBatchSecondPreparedLocationV2{PlanMode: b.PlanMode, BatchDigest: h.Review.Digest, BatchPlanRef: b.GoalParallelBatch.BatchPlanRef, Ordinal: 2, AcceptedPrefix: 1, Total: 2, TaskID: current.ID, TaskRevision: current.Revision, WorkflowID: workflow.ID(b.WorkflowID), DefinitionRevision: b.DefinitionRevision, ConfigFingerprint: b.ConfigFingerprint, ConfigFingerprints: [2]string{p.Items[0].ConfigFingerprint, p.Items[1].ConfigFingerprint}, TargetPinDigest: b.GoalParallelBatch.TargetPinDigest, SecondSource: *b.GoalParallelBatch.SecondSource, ReviewOnly: true}, nil
}

// LocatePreparedGoalParallelBatchSecondV2 双轮只读定位实际第二项准备，不是首启或恢复权限。
func (service Service) LocatePreparedGoalParallelBatchSecondV2(ctx context.Context, input GoalParallelBatchScopeV1, raw []byte) (GoalParallelBatchSecondPreparedLocationV2, error) {
	first, err := service.observePreparedGoalParallelBatchSecondV2(ctx, input, raw)
	if err != nil {
		return GoalParallelBatchSecondPreparedLocationV2{}, err
	}
	second, err := service.observePreparedGoalParallelBatchSecondV2(ctx, input, raw)
	if err != nil {
		return GoalParallelBatchSecondPreparedLocationV2{}, err
	}
	if !reflect.DeepEqual(first, second) {
		return GoalParallelBatchSecondPreparedLocationV2{}, ErrTaskConflict
	}
	return second, nil
}
