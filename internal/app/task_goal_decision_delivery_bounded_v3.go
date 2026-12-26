// [INPUT]: 独立明确合成 Goal/Task、原已审定义及新世代有界模式。
// [OUTPUT]: 专属准备和真实 Created 后唯一 Task 挂接；无模型、工具或接受授权。
// [POS]: 仅独立 schema7 与 Task schema6；原 schema1–5 和工作流1–6 保持不变。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package app

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"slices"
	"time"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/capabilities/task"
	tasksqlite "github.com/fxbin/cairn/internal/capabilities/task/sqlite"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

// WorkerDecisionDeliveryBoundedPreparationReviewV3 仅冻结新模式的明确 Task/Goal 和原计划。
type WorkerDecisionDeliveryBoundedPreparationReviewV3 struct {
	Version       int                                             `json:"version"`
	Identity      workflow.TaskParallelDecisionDeliveryIdentityV3 `json:"identity"`
	WorkflowID    workflow.ID                                     `json:"workflow_id"`
	HandoffSHA256 string                                          `json:"handoff_sha256"`
	GoalDigest    string                                          `json:"goal_digest"`
	ReviewDigest  string                                          `json:"review_digest"`
}

// WorkerDecisionDeliveryBoundedPreparedV3 返回实际已准备 Task2 和原 Goal，不表示同意或执行。
type WorkerDecisionDeliveryBoundedPreparedV3 struct {
	Task   Task                                             `json:"task"`
	Goal   Task                                             `json:"goal"`
	Review WorkerDecisionDeliveryBoundedPreparationReviewV3 `json:"review"`
}

type workerDecisionDeliveryBoundedTaskArtifactsV3 struct {
	Scope          TaskScope
	WorkspaceHash  string
	Task           task.Task
	Goal           task.Task
	Definition     WorkflowDefinition
	DefinitionJSON []byte
	DefinitionRef  WorkflowDefinitionRef
	Review         WorkerDecisionDeliveryBoundedPreparationReviewV3
}

func decisionDeliveryBoundedReviewDigestV3(r WorkerDecisionDeliveryBoundedPreparationReviewV3) (string, error) {
	r.ReviewDigest = ""
	return canonicaljson.Fingerprint("cairn.app.worker-decision-delivery.bounded.prepare-review.v3", r)
}

func decisionDeliveryBoundedTaskPinV3(p workflow.BoundedWorkflowOperationGrantPinV2) task.WorkerDecisionDeliveryBoundedConsentPinV3 {
	return task.WorkerDecisionDeliveryBoundedConsentPinV3{GrantDigest: p.GrantDigest, ConsentReviewDigest: p.ConsentReviewDigest, UserDecisionID: p.UserDecisionID, UserDecisionProofSHA256: p.UserDecisionProofSHA256,
		PreparedTaskDigest: p.PreparedTaskDigest, GoalDigest: p.GoalDigest, ProcessEpochDigest: p.ProcessEpochDigest, ChallengeSHA256: p.ChallengeSHA256, StoreDevice: p.StoreDevice, StoreInode: p.StoreInode, IssuedAt: p.IssuedAt, ExpiresAt: p.ExpiresAt}
}
func decisionDeliveryBoundedWorkflowPinV3(p task.WorkerDecisionDeliveryBoundedConsentPinV3) workflow.BoundedWorkflowOperationGrantPinV2 {
	return workflow.BoundedWorkflowOperationGrantPinV2{GrantDigest: p.GrantDigest, ConsentReviewDigest: p.ConsentReviewDigest, UserDecisionID: p.UserDecisionID, UserDecisionProofSHA256: p.UserDecisionProofSHA256,
		PreparedTaskDigest: p.PreparedTaskDigest, GoalDigest: p.GoalDigest, ProcessEpochDigest: p.ProcessEpochDigest, ChallengeSHA256: p.ChallengeSHA256, StoreDevice: p.StoreDevice, StoreInode: p.StoreInode, IssuedAt: p.IssuedAt, ExpiresAt: p.ExpiresAt}
}

func decisionDeliveryBoundedTaskBindingV3(r WorkerDecisionDeliveryBoundedPreparationReviewV3) task.WorkflowBinding {
	i := r.Identity
	return task.WorkflowBinding{WorkflowID: string(r.WorkflowID), PlanMode: workflow.TaskParallelDecisionDeliveryModeV3, PreparedGoalSequenceDigest: i.GoalSequenceDigest, DefinitionID: string(i.Definition.ID), DefinitionRevision: i.Definition.Revision,
		DefinitionArtifact: i.Definition.Artifact, ConfigFingerprint: i.BaseConfigFingerprint, AuthorizedRevision: i.AuthorizedRevision, ReviewedPlanDigest: i.ReviewedPlanDigest, MaxModelRequests: 6,
		DecisionThroughReviewBounded: &task.WorkerDecisionDeliveryBoundedBindingV3{Version: 3, GoalID: TaskID(i.GoalID), GoalRevision: i.GoalRevision, GoalDigest: r.GoalDigest, GoalSequenceDigest: i.GoalSequenceDigest,
			StateScopeHash: i.StateScopeHash, ProviderReviewDigest: i.ProviderReviewDigest, HandoffSHA256: r.HandoffSHA256, PreparationReviewDigest: r.ReviewDigest, AcceptanceDigest: i.AcceptanceDigest, DispatchCap: i.DispatchCap}}
}

func deriveWorkerDecisionDeliveryBoundedTaskV3(ctx context.Context, input TaskScope, id TaskID, raw []byte, pr TaskParallelModelPilotProviderReviewV1, phase int, afterWrite bool) (workerDecisionDeliveryBoundedTaskArtifactsV3, error) {
	var z workerDecisionDeliveryBoundedTaskArtifactsV3
	scope, hash, stateHash, e := workerDecisionDeliveryScopeV2(input, pr, afterWrite)
	if e != nil {
		return z, e
	}
	goal, row, seq, e := decisionDeliveryHandoffV2(ctx, scope, hash, raw)
	if e != nil || id != "" && row.TaskID != id {
		return z, errors.Join(ErrTaskConflict, e)
	}
	current, assign, _, h, e := readTaskContextRecord(ctx, scope, row.TaskID)
	if e != nil || h != hash || len(assign) != 0 || phase < 0 || phase > 3 || afterWrite && phase < 2 || phase == 3 && !afterWrite || current.Revision != row.Plan.TaskRevision+uint64(phase) {
		return z, errors.Join(ErrTaskConflict, e)
	}
	planTask := current
	if phase == 3 {
		if current.SchemaVersion != task.WorkerDecisionDeliveryBoundedAcceptedSchemaVersionV3 || current.State != task.Completed {
			return z, ErrTaskConflict
		}
		planTask, e = task.WorkerDecisionThroughReviewBoundedPriorTaskV3(current)
		if e != nil {
			return z, e
		}
	} else if phase == 0 && (current.SchemaVersion != task.SchemaVersion || current.WorkflowBinding != nil) || phase != 0 && (current.SchemaVersion != task.WorkerDecisionDeliveryBoundedSchemaVersionV3 || !current.WorkflowBinding.HasWorkerDecisionDeliveryBoundedV3()) {
		return z, ErrTaskConflict
	}
	if current.ValidateSchema() != nil || !decisionDeliverySyntheticTaskExactV2(planTask, WorkerDecisionDeliverySyntheticTaskDefinitionV2()) {
		return z, ErrTaskConflict
	}
	store, e := openWorkflowStoreReadOnly(scope.StateDir, hash)
	if e != nil {
		return z, e
	}
	ref, e := store.ReadDefinition(ctx, hash, taskParallelPlanDefinitionID(row.TaskID), row.Plan.DefinitionRevision)
	if x := store.Close(); e != nil || x != nil {
		return z, errors.Join(e, x)
	}
	def, body, e := taskParallelDefinitionBodyV2(scope.StateDir, hash, ref)
	if e != nil {
		return z, e
	}
	if e = decisionDeliveryDefinitionExactV2(planTask, def, row.Plan); e != nil {
		return z, e
	}
	goalDigest, e := task.WorkerDecisionDeliveryTaskDigestV3(goal)
	if e != nil {
		return z, e
	}
	i := workflow.TaskParallelDecisionDeliveryIdentityV3{WorkspaceHash: hash, StateScopeHash: stateHash, TaskID: string(current.ID), AuthorizedRevision: row.Plan.TaskRevision, GoalID: string(goal.ID), GoalRevision: goal.Revision, GoalSequenceDigest: seq,
		ReviewedPlanDigest: row.Plan.Digest, Definition: ref, AcceptanceDigest: current.Definition.AcceptanceDigest, BaseConfigFingerprint: scope.Config.Fingerprint(), ProviderReviewDigest: pr.Digest, DispatchCap: workflow.TaskParallelDecisionDeliveryDispatchCapV3}
	wid, e := workflow.TaskParallelDecisionDeliveryWorkflowIDV3(i)
	if e != nil {
		return z, e
	}
	r := WorkerDecisionDeliveryBoundedPreparationReviewV3{Version: 3, Identity: i, WorkflowID: wid, HandoffSHA256: taskParallelEvidenceDigestV2(raw), GoalDigest: goalDigest}
	r.ReviewDigest, e = decisionDeliveryBoundedReviewDigestV3(r)
	if e != nil {
		return z, e
	}
	if phase != 0 {
		expected := decisionDeliveryBoundedTaskBindingV3(r)
		if phase >= 2 {
			if current.WorkflowBinding.DecisionThroughReviewBounded.Consent == nil || current.WorkflowBinding.DecisionThroughReviewBounded.PreparedUpdatedAt == nil {
				return z, ErrTaskConflict
			}
			expected.Attached = true
			expected.GoalSequenceDigest = seq
			expected.DecisionThroughReviewBounded.Consent = current.WorkflowBinding.DecisionThroughReviewBounded.Consent
			expected.DecisionThroughReviewBounded.PreparedUpdatedAt = current.WorkflowBinding.DecisionThroughReviewBounded.PreparedUpdatedAt
		}
		if !reflect.DeepEqual(current.WorkflowBinding, &expected) {
			return z, ErrTaskConflict
		}
	}
	// 原实际两行和物理 scope 必须在读取制品前后同一。
	again, a2, _, h2, e1 := readTaskContextRecord(ctx, scope, current.ID)
	g2, ga2, _, gh2, e2 := readTaskContextRecord(ctx, scope, goal.ID)
	scope2, h3, state2, e3 := workerDecisionDeliveryScopeV2(scope, pr, afterWrite)
	if e1 != nil || e2 != nil || e3 != nil || h2 != hash || gh2 != hash || h3 != hash || state2 != stateHash || scope2.Workspace != scope.Workspace || scope2.StateDir != scope.StateDir || len(a2) != 0 || len(ga2) != 0 ||
		!reflect.DeepEqual(again, current) || !reflect.DeepEqual(g2, goal) {
		return z, errors.Join(ErrTaskConflict, e1, e2, e3)
	}
	return workerDecisionDeliveryBoundedTaskArtifactsV3{Scope: scope, WorkspaceHash: hash, Task: current, Goal: goal, Definition: def, DefinitionJSON: body, DefinitionRef: ref, Review: r}, nil
}

func readWorkerDecisionDeliveryBoundedTaskV3(ctx context.Context, scope TaskScope, id TaskID, handoff []byte, pr TaskParallelModelPilotProviderReviewV1, attached, afterWrite bool) (workerDecisionDeliveryBoundedTaskArtifactsV3, error) {
	phase := 1
	if attached {
		phase = 2
	}
	return deriveWorkerDecisionDeliveryBoundedTaskV3(ctx, scope, id, handoff, pr, phase, afterWrite)
}
func requireDecisionDeliveryBoundedAbsentV3(ctx context.Context, x workerDecisionDeliveryBoundedTaskArtifactsV3) error {
	store, e := openWorkflowStoreReadOnly(x.Scope.StateDir, x.WorkspaceHash)
	if e != nil {
		return e
	}
	defer store.Close()
	_, e = store.ReadTaskParallelDecisionDeliveryV3(ctx, x.Review.WorkflowID, x.DefinitionJSON)
	if !errors.Is(e, sql.ErrNoRows) {
		return errors.Join(ErrTaskConflict, e)
	}
	ids, e := store.ListInstances(ctx, x.WorkspaceHash)
	if e != nil || len(ids) != 0 {
		return errors.Join(ErrTaskConflict, e)
	}
	return ctx.Err()
}

// ReviewGoalNextDecisionDeliveryBoundedV3 只读新候选固定计划与空实例。
func (service Service) ReviewGoalNextDecisionDeliveryBoundedV3(ctx context.Context, scope TaskScope, handoff []byte, pr TaskParallelModelPilotProviderReviewV1) (WorkerDecisionDeliveryBoundedPreparationReviewV3, error) {
	x, e := deriveWorkerDecisionDeliveryBoundedTaskV3(ctx, scope, "", handoff, pr, 0, false)
	if e != nil {
		return WorkerDecisionDeliveryBoundedPreparationReviewV3{}, e
	}
	scan, e := service.scanGoalParallelHandoffV2(ctx, x.Scope, handoff)
	if e != nil || scan.preview.AcceptedPrefix != 0 || scan.preview.Total != 1 || scan.preview.Status != goalNextReview || scan.preview.TaskID != x.Task.ID || scan.preview.SequenceDigest != x.Review.Identity.GoalSequenceDigest ||
		scan.admission == nil || scan.admission.Definition != x.DefinitionRef || scan.admission.ConfigFingerprint != x.Review.Identity.BaseConfigFingerprint {
		return WorkerDecisionDeliveryBoundedPreparationReviewV3{}, errors.Join(ErrTaskConflict, e)
	}
	if e = requireDecisionDeliveryBoundedAbsentV3(ctx, x); e != nil {
		return WorkerDecisionDeliveryBoundedPreparationReviewV3{}, e
	}
	return x.Review, nil
}

// PrepareGoalNextDecisionDeliveryBoundedV3 原工作区锁下再次确切核对后仅准备一次 Task2。
func (service Service) PrepareGoalNextDecisionDeliveryBoundedV3(ctx context.Context, scope TaskScope, handoff []byte, pr TaskParallelModelPilotProviderReviewV1, choice WorkerDecisionDeliveryBoundedPreparationReviewV3) (WorkerDecisionDeliveryBoundedPreparedV3, error) {
	var z WorkerDecisionDeliveryBoundedPreparedV3
	scope, hash, _, e := workerDecisionDeliveryScopeV2(scope, pr, false)
	if e != nil {
		return z, e
	}
	lease, e := acquireWorkspaceLock(scope.StateDir, hash)
	if e != nil {
		return z, e
	}
	defer lease.Release()
	r, e := service.ReviewGoalNextDecisionDeliveryBoundedV3(ctx, scope, handoff, pr)
	if e != nil || r != choice {
		return z, errors.Join(ErrTaskConflict, e)
	}
	x, e := deriveWorkerDecisionDeliveryBoundedTaskV3(ctx, scope, TaskID(choice.Identity.TaskID), handoff, pr, 0, false)
	if e != nil || x.Review != choice {
		return z, errors.Join(ErrTaskConflict, e)
	}
	current := x.Task
	if e = current.PrepareWorkerDecisionDeliveryBoundedV3(decisionDeliveryBoundedTaskBindingV3(choice)); e != nil {
		return z, e
	}
	current.UpdatedAt = time.Now().UTC()
	store, e := tasksqlite.Open(ctx, scope.databasePath(hash), false)
	if e != nil {
		return z, e
	}
	if e = errors.Join(store.CommitWorkerDecisionDeliveryBoundedPreparationV3(ctx, current), store.Close()); e != nil {
		return z, e
	}
	return service.ReadPreparedDecisionDeliveryBoundedV3(ctx, scope, current.ID, handoff, pr)
}

// ReadPreparedDecisionDeliveryBoundedV3 只读已准备新任务及未创建实例。
func (service Service) ReadPreparedDecisionDeliveryBoundedV3(ctx context.Context, scope TaskScope, id TaskID, handoff []byte, pr TaskParallelModelPilotProviderReviewV1) (WorkerDecisionDeliveryBoundedPreparedV3, error) {
	x, e := readWorkerDecisionDeliveryBoundedTaskV3(ctx, scope, id, handoff, pr, false, false)
	if e != nil {
		return WorkerDecisionDeliveryBoundedPreparedV3{}, e
	}
	if e = requireDecisionDeliveryBoundedAbsentV3(ctx, x); e != nil {
		return WorkerDecisionDeliveryBoundedPreparedV3{}, e
	}
	return WorkerDecisionDeliveryBoundedPreparedV3{Task: x.Task, Goal: x.Goal, Review: x.Review}, nil
}

// attachWorkerDecisionDeliveryBoundedTaskLockedV3 原 instance→workspace lease 内核实际 Created 同意 pin，且只挂接一次。
func (service Service) attachWorkerDecisionDeliveryBoundedTaskLockedV3(ctx context.Context, scope TaskScope, id TaskID, handoff []byte, pr TaskParallelModelPilotProviderReviewV1, gate *RuntimeHostParallelV2ClaimGate, launchDigest string, pin workflow.BoundedWorkflowOperationGrantPinV2) (workerDecisionDeliveryBoundedTaskArtifactsV3, error) {
	var z workerDecisionDeliveryBoundedTaskArtifactsV3
	x, e := readWorkerDecisionDeliveryBoundedTaskV3(ctx, scope, id, handoff, pr, false, false)
	if e != nil {
		return z, e
	}
	i := x.Review.Identity
	if !validIssueDigest(launchDigest) || pin.Validate() != nil || gate == nil || gate.scope.Workspace != x.Scope.Workspace || gate.scope.StateDir != x.Scope.StateDir ||
		gate.selection != (RuntimeHostSelectedTask{Task: id, Revision: x.Task.Revision, Workflow: string(x.Review.WorkflowID), DefinitionRevision: i.Definition.Revision}) || gate.LaunchRecord().PreparedRevision != x.Task.Revision {
		return z, ErrTaskConflict
	}
	if e = gate.check(ctx); e != nil {
		return z, e
	}
	_, effective, e := taskParallelConfigsV2(scope.Config, x.Definition)
	if e != nil {
		return z, e
	}
	store, e := openWorkflowStoreReadOnly(x.Scope.StateDir, x.WorkspaceHash)
	if e != nil {
		return z, e
	}
	read, e := store.ReadTaskParallelDecisionDeliveryV3(ctx, x.Review.WorkflowID, x.DefinitionJSON)
	if c := store.Close(); e != nil || c != nil {
		return z, errors.Join(e, c)
	}
	s := read.Snapshot
	if s == nil || s.HeadSeq != 1 || len(read.Events) != 1 || s.Created.IdentityV3(s.WorkspaceHash) != i || s.Created.LaunchReviewDigest != launchDigest || s.Created.HostLaunch != gate.LaunchRecord() ||
		s.Created.EffectiveConfigs != effective || s.Created.GrantPin != pin || !slices.Equal(s.ReadyNodes, []string{"research-a", "research-b"}) || s.Delivery != nil || len(s.Dispatches) != 0 || s.WriterAsk != nil {
		return z, ErrTaskConflict
	}
	// 新 grant 必须已经独立创建且尚未消耗，真实物理身份与声明不可分离。
	g, events, e := readBoundedWorkflowGrantEvidenceV2(ctx, x.Scope.StateDir, x.WorkspaceHash, x.Review.WorkflowID, pin)
	if e != nil || len(events) != 0 || g.Scope.PreparedTaskDigest != pin.PreparedTaskDigest || g.Scope.GoalDigest != x.Review.GoalDigest || g.Scope.Identity != i || g.Scope.HostLaunch != gate.LaunchRecord() ||
		g.Scope.LaunchReviewDigest != launchDigest || !time.Now().UTC().Before(pin.ExpiresAt) {
		return z, errors.Join(ErrTaskConflict, e)
	}
	current := x.Task
	if e = current.AttachWorkerDecisionDeliveryBoundedV3(string(x.Review.WorkflowID), i.GoalSequenceDigest, decisionDeliveryBoundedTaskPinV3(pin)); e != nil {
		return z, e
	}
	if e = gate.check(ctx); e != nil {
		return z, e
	}
	current.UpdatedAt = time.Now().UTC()
	tasks, e := tasksqlite.Open(ctx, x.Scope.databasePath(x.WorkspaceHash), false)
	if e != nil {
		return z, e
	}
	if e = errors.Join(tasks.CommitWorkerDecisionDeliveryBoundedAttachmentV3(ctx, current), tasks.Close()); e != nil {
		return z, e
	}
	after, e := readWorkerDecisionDeliveryBoundedTaskV3(ctx, scope, id, handoff, pr, true, false)
	if e != nil || after.Review != x.Review || after.Task.WorkflowBinding.DecisionThroughReviewBounded.Consent == nil || decisionDeliveryBoundedWorkflowPinV3(*after.Task.WorkflowBinding.DecisionThroughReviewBounded.Consent) != pin {
		return z, errors.Join(ErrTaskConflict, e)
	}
	if e = gate.check(ctx); e != nil {
		return z, e
	}
	return after, nil
}
