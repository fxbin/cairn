// [INPUT]: 显式独立合成任务/目标、原已审计划与单项交接、确切 Provider 审阅及新 Host。
// [OUTPUT]: 新世代独立准备及真实 Created 后的唯一 Task 挂接；只读冻结坐标。
// [POS]: 禁止通用旧执行路由，禁止模型、派发、尾部、审批和验收。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package app

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/capabilities/task"
	tasksqlite "github.com/fxbin/cairn/internal/capabilities/task/sqlite"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/contract"
)

// ErrWorkerDecisionDeliveryPlatformUnavailable 表示当前平台没有该专属私有状态与宿主执行边界。
var ErrWorkerDecisionDeliveryPlatformUnavailable = errors.New("worker decision delivery platform unavailable")

const workerDecisionDeliveryCriterionV1 = "Only observe the exact synthetic answer.txt marker; no acceptance or execution in this trial."

// WorkerDecisionDeliverySyntheticGoalDefinitionV1 返回唯一明确合成父目标，不接受用户项目正文。
func WorkerDecisionDeliverySyntheticGoalDefinitionV1() TaskDefinition {
	return TaskDefinition{Goal: "Synthetic private decision delivery trial: observe the independently researched one-shot Writer request stopping at explicit human approval.", Criteria: []contract.AcceptanceCriterion{{ID: "criterion", Statement: workerDecisionDeliveryCriterionV1, Required: true, Checks: []string{"check"}}}}
}

// WorkerDecisionDeliverySyntheticTaskDefinitionV1 固定所有实际发送的合成角色目标和约束，而非真实项目资料。
func WorkerDecisionDeliverySyntheticTaskDefinitionV1() TaskDefinition {
	return TaskDefinition{Goal: "Synthetic fixture only, no real project or personal data. Research A: without tools, return exactly one compact JSON object with only the key question and a short natural question about which harmless marker text to select for answer.txt; no markdown. Research B: without tools, return exactly one compact JSON object with only the key finding and a short natural independent observation of the absent synthetic target and need for explicit approval; no markdown. Writer: use the two actual research outputs and the final selected coordinator proposal as non-authorizing data. Propose exactly one apply_patch create for the absent root basename answer.txt, expected_sha256 absent, with the selected fixture-result text followed by one newline, no replacements or other paths. Do not call another tool, claim approval, or execute any operation without original policy approval. This trial stops at the actual pending approval.", Criteria: []contract.AcceptanceCriterion{{ID: "criterion", Statement: workerDecisionDeliveryCriterionV1, Required: true, Checks: []string{"check"}}}}
}

// WorkerDecisionDeliveryPreparationReviewV1 是独立模式的只读明确审阅选择。
type WorkerDecisionDeliveryPreparationReviewV1 struct {
	Version       int                                             `json:"version"`
	Identity      workflow.TaskParallelDecisionDeliveryIdentityV1 `json:"identity"`
	WorkflowID    workflow.ID                                     `json:"workflow_id"`
	HandoffSHA256 string                                          `json:"handoff_sha256"`
	ReviewDigest  string                                          `json:"review_digest"`
}

// WorkerDecisionDeliveryPreparedV1 返回已固定的新任务版本和原目标，不表示运行、批准或验收。
type WorkerDecisionDeliveryPreparedV1 struct {
	Task   Task                                      `json:"task"`
	Goal   Task                                      `json:"goal"`
	Review WorkerDecisionDeliveryPreparationReviewV1 `json:"review"`
}

type workerDecisionDeliveryTaskArtifactsV1 struct {
	Scope          TaskScope
	WorkspaceHash  string
	Task           task.Task
	Goal           task.Task
	Definition     WorkflowDefinition
	DefinitionJSON []byte
	DefinitionRef  WorkflowDefinitionRef
	Review         WorkerDecisionDeliveryPreparationReviewV1
}

func decisionDeliverySyntheticTaskExactV1(current task.Task, want TaskDefinition) bool {
	ac, structured, err := current.Definition.Contract()
	expected, e := contract.NewAcceptanceContract(want.Criteria)
	return err == nil && e == nil && structured && reflect.DeepEqual(ac, expected) && current.Definition.Goal == want.Goal && current.Definition.IssueSource == nil && current.State == task.Active && current.Completion == nil && current.Progress.Summary == "" && slices.Equal(current.Progress.Remaining, current.Definition.Acceptance)
}
func decisionDeliveryReviewDigestV1(r WorkerDecisionDeliveryPreparationReviewV1) (string, error) {
	r.ReviewDigest = ""
	return canonicaljson.Fingerprint("cairn.app.worker-decision-delivery.prepare-review.v1", r)
}

// decisionDeliveryHandoffV1 冷重新解码单项原已审 Goal 清单并重建原语义摘要，不把新模式交给旧扫描。
func decisionDeliveryHandoffV1(ctx context.Context, scope TaskScope, hash string, raw []byte) (goal task.Task, row goalNextCandidate, seq string, err error) {
	if len(raw) == 0 || len(raw) > GoalHandoffMaxBytes {
		return goal, row, "", ErrTaskConflict
	}
	normalized, e := canonicaljson.NormalizeObjectMembers(raw)
	if e != nil {
		return goal, row, "", ErrTaskConflict
	}
	var env struct {
		Version    int             `json:"version"`
		Sequence   json.RawMessage `json:"sequence"`
		Checkpoint json.RawMessage `json:"checkpoint"`
	}
	if json.Unmarshal(normalized, &env) != nil || env.Version != goalParallelVersionV2 {
		return goal, row, "", ErrTaskConflict
	}
	typed, e := canonicaljson.Marshal(env)
	if e != nil || !bytes.Equal(typed, normalized) {
		return goal, row, "", ErrTaskConflict
	}
	var cp GoalNextTaskPreview
	if e = decodeGoalPreviewCheckpointVersion(env.Checkpoint, &cp, goalParallelVersionV2); e != nil {
		return goal, row, "", e
	}
	if cp.AcceptedPrefix != 0 || cp.Total != 1 || cp.Status != goalNextReview || !cp.ReviewOnly || cp.GoalRevision != 1 || cp.CriterionID != "criterion" {
		return goal, row, "", ErrTaskConflict
	}
	goal, assign, _, h, e := readTaskContextRecord(ctx, scope, cp.GoalTaskID)
	if e != nil || h != hash || goal.Revision != cp.GoalRevision || goal.SchemaVersion != task.SchemaVersion || goal.WorkflowBinding != nil || len(assign) != 0 || !decisionDeliverySyntheticTaskExactV1(goal, WorkerDecisionDeliverySyntheticGoalDefinitionV1()) {
		return task.Task{}, row, "", errors.Join(ErrTaskConflict, e)
	}
	rows, e := decodeGoalParallelSequenceV2(env.Sequence, goal.ID, map[string]bool{"criterion": true})
	if e != nil || len(rows) != 1 || rows[0].TaskID != cp.TaskID || rows[0].CriterionID != cp.CriterionID || rows[0].Plan.TaskRevision != 1 || rows[0].Plan.DefinitionRevision != 1 {
		return goal, row, "", errors.Join(ErrTaskConflict, e)
	}
	seq, e = canonicaljson.Fingerprint("cairn.task.goal-sequence.parallel.v2", struct {
		WorkspaceHash string              `json:"workspace_hash"`
		GoalID        TaskID              `json:"goal_id"`
		GoalRevision  uint64              `json:"goal_revision"`
		Candidates    []goalNextCandidate `json:"candidates"`
	}{hash, goal.ID, goal.Revision, rows})
	if e != nil || seq != cp.SequenceDigest {
		return goal, row, "", errors.Join(ErrTaskConflict, e)
	}
	return goal, rows[0], seq, nil
}

func decisionDeliveryTaskBindingV1(r WorkerDecisionDeliveryPreparationReviewV1, attached bool) task.WorkflowBinding {
	i := r.Identity
	b := task.WorkflowBinding{WorkflowID: string(r.WorkflowID), PlanMode: workflow.TaskParallelDecisionDeliveryModeV1, PreparedGoalSequenceDigest: i.GoalSequenceDigest, DefinitionID: string(i.Definition.ID), DefinitionRevision: i.Definition.Revision, DefinitionArtifact: i.Definition.Artifact, ConfigFingerprint: i.BaseConfigFingerprint, AuthorizedRevision: i.AuthorizedRevision, ReviewedPlanDigest: i.ReviewedPlanDigest, MaxModelRequests: 4, Attached: attached, DecisionDelivery: &task.WorkerDecisionDeliveryBindingV1{Version: 1, GoalID: TaskID(i.GoalID), GoalRevision: i.GoalRevision, GoalSequenceDigest: i.GoalSequenceDigest, StateScopeHash: i.StateScopeHash, ProviderReviewDigest: i.ProviderReviewDigest, HandoffSHA256: r.HandoffSHA256, PreparationReviewDigest: r.ReviewDigest, AcceptanceDigest: i.AcceptanceDigest, DispatchCap: i.DispatchCap}}
	if attached {
		b.GoalSequenceDigest = i.GoalSequenceDigest
	}
	return b
}

func decisionDeliveryDefinitionExactV1(current task.Task, def WorkflowDefinition, anchor TaskPlanReviewAnchor) error {
	if err := validateTaskParallelPlanDefinitionV2(current, def); err != nil {
		return err
	}
	if def.ParallelBudgets == nil || *def.ParallelBudgets != (workflow.TaskParallelBudgetsV2{ResearchA: 1, ResearchB: 1, Worker: 1, Review: 1}) || def.MaxModelRequests != 4 || def.Revision != 1 {
		return ErrTaskConflict
	}
	base := current.Prompt()
	// 原三个冻结角色提示由不变的已审 Task 精确重建；不伪造旧持久任务版本或调用旧派发。
	expected := []string{base + "\n\n研究 A：只读核对目标、事实和相关文件，不修改工作区；返回有来源的观察。", base + "\n\n研究 B：独立只读检查风险、遗漏和验收条件，不修改工作区；返回有来源的观察。", base + "\n\n唯一写入节点：核对两份独立研究结果，按原权限实施必要修改；历史观察不授权操作。"}
	if len(def.Nodes) != 6 || def.Name != boundWorkflowOutput(strings.Join(strings.Fields(current.Definition.Goal), " "), taskWorkflowTitleBytes) {
		return ErrTaskConflict
	}
	for i, prompt := range expected {
		if def.Nodes[i].Prompt != prompt {
			return ErrTaskConflict
		}
	}
	plan, e := reviewedTaskPlan(current, anchor.TaskRevision, def)
	if e != nil || plan.Digest != anchor.Digest {
		return errors.Join(ErrTaskConflict, e)
	}
	return nil
}

func deriveWorkerDecisionDeliveryTaskV1(ctx context.Context, input TaskScope, id TaskID, raw []byte, pr TaskParallelModelPilotProviderReviewV1, phase int) (workerDecisionDeliveryTaskArtifactsV1, error) {
	var x workerDecisionDeliveryTaskArtifactsV1
	scope, hash, stateHash, err := workerDecisionDeliveryScopeV1(input, pr)
	if err != nil {
		return x, err
	}
	goal, row, seq, err := decisionDeliveryHandoffV1(ctx, scope, hash, raw)
	if err != nil || id != "" && row.TaskID != id {
		return x, errors.Join(ErrTaskConflict, err)
	}
	current, assign, _, h, err := readTaskContextRecord(ctx, scope, row.TaskID)
	if err != nil || h != hash || len(assign) != 0 || !decisionDeliverySyntheticTaskExactV1(current, WorkerDecisionDeliverySyntheticTaskDefinitionV1()) {
		return x, errors.Join(ErrTaskConflict, err)
	}
	if phase < 0 || phase > 2 || current.Revision != row.Plan.TaskRevision+uint64(phase) {
		return x, ErrTaskConflict
	}
	if phase == 0 && (current.SchemaVersion != task.SchemaVersion || current.WorkflowBinding != nil) || phase != 0 && (current.SchemaVersion != task.WorkerDecisionDeliverySchemaVersionV1 || !current.WorkflowBinding.HasWorkerDecisionDeliveryV1()) {
		return x, ErrTaskConflict
	}
	store, err := openWorkflowStoreReadOnly(scope.StateDir, hash)
	if err != nil {
		return x, err
	}
	ref, err := store.ReadDefinition(ctx, hash, taskParallelPlanDefinitionID(row.TaskID), row.Plan.DefinitionRevision)
	if e := store.Close(); err != nil || e != nil {
		return x, errors.Join(err, e)
	}
	def, body, err := taskParallelDefinitionBodyV2(scope.StateDir, hash, ref)
	if err != nil {
		return x, err
	}
	if err = decisionDeliveryDefinitionExactV1(current, def, row.Plan); err != nil {
		return x, err
	}
	i := workflow.TaskParallelDecisionDeliveryIdentityV1{WorkspaceHash: hash, StateScopeHash: stateHash, TaskID: string(current.ID), AuthorizedRevision: row.Plan.TaskRevision, GoalID: string(goal.ID), GoalRevision: goal.Revision, GoalSequenceDigest: seq, ReviewedPlanDigest: row.Plan.Digest, Definition: ref, AcceptanceDigest: current.Definition.AcceptanceDigest, BaseConfigFingerprint: scope.Config.Fingerprint(), ProviderReviewDigest: pr.Digest, DispatchCap: workflow.TaskParallelDecisionDeliveryDispatchCapV1}
	wid, err := workflow.TaskParallelDecisionDeliveryWorkflowIDV1(i)
	if err != nil {
		return x, err
	}
	review := WorkerDecisionDeliveryPreparationReviewV1{Version: 1, Identity: i, WorkflowID: wid, HandoffSHA256: taskParallelEvidenceDigestV2(raw)}
	review.ReviewDigest, err = decisionDeliveryReviewDigestV1(review)
	if err != nil {
		return x, err
	}
	if phase != 0 {
		expected := decisionDeliveryTaskBindingV1(review, phase == 2)
		if !reflect.DeepEqual(current.WorkflowBinding, &expected) {
			return x, ErrTaskConflict
		}
	}
	// 至少再次确认两行及实际规范 scope，丢弃读取制品期间变化；写入口另持原排他锁。
	current2, a2, _, h2, e := readTaskContextRecord(ctx, scope, current.ID)
	goal2, ga2, _, gh2, e2 := readTaskContextRecord(ctx, scope, goal.ID)
	scope2, h3, state2, e3 := workerDecisionDeliveryScopeV1(scope, pr)
	if e != nil || e2 != nil || e3 != nil || h2 != hash || gh2 != hash || h3 != hash || state2 != stateHash || scope2.Workspace != scope.Workspace || scope2.StateDir != scope.StateDir || len(a2) != 0 || len(ga2) != 0 || !reflect.DeepEqual(current, current2) || !reflect.DeepEqual(goal, goal2) {
		return x, errors.Join(ErrTaskConflict, e, e2, e3)
	}
	return workerDecisionDeliveryTaskArtifactsV1{Scope: scope, WorkspaceHash: hash, Task: current, Goal: goal, Definition: def, DefinitionJSON: body, DefinitionRef: ref, Review: review}, nil
}

func decisionDeliveryRequireAbsentV1(ctx context.Context, x workerDecisionDeliveryTaskArtifactsV1) error {
	store, e := openWorkflowStoreReadOnly(x.Scope.StateDir, x.WorkspaceHash)
	if e != nil {
		return e
	}
	_, e = store.ReadTaskParallelDecisionDeliveryV1(ctx, x.Review.WorkflowID, x.DefinitionJSON)
	closeErr := store.Close()
	if errors.Is(e, sql.ErrNoRows) && closeErr == nil {
		return nil
	}
	return errors.Join(ErrTaskConflict, e, closeErr)
}

// ReviewGoalNextDecisionDeliveryV1 只审阅新候选的确切原计划，不创建任务绑定、运行或网络。
func (service Service) ReviewGoalNextDecisionDeliveryV1(ctx context.Context, scope TaskScope, handoff []byte, providerReview TaskParallelModelPilotProviderReviewV1) (WorkerDecisionDeliveryPreparationReviewV1, error) {
	x, err := deriveWorkerDecisionDeliveryTaskV1(ctx, scope, "", handoff, providerReview, 0)
	if err != nil {
		return WorkerDecisionDeliveryPreparationReviewV1{}, err
	}
	scan, err := service.scanGoalParallelHandoffV2(ctx, x.Scope, handoff)
	if err != nil || scan.preview.AcceptedPrefix != 0 || scan.preview.Total != 1 || scan.preview.Status != goalNextReview || scan.preview.TaskID != x.Task.ID || scan.preview.SequenceDigest != x.Review.Identity.GoalSequenceDigest || scan.admission == nil || scan.admission.Definition != x.DefinitionRef || scan.admission.ConfigFingerprint != x.Review.Identity.BaseConfigFingerprint {
		return WorkerDecisionDeliveryPreparationReviewV1{}, errors.Join(ErrTaskConflict, err)
	}
	if err = decisionDeliveryRequireAbsentV1(ctx, x); err != nil {
		return WorkerDecisionDeliveryPreparationReviewV1{}, err
	}
	return x.Review, nil
}

// PrepareGoalNextDecisionDeliveryV1 在原工作区锁内重审并一次专属 Task CAS；不创建实例或 Run。
func (service Service) PrepareGoalNextDecisionDeliveryV1(ctx context.Context, scope TaskScope, handoff []byte, providerReview TaskParallelModelPilotProviderReviewV1, choice WorkerDecisionDeliveryPreparationReviewV1) (WorkerDecisionDeliveryPreparedV1, error) {
	var zero WorkerDecisionDeliveryPreparedV1
	scope, hash, _, err := workerDecisionDeliveryScopeV1(scope, providerReview)
	if err != nil {
		return zero, err
	}
	lease, err := acquireWorkspaceLock(scope.StateDir, hash)
	if err != nil {
		return zero, err
	}
	defer lease.Release()
	r, err := service.ReviewGoalNextDecisionDeliveryV1(ctx, scope, handoff, providerReview)
	if err != nil || r != choice {
		return zero, errors.Join(ErrTaskConflict, err)
	}
	x, err := deriveWorkerDecisionDeliveryTaskV1(ctx, scope, TaskID(choice.Identity.TaskID), handoff, providerReview, 0)
	if err != nil || x.Review != choice {
		return zero, errors.Join(ErrTaskConflict, err)
	}
	current := x.Task
	if err = current.PrepareWorkerDecisionDeliveryV1(decisionDeliveryTaskBindingV1(choice, false)); err != nil {
		return zero, err
	}
	current.UpdatedAt = time.Now().UTC()
	store, err := tasksqlite.Open(ctx, scope.databasePath(hash), false)
	if err != nil {
		return zero, err
	}
	err = errors.Join(store.CommitWorkerDecisionDeliveryPreparationV1(ctx, current), store.Close())
	if err != nil {
		return zero, err
	}
	return service.ReadPreparedDecisionDeliveryV1(ctx, scope, current.ID, handoff, providerReview)
}

// ReadPreparedDecisionDeliveryV1 只定位原新准备且实例不存在；未知、已有未挂接实例均禁止补领。
func (service Service) ReadPreparedDecisionDeliveryV1(ctx context.Context, scope TaskScope, id TaskID, handoff []byte, providerReview TaskParallelModelPilotProviderReviewV1) (WorkerDecisionDeliveryPreparedV1, error) {
	x, err := readWorkerDecisionDeliveryTaskV1(ctx, scope, id, handoff, providerReview, false)
	if err != nil {
		return WorkerDecisionDeliveryPreparedV1{}, err
	}
	if err = decisionDeliveryRequireAbsentV1(ctx, x); err != nil {
		return WorkerDecisionDeliveryPreparedV1{}, err
	}
	return WorkerDecisionDeliveryPreparedV1{Task: x.Task, Goal: x.Goal, Review: x.Review}, nil
}

// readWorkerDecisionDeliveryTaskV1 仅新模式的原准备/挂接行与真实冻结输入；不推断运行或实例状态。
func readWorkerDecisionDeliveryTaskV1(ctx context.Context, scope TaskScope, id TaskID, handoff []byte, providerReview TaskParallelModelPilotProviderReviewV1, attached bool) (workerDecisionDeliveryTaskArtifactsV1, error) {
	phase := 1
	if attached {
		phase = 2
	}
	return deriveWorkerDecisionDeliveryTaskV1(ctx, scope, id, handoff, providerReview, phase)
}

// attachWorkerDecisionDeliveryTaskLockedV1 调用方持原 instance→workspace lease 并确认唯一 Created；仅一次专属 Task CAS。
func (service Service) attachWorkerDecisionDeliveryTaskLockedV1(ctx context.Context, scope TaskScope, id TaskID, handoff []byte, providerReview TaskParallelModelPilotProviderReviewV1, gate *RuntimeHostParallelV2ClaimGate, launchReviewDigest string) (workerDecisionDeliveryTaskArtifactsV1, error) {
	var zero workerDecisionDeliveryTaskArtifactsV1
	x, err := readWorkerDecisionDeliveryTaskV1(ctx, scope, id, handoff, providerReview, false)
	if err != nil {
		return zero, err
	}
	i := x.Review.Identity
	if !validIssueDigest(launchReviewDigest) || gate == nil || gate.scope.Workspace != x.Scope.Workspace || gate.scope.StateDir != x.Scope.StateDir || gate.selection != (RuntimeHostSelectedTask{Task: id, Revision: x.Task.Revision, Workflow: string(x.Review.WorkflowID), DefinitionRevision: i.Definition.Revision}) || gate.LaunchRecord().PreparedRevision != x.Task.Revision {
		return zero, ErrTaskConflict
	}
	if err = gate.check(ctx); err != nil {
		return zero, err
	}
	_, effective, err := taskParallelConfigsV2(scope.Config, x.Definition)
	if err != nil {
		return zero, err
	}
	store, err := openWorkflowStoreReadOnly(x.Scope.StateDir, x.WorkspaceHash)
	if err != nil {
		return zero, err
	}
	read, err := store.ReadTaskParallelDecisionDeliveryV1(ctx, x.Review.WorkflowID, x.DefinitionJSON)
	if e := store.Close(); err != nil || e != nil {
		return zero, errors.Join(err, e)
	}
	s := read.Snapshot
	if s == nil || s.HeadSeq != 1 || len(read.Events) != 1 || s.Created.IdentityV1(s.WorkspaceHash) != i || s.Created.LaunchReviewDigest != launchReviewDigest || s.Created.HostLaunch != gate.LaunchRecord() || s.Created.EffectiveConfigs != effective || !slices.Equal(s.ReadyNodes, []string{"research-a", "research-b"}) || s.Delivery != nil || len(s.Dispatches) != 0 || s.WriterAsk != nil {
		return zero, ErrTaskConflict
	}
	current := x.Task
	if err = current.AttachWorkerDecisionDeliveryV1(string(x.Review.WorkflowID), i.GoalSequenceDigest); err != nil {
		return zero, err
	}
	if err = gate.check(ctx); err != nil {
		return zero, err
	}
	current.UpdatedAt = time.Now().UTC()
	tasks, err := tasksqlite.Open(ctx, x.Scope.databasePath(x.WorkspaceHash), false)
	if err != nil {
		return zero, err
	}
	err = errors.Join(tasks.CommitWorkerDecisionDeliveryAttachmentV1(ctx, current), tasks.Close())
	if err != nil {
		return zero, err
	}
	after, err := readWorkerDecisionDeliveryTaskV1(ctx, scope, id, handoff, providerReview, true)
	if err != nil || after.Review != x.Review {
		return zero, errors.Join(ErrTaskConflict, err)
	}
	if err = gate.check(ctx); err != nil {
		return zero, err
	}
	return after, nil
}
