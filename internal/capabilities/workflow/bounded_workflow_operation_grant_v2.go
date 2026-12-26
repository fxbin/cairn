// [INPUT]: 专属 schema7 准备身份、同一进程的准确用户审阅同意声明和实际 Ask。
// [OUTPUT]: 新独立有界同意事实、两槽一次消费及撤销；历史事实本身不是执行许可。
// [POS]: 纯合同不认证操作者，App/Core 必须同源核验实际实时授权；旧 V1/schema6 未改变。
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
)

const (
	BoundedWorkflowOperationGrantVersionV2       = 2
	BoundedWorkflowOperationGrantMaxEventsV2     = 3
	BoundedWorkflowOperationGrantMaxBytesV2      = 8192
	BoundedWorkflowOperationGrantMaxEventBytesV2 = 16384
)

var ErrBoundedWorkflowOperationGrantV2 = errors.New("bounded workflow operation grant v2 exact contract mismatch")

// BoundedWorkflowOperationGrantScopeV2 在签发前冻结新实例及真实准备事实；同意证明/GrantDigest 不参与本原审阅。
type BoundedWorkflowOperationGrantScopeV2 struct {
	WorkspaceHash                string                                 `json:"workspace_hash"`
	WorkflowID                   ID                                     `json:"workflow_id"`
	Identity                     TaskParallelDecisionDeliveryIdentityV3 `json:"identity"`
	HostLaunch                   HostLaunchRecordV1                     `json:"host_launch"`
	LaunchReviewDigest           string                                 `json:"launch_review_digest"`
	PreparedTaskDigest           string                                 `json:"prepared_task_digest"`
	GoalDigest                   string                                 `json:"goal_digest"`
	AdmissionDecisionFingerprint string                                 `json:"admission_decision_fingerprint"`
	AdmissionEvidenceFingerprint string                                 `json:"admission_evidence_fingerprint"`
	ChallengeSHA256              string                                 `json:"challenge_sha256"`
	ProcessEpochDigest           string                                 `json:"process_epoch_digest"`
	EffectiveConfigs             TaskParallelConfigFingerprintsV2       `json:"effective_configs"`
	IssuedAt                     time.Time                              `json:"issued_at"`
	ExpiresAt                    time.Time                              `json:"expires_at"`
	Slots                        [2]BoundedWorkflowOperationSlotV1      `json:"slots"`
}

// Validate 核对原冻结两槽、独立新 WID、明确同一原 Host 及唯一短期挑战。
func (s BoundedWorkflowOperationGrantScopeV2) Validate() error {
	wid, err := TaskParallelDecisionDeliveryWorkflowIDV3(s.Identity)
	slots, e := BoundedWorkflowOperationGrantSlotsV1()
	if err != nil || e != nil || wid != s.WorkflowID || s.WorkspaceHash != s.Identity.WorkspaceHash || s.Identity.AuthorizedRevision != 1 || s.Identity.GoalRevision != 1 ||
		s.Identity.DispatchCap != 6 || s.HostLaunch.PreparedRevision != 2 || s.Slots != slots ||
		!boundedGrantUTC(s.IssuedAt) || !boundedGrantUTC(s.ExpiresAt) || !s.ExpiresAt.After(s.IssuedAt) || s.ExpiresAt.Sub(s.IssuedAt) > BoundedWorkflowOperationGrantMaxLifetimeV1 ||
		s.AdmissionDecisionFingerprint == s.AdmissionEvidenceFingerprint || s.ChallengeSHA256 == s.ProcessEpochDigest {
		return ErrBoundedWorkflowOperationGrantV2
	}
	for _, d := range []string{s.HostLaunch.LaunchSHA256, s.LaunchReviewDigest, s.PreparedTaskDigest, s.GoalDigest, s.AdmissionDecisionFingerprint, s.AdmissionEvidenceFingerprint, s.ChallengeSHA256, s.ProcessEpochDigest,
		s.EffectiveConfigs.ResearchA, s.EffectiveConfigs.ResearchB, s.EffectiveConfigs.Worker, s.EffectiveConfigs.Program, s.EffectiveConfigs.Review} {
		if !parallelDigest(d) {
			return ErrBoundedWorkflowOperationGrantV2
		}
	}
	return nil
}

// ReviewDigest 是由可信进程显示的准确冻结 scope 摘要；单纯知道该值不代表认证或同意。
func (s BoundedWorkflowOperationGrantScopeV2) ReviewDigest() (string, error) {
	if err := s.Validate(); err != nil {
		return "", err
	}
	return canonicaljson.Fingerprint("cairn-bounded-workflow-operation-review-v2", s)
}

// BoundedWorkflowOperationGrantV2 是新独立同意信封；App 必须来自同一活进程的一次可信交互。
type BoundedWorkflowOperationGrantV2 struct {
	Version                 int                                  `json:"version"`
	AuthorizationSource     string                               `json:"authorization_source"`
	UserDecisionOrigin      string                               `json:"user_decision_origin"`
	UserDecisionID          string                               `json:"user_decision_id"`
	UserDecisionProofSHA256 string                               `json:"user_decision_proof_sha256"`
	ConsentReviewDigest     string                               `json:"consent_review_digest"`
	Scope                   BoundedWorkflowOperationGrantScopeV2 `json:"scope"`
}

// Validate 仅核对声明与准确审阅的规范形状，不把外部 JSON 或历史回执变成许可。
func (g BoundedWorkflowOperationGrantV2) Validate() error {
	d, e := g.Scope.ReviewDigest()
	if e != nil || g.Version != BoundedWorkflowOperationGrantVersionV2 || g.AuthorizationSource != BoundedWorkflowOperationGrantSourceV1 ||
		g.UserDecisionOrigin != BoundedWorkflowOperationUserOriginV1 || !boundedGrantUserID(g.UserDecisionID) || !parallelDigest(g.UserDecisionProofSHA256) ||
		g.ConsentReviewDigest != d || g.UserDecisionProofSHA256 == d || g.UserDecisionProofSHA256 == g.Scope.ChallengeSHA256 {
		return ErrBoundedWorkflowOperationGrantV2
	}
	return nil
}

// Digest 与旧声明-only V1 分域。
func (g BoundedWorkflowOperationGrantV2) Digest() (string, error) {
	if err := g.Validate(); err != nil {
		return "", err
	}
	return canonicaljson.Fingerprint("cairn-bounded-workflow-operation-grant-v2", g)
}

// BoundedWorkflowOperationGrantPinV2 固定实际同意、创建原库物理身份、原准备和时限。
type BoundedWorkflowOperationGrantPinV2 struct {
	GrantDigest             string    `json:"grant_digest"`
	ConsentReviewDigest     string    `json:"consent_review_digest"`
	UserDecisionID          string    `json:"user_decision_id"`
	UserDecisionProofSHA256 string    `json:"user_decision_proof_sha256"`
	PreparedTaskDigest      string    `json:"prepared_task_digest"`
	GoalDigest              string    `json:"goal_digest"`
	ProcessEpochDigest      string    `json:"process_epoch_digest"`
	ChallengeSHA256         string    `json:"challenge_sha256"`
	StoreDevice             uint64    `json:"store_device"`
	StoreInode              uint64    `json:"store_inode"`
	IssuedAt                time.Time `json:"issued_at"`
	ExpiresAt               time.Time `json:"expires_at"`
}

// Validate 核对新创建记录的声明坐标，实际文件身份只接受 App 从原 Create pin 冷读。
func (p BoundedWorkflowOperationGrantPinV2) Validate() error {
	if !boundedGrantUserID(p.UserDecisionID) || p.StoreDevice == 0 || p.StoreInode == 0 || !boundedGrantUTC(p.IssuedAt) || !boundedGrantUTC(p.ExpiresAt) ||
		!p.ExpiresAt.After(p.IssuedAt) || p.ExpiresAt.Sub(p.IssuedAt) > BoundedWorkflowOperationGrantMaxLifetimeV1 || p.GrantDigest == p.ConsentReviewDigest || p.ProcessEpochDigest == p.ChallengeSHA256 {
		return ErrBoundedWorkflowOperationGrantV2
	}
	for _, d := range []string{p.GrantDigest, p.ConsentReviewDigest, p.UserDecisionProofSHA256, p.PreparedTaskDigest, p.GoalDigest, p.ProcessEpochDigest, p.ChallengeSHA256} {
		if !parallelDigest(d) {
			return ErrBoundedWorkflowOperationGrantV2
		}
	}
	return nil
}

// Pin 映射同一已认证 grant 和真实创建库坐标，不从后续 Open 推导可信身份。
func (g BoundedWorkflowOperationGrantV2) Pin(device, inode uint64) (BoundedWorkflowOperationGrantPinV2, error) {
	d, e := g.Digest()
	if e != nil {
		return BoundedWorkflowOperationGrantPinV2{}, e
	}
	s := g.Scope
	p := BoundedWorkflowOperationGrantPinV2{GrantDigest: d, ConsentReviewDigest: g.ConsentReviewDigest, UserDecisionID: g.UserDecisionID, UserDecisionProofSHA256: g.UserDecisionProofSHA256,
		PreparedTaskDigest: s.PreparedTaskDigest, GoalDigest: s.GoalDigest, ProcessEpochDigest: s.ProcessEpochDigest, ChallengeSHA256: s.ChallengeSHA256, StoreDevice: device, StoreInode: inode, IssuedAt: s.IssuedAt, ExpiresAt: s.ExpiresAt}
	if e = p.Validate(); e != nil {
		return BoundedWorkflowOperationGrantPinV2{}, e
	}
	return p, nil
}

func EncodeBoundedWorkflowOperationGrantV2(g BoundedWorkflowOperationGrantV2) ([]byte, error) {
	if err := g.Validate(); err != nil {
		return nil, err
	}
	raw, e := canonicaljson.Marshal(g)
	if e != nil || len(raw) == 0 || len(raw) > BoundedWorkflowOperationGrantMaxBytesV2 {
		return nil, ErrBoundedWorkflowOperationGrantV2
	}
	return raw, nil
}

func DecodeBoundedWorkflowOperationGrantV2(raw []byte) (BoundedWorkflowOperationGrantV2, error) {
	var g BoundedWorkflowOperationGrantV2
	if len(raw) == 0 || len(raw) > BoundedWorkflowOperationGrantMaxBytesV2 || json.Unmarshal(raw, &g) != nil {
		return BoundedWorkflowOperationGrantV2{}, ErrBoundedWorkflowOperationGrantV2
	}
	want, e := EncodeBoundedWorkflowOperationGrantV2(g)
	if e != nil || !bytes.Equal(raw, want) {
		return BoundedWorkflowOperationGrantV2{}, ErrBoundedWorkflowOperationGrantV2
	}
	return g, nil
}

// BoundedWorkflowWriterSettlementV2 增加原 slot1 的真实有界消费坐标，不把旧实时批准当作本次许可。
type BoundedWorkflowWriterSettlementV2 struct {
	BoundedWorkflowWriterSettlementV1
	GrantEventSequence uint64 `json:"grant_event_sequence"`
	GrantEventHash     string `json:"grant_event_hash"`
	ConsumptionDigest  string `json:"consumption_digest"`
}

// BoundedWorkflowOperationConsumptionV2 是唯一实际 pending 绑定的消耗事实，非可重放 Core 权力。
type BoundedWorkflowOperationConsumptionV2 struct {
	AuthorizationSource string                                        `json:"authorization_source"`
	SlotIndex           int                                           `json:"slot_index"`
	Request             TaskParallelDecisionDeliveryApprovalRequestV3 `json:"request"`
	PolicyEffect        string                                        `json:"policy_effect"`
	Pin                 BoundedWorkflowOperationGrantPinV2            `json:"pin"`
	PriorWriter         *BoundedWorkflowWriterSettlementV2            `json:"prior_writer,omitempty"`
}

// Digest 固定精确实际消费声明，用于独立 workflow/Core 事件交叉核验。
func (c BoundedWorkflowOperationConsumptionV2) Digest() (string, error) {
	return canonicaljson.Fingerprint("cairn-bounded-workflow-operation-consumption-v2", c)
}

func (c BoundedWorkflowOperationConsumptionV2) validate(g BoundedWorkflowOperationGrantV2) error {
	p, e := g.Pin(c.Pin.StoreDevice, c.Pin.StoreInode)
	if e != nil || p != c.Pin || c.AuthorizationSource != BoundedWorkflowOperationGrantSourceV1 || c.PolicyEffect != "ask" || c.SlotIndex < 1 || c.SlotIndex > 2 {
		return ErrBoundedWorkflowOperationGrantV2
	}
	s := g.Scope
	slot, r := s.Slots[c.SlotIndex-1], c.Request
	a := r.Ask
	wantSeq := uint64(15)
	cfg := s.EffectiveConfigs.Worker
	if c.SlotIndex == 2 {
		wantSeq = 21
		cfg = s.EffectiveConfigs.Program
	}
	if r.WorkflowID != s.WorkflowID || r.HostLaunch != s.HostLaunch || r.WorkflowHead.Sequence != wantSeq || !boundedGrantBare(r.WorkflowHead.Hash) ||
		r.ApprovalScopeDigest != slot.ApprovalScopeDigest || r.ExpectedTargetSHA256 != slot.ExpectedTargetSHA256 || r.ExpectedTargetBytes != slot.ExpectedTargetBytes ||
		!parallelDigest(a.ExecutionDigest) || a.StepID != slot.StepID || a.Attempt != slot.Attempt || a.ToolName != slot.ToolName || a.ArgumentsSHA256 != slot.ArgumentsSHA256 || a.ArgumentsBytes != slot.ArgumentsBytes ||
		a.ConfigFingerprint != cfg || !parallelDigest(a.ClaimObservation) || !validDefinitionID(string(a.RunID)) || !validDefinitionID(string(a.OperationID)) ||
		!boundedGrantBare(a.ClaimEventHash) || !parallelDigest(a.Fingerprint) || !parallelAnchor(a.CreationAnchor) || a.CreationAnchor.Sequence != 1 ||
		!boundedGrantAnchorChain(1, a.Proposed, a.PolicyDecided, a.ApprovalRequested) || a.RunHead != a.ApprovalRequested || a.CommandIndex != 0 {
		return ErrBoundedWorkflowOperationGrantV2
	}
	if c.SlotIndex == 1 {
		if c.PriorWriter != nil || a.PlanRef != nil || a.VerificationID != "" || !boundedGrantBare(a.DispatchEventHash) || a.ResponseAnchor == nil ||
			!boundedGrantAnchorChain(1, *a.ResponseAnchor, a.Proposed) || !parallelOutput(a.PhysicalReceiptRef) {
			return ErrBoundedWorkflowOperationGrantV2
		}
	} else {
		w := c.PriorWriter
		if a.ResponseAnchor != nil || a.PhysicalReceiptRef != nil || a.DispatchEventHash != "" || !parallelOutput(a.PlanRef) || !strings.HasPrefix(a.VerificationID, "verify_") || !validDefinitionID(a.VerificationID) ||
			w == nil || w.GrantEventSequence != 1 || !boundedGrantBare(w.GrantEventHash) || !parallelDigest(w.ConsumptionDigest) ||
			w.WorkflowHead.Sequence != 18 || !boundedGrantBare(w.WorkflowHead.Hash) || !boundedGrantBare(w.WriterAskEventHash) || !boundedGrantBare(w.WriterApprovalEventHash) || w.WriterAskEventHash == w.WriterApprovalEventHash ||
			!validDefinitionID(string(w.WriterRunID)) || !validDefinitionID(string(w.WriterOperationID)) || w.WriterRunID == a.RunID || w.WriterOperationID == a.OperationID || !boundedGrantBare(w.ClaimEventHash) ||
			!boundedGrantAnchorChain(1, w.ApprovalGranted, w.OperationStarted, w.OperationSucceeded, w.ToolResult, w.RunHead) || !parallelOutput(&w.ToolResultRef) ||
			w.MarkerSHA256 != slot.ExpectedTargetSHA256 || w.MarkerBytes != slot.ExpectedTargetBytes || w.WorkspaceObservation != a.ClaimObservation {
			return ErrBoundedWorkflowOperationGrantV2
		}
	}
	return nil
}

// BuildBoundedWorkflowOperationConsumptionV2 对真实新 schema7 ledger 的精确当前 Ask 重放；不接受旧 schema6 或非此 grant。
func BuildBoundedWorkflowOperationConsumptionV2(g BoundedWorkflowOperationGrantV2, request TaskParallelDecisionDeliveryApprovalRequestV3, ledger []Event, definitionJSON []byte) (BoundedWorkflowOperationConsumptionV2, error) {
	var out BoundedWorkflowOperationConsumptionV2
	if e := g.Validate(); e != nil {
		return out, e
	}
	s, e := ProjectTaskParallelDecisionDeliveryV3(ledger, definitionJSON)
	if e != nil || s == nil {
		return out, ErrBoundedWorkflowOperationGrantV2
	}
	scope := g.Scope
	pin, e := g.Pin(s.Created.GrantPin.StoreDevice, s.Created.GrantPin.StoreInode)
	if e != nil || pin != s.Created.GrantPin || s.WorkflowID != scope.WorkflowID || s.WorkspaceHash != scope.WorkspaceHash ||
		s.Created.IdentityV3(s.WorkspaceHash) != scope.Identity || s.Created.HostLaunch != scope.HostLaunch || s.Created.LaunchReviewDigest != scope.LaunchReviewDigest ||
		s.Created.EffectiveConfigs != scope.EffectiveConfigs || request.WorkflowHead != (WorkerDecisionHandoffHeadV1{Sequence: s.HeadSeq, Hash: s.HeadHash}) || request.Ask.ExecutionDigest != s.Created.ExecutionDigest {
		return out, ErrBoundedWorkflowOperationGrantV2
	}
	out = BoundedWorkflowOperationConsumptionV2{AuthorizationSource: BoundedWorkflowOperationGrantSourceV1, Request: request, PolicyEffect: "ask", Pin: pin}
	switch s.HeadSeq {
	case 15:
		if s.WriterAsk == nil || s.WriterApproval != nil || !reflect.DeepEqual(*s.WriterAsk, request.Ask) {
			return BoundedWorkflowOperationConsumptionV2{}, ErrBoundedWorkflowOperationGrantV2
		}
		out.SlotIndex = 1
	case 21:
		if s.ProgramAsk == nil || s.ProgramApproval != nil || s.WriterObserved == nil || s.WriterAsk == nil || s.WriterApproval == nil ||
			!reflect.DeepEqual(*s.ProgramAsk, request.Ask) || s.WriterObserved.State != StepSucceeded || s.WriterObserved.ModelRequests != 2 ||
			s.WriterApproval.GrantDigest != pin.GrantDigest || s.WriterApproval.SlotIndex != 1 || s.WriterApproval.GrantEventSequence != 1 {
			return BoundedWorkflowOperationConsumptionV2{}, ErrBoundedWorkflowOperationGrantV2
		}
		w := s.WriterObserved
		ap := s.WriterApproval
		out.SlotIndex = 2
		out.PriorWriter = &BoundedWorkflowWriterSettlementV2{BoundedWorkflowWriterSettlementV1: BoundedWorkflowWriterSettlementV1{
			WorkflowHead: WorkerDecisionHandoffHeadV1{Sequence: 18, Hash: s.WriterObservedEventHash}, WriterAskEventHash: s.WriterAskEventHash, WriterApprovalEventHash: s.WriterApprovalEventHash,
			WriterRunID: w.RunID, WriterOperationID: s.WriterAsk.OperationID, ClaimEventHash: w.ClaimEventHash, RunHead: w.RunHead, ApprovalGranted: w.ApprovalGranted, OperationStarted: w.OperationStarted,
			OperationSucceeded: w.OperationSucceeded, ToolResult: w.ToolResult, ToolResultRef: w.ToolResultRef, WorkspaceObservation: w.WorkspaceObservation, MarkerSHA256: w.MarkerSHA256, MarkerBytes: w.MarkerBytes,
		}, GrantEventSequence: ap.GrantEventSequence, GrantEventHash: ap.GrantEventHash, ConsumptionDigest: ap.ConsumptionDigest}
	default:
		return BoundedWorkflowOperationConsumptionV2{}, ErrBoundedWorkflowOperationGrantV2
	}
	if e = out.validate(g); e != nil {
		return BoundedWorkflowOperationConsumptionV2{}, e
	}
	return out, nil
}

// BoundedWorkflowOperationRevocationV2 是独立新信封撤销选择；只减少剩余授权。
type BoundedWorkflowOperationRevocationV2 BoundedWorkflowOperationRevocationV1

func (r BoundedWorkflowOperationRevocationV2) valid() bool {
	return BoundedWorkflowOperationRevocationV1(r).valid()
}

// BoundedWorkflowOperationGrantEventV2 为独立新库的最多两消耗及一撤销的事实链。
type BoundedWorkflowOperationGrantEventV2 struct {
	Version      int                                    `json:"version"`
	Sequence     uint64                                 `json:"sequence"`
	PreviousHash string                                 `json:"previous_hash"`
	EventHash    string                                 `json:"event_hash"`
	GrantDigest  string                                 `json:"grant_digest"`
	Kind         string                                 `json:"kind"`
	OccurredAt   time.Time                              `json:"occurred_at"`
	Consumption  *BoundedWorkflowOperationConsumptionV2 `json:"consumption,omitempty"`
	Revocation   *BoundedWorkflowOperationRevocationV2  `json:"revocation,omitempty"`
}

func boundedGrantEventHashV2(e BoundedWorkflowOperationGrantEventV2) (string, error) {
	e.EventHash = ""
	d, err := canonicaljson.Fingerprint("cairn-bounded-workflow-operation-event-v2", e)
	return strings.TrimPrefix(d, "sha256:"), err
}
func EncodeBoundedWorkflowOperationGrantEventV2(e BoundedWorkflowOperationGrantEventV2) ([]byte, error) {
	if e.Version != BoundedWorkflowOperationGrantVersionV2 || e.Sequence < 1 || e.Sequence > BoundedWorkflowOperationGrantMaxEventsV2 || !parallelBareHash(e.PreviousHash) ||
		(e.Sequence == 1) != (e.PreviousHash == GenesisHash) || !boundedGrantBare(e.EventHash) || !parallelDigest(e.GrantDigest) || !boundedGrantUTC(e.OccurredAt) {
		return nil, ErrBoundedWorkflowOperationGrantV2
	}
	switch e.Kind {
	case BoundedWorkflowOperationGrantConsumeKindV1:
		if e.Consumption == nil || e.Revocation != nil {
			return nil, ErrBoundedWorkflowOperationGrantV2
		}
	case BoundedWorkflowOperationGrantRevokeKindV1:
		if e.Consumption != nil || e.Revocation == nil || !e.Revocation.valid() {
			return nil, ErrBoundedWorkflowOperationGrantV2
		}
	default:
		return nil, ErrBoundedWorkflowOperationGrantV2
	}
	h, err := boundedGrantEventHashV2(e)
	if err != nil || h != e.EventHash {
		return nil, ErrBoundedWorkflowOperationGrantV2
	}
	raw, err := canonicaljson.Marshal(e)
	if err != nil || len(raw) == 0 || len(raw) > BoundedWorkflowOperationGrantMaxEventBytesV2 {
		return nil, ErrBoundedWorkflowOperationGrantV2
	}
	return raw, nil
}
func DecodeBoundedWorkflowOperationGrantEventV2(raw []byte) (BoundedWorkflowOperationGrantEventV2, error) {
	var e BoundedWorkflowOperationGrantEventV2
	if len(raw) == 0 || len(raw) > BoundedWorkflowOperationGrantMaxEventBytesV2 || json.Unmarshal(raw, &e) != nil {
		return BoundedWorkflowOperationGrantEventV2{}, ErrBoundedWorkflowOperationGrantV2
	}
	want, err := EncodeBoundedWorkflowOperationGrantEventV2(e)
	if err != nil || !bytes.Equal(want, raw) {
		return BoundedWorkflowOperationGrantEventV2{}, ErrBoundedWorkflowOperationGrantV2
	}
	return e, nil
}
func NewBoundedWorkflowOperationGrantEventV2(g BoundedWorkflowOperationGrantV2, head WorkerDecisionHandoffHeadV1, at time.Time, consume *BoundedWorkflowOperationConsumptionV2, revoke *BoundedWorkflowOperationRevocationV2) (BoundedWorkflowOperationGrantEventV2, error) {
	d, err := g.Digest()
	if err != nil || head.Sequence >= BoundedWorkflowOperationGrantMaxEventsV2 || (consume == nil) == (revoke == nil) || at.Before(g.Scope.IssuedAt) {
		return BoundedWorkflowOperationGrantEventV2{}, ErrBoundedWorkflowOperationGrantV2
	}
	kind := BoundedWorkflowOperationGrantRevokeKindV1
	if consume != nil {
		kind = BoundedWorkflowOperationGrantConsumeKindV1
		if consume.validate(g) != nil || !at.Before(g.Scope.ExpiresAt) {
			return BoundedWorkflowOperationGrantEventV2{}, ErrBoundedWorkflowOperationGrantV2
		}
	}
	e := BoundedWorkflowOperationGrantEventV2{Version: BoundedWorkflowOperationGrantVersionV2, Sequence: head.Sequence + 1, PreviousHash: head.Hash, GrantDigest: d, Kind: kind, OccurredAt: at, Consumption: consume, Revocation: revoke}
	e.EventHash, err = boundedGrantEventHashV2(e)
	if err != nil {
		return BoundedWorkflowOperationGrantEventV2{}, err
	}
	if _, err = EncodeBoundedWorkflowOperationGrantEventV2(e); err != nil {
		return BoundedWorkflowOperationGrantEventV2{}, err
	}
	return e, nil
}

type BoundedWorkflowOperationGrantSnapshotV2 struct {
	GrantDigest string
	Head        WorkerDecisionHandoffHeadV1
	Consumed    []BoundedWorkflowOperationGrantEventV2
	Revoked     *BoundedWorkflowOperationGrantEventV2
}

// ProjectBoundedWorkflowOperationGrantV2 只复核历史事实，撤销后无任何后续消耗；第二槽须引用精确第一消耗及实际 Writer。
func ProjectBoundedWorkflowOperationGrantV2(g BoundedWorkflowOperationGrantV2, events []BoundedWorkflowOperationGrantEventV2) (BoundedWorkflowOperationGrantSnapshotV2, error) {
	var empty BoundedWorkflowOperationGrantSnapshotV2
	d, err := g.Digest()
	if err != nil || len(events) > BoundedWorkflowOperationGrantMaxEventsV2 {
		return empty, ErrBoundedWorkflowOperationGrantV2
	}
	s := BoundedWorkflowOperationGrantSnapshotV2{GrantDigest: d, Head: WorkerDecisionHandoffHeadV1{Hash: GenesisHash}}
	last := g.Scope.IssuedAt
	for _, e := range events {
		if _, err := EncodeBoundedWorkflowOperationGrantEventV2(e); err != nil || e.GrantDigest != d || e.Sequence != s.Head.Sequence+1 || e.PreviousHash != s.Head.Hash || e.OccurredAt.Before(last) || s.Revoked != nil {
			return empty, ErrBoundedWorkflowOperationGrantV2
		}
		switch e.Kind {
		case BoundedWorkflowOperationGrantConsumeKindV1:
			v := e.Consumption
			if v == nil || v.validate(g) != nil || !e.OccurredAt.Before(g.Scope.ExpiresAt) || v.SlotIndex != len(s.Consumed)+1 || len(s.Consumed) >= 2 {
				return empty, ErrBoundedWorkflowOperationGrantV2
			}
			if v.SlotIndex == 2 {
				first := s.Consumed[0]
				a, p := first.Consumption.Request.Ask, v.PriorWriter
				cd, err := first.Consumption.Digest()
				if err != nil || p == nil || p.GrantEventHash != first.EventHash || p.GrantEventSequence != first.Sequence || p.ConsumptionDigest != cd ||
					v.Pin != first.Consumption.Pin || v.Request.Ask.ExecutionDigest != a.ExecutionDigest || p.WriterRunID != a.RunID || p.WriterOperationID != a.OperationID || p.ClaimEventHash != a.ClaimEventHash ||
					p.WriterAskEventHash != first.Consumption.Request.WorkflowHead.Hash || p.ApprovalGranted.Sequence <= a.RunHead.Sequence {
					return empty, ErrBoundedWorkflowOperationGrantV2
				}
			}
			s.Consumed = append(s.Consumed, e)
		case BoundedWorkflowOperationGrantRevokeKindV1:
			if e.Revocation == nil || e.Revocation.UserDecisionID == g.UserDecisionID || e.Revocation.UserDecisionProofSHA256 == g.UserDecisionProofSHA256 {
				return empty, ErrBoundedWorkflowOperationGrantV2
			}
			copy := e
			s.Revoked = &copy
		default:
			return empty, ErrBoundedWorkflowOperationGrantV2
		}
		last = e.OccurredAt
		s.Head = WorkerDecisionHandoffHeadV1{Sequence: e.Sequence, Hash: e.EventHash}
	}
	return s, nil
}
