// [INPUT]: 明确操作者预授清单、冻结工作流/Host 坐标与原 pending Ask 声明。
// [OUTPUT]: 仅固定合成两槽的版本化授权事实、严格一次消费及撤销投影；不授予实际工具权限。
// [POS]: 独立于旧 schema6 实时审批；来源认证和真实 Journal 仍由未来 App 入口核验。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package workflow

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"time"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
)

const (
	BoundedWorkflowOperationGrantVersionV1       = 1
	BoundedWorkflowOperationGrantSourceV1        = "bounded-user-grant"
	BoundedWorkflowOperationUserOriginV1         = "authenticated-local-user"
	BoundedWorkflowOperationGrantConsumeKindV1   = "consume"
	BoundedWorkflowOperationGrantRevokeKindV1    = "revoke"
	BoundedWorkflowOperationGrantMaxEventsV1     = 3
	BoundedWorkflowOperationGrantMaxBytesV1      = 8192
	BoundedWorkflowOperationGrantMaxEventBytesV1 = 16384
	BoundedWorkflowOperationGrantMaxLifetimeV1   = 15 * time.Minute
)

var ErrBoundedWorkflowOperationGrantV1 = errors.New("bounded workflow operation grant contract mismatch")

// BoundedWorkflowOperationSlotV1 为用户审阅的稳定动作槽；真实 Run/Operation 仅在实际 Ask 出现后核对。
type BoundedWorkflowOperationSlotV1 struct {
	Index                int    `json:"index"`
	StepID               string `json:"step_id"`
	Attempt              int    `json:"attempt"`
	ToolName             string `json:"tool_name"`
	ArgumentsSHA256      string `json:"arguments_sha256"`
	ArgumentsBytes       int64  `json:"arguments_bytes"`
	ApprovalScopeDigest  string `json:"approval_scope_digest"`
	ExpectedBefore       string `json:"expected_before"`
	ExpectedTargetSHA256 string `json:"expected_target_sha256"`
	ExpectedTargetBytes  int64  `json:"expected_target_bytes"`
}

// BoundedWorkflowOperationGrantSlotsV1 仅返回已冻结固定 create-only 和原独立 grep 两个动作。
func BoundedWorkflowOperationGrantSlotsV1() ([2]BoundedWorkflowOperationSlotV1, error) {
	var out [2]BoundedWorkflowOperationSlotV1
	marker, n := TaskParallelDecisionDeliveryExpectedMarkerV2()
	for i, step := range []string{"worker", "program"} {
		raw, err := WorkerDecisionDeliveryPatchArgumentsV2()
		tool, before := "apply_patch", "absent"
		if step == "program" {
			raw, err = WorkerDecisionDeliveryProgramArgumentsV2()
			tool, before = "exec_command", marker
		}
		scope, e := TaskParallelDecisionDeliveryApprovalScopeDigestV2(step)
		if err != nil || e != nil {
			return out, ErrBoundedWorkflowOperationGrantV1
		}
		out[i] = BoundedWorkflowOperationSlotV1{
			Index: i + 1, StepID: step, Attempt: 1, ToolName: tool, ArgumentsSHA256: decisionDeliveryHashV2(raw),
			ArgumentsBytes: int64(len(raw)), ApprovalScopeDigest: scope, ExpectedBefore: before,
			ExpectedTargetSHA256: marker, ExpectedTargetBytes: n,
		}
	}
	return out, nil
}

// BoundedWorkflowOperationGrantV1 描述一次已明确选择的清单。UserDecisionProofSHA256 是外部可信交互回执摘要。
// 本纯合同校验绑定与规范形状，不认证该回执真实性；禁止由模型或历史记忆构造实际许可。
type BoundedWorkflowOperationGrantV1 struct {
	Version                      int                                          `json:"version"`
	AuthorizationSource          string                                       `json:"authorization_source"`
	UserDecisionOrigin           string                                       `json:"user_decision_origin"`
	UserDecisionID               string                                       `json:"user_decision_id"`
	UserDecisionProofSHA256      string                                       `json:"user_decision_proof_sha256"`
	ConsentReviewDigest          string                                       `json:"consent_review_digest"`
	WorkspaceHash                string                                       `json:"workspace_hash"`
	WorkflowID                   ID                                           `json:"workflow_id"`
	Created                      TaskParallelDecisionDeliveryCreatedPayloadV2 `json:"created"`
	AdmissionDecisionFingerprint string                                       `json:"admission_decision_fingerprint"`
	AdmissionEvidenceFingerprint string                                       `json:"admission_evidence_fingerprint"`
	IssuedAt                     time.Time                                    `json:"issued_at"`
	ExpiresAt                    time.Time                                    `json:"expires_at"`
	Slots                        [2]BoundedWorkflowOperationSlotV1            `json:"slots"`
}

func boundedGrantUTC(t time.Time) bool { return !t.IsZero() && t.Location() == time.UTC }

// ReviewDigest 固定用户可见清单及有效期限；不包含事后取得的同意回执，避免循环摘要。
func (g BoundedWorkflowOperationGrantV1) ReviewDigest() (string, error) {
	g.UserDecisionID, g.UserDecisionProofSHA256, g.ConsentReviewDigest = "", "", ""
	return canonicaljson.Fingerprint("cairn-bounded-workflow-operation-review-v1", g)
}

func boundedGrantUserID(v string) bool {
	return validDefinitionID(v) && strings.HasPrefix(v, "consent_") && len(v) > len("consent_")
}

func (g BoundedWorkflowOperationGrantV1) Validate() error {
	slots, err := BoundedWorkflowOperationGrantSlotsV1()
	if err != nil || g.Version != BoundedWorkflowOperationGrantVersionV1 ||
		g.AuthorizationSource != BoundedWorkflowOperationGrantSourceV1 || g.UserDecisionOrigin != BoundedWorkflowOperationUserOriginV1 ||
		!boundedGrantUserID(g.UserDecisionID) || !parallelDigest(g.UserDecisionProofSHA256) || !parallelDigest(g.AdmissionDecisionFingerprint) || !parallelDigest(g.AdmissionEvidenceFingerprint) ||
		g.AdmissionDecisionFingerprint == g.AdmissionEvidenceFingerprint ||
		!boundedGrantUTC(g.IssuedAt) || !boundedGrantUTC(g.ExpiresAt) || !g.ExpiresAt.After(g.IssuedAt) ||
		g.ExpiresAt.Sub(g.IssuedAt) > BoundedWorkflowOperationGrantMaxLifetimeV1 || g.Slots != slots ||
		decisionDeliveryCreatedV2(Event{WorkflowID: g.WorkflowID, WorkspaceHash: g.WorkspaceHash}, g.Created) != nil {
		return ErrBoundedWorkflowOperationGrantV1
	}
	digest, e := g.ReviewDigest()
	if e != nil || digest != g.ConsentReviewDigest {
		return ErrBoundedWorkflowOperationGrantV1
	}
	return nil
}

func (g BoundedWorkflowOperationGrantV1) Digest() (string, error) {
	if err := g.Validate(); err != nil {
		return "", err
	}
	return canonicaljson.Fingerprint("cairn-bounded-workflow-operation-grant-v1", g)
}

func EncodeBoundedWorkflowOperationGrantV1(g BoundedWorkflowOperationGrantV1) ([]byte, error) {
	if err := g.Validate(); err != nil {
		return nil, err
	}
	raw, err := canonicaljson.Marshal(g)
	if err != nil || len(raw) == 0 || len(raw) > BoundedWorkflowOperationGrantMaxBytesV1 {
		return nil, ErrBoundedWorkflowOperationGrantV1
	}
	return raw, nil
}

func DecodeBoundedWorkflowOperationGrantV1(raw []byte) (BoundedWorkflowOperationGrantV1, error) {
	var g BoundedWorkflowOperationGrantV1
	if len(raw) == 0 || len(raw) > BoundedWorkflowOperationGrantMaxBytesV1 || json.Unmarshal(raw, &g) != nil {
		return BoundedWorkflowOperationGrantV1{}, ErrBoundedWorkflowOperationGrantV1
	}
	want, e := EncodeBoundedWorkflowOperationGrantV1(g)
	if e != nil || !bytes.Equal(want, raw) {
		return BoundedWorkflowOperationGrantV1{}, ErrBoundedWorkflowOperationGrantV1
	}
	return g, nil
}

// BoundedWorkflowWriterSettlementV1 只记录原 Writer 已成功结算的真实证据锚，不表示该操作由本预授执行。
type BoundedWorkflowWriterSettlementV1 struct {
	WorkflowHead            WorkerDecisionHandoffHeadV1 `json:"workflow_head"`
	WriterAskEventHash      string                      `json:"writer_ask_event_hash"`
	WriterApprovalEventHash string                      `json:"writer_approval_event_hash"`
	WriterRunID             domain.RunID                `json:"writer_run_id"`
	WriterOperationID       domain.OperationID          `json:"writer_operation_id"`
	ClaimEventHash          string                      `json:"claim_event_hash"`
	RunHead                 RunAnchor                   `json:"run_head"`
	ApprovalGranted         RunAnchor                   `json:"approval_granted"`
	OperationStarted        RunAnchor                   `json:"operation_started"`
	OperationSucceeded      RunAnchor                   `json:"operation_succeeded"`
	ToolResult              RunAnchor                   `json:"tool_result"`
	ToolResultRef           contract.Ref                `json:"tool_result_ref"`
	WorkspaceObservation    string                      `json:"workspace_observation"`
	MarkerSHA256            string                      `json:"marker_sha256"`
	MarkerBytes             int64                       `json:"marker_bytes"`
}

// BoundedWorkflowOperationConsumptionV1 是一次实际 scope/Ask 绑定的消费声明，不是 Core Approval。
type BoundedWorkflowOperationConsumptionV1 struct {
	AuthorizationSource string                                        `json:"authorization_source"`
	SlotIndex           int                                           `json:"slot_index"`
	Request             TaskParallelDecisionDeliveryApprovalRequestV2 `json:"request"`
	PolicyEffect        string                                        `json:"policy_effect"`
	PriorWriter         *BoundedWorkflowWriterSettlementV1            `json:"prior_writer,omitempty"`
}

func boundedGrantAnchorChain(base uint64, anchors ...RunAnchor) bool {
	seen := map[string]bool{}
	for _, a := range anchors {
		if !parallelAnchor(a) || a.Sequence <= base || seen[a.EventHash] {
			return false
		}
		base = a.Sequence
		seen[a.EventHash] = true
	}
	return true
}

func boundedGrantBare(v string) bool { return parallelBareHash(v) && v != GenesisHash }

func (c BoundedWorkflowOperationConsumptionV1) validate(g BoundedWorkflowOperationGrantV1) error {
	if c.AuthorizationSource != BoundedWorkflowOperationGrantSourceV1 || c.PolicyEffect != "ask" || c.SlotIndex < 1 || c.SlotIndex > 2 {
		return ErrBoundedWorkflowOperationGrantV1
	}
	slot, r := g.Slots[c.SlotIndex-1], c.Request
	a := r.Ask
	wantSeq := uint64(15)
	cfg := g.Created.EffectiveConfigs.Worker
	if c.SlotIndex == 2 {
		wantSeq = 21
		cfg = g.Created.EffectiveConfigs.Program
	}
	if r.WorkflowID != g.WorkflowID || r.HostLaunch != g.Created.HostLaunch || r.WorkflowHead.Sequence != wantSeq || !boundedGrantBare(r.WorkflowHead.Hash) ||
		r.ApprovalScopeDigest != slot.ApprovalScopeDigest || r.ExpectedTargetSHA256 != slot.ExpectedTargetSHA256 || r.ExpectedTargetBytes != slot.ExpectedTargetBytes ||
		a.ExecutionDigest != g.Created.ExecutionDigest || a.StepID != slot.StepID || a.Attempt != slot.Attempt || a.ToolName != slot.ToolName ||
		a.ArgumentsSHA256 != slot.ArgumentsSHA256 || a.ArgumentsBytes != slot.ArgumentsBytes || a.ConfigFingerprint != cfg || !parallelDigest(a.ClaimObservation) ||
		!validDefinitionID(string(a.RunID)) || !validDefinitionID(string(a.OperationID)) || !boundedGrantBare(a.ClaimEventHash) || !parallelDigest(a.Fingerprint) ||
		!parallelAnchor(a.CreationAnchor) || a.CreationAnchor.Sequence != 1 || !boundedGrantAnchorChain(1, a.Proposed, a.PolicyDecided, a.ApprovalRequested) ||
		a.RunHead != a.ApprovalRequested || a.CommandIndex != 0 {
		return ErrBoundedWorkflowOperationGrantV1
	}
	if c.SlotIndex == 1 {
		if c.PriorWriter != nil || a.PlanRef != nil || a.VerificationID != "" || !boundedGrantBare(a.DispatchEventHash) ||
			a.ResponseAnchor == nil || !boundedGrantAnchorChain(1, *a.ResponseAnchor, a.Proposed) || !parallelOutput(a.PhysicalReceiptRef) {
			return ErrBoundedWorkflowOperationGrantV1
		}
	} else {
		p := c.PriorWriter
		if a.ResponseAnchor != nil || a.PhysicalReceiptRef != nil || a.DispatchEventHash != "" || !parallelOutput(a.PlanRef) ||
			!strings.HasPrefix(a.VerificationID, "verify_") || !validDefinitionID(a.VerificationID) ||
			p == nil || p.WorkflowHead.Sequence != 18 || !boundedGrantBare(p.WorkflowHead.Hash) ||
			!boundedGrantBare(p.WriterAskEventHash) || !boundedGrantBare(p.WriterApprovalEventHash) || p.WriterAskEventHash == p.WriterApprovalEventHash ||
			!validDefinitionID(string(p.WriterRunID)) || !validDefinitionID(string(p.WriterOperationID)) || p.WriterRunID == a.RunID || p.WriterOperationID == a.OperationID ||
			!boundedGrantBare(p.ClaimEventHash) || !boundedGrantAnchorChain(1, p.ApprovalGranted, p.OperationStarted, p.OperationSucceeded, p.ToolResult, p.RunHead) ||
			!parallelOutput(&p.ToolResultRef) || p.MarkerSHA256 != slot.ExpectedTargetSHA256 || p.MarkerBytes != slot.ExpectedTargetBytes || p.WorkspaceObservation != a.ClaimObservation {
			return ErrBoundedWorkflowOperationGrantV1
		}
	}
	return nil
}

// BuildBoundedWorkflowOperationConsumptionV1 重放调用方提供的原完整 schema6 前缀。
// 本函数仅校验声明；原 Journal、当前 Policy、Host、物理目标及认证同意回执由 App 独立核对。
func BuildBoundedWorkflowOperationConsumptionV1(g BoundedWorkflowOperationGrantV1, request TaskParallelDecisionDeliveryApprovalRequestV2, ledger []Event, definitionJSON []byte) (BoundedWorkflowOperationConsumptionV1, error) {
	var out BoundedWorkflowOperationConsumptionV1
	if err := g.Validate(); err != nil {
		return out, err
	}
	s, e := ProjectTaskParallelDecisionDeliveryV2(ledger, definitionJSON)
	if e != nil || s == nil || s.WorkflowID != g.WorkflowID || s.WorkspaceHash != g.WorkspaceHash || !reflect.DeepEqual(s.Created, g.Created) ||
		request.WorkflowHead != (WorkerDecisionHandoffHeadV1{Sequence: s.HeadSeq, Hash: s.HeadHash}) {
		return out, ErrBoundedWorkflowOperationGrantV1
	}
	out = BoundedWorkflowOperationConsumptionV1{AuthorizationSource: BoundedWorkflowOperationGrantSourceV1, Request: request, PolicyEffect: "ask"}
	switch s.HeadSeq {
	case 15:
		if s.WriterAsk == nil || s.WriterApproval != nil || !reflect.DeepEqual(*s.WriterAsk, request.Ask) {
			return BoundedWorkflowOperationConsumptionV1{}, ErrBoundedWorkflowOperationGrantV1
		}
		out.SlotIndex = 1
	case 21:
		if s.ProgramAsk == nil || s.ProgramApproval != nil || s.WriterObserved == nil || s.WriterAsk == nil || s.WriterApproval == nil ||
			!reflect.DeepEqual(*s.ProgramAsk, request.Ask) || s.WriterObserved.State != StepSucceeded || s.WriterObserved.ModelRequests != 2 {
			return BoundedWorkflowOperationConsumptionV1{}, ErrBoundedWorkflowOperationGrantV1
		}
		w := s.WriterObserved
		out.SlotIndex = 2
		out.PriorWriter = &BoundedWorkflowWriterSettlementV1{
			WorkflowHead:       WorkerDecisionHandoffHeadV1{Sequence: 18, Hash: s.WriterObservedEventHash},
			WriterAskEventHash: s.WriterAskEventHash, WriterApprovalEventHash: s.WriterApprovalEventHash,
			WriterRunID: w.RunID, WriterOperationID: s.WriterAsk.OperationID, ClaimEventHash: w.ClaimEventHash, RunHead: w.RunHead,
			ApprovalGranted: w.ApprovalGranted, OperationStarted: w.OperationStarted, OperationSucceeded: w.OperationSucceeded, ToolResult: w.ToolResult, ToolResultRef: w.ToolResultRef,
			WorkspaceObservation: w.WorkspaceObservation, MarkerSHA256: w.MarkerSHA256, MarkerBytes: w.MarkerBytes,
		}
	default:
		return BoundedWorkflowOperationConsumptionV1{}, ErrBoundedWorkflowOperationGrantV1
	}
	if err := out.validate(g); err != nil {
		return BoundedWorkflowOperationConsumptionV1{}, err
	}
	return out, nil
}

// BoundedWorkflowOperationRevocationV1 记录明确撤销选择；仅减少授权，已消费动作可能在途。
type BoundedWorkflowOperationRevocationV1 struct {
	UserDecisionOrigin      string `json:"user_decision_origin"`
	UserDecisionID          string `json:"user_decision_id"`
	UserDecisionProofSHA256 string `json:"user_decision_proof_sha256"`
	Reason                  string `json:"reason"`
}

func (r BoundedWorkflowOperationRevocationV1) valid() bool {
	return r.UserDecisionOrigin == BoundedWorkflowOperationUserOriginV1 && boundedGrantUserID(r.UserDecisionID) &&
		parallelDigest(r.UserDecisionProofSHA256) && workerDecisionHandoffTextV1(r.Reason, 512)
}

// BoundedWorkflowOperationGrantEventV1 只存同一 grant 的消费/撤销原事实，最多二消费和一撤销。
type BoundedWorkflowOperationGrantEventV1 struct {
	Version      int                                    `json:"version"`
	Sequence     uint64                                 `json:"sequence"`
	PreviousHash string                                 `json:"previous_hash"`
	EventHash    string                                 `json:"event_hash"`
	GrantDigest  string                                 `json:"grant_digest"`
	Kind         string                                 `json:"kind"`
	OccurredAt   time.Time                              `json:"occurred_at"`
	Consumption  *BoundedWorkflowOperationConsumptionV1 `json:"consumption,omitempty"`
	Revocation   *BoundedWorkflowOperationRevocationV1  `json:"revocation,omitempty"`
}

func boundedGrantEventHash(e BoundedWorkflowOperationGrantEventV1) (string, error) {
	e.EventHash = ""
	d, err := canonicaljson.Fingerprint("cairn-bounded-workflow-operation-event-v1", e)
	return strings.TrimPrefix(d, "sha256:"), err
}

func EncodeBoundedWorkflowOperationGrantEventV1(e BoundedWorkflowOperationGrantEventV1) ([]byte, error) {
	if e.Version != BoundedWorkflowOperationGrantVersionV1 || e.Sequence < 1 || e.Sequence > BoundedWorkflowOperationGrantMaxEventsV1 ||
		!parallelBareHash(e.PreviousHash) || (e.Sequence == 1) != (e.PreviousHash == GenesisHash) || !boundedGrantBare(e.EventHash) ||
		!parallelDigest(e.GrantDigest) || !boundedGrantUTC(e.OccurredAt) {
		return nil, ErrBoundedWorkflowOperationGrantV1
	}
	switch e.Kind {
	case BoundedWorkflowOperationGrantConsumeKindV1:
		if e.Consumption == nil || e.Revocation != nil {
			return nil, ErrBoundedWorkflowOperationGrantV1
		}
	case BoundedWorkflowOperationGrantRevokeKindV1:
		if e.Consumption != nil || e.Revocation == nil || !e.Revocation.valid() {
			return nil, ErrBoundedWorkflowOperationGrantV1
		}
	default:
		return nil, ErrBoundedWorkflowOperationGrantV1
	}
	hash, err := boundedGrantEventHash(e)
	if err != nil || hash != e.EventHash {
		return nil, ErrBoundedWorkflowOperationGrantV1
	}
	raw, err := canonicaljson.Marshal(e)
	if err != nil || len(raw) == 0 || len(raw) > BoundedWorkflowOperationGrantMaxEventBytesV1 {
		return nil, ErrBoundedWorkflowOperationGrantV1
	}
	return raw, nil
}

func DecodeBoundedWorkflowOperationGrantEventV1(raw []byte) (BoundedWorkflowOperationGrantEventV1, error) {
	var e BoundedWorkflowOperationGrantEventV1
	if len(raw) == 0 || len(raw) > BoundedWorkflowOperationGrantMaxEventBytesV1 || json.Unmarshal(raw, &e) != nil {
		return BoundedWorkflowOperationGrantEventV1{}, ErrBoundedWorkflowOperationGrantV1
	}
	want, err := EncodeBoundedWorkflowOperationGrantEventV1(e)
	if err != nil || !bytes.Equal(want, raw) {
		return BoundedWorkflowOperationGrantEventV1{}, ErrBoundedWorkflowOperationGrantV1
	}
	return e, nil
}

// NewBoundedWorkflowOperationGrantEventV1 生成唯一下一事实；当前头和既往消费还须完整 Project/CAS。
func NewBoundedWorkflowOperationGrantEventV1(g BoundedWorkflowOperationGrantV1, head WorkerDecisionHandoffHeadV1, at time.Time, consume *BoundedWorkflowOperationConsumptionV1, revoke *BoundedWorkflowOperationRevocationV1) (BoundedWorkflowOperationGrantEventV1, error) {
	d, err := g.Digest()
	if err != nil || head.Sequence >= BoundedWorkflowOperationGrantMaxEventsV1 || (consume == nil) == (revoke == nil) {
		return BoundedWorkflowOperationGrantEventV1{}, ErrBoundedWorkflowOperationGrantV1
	}
	kind := BoundedWorkflowOperationGrantRevokeKindV1
	if consume != nil {
		kind = BoundedWorkflowOperationGrantConsumeKindV1
		if consume.validate(g) != nil || at.Before(g.IssuedAt) || !at.Before(g.ExpiresAt) {
			return BoundedWorkflowOperationGrantEventV1{}, ErrBoundedWorkflowOperationGrantV1
		}
	}
	e := BoundedWorkflowOperationGrantEventV1{Version: BoundedWorkflowOperationGrantVersionV1, Sequence: head.Sequence + 1, PreviousHash: head.Hash, GrantDigest: d, Kind: kind, OccurredAt: at, Consumption: consume, Revocation: revoke}
	e.EventHash, err = boundedGrantEventHash(e)
	if err != nil {
		return BoundedWorkflowOperationGrantEventV1{}, err
	}
	if _, err = EncodeBoundedWorkflowOperationGrantEventV1(e); err != nil {
		return BoundedWorkflowOperationGrantEventV1{}, err
	}
	return e, nil
}

// BoundedWorkflowOperationGrantSnapshotV1 仅事实投影，没有执行可用或自动授权标记。
type BoundedWorkflowOperationGrantSnapshotV1 struct {
	GrantDigest string
	Head        WorkerDecisionHandoffHeadV1
	Consumed    []BoundedWorkflowOperationGrantEventV1
	Revoked     *BoundedWorkflowOperationGrantEventV1
}

// ProjectBoundedWorkflowOperationGrantV1 历史消费过期后仍保留；撤销终结任何新消费。
func ProjectBoundedWorkflowOperationGrantV1(g BoundedWorkflowOperationGrantV1, events []BoundedWorkflowOperationGrantEventV1) (BoundedWorkflowOperationGrantSnapshotV1, error) {
	var empty BoundedWorkflowOperationGrantSnapshotV1
	d, err := g.Digest()
	if err != nil || len(events) > BoundedWorkflowOperationGrantMaxEventsV1 {
		return empty, ErrBoundedWorkflowOperationGrantV1
	}
	s := BoundedWorkflowOperationGrantSnapshotV1{GrantDigest: d, Head: WorkerDecisionHandoffHeadV1{Hash: GenesisHash}}
	last := g.IssuedAt
	for _, e := range events {
		if _, err := EncodeBoundedWorkflowOperationGrantEventV1(e); err != nil || e.GrantDigest != d || e.Sequence != s.Head.Sequence+1 ||
			e.PreviousHash != s.Head.Hash || e.OccurredAt.Before(last) || s.Revoked != nil {
			return empty, ErrBoundedWorkflowOperationGrantV1
		}
		switch e.Kind {
		case BoundedWorkflowOperationGrantConsumeKindV1:
			v := e.Consumption
			if v == nil || v.validate(g) != nil || !e.OccurredAt.Before(g.ExpiresAt) || v.SlotIndex != len(s.Consumed)+1 || len(s.Consumed) >= 2 {
				return empty, ErrBoundedWorkflowOperationGrantV1
			}
			if v.SlotIndex == 2 {
				first := s.Consumed[0].Consumption.Request
				a, p := first.Ask, v.PriorWriter
				if p == nil || p.WriterRunID != a.RunID || p.WriterOperationID != a.OperationID || p.ClaimEventHash != a.ClaimEventHash ||
					p.WriterAskEventHash != first.WorkflowHead.Hash || p.ApprovalGranted.Sequence <= a.RunHead.Sequence {
					return empty, ErrBoundedWorkflowOperationGrantV1
				}
			}
			s.Consumed = append(s.Consumed, e)
		case BoundedWorkflowOperationGrantRevokeKindV1:
			if e.Revocation == nil || e.Revocation.UserDecisionID == g.UserDecisionID || e.Revocation.UserDecisionProofSHA256 == g.UserDecisionProofSHA256 {
				return empty, ErrBoundedWorkflowOperationGrantV1
			}
			copy := e
			s.Revoked = &copy
		default:
			return empty, ErrBoundedWorkflowOperationGrantV1
		}
		last = e.OccurredAt
		s.Head = WorkerDecisionHandoffHeadV1{Sequence: e.Sequence, Hash: e.EventHash}
	}
	return s, nil
}
