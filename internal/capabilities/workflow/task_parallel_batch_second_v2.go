// [INPUT]: 原批计划/第二项定义/B1 来源和材料原字节、独立 schema4 事件声明。
// [OUTPUT]: 第二项专用域摘要、严格原哈希链及逐波领取/绑定/结算/人工门投影。
// [POS]: 纯领域，不读取任何真实 Task、Run、文件、Host 或授权；不提供派发。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package workflow

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/contract"
)

const (
	TaskParallelBatchSecondEventSchemaV2     uint32    = 4
	TaskParallelBatchSecondCreatedV2         EventType = "task_parallel_batch_second_created_v2"
	TaskParallelBatchSecondWaveClaimedV2     EventType = "task_parallel_batch_second_wave_claimed_v2"
	TaskParallelBatchSecondRunBoundV2        EventType = "task_parallel_batch_second_run_bound_v2"
	TaskParallelBatchSecondAttemptObservedV2 EventType = "task_parallel_batch_second_attempt_observed_v2"
	TaskParallelBatchSecondGateDecidedV2     EventType = "task_parallel_batch_second_gate_decided_v2"
	TaskParallelBatchSecondFinishedV2        EventType = "task_parallel_batch_second_finished_v2"
)

// TaskParallelBatchSecondExecutionBindingV2 保留原批第二项的全部不可变标识；来源只作材料，不是许可。
type TaskParallelBatchSecondExecutionBindingV2 struct {
	Version               int                                    `json:"version"`
	BatchPlanRef          contract.Ref                           `json:"batch_plan_ref"`
	BatchPlanDomainDigest string                                 `json:"batch_plan_domain_digest"`
	Ordinal               int                                    `json:"ordinal"`
	Target                TaskParallelBatchTargetPinV1           `json:"target"`
	TargetPinDigest       string                                 `json:"target_pin_digest"`
	RowCap                uint64                                 `json:"row_cap"`
	TotalCap              uint64                                 `json:"total_cap"`
	Source                TaskParallelBatchSecondSourceBindingV1 `json:"source"`
	RootPrompts           TaskParallelBatchRootPromptsV1         `json:"root_prompts"`
}

type TaskParallelBatchSecondCreatedPayloadV2 struct {
	TaskParallelCreatedPayloadV2
	Batch           TaskParallelBatchSecondExecutionBindingV2 `json:"batch"`
	ExecutionDigest string                                    `json:"execution_digest"`
}

// TaskParallelBatchSecondWavePayloadV2 仅首个双根原子领取包含 research-a 的精确前序材料坐标。
// 后续领取必须显式为 null；旧来源不是工作流内部 Run 依赖，也不可传播给 research-b。
type TaskParallelBatchSecondWavePayloadV2 struct {
	TaskParallelWavePayloadV2
	ExecutionDigest      string                                  `json:"execution_digest"`
	ResearchAPredecessor *TaskParallelBatchSecondSourceBindingV1 `json:"research_a_predecessor"`
}

type TaskParallelBatchSecondBoundPayloadV2 struct {
	TaskParallelBoundPayloadV2
	ExecutionDigest string `json:"execution_digest"`
}

type TaskParallelBatchSecondObservedPayloadV2 struct {
	TaskParallelObservedPayloadV2
	ExecutionDigest string `json:"execution_digest"`
}

type TaskParallelBatchSecondGatePayloadV2 struct {
	TaskParallelGatePayloadV2
	ExecutionDigest string `json:"execution_digest"`
}

type TaskParallelBatchSecondFinishedPayloadV2 struct {
	TaskParallelFinishedPayloadV2
	ExecutionDigest string `json:"execution_digest"`
}

// TaskParallelBatchSecondSnapshotV2 是独立领域声明投影，不暴露旧可执行模式。
// SourceWorkspaceObservation 是原 A 报告声明；只核第一波的冻结基线，B 写入后采用 B 自身观察。
type TaskParallelBatchSecondSnapshotV2 struct {
	WorkflowID                 ID
	WorkspaceHash              string
	Created                    TaskParallelBatchSecondCreatedPayloadV2
	HeadSeq                    uint64
	HeadHash                   string
	Nodes                      []TaskParallelNodeV2
	ReadyNodes                 []string
	HumanReview                bool
	RootObservation            string
	SourceWorkspaceObservation string
	Finished                   bool
	FinishState                string
	FinishReason               string
	kernel                     *TaskParallelSnapshotV2
	sourceReceipt              taskParallelBatchSecondSourceReceiptV1
	sourceOutputs              map[string]bool
}

func (p TaskParallelBatchSecondCreatedPayloadV2) identityV2(workspace string) TaskParallelBatchSecondIdentityV2 {
	b := p.Batch
	return TaskParallelBatchSecondIdentityV2{WorkspaceHash: workspace, TaskID: p.TaskID, AuthorizedRevision: p.AuthorizedRevision, BatchPlanRef: b.BatchPlanRef, BatchPlanDomainDigest: b.BatchPlanDomainDigest,
		Ordinal: b.Ordinal, ReviewedPlanDigest: p.ReviewedPlanDigest, Definition: p.Definition, ConfigFingerprint: p.BaseConfigFingerprint, TargetPinDigest: b.TargetPinDigest,
		RowCap: b.RowCap, TotalCap: b.TotalCap, Source: b.Source}
}

// TaskParallelBatchSecondExecutionDigestV2 使用独立世代域锚定完整原创建声明。
func TaskParallelBatchSecondExecutionDigestV2(wid ID, workspace string, p TaskParallelBatchSecondCreatedPayloadV2) (string, error) {
	p.ExecutionDigest = ""
	return canonicaljson.Fingerprint("cairn-task-parallel-batch-second-execution-v2", struct {
		Workflow  ID
		Workspace string
		Created   TaskParallelBatchSecondCreatedPayloadV2
	}{wid, workspace, p})
}

func taskParallelBatchSecondDefinitionV2(e Event, p TaskParallelBatchSecondCreatedPayloadV2, definition, plan, receipt, material []byte) (Definition, taskParallelBatchSecondSourceReceiptV1, [2]string, error) {
	var empty taskParallelBatchSecondSourceReceiptV1
	d, err := taskParallelDefinitionFactsV2(e, p.TaskParallelCreatedPayloadV2, definition)
	if err != nil {
		return Definition{}, empty, [2]string{}, err
	}
	b := p.Batch
	identity := p.identityV2(e.WorkspaceHash)
	wid, err := TaskParallelBatchSecondWorkflowIDV2(identity)
	digest, digestErr := TaskParallelBatchSecondExecutionDigestV2(e.WorkflowID, e.WorkspaceHash, p)
	if err != nil || digestErr != nil || wid != e.WorkflowID || digest != p.ExecutionDigest ||
		p.PlanMode != TaskParallelBatchSecondModeV2 || b.Version != 2 || p.GoalID != b.Source.GoalTaskID || p.GoalRevision != b.Source.GoalRevision ||
		p.GoalSequenceDigest != b.BatchPlanDomainDigest || b.RootPrompts.ResearchA != taskParallelBatchSHA256V1([]byte(d.Nodes[0].Prompt)) ||
		b.RootPrompts.ResearchB != taskParallelBatchSHA256V1([]byte(d.Nodes[1].Prompt)) || b.RootPrompts.ResearchA != b.Source.RecipientPromptSHA256 {
		return Definition{}, empty, [2]string{}, errors.New("task parallel batch second created identity, mode or root source mismatch")
	}
	targetDigest, err := canonicaljson.Fingerprint(taskParallelBatchTargetDomainV1, b.Target)
	if err != nil || targetDigest != b.TargetPinDigest {
		return Definition{}, empty, [2]string{}, errors.New("task parallel batch second target pin mismatch")
	}
	_, r, coverage, err := taskParallelBatchSecondPreparedArtifactFactsV2(identity, definition, plan, receipt, material)
	if err != nil || r.Destination.Target != b.Target {
		return Definition{}, empty, [2]string{}, errors.New("task parallel batch second frozen plan or source mismatch")
	}
	return d, r, coverage, nil
}

func taskParallelBatchSecondEventPayloadV2(e Event) (any, error) {
	var p any
	switch e.Type {
	case TaskParallelBatchSecondCreatedV2:
		p = &TaskParallelBatchSecondCreatedPayloadV2{}
	case TaskParallelBatchSecondWaveClaimedV2:
		p = &TaskParallelBatchSecondWavePayloadV2{}
	case TaskParallelBatchSecondRunBoundV2:
		p = &TaskParallelBatchSecondBoundPayloadV2{}
	case TaskParallelBatchSecondAttemptObservedV2:
		p = &TaskParallelBatchSecondObservedPayloadV2{}
	case TaskParallelBatchSecondGateDecidedV2:
		p = &TaskParallelBatchSecondGatePayloadV2{}
	case TaskParallelBatchSecondFinishedV2:
		p = &TaskParallelBatchSecondFinishedPayloadV2{}
	default:
		return nil, errors.New("unrecognized task parallel batch second schema4 event")
	}
	return p, taskParallelDecodeV2(e.Payload, p, true)
}

func taskParallelBatchSecondEventShapeV2(e Event) error {
	if e.SchemaVersion != TaskParallelBatchSecondEventSchemaV2 || !taskParallelBatchSecondExactIDV2(e.WorkflowID, TaskParallelBatchSecondWorkflowIDPrefixV2) ||
		!validDefinitionID(e.EventID) || !parallelDigest(e.WorkspaceHash) || e.Seq == 0 || e.Seq > taskParallelMaxEventsV2 ||
		e.OccurredAt.IsZero() || e.OccurredAt.Location() != time.UTC || !parallelBareHash(e.PrevHash) ||
		(e.Seq == 1) != (e.Type == TaskParallelBatchSecondCreatedV2) || (e.Seq == 1) != (e.PrevHash == GenesisHash) ||
		len(e.Payload) == 0 || len(e.Payload) > taskParallelMaxPayloadV2 {
		return errors.New("invalid task parallel batch second event shape")
	}
	return nil
}

// NewTaskParallelBatchSecondEventV2 构造一次 schema4 事件身份；实际因果在完整专属重放中核验。
func NewTaskParallelBatchSecondEventV2(draft EventDraft, eventID string, seq uint64, prevHash string) (Event, error) {
	e := Event{SchemaVersion: TaskParallelBatchSecondEventSchemaV2, EventID: eventID, WorkflowID: draft.WorkflowID, WorkspaceHash: draft.WorkspaceHash,
		Seq: seq, OccurredAt: draft.OccurredAt.UTC(), Type: draft.Type, Payload: slices.Clone(draft.Payload), PrevHash: prevHash}
	if err := taskParallelBatchSecondEventShapeV2(e); err != nil {
		return Event{}, err
	}
	if _, err := taskParallelBatchSecondEventPayloadV2(e); err != nil {
		return Event{}, err
	}
	h, err := ComputeEventHash(e)
	if err != nil {
		return Event{}, err
	}
	e.EventHash = h
	return e, nil
}

// ProjectTaskParallelBatchSecondV2 根据新世代完整原字节重放声明，不读取实际源或产生授权。
// 原 B1 receipt/material 传入的是精确制品原字节；纯域核验并不是实际 A accepted 事实验证。
func ProjectTaskParallelBatchSecondV2(events []Event, definitionJSON, batchPlanJSON, sourceReceiptJSON, materialJSON []byte) (*TaskParallelBatchSecondSnapshotV2, error) {
	if len(events) == 0 || len(events) > taskParallelMaxEventsV2 || events[0].Type != TaskParallelBatchSecondCreatedV2 {
		return nil, errors.New("task parallel batch second requires its own bounded creation chain")
	}
	k := &TaskParallelSnapshotV2{WorkflowID: events[0].WorkflowID, WorkspaceHash: events[0].WorkspaceHash, HeadHash: GenesisHash, runAnchors: make(map[string]bool)}
	s := &TaskParallelBatchSecondSnapshotV2{WorkflowID: k.WorkflowID, WorkspaceHash: k.WorkspaceHash, kernel: k, sourceOutputs: make(map[string]bool)}
	seen := map[string]bool{}
	for i, e := range events {
		if err := taskParallelBatchSecondEventShapeV2(e); err != nil {
			return nil, err
		}
		if e.WorkflowID != k.WorkflowID || e.WorkspaceHash != k.WorkspaceHash || e.Seq != uint64(i+1) || e.PrevHash != k.HeadHash ||
			seen[e.EventID] || k.Finished || !parallelBareHash(e.EventHash) || e.EventHash == GenesisHash {
			return nil, errors.New("task parallel batch second chain order, identity or terminal mismatch")
		}
		h, err := ComputeEventHash(e)
		if err != nil || h != e.EventHash {
			return nil, errors.New("task parallel batch second event hash mismatch")
		}
		payload, err := taskParallelBatchSecondEventPayloadV2(e)
		if err != nil {
			return nil, err
		}
		if i == 0 {
			s.Created = *payload.(*TaskParallelBatchSecondCreatedPayloadV2)
			var oldCoverage [2]string
			k.definition, s.sourceReceipt, oldCoverage, err = taskParallelBatchSecondDefinitionV2(e, s.Created, definitionJSON, batchPlanJSON, sourceReceiptJSON, materialJSON)
			if err != nil {
				return nil, err
			}
			k.Created = s.Created.TaskParallelCreatedPayloadV2
			x := s.sourceReceipt.AcceptedA.Anchor
			s.SourceWorkspaceObservation = x.WorkspaceObservation
			// 已声明的 A Review Journal 锚点及原输出不能成为第二项的 Run 或结果。
			// 全局其它 Run/creation identities 仍由后续 SQLite/App 真实核验。
			k.runAnchors[x.ReviewCreationAnchor.EventHash] = true
			k.runAnchors[x.ReviewTerminalAnchor.EventHash] = true
			s.sourceOutputs[x.ReviewOutputRef.SHA256] = true
			for _, sha := range oldCoverage {
				s.sourceOutputs[sha] = true
			}
			s.sourceOutputs[s.Created.Batch.Source.MaterialRef.SHA256] = true
			s.sourceOutputs[s.Created.Batch.Source.SourceReceiptRef.SHA256] = true
			for _, n := range k.definition.Nodes {
				k.Nodes = append(k.Nodes, TaskParallelNodeV2{ID: n.ID, Kind: n.Kind, State: TaskParallelPendingV2})
			}
		} else if err = s.applySecondV2(e, payload); err != nil {
			return nil, fmt.Errorf("task parallel batch second event %d: %w", e.Seq, err)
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

// Dependencies 仅返回本批内部成功的 Run 前序，从不将 A 的 Run 冒充 B 的节点依赖。
func (s *TaskParallelBatchSecondSnapshotV2) Dependencies(stepID string) ([]TaskParallelDependencyV2, error) {
	if s == nil || s.kernel == nil {
		return nil, errors.New("task parallel batch second requires replayed snapshot")
	}
	return s.kernel.Dependencies(stepID)
}

// WaveDigestV2 固定本批链头与确切领取；仅首波 research-a 精确前序来源，预算不可从 A 借用。
func (s *TaskParallelBatchSecondSnapshotV2) WaveDigestV2(p TaskParallelBatchSecondWavePayloadV2) (string, error) {
	if s == nil || s.kernel == nil || p.ExecutionDigest != s.Created.ExecutionDigest {
		return "", errors.New("task parallel batch second wave execution mismatch")
	}
	if err := s.kernel.validateWaveV2(p.TaskParallelWavePayloadV2); err != nil {
		return "", err
	}
	first := s.kernel.HeadSeq == 1
	if first {
		if p.ResearchAPredecessor == nil || *p.ResearchAPredecessor != s.Created.Batch.Source || p.WorkspaceObservation != s.SourceWorkspaceObservation ||
			len(p.Claims) != 2 || p.Claims[0].StepID != "research-a" || p.Claims[1].StepID != "research-b" {
			return "", errors.New("task parallel batch second first wave requires exact research-a-only reviewed predecessor and original observation")
		}
	} else if p.ResearchAPredecessor != nil {
		return "", errors.New("task parallel batch second predecessor is exclusive to first research-a claim")
	}
	for _, c := range p.Claims {
		for _, prior := range s.sourceReceipt.SourceNodeUsage {
			if c.RunID == prior.RunID {
				return "", errors.New("task parallel batch second may not reclaim first task Run identity")
			}
		}
	}
	p.ClaimDigest = ""
	return canonicaljson.Fingerprint("cairn-task-parallel-batch-second-wave-v2", struct {
		Workflow  ID
		Workspace string
		Seq       uint64
		Head      string
		Created   TaskParallelBatchSecondCreatedPayloadV2
		Wave      TaskParallelBatchSecondWavePayloadV2
	}{s.kernel.WorkflowID, s.kernel.WorkspaceHash, s.kernel.HeadSeq, s.kernel.HeadHash, s.Created, p})
}

// GateDigestV2 是本批自己的报告声明及显式决定坐标，第一项的决定不能用于本批。
func (s *TaskParallelBatchSecondSnapshotV2) GateDigestV2(p TaskParallelBatchSecondGatePayloadV2) (string, error) {
	if s == nil || s.kernel == nil || p.ExecutionDigest != s.Created.ExecutionDigest {
		return "", errors.New("task parallel batch second gate execution mismatch")
	}
	if err := s.kernel.validateGateV2(p.TaskParallelGatePayloadV2); err != nil {
		return "", err
	}
	if p.VerificationDigest == s.sourceReceipt.AcceptedA.Anchor.VerificationDigest || p.ResearchProvenanceDigest == s.sourceReceipt.AcceptedA.Anchor.ResearchProvenanceDigest {
		return "", errors.New("task parallel batch second gate may not reuse first task verification")
	}
	p.ReviewDigest = ""
	return canonicaljson.Fingerprint("cairn-task-parallel-batch-second-gate-v2", struct {
		Workflow  ID
		Workspace string
		Seq       uint64
		Head      string
		Created   TaskParallelBatchSecondCreatedPayloadV2
		Gate      TaskParallelBatchSecondGatePayloadV2
	}{s.kernel.WorkflowID, s.kernel.WorkspaceHash, s.kernel.HeadSeq, s.kernel.HeadHash, s.Created, p})
}

func (s *TaskParallelBatchSecondSnapshotV2) applySecondV2(e Event, p any) error {
	mismatch := errors.New("task parallel batch second execution digest mismatch")
	switch v := p.(type) {
	case *TaskParallelBatchSecondWavePayloadV2:
		d, err := s.WaveDigestV2(*v)
		if err != nil || d != v.ClaimDigest {
			return errors.New("task parallel batch second wave digest mismatch")
		}
		s.kernel.commitWaveV2(e, v.TaskParallelWavePayloadV2)
	case *TaskParallelBatchSecondBoundPayloadV2:
		if v.ExecutionDigest != s.Created.ExecutionDigest {
			return mismatch
		}
		return s.kernel.applyBoundV2(v.TaskParallelBoundPayloadV2)
	case *TaskParallelBatchSecondObservedPayloadV2:
		if v.ExecutionDigest != s.Created.ExecutionDigest {
			return mismatch
		}
		if v.Output != nil && s.sourceOutputs[v.Output.SHA256] {
			return errors.New("task parallel batch second may not reuse first task output or source artifact")
		}
		if v.StepID == "review" && (v.VerificationDigest == s.sourceReceipt.AcceptedA.Anchor.VerificationDigest ||
			v.ResearchProvenanceDigest == s.sourceReceipt.AcceptedA.Anchor.ResearchProvenanceDigest) {
			return errors.New("task parallel batch second review may not inherit first task report")
		}
		return s.kernel.applyObservedV2(v.TaskParallelObservedPayloadV2)
	case *TaskParallelBatchSecondGatePayloadV2:
		d, err := s.GateDigestV2(*v)
		if err != nil || d != v.ReviewDigest {
			return errors.New("task parallel batch second gate digest mismatch")
		}
		s.kernel.commitGateV2(v.TaskParallelGatePayloadV2)
	case *TaskParallelBatchSecondFinishedPayloadV2:
		if v.ExecutionDigest != s.Created.ExecutionDigest {
			return mismatch
		}
		return s.kernel.applyFinishedV2(v.TaskParallelFinishedPayloadV2)
	default:
		return errors.New("mixed mode or duplicate task parallel batch second creation")
	}
	return nil
}
