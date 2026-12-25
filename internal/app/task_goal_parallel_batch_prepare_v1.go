// [INPUT]: 新批明确第一项的审阅选择及原私有固定工作区。
// [OUTPUT]: 一次真实 Task 准备 CAS 与专属只读冷定位；不创建工作流、Host 或 Run。
// [POS]: 固定不可变批计划制品、唯一模式身份和原子准备，禁止第二项、旧入口或隐式启动。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package app

import (
	"bytes"
	"context"
	"fmt"
	"reflect"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/capabilities/task"
	tasksqlite "github.com/fxbin/cairn/internal/capabilities/task/sqlite"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/runtime/artifact"
)

// GoalParallelBatchPreparedLocationV1 只观察新批第一项原准备，不提供任何实际首启权。
type GoalParallelBatchPreparedLocationV1 struct {
	PlanMode           string       `json:"plan_mode"`
	BatchDigest        string       `json:"batch_digest"`
	BatchPlanRef       contract.Ref `json:"batch_plan_ref"`
	Ordinal            int          `json:"ordinal"`
	AcceptedPrefix     int          `json:"accepted_prefix"`
	Total              int          `json:"total"`
	TaskID             TaskID       `json:"task_id"`
	TaskRevision       uint64       `json:"task_revision"`
	WorkflowID         workflow.ID  `json:"workflow_id"`
	DefinitionRevision uint64       `json:"definition_revision"`
	ConfigFingerprint  string       `json:"config_fingerprint"`
	TargetPinDigest    string       `json:"target_pin_digest"`
	Attached           bool         `json:"attached"`
	InstanceObserved   bool         `json:"instance_observed"`
	ExecutionAvailable bool         `json:"execution_available"`
	ReviewOnly         bool         `json:"review_only"`
}

func validateGoalParallelBatchFrozenPlanV1(p GoalParallelBatchPlanV1) error {
	if p.Version != GoalParallelBatchVersionV1 || p.Mode != GoalParallelBatchModeV1 || p.TaskPlanMode != workflow.TaskParallelPlanMode ||
		!validIssueDigest(p.WorkspaceHash) || p.GoalRevision == 0 || !taskPlannerTextAllowed(string(p.GoalTaskID)) || !validIssueDigest(p.GoalAcceptanceDigest) ||
		len(p.Items) != 2 || p.Items[0].TaskID == p.Items[1].TaskID || p.Items[0].CriterionID == p.Items[1].CriterionID ||
		p.BudgetBasis != goalParallelBatchBudgetBasisV1 || p.MaxModelRequests != 18 || p.AdmissionProbesIncluded {
		return ErrTaskConflict
	}
	fixed := workflow.TaskParallelBudgetsV2{ResearchA: 2, ResearchB: 2, Worker: 3, Review: 2}
	for i, r := range p.Items {
		path, line, _ := goalParallelBatchTargetV1(i + 1)
		content := []byte(line + "\n")
		pin := r.Target
		if r.TaskID == p.GoalTaskID || !taskPlannerTextAllowed(string(r.TaskID)) || !taskPlannerTextAllowed(r.CriterionID) ||
			r.Plan.TaskRevision == 0 || r.Plan.DefinitionRevision == 0 || !validIssueDigest(r.Plan.Digest) ||
			r.Definition.ID != taskParallelPlanDefinitionID(r.TaskID) || r.Definition.Revision != r.Plan.DefinitionRevision ||
			r.Definition.Validate() != nil || r.Definition.Artifact.TruncatedPreview != "" || !validIssueDigest(r.AcceptanceDigest) ||
			!validIssueDigest(r.ConfigFingerprint) || r.NodeLimits != fixed || r.MaxModelRequests != 9 ||
			pin.Path != path || pin.ExpectedBeforeSHA256 != "absent" || pin.ExpectedAfterSHA256 != taskParallelEvidenceDigestV2(content) ||
			pin.ExpectedAfterBytes != uint64(len(content)) || pin.CheckID != "check" || !validIssueDigest(pin.VerificationArgumentsSHA256) {
			return ErrTaskConflict
		}
		digest, err := canonicaljson.Fingerprint(goalParallelBatchTargetDomainV1, pin)
		if err != nil || digest != r.TargetPinDigest {
			return ErrTaskConflict
		}
		if i == 0 {
			if r.PredecessorRule != nil {
				return ErrTaskConflict
			}
		} else {
			if r.PredecessorRule == nil || *r.PredecessorRule != (GoalParallelBatchPredecessorRuleV1{SourceOrdinal: 1, Recipient: "research-a", MaterialKind: "accepted-workflow-report-summary-v1", MaxBytes: 4096}) {
				return ErrTaskConflict
			}
		}
	}
	if p.Items[0].ConfigFingerprint == p.Items[1].ConfigFingerprint {
		return ErrTaskConflict
	}
	return nil
}

// readGoalParallelBatchPreparedPlanV1 冷读原制品和第一项全部绑定；不读取工作流或重新审阅当前模板。
func readGoalParallelBatchPreparedPlanV1(stateDir, hash string, current task.Task) (GoalParallelBatchPlanV1, error) {
	var p GoalParallelBatchPlanV1
	b := current.WorkflowBinding
	if b == nil || b.ValidateGoalParallelBatchV1() != nil || b.PlanMode != task.GoalParallelBatchBindingModeV1 || b.GoalParallelBatch == nil || current.WorkspaceHash != hash {
		return p, ErrStateCorrupt
	}
	typed := b.GoalParallelBatch
	raw, err := (&artifact.Store{Root: manifestArtifactRoot(stateDir, hash)}).OpenBounded(typed.BatchPlanRef, TaskPlannerCandidateMaxBytes)
	if err != nil || int64(len(raw)) != typed.BatchPlanRef.Bytes || decodeGoalParallelBatchJSONV1(raw, &p) != nil || validateGoalParallelBatchFrozenPlanV1(p) != nil {
		return p, ErrStateCorrupt
	}
	digest, err := canonicaljson.Fingerprint(goalParallelBatchDigestDomainV1, p)
	if err != nil || digest != typed.BatchPlanDomainDigest || p.WorkspaceHash != hash {
		return p, ErrStateCorrupt
	}
	a := p.Items[0]
	if a.TaskID != current.ID || a.Plan.TaskRevision != b.AuthorizedRevision || a.Plan.DefinitionRevision != b.DefinitionRevision ||
		a.Plan.Digest != b.ReviewedPlanDigest || a.Definition != taskWorkflowDefinitionRef(*b) || a.AcceptanceDigest != current.Definition.AcceptanceDigest ||
		a.ConfigFingerprint != b.ConfigFingerprint || a.TargetPinDigest != typed.TargetPinDigest || a.MaxModelRequests != b.MaxModelRequests {
		return p, ErrStateCorrupt
	}
	return p, nil
}

func goalParallelBatchPreparedScopesV1(input GoalParallelBatchScopeV1, p GoalParallelBatchPlanV1) ([2]TaskScope, string, error) {
	var scopes [2]TaskScope
	if err := validateGoalParallelBatchFrozenPlanV1(p); err != nil {
		return scopes, "", err
	}
	for i, cfg := range input.Configs {
		pin, err := validateGoalParallelBatchConfigV1(i+1, cfg)
		if err != nil {
			return scopes, "", err
		}
		scope, h, err := taskParallelExecutionScopeV2(TaskScope{Workspace: input.Workspace, StateDir: input.StateDir, Config: cfg})
		if err != nil {
			return scopes, "", err
		}
		if h != p.WorkspaceHash || pin != p.Items[i].Target || cfg.Fingerprint() != p.Items[i].ConfigFingerprint {
			return scopes, "", ErrTaskConflict
		}
		if err := checkGoalParallelBatchTargetAbsentV1(scope, pin); err != nil {
			return scopes, "", err
		}
		scopes[i] = scope
	}
	if scopes[0].Workspace != scopes[1].Workspace || scopes[0].StateDir != scopes[1].StateDir {
		return scopes, "", ErrTaskConflict
	}
	return scopes, p.WorkspaceHash, nil
}

// PrepareGoalParallelBatchFirstTaskV1 仅显式提交原0/2第一项审阅。在原锁内重新读取整个草案，再保存一次 Task 绑定。
func (service Service) PrepareGoalParallelBatchFirstTaskV1(ctx context.Context, input GoalParallelBatchScopeV1, raw []byte, choice GoalParallelBatchNextReviewV1) (TaskView, error) {
	if choice.Ordinal != 1 || choice.ExpectedAcceptedPrefix != 0 || !choice.ReviewOnly || !validIssueDigest(choice.BatchDigest) {
		return TaskView{}, ErrTaskConflict
	}
	var h GoalParallelBatchHandoffV1
	if decodeGoalParallelBatchJSONV1(raw, &h) != nil {
		return TaskView{}, ErrTaskConflict
	}
	scopes, hash, err := goalParallelBatchPreparedScopesV1(input, h.Review.Plan)
	if err != nil {
		return TaskView{}, err
	}
	lease, err := acquireWorkspaceLock(scopes[0].StateDir, hash)
	if err != nil {
		return TaskView{}, err
	}
	defer lease.Release()
	read, err := service.ReadGoalParallelBatchHandoffV1(ctx, input, raw)
	if err != nil {
		return TaskView{}, err
	}
	if !reflect.DeepEqual(read.Next, choice) {
		return TaskView{}, ErrTaskConflict
	}
	p := read.Handoff.Review.Plan
	a := p.Items[0]
	store, err := tasksqlite.Open(ctx, scopes[0].databasePath(hash), false)
	if err != nil {
		return TaskView{}, err
	}
	defer store.Close()
	current, err := readTaskView(ctx, store, scopes[0].StateDir, hash, a.TaskID)
	if err != nil {
		return TaskView{}, err
	}
	if !goalParallelBatchUnstartedV1(current) || current.Revision != a.Plan.TaskRevision {
		return TaskView{}, ErrTaskConflict
	}
	// 保留原预审 Plan 的规范脱敏制品，绝不写配置原文或可选来源正文。
	canonical, err := canonicaljson.Marshal(p)
	if err != nil || len(canonical) > TaskPlannerCandidateMaxBytes {
		return TaskView{}, ErrTaskConflict
	}
	redacted := contract.RedactJSON(canonical)
	var checked GoalParallelBatchPlanV1
	if decodeGoalParallelBatchJSONV1(redacted, &checked) != nil || !reflect.DeepEqual(checked, p) {
		return TaskView{}, ErrTaskConflict
	}
	artifacts := artifact.Store{Root: manifestArtifactRoot(scopes[0].StateDir, hash), MaxBytes: TaskPlannerCandidateMaxBytes}
	ref, err := artifacts.Put(canonical, "application/json")
	if err != nil {
		return TaskView{}, err
	}
	ref.TruncatedPreview = ""
	got, err := artifacts.OpenBounded(ref, TaskPlannerCandidateMaxBytes)
	if err != nil || !bytes.Equal(got, redacted) {
		return TaskView{}, ErrStateCorrupt
	}
	identity, err := workflow.TaskParallelBatchWorkflowIDV1(string(a.TaskID), read.Handoff.Review.Digest, ref.SHA256, 1, a.Plan.Digest, a.Definition.Artifact.SHA256, a.ConfigFingerprint, a.TargetPinDigest, a.MaxModelRequests)
	if err != nil {
		return TaskView{}, err
	}
	binding := task.WorkflowBinding{WorkflowID: string(identity), PlanMode: task.GoalParallelBatchBindingModeV1, PreparedGoalSequenceDigest: read.Handoff.Review.Digest, DefinitionID: string(a.Definition.ID), DefinitionRevision: a.Definition.Revision, DefinitionArtifact: a.Definition.Artifact, ConfigFingerprint: a.ConfigFingerprint, AuthorizedRevision: a.Plan.TaskRevision, ReviewedPlanDigest: a.Plan.Digest, MaxModelRequests: a.MaxModelRequests, GoalParallelBatch: &task.GoalParallelBatchBindingV1{Version: 1, BatchPlanRef: ref, BatchPlanDomainDigest: read.Handoff.Review.Digest, Ordinal: 1, TargetPinDigest: a.TargetPinDigest}}
	if err := current.PrepareWorkflow(binding); err != nil {
		return TaskView{}, err
	}
	prospective := current.Task
	prospective.Revision++
	if err := validateTaskWorkflowBinding(prospective); err != nil {
		return TaskView{}, err
	}
	if _, err := readGoalParallelBatchPreparedPlanV1(scopes[0].StateDir, hash, prospective); err != nil {
		return TaskView{}, err
	}
	definition, err := readWorkflowDefinitionArtifact(scopes[0].StateDir, hash, a.Definition)
	if err != nil {
		return TaskView{}, err
	}
	if err := validateTaskWorkflowDefinition(prospective, &definition); err != nil {
		return TaskView{}, err
	}
	if err := commitTaskWorkflowBinding(ctx, store, &current.Task); err != nil {
		return TaskView{}, err
	}
	actual, err := readTaskView(ctx, store, scopes[0].StateDir, hash, a.TaskID)
	if err != nil {
		return TaskView{}, err
	}
	if actual.Revision != prospective.Revision || actual.State != task.Active || actual.Workflow != nil || len(actual.Assignments) != 0 || actual.Completion != nil || !reflect.DeepEqual(actual.WorkflowBinding, &binding) {
		return TaskView{}, ErrStateCorrupt
	}
	return actual, nil
}

// LocatePreparedGoalParallelBatchFirstV1 只回读原第一项准备，且明确没有专属执行入口。
func (service Service) LocatePreparedGoalParallelBatchFirstV1(ctx context.Context, input GoalParallelBatchScopeV1, raw []byte) (GoalParallelBatchPreparedLocationV1, error) {
	var empty GoalParallelBatchPreparedLocationV1
	var h GoalParallelBatchHandoffV1
	if decodeGoalParallelBatchJSONV1(raw, &h) != nil || h.Version != GoalParallelBatchVersionV1 || h.Mode != GoalParallelBatchModeV1 || !h.Review.ReviewOnly {
		return empty, ErrTaskConflict
	}
	p := h.Review.Plan
	scopes, hash, err := goalParallelBatchPreparedScopesV1(input, p)
	if err != nil {
		return empty, err
	}
	digest, err := canonicaljson.Fingerprint(goalParallelBatchDigestDomainV1, p)
	if err != nil || digest != h.Review.Digest || h.Checkpoint != goalParallelBatchCheckpointV1(h.Review) {
		return empty, ErrTaskConflict
	}
	a, b := p.Items[0], p.Items[1]
	current, err := service.GetTask(ctx, scopes[0], a.TaskID)
	if err != nil {
		return empty, err
	}
	binding := current.WorkflowBinding
	if current.State != task.Active || current.Revision != a.Plan.TaskRevision+1 || current.Workflow != nil || current.Completion != nil || len(current.Assignments) != 0 ||
		binding == nil || binding.PlanMode != task.GoalParallelBatchBindingModeV1 || binding.GoalParallelBatch == nil || binding.Attached {
		return empty, ErrTaskConflict
	}
	frozen, err := readGoalParallelBatchPreparedPlanV1(scopes[0].StateDir, hash, current.Task)
	if err != nil || !reflect.DeepEqual(frozen, p) || binding.GoalParallelBatch.BatchPlanDomainDigest != digest {
		return empty, ErrTaskConflict
	}
	goal, err := service.GetTask(ctx, scopes[0], p.GoalTaskID)
	if err != nil {
		return empty, err
	}
	if !goalParallelBatchUnstartedV1(goal) || goal.Revision != p.GoalRevision || goal.Definition.AcceptanceDigest != p.GoalAcceptanceDigest {
		return empty, ErrTaskConflict
	}
	child, err := service.GetTask(ctx, scopes[1], b.TaskID)
	if err != nil {
		return empty, err
	}
	if !goalParallelBatchUnstartedV1(child) || child.Revision != b.Plan.TaskRevision || child.Definition.AcceptanceDigest != b.AcceptanceDigest {
		return empty, ErrTaskConflict
	}
	planned, ref, err := service.readSavedTaskParallelPlanV2(ctx, scopes[1], b.TaskID, b.Plan.TaskRevision, b.Plan.DefinitionRevision)
	if err != nil {
		return empty, err
	}
	ref.Artifact.TruncatedPreview = ""
	if planned.Digest != b.Plan.Digest || ref != b.Definition {
		return empty, ErrTaskConflict
	}
	admission, err := service.checkTaskParallelGoalAdmissionV2(ctx, scopes[1], b.TaskID, b.Plan)
	if err != nil || admission.ConfigFingerprint != b.ConfigFingerprint || admission.MaxModelRequests != b.MaxModelRequests {
		return empty, ErrTaskConflict
	}
	// 原专属执行未接线；即使观察到任何未知实例也拒绝，不将其当作可重试准备。
	wstore, err := openWorkflowStoreReadOnly(scopes[0].StateDir, hash)
	if err != nil {
		return empty, err
	}
	defer wstore.Close()
	events, err := wstore.Load(ctx, workflow.ID(binding.WorkflowID))
	if err != nil {
		return empty, err
	}
	if len(events) != 0 {
		return empty, fmt.Errorf("%w: unexpected batch workflow instance", ErrTaskConflict)
	}
	latest, err := service.GetTask(ctx, scopes[0], a.TaskID)
	if err != nil {
		return empty, err
	}
	if latest.Revision != current.Revision || latest.State != task.Active || !reflect.DeepEqual(latest.WorkflowBinding, binding) {
		return empty, ErrTaskConflict
	}
	return GoalParallelBatchPreparedLocationV1{PlanMode: binding.PlanMode, BatchDigest: digest, BatchPlanRef: binding.GoalParallelBatch.BatchPlanRef, Ordinal: 1, AcceptedPrefix: 0, Total: 2, TaskID: a.TaskID, TaskRevision: current.Revision, WorkflowID: workflow.ID(binding.WorkflowID), DefinitionRevision: binding.DefinitionRevision, ConfigFingerprint: binding.ConfigFingerprint, TargetPinDigest: binding.GoalParallelBatch.TargetPinDigest, Attached: false, InstanceObserved: false, ExecutionAvailable: false, ReviewOnly: true}, nil
}
