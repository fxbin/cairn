/*
 * [INPUT]: 原批计划及定义制品精确字节、第一项冻结身份与新世代事件。
 * [OUTPUT]: 严格批计划字节核验、独立事件哈希链及原子领取/审查投影。
 * [POS]: 纯领域声明；不读取任务、运行 Journal、配置或实际人工授权，不派发。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 */
// 第一项合成预算批次的专属事件世代，复用 V2 冻结节点的状态核。
// Author: fxbin
package workflow

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"unicode"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/contract"
)

const (
	// TaskParallelBatchEventSchemaV1 独立于旧线性及单任务并行事件世代。
	TaskParallelBatchEventSchemaV1     uint32    = 3
	TaskParallelBatchModeV1                      = "task-parallel-batch-v1"
	TaskParallelBatchCreatedV1         EventType = "task_parallel_batch_created_v1"
	TaskParallelBatchWaveClaimedV1     EventType = "task_parallel_batch_wave_claimed_v1"
	TaskParallelBatchRunBoundV1        EventType = "task_parallel_batch_run_bound_v1"
	TaskParallelBatchAttemptObservedV1 EventType = "task_parallel_batch_attempt_observed_v1"
	TaskParallelBatchGateDecidedV1     EventType = "task_parallel_batch_gate_decided_v1"
	TaskParallelBatchFinishedV1        EventType = "task_parallel_batch_finished_v1"
	taskParallelBatchPlanMaxBytesV1              = 8192
	taskParallelBatchPlanDomainV1                = "cairn.task.goal-parallel-batch.v1"
	taskParallelBatchTargetDomainV1              = "cairn.task.goal-parallel-batch-target.v1"
)

// TaskParallelBatchTargetPinV1 是批计划的规范目标声明，不解释其命令字节为执行权。
type TaskParallelBatchTargetPinV1 struct {
	Path                        string `json:"path"`
	ExpectedBeforeSHA256        string `json:"expected_before_sha256"`
	ExpectedAfterSHA256         string `json:"expected_after_sha256"`
	ExpectedAfterBytes          uint64 `json:"expected_after_bytes"`
	CheckID                     string `json:"check_id"`
	VerificationArgumentsSHA256 string `json:"verification_arguments_sha256"`
}

// taskParallelBatchReviewAnchorV1 对应已保存批计划中的原审阅锚点。
type taskParallelBatchReviewAnchorV1 struct {
	TaskRevision       uint64 `json:"task_revision"`
	DefinitionRevision uint64 `json:"definition_revision"`
	Digest             string `json:"digest"`
}

// taskParallelBatchPredecessorRuleV1 仅声明未来第二项所需来源，不承认实际来源。
type taskParallelBatchPredecessorRuleV1 struct {
	SourceOrdinal int    `json:"source_ordinal"`
	Recipient     string `json:"recipient"`
	MaterialKind  string `json:"material_kind"`
	MaxBytes      uint64 `json:"max_bytes"`
}

// taskParallelBatchPlanItemV1 是现有批计划制品的精确只读 wire；不构造 Task。
type taskParallelBatchPlanItemV1 struct {
	TaskID            string                              `json:"task_id"`
	CriterionID       string                              `json:"criterion_id"`
	Plan              taskParallelBatchReviewAnchorV1     `json:"plan"`
	Definition        DefinitionRef                       `json:"definition"`
	AcceptanceDigest  string                              `json:"acceptance_digest"`
	ConfigFingerprint string                              `json:"config_fingerprint"`
	NodeLimits        TaskParallelBudgetsV2               `json:"node_limits"`
	MaxModelRequests  uint64                              `json:"max_model_requests"`
	Target            TaskParallelBatchTargetPinV1        `json:"target"`
	TargetPinDigest   string                              `json:"target_pin_digest"`
	PredecessorRule   *taskParallelBatchPredecessorRuleV1 `json:"predecessor_rule,omitempty"`
}

// taskParallelBatchPlanV1 对应规范脱敏批计划，不推导或保存配置正文。
type taskParallelBatchPlanV1 struct {
	Version                 int                           `json:"version"`
	Mode                    string                        `json:"mode"`
	TaskPlanMode            string                        `json:"task_plan_mode"`
	WorkspaceHash           string                        `json:"workspace_hash"`
	GoalTaskID              string                        `json:"goal_task_id"`
	GoalRevision            uint64                        `json:"goal_revision"`
	GoalAcceptanceDigest    string                        `json:"goal_acceptance_digest"`
	Items                   []taskParallelBatchPlanItemV1 `json:"items"`
	BudgetBasis             string                        `json:"budget_basis"`
	MaxModelRequests        uint64                        `json:"max_model_requests"`
	AdmissionProbesIncluded bool                          `json:"admission_probes_included"`
}

// TaskParallelBatchRootPromptsV1 固定第一项两个只读根的定义提示摘要，不包含提示正文。
type TaskParallelBatchRootPromptsV1 struct {
	ResearchA string `json:"research_a"`
	ResearchB string `json:"research_b"`
}

// TaskParallelBatchExecutionBindingV1 区分原批次及本项预算；未来来源只有明确空值可接受。
type TaskParallelBatchExecutionBindingV1 struct {
	Version               int                            `json:"version"`
	BatchPlanRef          contract.Ref                   `json:"batch_plan_ref"`
	BatchPlanDomainDigest string                         `json:"batch_plan_domain_digest"`
	Ordinal               int                            `json:"ordinal"`
	Target                TaskParallelBatchTargetPinV1   `json:"target"`
	TargetPinDigest       string                         `json:"target_pin_digest"`
	RowCap                uint64                         `json:"row_cap"`
	TotalCap              uint64                         `json:"total_cap"`
	PredecessorSourceRef  *contract.Ref                  `json:"predecessor_source_ref"`
	RootPrompts           TaskParallelBatchRootPromptsV1 `json:"root_prompts"`
}

// TaskParallelBatchCreatedPayloadV1 保留真实新模式，不将批次作为旧单任务 V2。
type TaskParallelBatchCreatedPayloadV1 struct {
	TaskParallelCreatedPayloadV2
	Batch           TaskParallelBatchExecutionBindingV1 `json:"batch"`
	ExecutionDigest string                              `json:"execution_digest"`
}

// TaskParallelBatchWavePayloadV1 锚定新世代执行声明；根领取仍是完整原子波次。
type TaskParallelBatchWavePayloadV1 struct {
	TaskParallelWavePayloadV2
	ExecutionDigest string `json:"execution_digest"`
}

// TaskParallelBatchGatePayloadV1 锚定新世代证据摘要；声明不等于实际人工批准。
type TaskParallelBatchGatePayloadV1 struct {
	TaskParallelGatePayloadV2
	ExecutionDigest string `json:"execution_digest"`
}

// TaskParallelBatchSnapshotV1 是第一项领域事实的冷投影，内部复用旧节点状态核但不暴露旧模式。
type TaskParallelBatchSnapshotV1 struct {
	WorkflowID      ID
	WorkspaceHash   string
	Created         TaskParallelBatchCreatedPayloadV1
	HeadSeq         uint64
	HeadHash        string
	Nodes           []TaskParallelNodeV2
	ReadyNodes      []string
	HumanReview     bool
	RootObservation string
	Finished        bool
	FinishState     string
	FinishReason    string
	kernel          *TaskParallelSnapshotV2
}

// taskParallelBatchSHA256V1 计算原始制品字节的带算法摘要。
func taskParallelBatchSHA256V1(raw []byte) string {
	return fmt.Sprintf("sha256:%x", sha256.Sum256(raw))
}

// taskParallelBatchTextV1 核对批计划中有限、非敏感的标识文字。
func taskParallelBatchTextV1(s string) bool {
	return len(s) > 0 && len(s) <= 512 && !strings.ContainsFunc(s, unicode.IsControl) && string(contract.Redact([]byte(s))) == s
}

// taskParallelBatchPlanFromArtifactV1 对照准备阶段的完整 wire、规范脱敏原字节及冻结域摘要。
func taskParallelBatchPlanFromArtifactV1(ref contract.Ref, digest string, raw []byte) (taskParallelBatchPlanV1, error) {
	var p taskParallelBatchPlanV1
	errInvalid := errors.New("invalid frozen task parallel batch plan")
	if len(raw) == 0 || len(raw) > taskParallelBatchPlanMaxBytesV1 || int64(len(raw)) != ref.Bytes || ref.MediaType != "application/json" || ref.TruncatedPreview != "" ||
		!parallelDigest(ref.SHA256) || taskParallelBatchSHA256V1(raw) != ref.SHA256 || !parallelDigest(digest) || taskParallelDecodeV2(raw, &p, false) != nil {
		return p, errInvalid
	}
	canonical, err := canonicaljson.Marshal(p)
	if err != nil || !bytes.Equal(raw, contract.RedactJSON(canonical)) {
		return p, errInvalid
	}
	actual, err := canonicaljson.Fingerprint(taskParallelBatchPlanDomainV1, p)
	if err != nil || actual != digest || p.Version != 3 || p.Mode != TaskParallelBatchModeV1 || p.TaskPlanMode != TaskParallelPlanMode ||
		!parallelDigest(p.WorkspaceHash) || p.GoalRevision == 0 || p.GoalRevision > math.MaxInt64 || !validDefinitionID(p.GoalTaskID) ||
		!parallelDigest(p.GoalAcceptanceDigest) || len(p.Items) != 2 || p.Items[0].TaskID == p.Items[1].TaskID || p.Items[0].CriterionID == p.Items[1].CriterionID ||
		p.BudgetBasis != "synthetic_logical_model_requests" || p.MaxModelRequests != 18 || p.AdmissionProbesIncluded || p.Items[0].ConfigFingerprint == p.Items[1].ConfigFingerprint {
		return p, errInvalid
	}
	fixed := TaskParallelBudgetsV2{ResearchA: 2, ResearchB: 2, Worker: 3, Review: 2}
	for i, r := range p.Items {
		path, line := "answer.txt", "fixture-result"
		if i == 1 {
			path, line = "answer-next.txt", "fixture-result-next"
		}
		content := []byte(line + "\n")
		t := r.Target
		pin, err := canonicaljson.Fingerprint(taskParallelBatchTargetDomainV1, t)
		if err != nil || pin != r.TargetPinDigest || r.TaskID == p.GoalTaskID || !validDefinitionID(r.TaskID) || !taskParallelBatchTextV1(r.CriterionID) ||
			r.Plan.TaskRevision == 0 || r.Plan.TaskRevision > math.MaxInt64-2 || r.Plan.DefinitionRevision == 0 || !parallelDigest(r.Plan.Digest) ||
			r.Definition.Validate() != nil || r.Definition.ID != DefinitionID(TaskParallelPlanDefinitionPrefix+r.TaskID) || r.Definition.Revision != r.Plan.DefinitionRevision ||
			!parallelDigest(r.AcceptanceDigest) || !parallelDigest(r.ConfigFingerprint) || r.NodeLimits != fixed || r.MaxModelRequests != 9 ||
			t.Path != path || t.ExpectedBeforeSHA256 != "absent" || t.ExpectedAfterSHA256 != taskParallelBatchSHA256V1(content) || t.ExpectedAfterBytes != uint64(len(content)) ||
			t.CheckID != "check" || !parallelDigest(t.VerificationArgumentsSHA256) {
			return p, errInvalid
		}
		if (i == 0 && r.PredecessorRule != nil) || (i == 1 && (r.PredecessorRule == nil || *r.PredecessorRule != (taskParallelBatchPredecessorRuleV1{SourceOrdinal: 1, Recipient: "research-a", MaterialKind: "accepted-workflow-report-summary-v1", MaxBytes: 4096}))) {
			return p, errInvalid
		}
	}
	return p, nil
}

// ValidateTaskParallelBatchPlanArtifactV1 公开同一制品 wire 的只读核验供以后宿主复用。
func ValidateTaskParallelBatchPlanArtifactV1(ref contract.Ref, digest string, raw []byte) error {
	_, err := taskParallelBatchPlanFromArtifactV1(ref, digest, raw)
	return err
}

// TaskParallelBatchExecutionDigestV1 锚定新模式完整创建声明；不证明 Task/Run 或执行许可。
func TaskParallelBatchExecutionDigestV1(wid ID, workspace string, p TaskParallelBatchCreatedPayloadV1) (string, error) {
	p.ExecutionDigest = ""
	return canonicaljson.Fingerprint("cairn-task-parallel-batch-execution-v1", struct {
		Workflow  ID
		Workspace string
		Created   TaskParallelBatchCreatedPayloadV1
	}{wid, workspace, p})
}

// taskParallelBatchDefinitionV1 将第一项创建声明与实际原定义及批计划原字节一一对应。
func taskParallelBatchDefinitionV1(e Event, p TaskParallelBatchCreatedPayloadV1, definition, plan []byte) (Definition, error) {
	d, err := taskParallelDefinitionFactsV2(e, p.TaskParallelCreatedPayloadV2, definition)
	if err != nil {
		return Definition{}, err
	}
	b := p.Batch
	frozen, err := taskParallelBatchPlanFromArtifactV1(b.BatchPlanRef, b.BatchPlanDomainDigest, plan)
	if err != nil {
		return Definition{}, err
	}
	a := frozen.Items[0]
	wid, err := TaskParallelBatchWorkflowIDV1(p.TaskID, b.BatchPlanDomainDigest, b.BatchPlanRef.SHA256, b.Ordinal, p.ReviewedPlanDigest, p.Definition.Artifact.SHA256, p.BaseConfigFingerprint, b.TargetPinDigest, b.RowCap)
	digest, digestErr := TaskParallelBatchExecutionDigestV1(e.WorkflowID, e.WorkspaceHash, p)
	if err != nil || digestErr != nil || digest != p.ExecutionDigest || wid != e.WorkflowID || p.PlanMode != TaskParallelBatchModeV1 || b.Version != 1 || b.Ordinal != 1 ||
		b.PredecessorSourceRef != nil || b.RowCap != 9 || b.TotalCap != 18 || b.Target != a.Target || b.TargetPinDigest != a.TargetPinDigest ||
		frozen.WorkspaceHash != e.WorkspaceHash || frozen.GoalTaskID != p.GoalID || frozen.GoalRevision != p.GoalRevision || b.BatchPlanDomainDigest != p.GoalSequenceDigest ||
		a.TaskID != p.TaskID || a.Plan.TaskRevision != p.AuthorizedRevision || a.Plan.Digest != p.ReviewedPlanDigest || a.Definition != p.Definition ||
		a.AcceptanceDigest != p.AcceptanceDigest || a.ConfigFingerprint != p.BaseConfigFingerprint || d.MaxModelRequests != b.RowCap || *d.ParallelBudgets != a.NodeLimits ||
		b.RootPrompts.ResearchA != taskParallelBatchSHA256V1([]byte(d.Nodes[0].Prompt)) || b.RootPrompts.ResearchB != taskParallelBatchSHA256V1([]byte(d.Nodes[1].Prompt)) {
		return Definition{}, errors.New("task parallel batch first item identity, frozen scope or source mismatch")
	}
	return d, nil
}

// taskParallelBatchEventPayloadV1 拒绝任何其它事件世代、非规范字段或负载。
func taskParallelBatchEventPayloadV1(e Event) (any, error) {
	var p any
	switch e.Type {
	case TaskParallelBatchCreatedV1:
		p = &TaskParallelBatchCreatedPayloadV1{}
	case TaskParallelBatchWaveClaimedV1:
		p = &TaskParallelBatchWavePayloadV1{}
	case TaskParallelBatchRunBoundV1:
		p = &TaskParallelBoundPayloadV2{}
	case TaskParallelBatchAttemptObservedV1:
		p = &TaskParallelObservedPayloadV2{}
	case TaskParallelBatchGateDecidedV1:
		p = &TaskParallelBatchGatePayloadV1{}
	case TaskParallelBatchFinishedV1:
		p = &TaskParallelFinishedPayloadV2{}
	default:
		return nil, errors.New("unrecognized task parallel batch event")
	}
	return p, taskParallelDecodeV2(e.Payload, p, true)
}

// taskParallelBatchEventShapeV1 核对新专属事件版本、实例身份和有界字段形状。
func taskParallelBatchEventShapeV1(e Event) error {
	id, prefixed := strings.CutPrefix(string(e.WorkflowID), TaskParallelBatchWorkflowIDPrefixV1)
	if e.SchemaVersion != TaskParallelBatchEventSchemaV1 || !prefixed || !parallelBareHash(id) ||
		!validDefinitionID(e.EventID) || !parallelDigest(e.WorkspaceHash) || e.Seq == 0 || e.Seq > taskParallelMaxEventsV2 ||
		e.OccurredAt.IsZero() || !parallelBareHash(e.PrevHash) || (e.Seq == 1) != (e.Type == TaskParallelBatchCreatedV1) ||
		(e.Seq == 1) != (e.PrevHash == GenesisHash) || len(e.Payload) == 0 || len(e.Payload) > taskParallelMaxPayloadV2 {
		return errors.New("invalid task parallel batch event shape")
	}
	return nil
}

// NewTaskParallelBatchEventV1 构造独立一次身份的规范事件；领域因果由完整重放核验。
func NewTaskParallelBatchEventV1(draft EventDraft, eventID string, seq uint64, prevHash string) (Event, error) {
	e := Event{SchemaVersion: TaskParallelBatchEventSchemaV1, EventID: eventID, WorkflowID: draft.WorkflowID, WorkspaceHash: draft.WorkspaceHash, Seq: seq, OccurredAt: draft.OccurredAt.UTC(), Type: draft.Type, Payload: slices.Clone(draft.Payload), PrevHash: prevHash}
	if err := taskParallelBatchEventShapeV1(e); err != nil {
		return Event{}, err
	}
	if _, err := taskParallelBatchEventPayloadV1(e); err != nil {
		return Event{}, err
	}
	h, err := ComputeEventHash(e)
	if err != nil {
		return Event{}, err
	}
	e.EventHash = h
	return e, nil
}

// ProjectTaskParallelBatchV1 只重放真实新模式第一项的声明；不读实际 Run、任务状态或工作区。
func ProjectTaskParallelBatchV1(events []Event, definitionJSON, batchPlanJSON []byte) (*TaskParallelBatchSnapshotV1, error) {
	if len(events) == 0 || len(events) > taskParallelMaxEventsV2 || events[0].Type != TaskParallelBatchCreatedV1 {
		return nil, errors.New("task parallel batch requires its own bounded creation chain")
	}
	k := &TaskParallelSnapshotV2{WorkflowID: events[0].WorkflowID, WorkspaceHash: events[0].WorkspaceHash, HeadHash: GenesisHash, runAnchors: make(map[string]bool)}
	s := &TaskParallelBatchSnapshotV1{WorkflowID: k.WorkflowID, WorkspaceHash: k.WorkspaceHash, kernel: k}
	seen := make(map[string]bool, len(events))
	for i, e := range events {
		if err := taskParallelBatchEventShapeV1(e); err != nil {
			return nil, err
		}
		if e.WorkflowID != k.WorkflowID || e.WorkspaceHash != k.WorkspaceHash || e.Seq != uint64(i+1) || e.PrevHash != k.HeadHash || seen[e.EventID] || k.Finished || !parallelBareHash(e.EventHash) {
			return nil, errors.New("task parallel batch chain identity, order or terminal mismatch")
		}
		h, err := ComputeEventHash(e)
		if err != nil || h != e.EventHash {
			return nil, errors.New("task parallel batch event hash mismatch")
		}
		p, err := taskParallelBatchEventPayloadV1(e)
		if err != nil {
			return nil, err
		}
		if i == 0 {
			s.Created = *p.(*TaskParallelBatchCreatedPayloadV1)
			k.definition, err = taskParallelBatchDefinitionV1(e, s.Created, definitionJSON, batchPlanJSON)
			if err != nil {
				return nil, err
			}
			k.Created = s.Created.TaskParallelCreatedPayloadV2
			for _, n := range k.definition.Nodes {
				k.Nodes = append(k.Nodes, TaskParallelNodeV2{ID: n.ID, Kind: n.Kind, State: TaskParallelPendingV2})
			}
		} else if err = s.applyBatchV1(e, p); err != nil {
			return nil, fmt.Errorf("task parallel batch event %d: %w", e.Seq, err)
		}
		seen[e.EventID] = true
		k.HeadSeq, k.HeadHash = e.Seq, e.EventHash
		k.refreshReadyV2()
	}
	s.HeadSeq, s.HeadHash = k.HeadSeq, k.HeadHash
	s.Nodes, s.ReadyNodes = k.Nodes, k.ReadyNodes
	s.HumanReview, s.RootObservation = k.HumanReview, k.RootObservation
	s.Finished, s.FinishState, s.FinishReason = k.Finished, k.FinishState, k.FinishReason
	return s, nil
}

// Dependencies 返回已声明成功的确定前序，不从外部批次取材料。
func (s *TaskParallelBatchSnapshotV1) Dependencies(stepID string) ([]TaskParallelDependencyV2, error) {
	if s == nil || s.kernel == nil {
		return nil, errors.New("task parallel batch requires replayed snapshot")
	}
	return s.kernel.Dependencies(stepID)
}

// WaveDigestV1 绑定新批创建、完整当前链头及待领取的冻结波次。
func (s *TaskParallelBatchSnapshotV1) WaveDigestV1(p TaskParallelBatchWavePayloadV1) (string, error) {
	if s == nil || s.kernel == nil || p.ExecutionDigest != s.Created.ExecutionDigest {
		return "", errors.New("task parallel batch wave execution mismatch")
	}
	if err := s.kernel.validateWaveV2(p.TaskParallelWavePayloadV2); err != nil {
		return "", err
	}
	p.ClaimDigest = ""
	return canonicaljson.Fingerprint("cairn-task-parallel-batch-wave-v1", struct {
		Workflow  ID
		Workspace string
		Seq       uint64
		Head      string
		Created   TaskParallelBatchCreatedPayloadV1
		Wave      TaskParallelBatchWavePayloadV1
	}{s.kernel.WorkflowID, s.kernel.WorkspaceHash, s.kernel.HeadSeq, s.kernel.HeadHash, s.Created, p})
}

// GateDigestV1 绑定新批创建、原链头与报告声明；不签发人工许可。
func (s *TaskParallelBatchSnapshotV1) GateDigestV1(p TaskParallelBatchGatePayloadV1) (string, error) {
	if s == nil || s.kernel == nil || p.ExecutionDigest != s.Created.ExecutionDigest {
		return "", errors.New("task parallel batch gate execution mismatch")
	}
	if err := s.kernel.validateGateV2(p.TaskParallelGatePayloadV2); err != nil {
		return "", err
	}
	p.ReviewDigest = ""
	return canonicaljson.Fingerprint("cairn-task-parallel-batch-human-gate-v1", struct {
		Workflow  ID
		Workspace string
		Seq       uint64
		Head      string
		Created   TaskParallelBatchCreatedPayloadV1
		Gate      TaskParallelBatchGatePayloadV1
	}{s.kernel.WorkflowID, s.kernel.WorkspaceHash, s.kernel.HeadSeq, s.kernel.HeadHash, s.Created, p})
}

// applyBatchV1 严格分派新事件；共享状态迁移不共享旧世代身份或摘要。
func (s *TaskParallelBatchSnapshotV1) applyBatchV1(e Event, p any) error {
	switch v := p.(type) {
	case *TaskParallelBatchWavePayloadV1:
		d, err := s.WaveDigestV1(*v)
		if err != nil || d != v.ClaimDigest {
			return errors.New("task parallel batch wave digest mismatch")
		}
		s.kernel.commitWaveV2(e, v.TaskParallelWavePayloadV2)
	case *TaskParallelBoundPayloadV2:
		return s.kernel.applyBoundV2(*v)
	case *TaskParallelObservedPayloadV2:
		return s.kernel.applyObservedV2(*v)
	case *TaskParallelBatchGatePayloadV1:
		d, err := s.GateDigestV1(*v)
		if err != nil || d != v.ReviewDigest {
			return errors.New("task parallel batch gate digest mismatch")
		}
		s.kernel.commitGateV2(v.TaskParallelGatePayloadV2)
	case *TaskParallelFinishedPayloadV2:
		return s.kernel.applyFinishedV2(*v)
	default:
		return errors.New("mixed mode or duplicate task parallel batch creation")
	}
	return nil
}
