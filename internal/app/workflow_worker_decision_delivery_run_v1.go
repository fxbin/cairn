// [INPUT]: 新 schema5 实际已领取角色、冻结定义/原 Host、完整实际 Journal。
// [OUTPUT]: 专属 RunLink、真实全波绑定、发送前唯一 Dispatch、独立传输及原 Ask/根终态证据。
// [POS]: 复用原真实 Core/Boot；不投影为旧 V2，不批准工具、不执行尾链、不恢复。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"time"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/cairn/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
	"github.com/fxbin/cairn/internal/ports"
	"github.com/fxbin/cairn/internal/runtime/artifact"
)

type decisionDeliveryWaveV1 struct {
	created       workflow.TaskParallelDecisionDeliveryCreatedPayloadV1
	definition    WorkflowDefinition
	dispatchReady chan struct{}
	dispatches    map[string]workflow.TaskParallelDecisionDeliveryDispatchRecordV1
	choice        WorkerDecisionDeliveryLaunchReviewV1
	handoff       []byte
}

type decisionDeliveryRunLinkV1 struct {
	Version              int                                   `json:"version"`
	PlanMode             string                                `json:"plan_mode"`
	WorkflowID           workflow.ID                           `json:"workflow_id"`
	TaskID               string                                `json:"task_id"`
	ExecutionDigest      string                                `json:"execution_digest"`
	LaunchReviewDigest   string                                `json:"launch_review_digest"`
	WorkspaceHash        string                                `json:"workspace_hash"`
	StateScopeHash       string                                `json:"state_scope_hash"`
	ProviderReviewDigest string                                `json:"provider_review_digest"`
	HostLaunchSHA256     string                                `json:"host_launch_sha256"`
	DefinitionSHA256     string                                `json:"definition_sha256"`
	GoalSequenceDigest   string                                `json:"goal_sequence_digest"`
	ReviewedPlanDigest   string                                `json:"reviewed_plan_digest"`
	ClaimEventHash       string                                `json:"claim_event_hash"`
	Claim                workflow.TaskParallelClaimV2          `json:"claim"`
	PromptSHA256         string                                `json:"prompt_sha256"`
	PromptBytes          int64                                 `json:"prompt_bytes"`
	Delivery             *workflow.WorkerDecisionDeliveryPinV1 `json:"delivery"`
}

// TaskParallelDecisionDeliveryPhysicalReceiptV1 是一次真实 HTTP 客户端观测及实际 Run 响应身份。
// 不含 URL、正文、密钥；不宣称服务端模型身份/内部并发或凭此签发执行权。
type TaskParallelDecisionDeliveryPhysicalReceiptV1 struct {
	Version           int                                                    `json:"version"`
	Dispatch          workflow.TaskParallelDecisionDeliveryDispatchPayloadV1 `json:"dispatch"`
	DispatchEventHash string                                                 `json:"dispatch_event_hash"`
	ResponseAnchor    workflow.RunAnchor                                     `json:"response_anchor"`
	Semantic          decisionDeliverySemanticV1                             `json:"semantic"`
	Physical          TaskParallelModelPilotPhysicalRequestV1                `json:"physical"`
}

func decisionDeliveryHeadV1(s *workflow.TaskParallelDecisionDeliverySnapshotV1) workflowsqlite.TaskParallelHeadV2 {
	return workflowsqlite.TaskParallelHeadV2{Sequence: s.HeadSeq, Hash: s.HeadHash}
}
func decisionDeliveryAnchorV1(e domain.Event) workflow.RunAnchor {
	return workflow.RunAnchor{Sequence: e.Seq, EventHash: e.EventHash}
}
func decisionDeliveryNodeV1(s *workflow.TaskParallelDecisionDeliverySnapshotV1, id string) (workflow.TaskParallelNodeV2, error) {
	if s != nil {
		for _, n := range s.Nodes {
			if n.ID == id {
				return n, nil
			}
		}
	}
	return workflow.TaskParallelNodeV2{}, ErrStateCorrupt
}
func appendDecisionDeliveryV1(ctx context.Context, store *workflowsqlite.Store, id workflow.ID, hash string, head workflowsqlite.TaskParallelHeadV2, body []byte, kind workflow.EventType, payload any) (workflow.Event, error) {
	raw, e := canonicaljson.Marshal(payload)
	if e != nil {
		return workflow.Event{}, e
	}
	r, e := store.AppendTaskParallelDecisionDeliveryV1(ctx, head, workflow.EventDraft{WorkflowID: id, WorkspaceHash: hash, Type: kind, OccurredAt: time.Now().UTC(), Payload: raw}, domain.NewID("wfe"), body)
	if e != nil {
		return r.Attempted, e
	}
	if !r.Confirmed || r.ReadbackHead != (workflowsqlite.TaskParallelHeadV2{Sequence: r.Attempted.Seq, Hash: r.Attempted.EventHash}) {
		return r.Attempted, workflowsqlite.ErrTaskParallelCommitUnconfirmedV2
	}
	return r.Attempted, nil
}

func (w *taskParallelWaveV2) deliveryReadV1(ctx context.Context) (workflowsqlite.TaskParallelDecisionDeliveryReadV1, error) {
	var zero workflowsqlite.TaskParallelDecisionDeliveryReadV1
	if w.delivery == nil || w.second != nil || w.pilot != nil || !workflow.IsTaskParallelDecisionDeliveryWorkflowIDV1(w.id) {
		return zero, ErrTaskConflict
	}
	r, e := w.store.ReadTaskParallelDecisionDeliveryV1(ctx, w.id, w.body)
	if e != nil || r.Snapshot == nil || r.Snapshot.WorkflowID != w.id || r.Snapshot.WorkspaceHash != w.hash ||
		!reflect.DeepEqual(r.Snapshot.Created, w.delivery.created) {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	return r, nil
}

// 私有桥使用真实新模式 Store/Journal；不构造旧 V2 快照，也不作为通用借锁入口。
func (p *taskParallelRunV2) deliveryRoleV1() bool {
	if !workerDecisionDeliveryPlatformSupportedV1() {
		return false
	}
	w := p.wave
	return w != nil && w.delivery != nil && w.second == nil && w.pilot == nil && w.target == nil && len(w.planBody) == 0 &&
		workflow.IsTaskParallelDecisionDeliveryWorkflowIDV1(w.id) && p.node.Claim != nil && p.node.Claim.Allowance == 1 &&
		(decisionDeliveryRootRoleV1(p.node.ID) || p.node.ID == "worker") && p.approve == nil && p.secondApprove == nil && p.plan == nil
}

func decisionDeliveryReadJournalV1(ctx context.Context, stateDir, hash string, id domain.RunID) ([]domain.Event, error) {
	j, e := openReadOnlyJournalContext(ctx, stateDir, hash)
	if e != nil {
		return nil, e
	}
	events, e := j.Load(ctx, id)
	return events, errors.Join(e, j.Close())
}

// 根任务只来自原冻结定义；Writer 必须复核两条实际独立根、原输出与 schema5 的精确 D2。
func decisionDeliveryPromptV1(ctx context.Context, stateDir string, s *workflow.TaskParallelDecisionDeliverySnapshotV1, def WorkflowDefinition, step string, ledger []workflow.Event, definitionJSON []byte) (string, *workflow.WorkerDecisionDeliveryPinV1, error) {
	if s == nil || len(def.Nodes) != 6 || len(s.Nodes) != 6 || def.ValidateTaskParallelV2() != nil {
		return "", nil, ErrStateCorrupt
	}
	switch step {
	case "research-a":
		return def.Nodes[0].Prompt, nil, nil
	case "research-b":
		return def.Nodes[1].Prompt, nil, nil
	case "worker":
	default:
		return "", nil, ErrTaskConflict
	}
	var refs []workflow.Dependency
	var outputs []workflowRunOutput
	for _, id := range []string{"research-a", "research-b"} {
		n, e := decisionDeliveryNodeV1(s, id)
		if e != nil || n.Claim == nil || n.RunHead == nil || n.Output == nil || n.State != workflow.TaskParallelSucceededV2 {
			return "", nil, errors.Join(ErrTaskUnverified, e)
		}
		events, e := decisionDeliveryReadJournalV1(ctx, stateDir, s.WorkspaceHash, n.Claim.RunID)
		if e != nil {
			return "", nil, e
		}
		prompt, _, e := decisionDeliveryPromptV1(ctx, stateDir, s, def, id, nil, nil)
		if e != nil {
			return "", nil, e
		}
		run, e := readDecisionDeliveryRunV1(ctx, stateDir, s, n, prompt, nil, events)
		if e != nil {
			return "", nil, e
		}
		output, e := verifyTaskParallelRootOutputV2(stateDir, s.WorkspaceHash, run, events, *n.Output)
		if e != nil || decisionDeliveryRootAnswerV1(id, []byte(output.Response)) != nil || output.Truncated {
			return "", nil, errors.Join(ErrTaskUnverified, e)
		}
		ob, ok := s.RootReceipts[id]
		if !ok || ob.RunHead != *n.RunHead || ob.OutputTextSHA256 != taskParallelEvidenceDigestV2([]byte(output.Response)) || ob.OutputTextBytes != int64(len(output.Response)) {
			return "", nil, ErrTaskUnverified
		}
		if _, e = readDecisionDeliveryPhysicalV1(stateDir, s, n, events, ob.PhysicalReceiptRef, ob.ResponseAnchor); e != nil {
			return "", nil, e
		}
		refs = append(refs, workflow.Dependency{StepID: id, Attempt: 1, Output: workflow.StepIO{Ref: n.Output.SHA256, SHA: n.Output.SHA256}})
		outputs = append(outputs, output)
	}
	base := workflowAgentPrompt(def.Nodes[2].Prompt, refs, outputs)
	source := s
	if s.HeadSeq != 11 {
		if s.HeadSeq < 11 || len(ledger) != int(s.HeadSeq) || len(definitionJSON) == 0 {
			return "", nil, ErrTaskConflict
		}
		prefix, err := workflow.ProjectTaskParallelDecisionDeliveryV1(ledger[:11], definitionJSON)
		if err != nil || prefix.HeadSeq != 11 || prefix.WorkflowID != s.WorkflowID || !reflect.DeepEqual(prefix.Created, s.Created) || !reflect.DeepEqual(prefix.Nodes[:2], s.Nodes[:2]) ||
			prefix.SupersessionEventHash != s.SupersessionEventHash {
			return "", nil, errors.Join(ErrTaskConflict, err)
		}
		source = prefix
	}
	prompt, pin, e := source.BuildWriterDeliveryV1(base)
	if e != nil || prompt == "" || len(prompt) > 32<<10 || string(contract.Redact([]byte(prompt))) != prompt {
		return "", nil, errors.Join(ErrVerifierTarget, e)
	}
	if s.Delivery != nil && *s.Delivery != pin {
		return "", nil, ErrTaskConflict
	}
	return prompt, &pin, nil
}

func decisionDeliveryReferenceV1(s *workflow.TaskParallelDecisionDeliverySnapshotV1, n workflow.TaskParallelNodeV2, prompt string, pin *workflow.WorkerDecisionDeliveryPinV1) (decisionDeliveryRunLinkV1, error) {
	var zero decisionDeliveryRunLinkV1
	if s == nil || n.Claim == nil || n.Claim.Allowance != 1 || n.Claim.Attempt != 1 || n.Claim.StepID != n.ID ||
		prompt == "" || !workflow.IsTaskParallelDecisionDeliveryWorkflowIDV1(s.WorkflowID) ||
		(decisionDeliveryRootRoleV1(n.ID) && (pin != nil)) || (n.ID == "worker" && (pin == nil || s.Delivery == nil || *pin != *s.Delivery || pin.PromptSHA256 != taskParallelEvidenceDigestV2([]byte(prompt)))) ||
		(!decisionDeliveryRootRoleV1(n.ID) && n.ID != "worker") {
		return zero, ErrTaskConflict
	}
	return decisionDeliveryRunLinkV1{Version: 1, PlanMode: workflow.TaskParallelDecisionDeliveryModeV1, WorkflowID: s.WorkflowID, TaskID: s.Created.TaskID, ExecutionDigest: s.Created.ExecutionDigest, LaunchReviewDigest: s.Created.LaunchReviewDigest, WorkspaceHash: s.WorkspaceHash, StateScopeHash: s.Created.Delivery.StateScopeHash, ProviderReviewDigest: s.Created.Delivery.ProviderReviewDigest, HostLaunchSHA256: s.Created.HostLaunch.LaunchSHA256, DefinitionSHA256: s.Created.Definition.Artifact.SHA256, GoalSequenceDigest: s.Created.GoalSequenceDigest, ReviewedPlanDigest: s.Created.ReviewedPlanDigest, ClaimEventHash: n.ClaimEventHash, Claim: *n.Claim, PromptSHA256: taskParallelEvidenceDigestV2([]byte(prompt)), PromptBytes: int64(len(prompt)), Delivery: pin}, nil
}

// 冷读把每个已领取角色的派发正文摘要重新锚定原实际 RunLink；
// 未到派发阶段仍允许读取已持久化的绑定。
func requireDecisionDeliveryDispatchPromptV1(s *workflow.TaskParallelDecisionDeliverySnapshotV1, step string, link decisionDeliveryRunLinkV1) error {
	if dispatch, ok := s.Dispatches[step]; ok && (dispatch.Payload.UserPromptSHA256 != link.PromptSHA256 || dispatch.Payload.UserPromptBytes != link.PromptBytes) {
		return ErrStateCorrupt
	}
	return nil
}

func readDecisionDeliveryRunV1(ctx context.Context, stateDir string, s *workflow.TaskParallelDecisionDeliverySnapshotV1, n workflow.TaskParallelNodeV2, prompt string, pin *workflow.WorkerDecisionDeliveryPinV1, events []domain.Event) (domain.RunProjection, error) {
	var zero domain.RunProjection
	if ctx.Err() != nil {
		return zero, ctx.Err()
	}
	link, e := decisionDeliveryReferenceV1(s, n, prompt, pin)
	if e != nil || len(events) == 0 {
		return zero, errors.Join(ErrWorkflowAttemptUnconfirmed, e)
	}
	run, e := domain.Replay(events)
	first := events[0]
	if e != nil || first.Type != domain.EventRunCreated || first.EventID != n.Claim.CreationEventID || first.Seq != 1 ||
		run.ID != n.Claim.RunID || run.Task != prompt || run.WorkspaceHash != s.WorkspaceHash || taskParallelEvidenceDigestV2([]byte(run.Workspace)) != s.WorkspaceHash ||
		run.ConfigFingerprint != n.Claim.ConfigFingerprint || run.SessionID != n.Claim.SessionID || run.ParentRunID != "" || run.PrevRunID != "" || run.ForkSource != nil || run.LastMutationSeq != 0 {
		return zero, errors.Join(ErrStateCorrupt, e)
	}
	if n.CreationAnchor == nil {
		if n.State != workflow.TaskParallelClaimedV2 || len(events) != 1 {
			return zero, ErrStateCorrupt
		}
	} else if *n.CreationAnchor != decisionDeliveryAnchorV1(first) {
		return zero, ErrStateCorrupt
	}
	var created struct {
		TaskRef      *contract.Ref   `json:"task_ref"`
		Limit        *uint64         `json:"workflow_max_model_requests"`
		Prior        json.RawMessage `json:"prior_context_ref"`
		Instructions json.RawMessage `json:"project_instructions_ref"`
	}
	if json.Unmarshal(first.Payload, &created) != nil || created.TaskRef == nil || created.Limit == nil || *created.Limit != 1 ||
		len(created.Prior) != 0 || len(created.Instructions) != 0 || created.TaskRef.MediaType != taskParallelDecisionDeliveryRunMediaTypeV1 || created.TaskRef.TruncatedPreview != "" {
		return zero, ErrStateCorrupt
	}
	ab := artifact.Store{Root: manifestArtifactRoot(stateDir, s.WorkspaceHash)}
	want, e := canonicaljson.Marshal(link)
	raw, e2 := ab.OpenBounded(*created.TaskRef, 64<<10)
	if e != nil || e2 != nil || !bytes.Equal(want, raw) {
		return zero, ErrStateCorrupt
	}
	if e = requireDecisionDeliveryDispatchPromptV1(s, n.ID, link); e != nil {
		return zero, e
	}
	if e = checkRunArtifactReferences(events, stateDir, s.WorkspaceHash); e != nil {
		return zero, e
	}
	frozenRaw, e := readFrozenRunConfig(events, stateDir, s.WorkspaceHash)
	var frozen contract.FrozenRunConfig
	if e != nil || json.Unmarshal(frozenRaw, &frozen) != nil || frozen.ConfigFingerprint != run.ConfigFingerprint {
		return zero, errors.Join(ErrStateCorrupt, e)
	}
	if decisionDeliveryRootRoleV1(n.ID) {
		if frozen.Projection.Preset != config.PresetReadOnly || frozen.Projection.Policy.Write != "deny" || frozen.Projection.Policy.Exec != "deny" {
			return zero, ErrStateCorrupt
		}
	} else if frozen.Projection.Preset != config.PresetCoding || frozen.Projection.Policy.Write != "ask" || frozen.Projection.Policy.Exec != "ask" {
		return zero, ErrStateCorrupt
	}
	if frozen.Projection.Verification.Commands != 0 {
		return zero, ErrStateCorrupt
	}
	count := 0
	for _, ev := range events {
		switch ev.Type {
		case domain.EventModelRequestStarted:
			count++
		case domain.EventApprovalGranted, domain.EventApprovalDenied, domain.EventOperationStarted, domain.EventOperationSucceeded, domain.EventOperationFailed, domain.EventOperationReconciled, domain.EventVerificationCommandProposed, domain.EventSubagentDelegated, domain.EventSteeringInputSubmitted, domain.EventSteeringInputConsumed, domain.EventContextPinAdded, domain.EventContextCompacted:
			return zero, ErrTaskUnverified
		case domain.EventToolCallProposed, domain.EventApprovalRequested:
			if decisionDeliveryRootRoleV1(n.ID) {
				return zero, ErrTaskUnverified
			}
		}
	}
	if count > 1 {
		return zero, ErrTaskUnverified
	}
	return run, nil
}

func (w *taskParallelWaveV2) deliveryOwnerV1(ctx context.Context, s *workflow.TaskParallelDecisionDeliverySnapshotV1, n workflow.TaskParallelNodeV2) error {
	if n.Claim == nil {
		return ErrTaskConflict
	}
	owner, e := w.store.ReadTaskParallelDecisionDeliveryRunOwnerV1(ctx, w.hash, n.Claim.RunID, w.body)
	if e != nil || owner.WorkflowID != w.id || owner.WorkspaceHash != w.hash || owner.Head != decisionDeliveryHeadV1(s) ||
		!reflect.DeepEqual(owner.Created, s.Created) || !reflect.DeepEqual(owner.Node, n) {
		return errors.Join(ErrStateCorrupt, e)
	}
	return nil
}

// 下列 Locked 边界复用原 wave mutex；不在等待另一角色时占锁。
func (p *taskParallelRunV2) deliveryValidateActiveLockedV1(ctx context.Context, boot *Boot, active []domain.RunProjection) error {
	w := p.wave
	r, e := w.deliveryReadV1(ctx)
	if e != nil {
		return e
	}
	for _, run := range active {
		other := w.members[run.ID]
		if other == nil || other == p {
			return ErrActiveRun
		}
		n, e := decisionDeliveryNodeV1(r.Snapshot, other.node.ID)
		if e != nil || n.Claim == nil || n.Claim.RunID != run.ID || n.ClaimEventHash != p.node.ClaimEventHash {
			return errors.Join(ErrActiveRun, e)
		}
		if e = w.deliveryOwnerV1(ctx, r.Snapshot, n); e != nil {
			return e
		}
		events, e := boot.Journal.Load(ctx, run.ID)
		if e != nil {
			return e
		}
		if _, e = readDecisionDeliveryRunV1(ctx, w.scope.StateDir, r.Snapshot, n, other.prompt, r.Snapshot.Delivery, events); e != nil {
			return e
		}
	}
	return nil
}
func (p *taskParallelRunV2) deliveryStoreLinkLockedV1(ctx context.Context, boot *Boot) (contract.Ref, error) {
	w := p.wave
	r, e := w.deliveryReadV1(ctx)
	if e != nil {
		return contract.Ref{}, e
	}
	n, e := decisionDeliveryNodeV1(r.Snapshot, p.node.ID)
	if e != nil || !reflect.DeepEqual(n, p.node) || n.State != workflow.TaskParallelClaimedV2 {
		return contract.Ref{}, errors.Join(ErrTaskConflict, e)
	}
	if e = w.deliveryOwnerV1(ctx, r.Snapshot, n); e != nil {
		return contract.Ref{}, e
	}
	if e = requireWorkflowVerificationVersion(boot, n.ClaimObservation); e != nil {
		return contract.Ref{}, e
	}
	prompt, pin, e := decisionDeliveryPromptV1(ctx, w.scope.StateDir, r.Snapshot, w.delivery.definition, n.ID, r.Events, w.body)
	if e != nil || prompt != p.prompt {
		return contract.Ref{}, errors.Join(ErrTaskConflict, e)
	}
	link, e := decisionDeliveryReferenceV1(r.Snapshot, n, prompt, pin)
	if e != nil {
		return contract.Ref{}, e
	}
	raw, e := canonicaljson.Marshal(link)
	if e != nil {
		return contract.Ref{}, e
	}
	if !bytes.Equal(contract.RedactJSON(raw), raw) {
		return contract.Ref{}, ErrStateCorrupt
	}
	ref, e := boot.Artifacts.Put(raw, "application/json")
	ref.MediaType = taskParallelDecisionDeliveryRunMediaTypeV1
	ref.TruncatedPreview = ""
	return ref, e
}
func (p *taskParallelRunV2) deliveryBindCreatedLockedV1(ctx context.Context, boot *Boot, first domain.Event) error {
	w := p.wave
	r, e := w.deliveryReadV1(ctx)
	if e != nil {
		return e
	}
	n, e := decisionDeliveryNodeV1(r.Snapshot, p.node.ID)
	if e != nil || !reflect.DeepEqual(n, p.node) || n.State != workflow.TaskParallelClaimedV2 {
		return errors.Join(ErrTaskConflict, e)
	}
	if e = w.deliveryOwnerV1(ctx, r.Snapshot, n); e != nil {
		return e
	}
	events, e := boot.Journal.Load(ctx, n.Claim.RunID)
	if e != nil || len(events) != 1 || events[0].EventHash != first.EventHash {
		return errors.Join(ErrTaskUnverified, e)
	}
	if _, e = readDecisionDeliveryRunV1(ctx, w.scope.StateDir, r.Snapshot, n, p.prompt, r.Snapshot.Delivery, events); e != nil {
		return e
	}
	if e = requireWorkflowVerificationVersion(boot, n.ClaimObservation); e != nil {
		return e
	}
	payload := workflow.TaskParallelDecisionDeliveryBoundPayloadV1{TaskParallelBoundPayloadV2: workflow.TaskParallelBoundPayloadV2{ClaimEventHash: n.ClaimEventHash, StepID: n.ID, Attempt: 1, RunID: n.Claim.RunID, CreationEventID: n.Claim.CreationEventID, SessionID: n.Claim.SessionID, WorkspaceHash: w.hash, ConfigFingerprint: n.Claim.ConfigFingerprint, CreationAnchor: decisionDeliveryAnchorV1(first)}, ExecutionDigest: r.Snapshot.Created.ExecutionDigest}
	_, e = appendDecisionDeliveryV1(ctx, w.store, w.id, w.hash, decisionDeliveryHeadV1(r.Snapshot), w.body, workflow.TaskParallelDecisionDeliveryRunBoundV1, payload)
	return e
}

// 在真实派发边界再次核对当前原准备、Task/Goal、空白合成目录及唯一已审准入。
func (w *taskParallelWaveV2) deliveryScopeCurrentV1(ctx context.Context) error {
	if e := w.gate.check(ctx); e != nil {
		return e
	}
	d := w.delivery
	if d.choice.Digest != d.created.LaunchReviewDigest {
		return ErrTaskConflict
	}
	a, e := readWorkerDecisionDeliveryTaskV1(ctx, w.scope, TaskID(d.created.TaskID), d.handoff, d.choice.Provider, true)
	if e != nil || a.Review != d.choice.Prepared || a.WorkspaceHash != w.hash || a.Task.Revision != d.created.PreparedRevision+1 ||
		!bytes.Equal(a.DefinitionJSON, w.body) {
		return errors.Join(ErrTaskConflict, e)
	}
	v, e := decisionDeliveryLaunchFromPreparedV1(a, d.choice.Provider)
	if e != nil || v != d.choice {
		return errors.Join(ErrTaskConflict, e)
	}
	return nil
}

// 原 actual ModelRequestStarted 已持久化；两根先完整确认 DispatchPinned 再发送各一次。
// 正常并发由独立传输真实观察；仅逻辑屏障不证明物理重叠。
func (p *taskParallelRunV2) deliveryPreSendV1(ctx context.Context, wire decisionDeliveryWireV1) error {
	w := p.wave
	e := func() error {
		w.mu.Lock()
		defer w.mu.Unlock()
		if !w.active || w.bound != len(w.members) || wire.UserPromptSHA256 != taskParallelEvidenceDigestV2([]byte(p.prompt)) || wire.UserPromptBytes != int64(len(p.prompt)) {
			return ErrTaskConflict
		}
		if e := w.deliveryScopeCurrentV1(ctx); e != nil {
			return e
		}
		r, e := w.deliveryReadV1(ctx)
		if e != nil {
			return e
		}
		n, e := decisionDeliveryNodeV1(r.Snapshot, p.node.ID)
		if e != nil || n.State != workflow.TaskParallelBoundV2 || n.Claim == nil || n.CreationAnchor == nil {
			return errors.Join(ErrTaskConflict, e)
		}
		if e = w.deliveryOwnerV1(ctx, r.Snapshot, n); e != nil {
			return e
		}
		events, e := decisionDeliveryReadJournalV1(ctx, w.scope.StateDir, w.hash, n.Claim.RunID)
		if e != nil {
			return e
		}
		if _, e = readDecisionDeliveryRunV1(ctx, w.scope.StateDir, r.Snapshot, n, p.prompt, r.Snapshot.Delivery, events); e != nil {
			return e
		}
		last := events[len(events)-1]
		if last.Type != domain.EventModelRequestStarted || last.TurnID == nil || last.AttemptID == nil {
			return ErrTaskConflict
		}
		var started struct {
			Model    string `json:"model"`
			Provider string `json:"provider"`
		}
		if json.Unmarshal(last.Payload, &started) != nil || started.Model != taskParallelModelPilotModelV1 || started.Provider != providerKindForProtocol(config.ProtocolAnthropicMessages) {
			return ErrTaskConflict
		}
		v := workflow.TaskParallelDecisionDeliveryDispatchPayloadV1{ExecutionDigest: r.Snapshot.Created.ExecutionDigest, StepID: n.ID, RunID: n.Claim.RunID, ClaimEventHash: n.ClaimEventHash, CreationAnchor: *n.CreationAnchor, ModelRequestStarted: decisionDeliveryAnchorV1(last), TurnID: *last.TurnID, AttemptID: *last.AttemptID, RequestOrdinal: 1, UserPromptSHA256: wire.UserPromptSHA256, UserPromptBytes: wire.UserPromptBytes, LogicalRequestSHA256: wire.LogicalRequestSHA256, LogicalRequestBytes: wire.LogicalRequestBytes, HTTPBodySHA256: wire.HTTPBodySHA256, HTTPBodyBytes: wire.HTTPBodyBytes}
		if _, ok := r.Snapshot.Dispatches[n.ID]; ok {
			return ErrTaskConflict
		}
		var ev workflow.Event
		e = w.gate.WithHostClaimGate(ctx, func() error {
			var x error
			ev, x = appendDecisionDeliveryV1(ctx, w.store, w.id, w.hash, decisionDeliveryHeadV1(r.Snapshot), w.body, workflow.TaskParallelDecisionDeliveryDispatchPinnedV1, v)
			return x
		})
		if e != nil {
			return e
		}
		w.delivery.dispatches[n.ID] = workflow.TaskParallelDecisionDeliveryDispatchRecordV1{Payload: v, EventHash: ev.EventHash}
		if len(w.delivery.dispatches) == len(w.members) {
			close(w.delivery.dispatchReady)
		}
		return nil
	}()
	if e != nil {
		return e
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-w.delivery.dispatchReady:
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	r, e := w.deliveryReadV1(ctx)
	if e != nil {
		return e
	}
	for id, v := range w.delivery.dispatches {
		if got, ok := r.Snapshot.Dispatches[id]; !ok || got != v {
			return ErrTaskConflict
		}
	}
	if !w.active || len(w.delivery.dispatches) != len(w.members) {
		return ErrTaskConflict
	}
	return w.deliveryScopeCurrentV1(ctx)
}

// 从真实 Journal 的同一 Turn/Attempt 验证实际语义。不信任 Provider 声称成功或未估算用量。
func decisionDeliveryResponseV1(s *workflow.TaskParallelDecisionDeliverySnapshotV1, n workflow.TaskParallelNodeV2, events []domain.Event) (decisionDeliverySemanticV1, workflow.RunAnchor, error) {
	var sem decisionDeliverySemanticV1
	var anchor workflow.RunAnchor
	pin, ok := s.Dispatches[n.ID]
	if !ok || n.Claim == nil || pin.Payload.RunID != n.Claim.RunID {
		return sem, anchor, ErrTaskUnverified
	}
	requests, responses := 0, 0
	for _, e := range events {
		switch e.Type {
		case domain.EventModelRequestStarted:
			requests++
			if decisionDeliveryAnchorV1(e) != pin.Payload.ModelRequestStarted || e.TurnID == nil || *e.TurnID != pin.Payload.TurnID || e.AttemptID == nil || *e.AttemptID != pin.Payload.AttemptID {
				return sem, anchor, ErrTaskUnverified
			}
		case domain.EventModelResponseFinished:
			responses++
			if e.TurnID == nil || *e.TurnID != pin.Payload.TurnID || e.AttemptID == nil || *e.AttemptID != pin.Payload.AttemptID {
				return sem, anchor, ErrTaskUnverified
			}
			var payload struct {
				Text              string           `json:"text"`
				ToolCalls         []ports.ToolCall `json:"tool_calls"`
				Usage             *ports.Usage     `json:"usage"`
				UsageEstimated    bool             `json:"usage_estimated"`
				StopReason        string           `json:"stop_reason"`
				ResponseRef       *contract.Ref    `json:"response_ref"`
				ProtocolBlocksRef *contract.Ref    `json:"protocol_blocks_ref"`
			}
			if json.Unmarshal(e.Payload, &payload) != nil || payload.Usage == nil || payload.UsageEstimated || payload.ProtocolBlocksRef != nil || payload.ResponseRef != nil ||
				payload.Usage.PromptTokens <= 0 || payload.Usage.CompletionTokens <= 0 || payload.Usage.CompletionTokens > taskParallelModelPilotMaxOutputV1 || payload.Usage.TotalTokens != payload.Usage.PromptTokens+payload.Usage.CompletionTokens {
				return sem, anchor, ErrTaskUnverified
			}
			sem = decisionDeliverySemanticV1{TextSHA256: taskParallelEvidenceDigestV2([]byte(payload.Text)), TextBytes: int64(len(payload.Text)), Usage: *payload.Usage, StopReason: payload.StopReason}
			if decisionDeliveryRootRoleV1(n.ID) {
				if len(payload.ToolCalls) != 0 || payload.StopReason != "end_turn" || decisionDeliveryRootAnswerV1(n.ID, []byte(payload.Text)) != nil {
					return sem, anchor, ErrTaskUnverified
				}
			} else {
				if len(payload.ToolCalls) != 1 || payload.StopReason != "tool_use" {
					return sem, anchor, ErrTaskUnverified
				}
				var err error
				sem.ArgumentsSHA256, sem.ArgumentsBytes, err = decisionDeliveryPatchV1(payload.ToolCalls[0], "fixture-result")
				if err != nil {
					return sem, anchor, err
				}
				sem.ToolID = payload.ToolCalls[0].ID
			}
			anchor = decisionDeliveryAnchorV1(e)
		}
	}
	if requests != 1 || responses != 1 || anchor.Sequence <= pin.Payload.ModelRequestStarted.Sequence {
		return sem, anchor, ErrTaskUnverified
	}
	return sem, anchor, nil
}

func readDecisionDeliveryPhysicalV1(stateDir string, s *workflow.TaskParallelDecisionDeliverySnapshotV1, n workflow.TaskParallelNodeV2, events []domain.Event, ref contract.Ref, response workflow.RunAnchor) (TaskParallelDecisionDeliveryPhysicalReceiptV1, error) {
	var r TaskParallelDecisionDeliveryPhysicalReceiptV1
	ab := artifact.Store{Root: manifestArtifactRoot(stateDir, s.WorkspaceHash)}
	raw, e := ab.OpenBounded(ref, 16<<10)
	if e != nil || ref.MediaType != "application/json" || ref.TruncatedPreview != "" || contract.DecodeToolArguments(raw, &r) != nil {
		return r, errors.Join(ErrTaskUnverified, e)
	}
	canonical, e := canonicaljson.Marshal(r)
	pin, ok := s.Dispatches[n.ID]
	sem, anchor, e2 := decisionDeliveryResponseV1(s, n, events)
	if e != nil || e2 != nil || !bytes.Equal(canonical, raw) || !ok || r.Version != 1 || r.Dispatch != pin.Payload || r.DispatchEventHash != pin.EventHash || r.ResponseAnchor != response || anchor != response || r.Semantic != sem ||
		r.Physical.Role != n.ID || r.Physical.Ordinal != 1 || !taskParallelPilotPhysicalSuccessV1(r.Physical) || r.Physical.BodySHA256 != pin.Payload.HTTPBodySHA256 || int64(r.Physical.BodyBytes) != pin.Payload.HTTPBodyBytes {
		return r, errors.Join(ErrTaskUnverified, e, e2)
	}
	if pin.Payload.ModelRequestStarted.Sequence > uint64(len(events)) || anchor.Sequence > uint64(len(events)) ||
		r.Physical.StartAt.Before(events[pin.Payload.ModelRequestStarted.Sequence-1].OccurredAt) ||
		r.Physical.EndAt.After(events[anchor.Sequence-1].OccurredAt) {
		return r, ErrTaskUnverified
	}
	return r, nil
}
func putDecisionDeliveryPhysicalV1(stateDir string, s *workflow.TaskParallelDecisionDeliverySnapshotV1, n workflow.TaskParallelNodeV2, events []domain.Event, provider *decisionDeliveryProviderV1, audit *taskParallelPilotAuditV1) (contract.Ref, workflow.RunAnchor, error) {
	var zero contract.Ref
	var anch workflow.RunAnchor
	pin, ok := s.Dispatches[n.ID]
	rows := taskParallelPilotRoleRowsV1(audit, n.ID)
	sem, anchor, e := decisionDeliveryResponseV1(s, n, events)
	if e != nil || !ok || provider == nil || provider.semantic != sem || len(rows) != 1 || rows[0].Ordinal != 1 || !taskParallelPilotPhysicalSuccessV1(rows[0]) ||
		rows[0].BodySHA256 != pin.Payload.HTTPBodySHA256 || int64(rows[0].BodyBytes) != pin.Payload.HTTPBodyBytes {
		return zero, anch, errors.Join(ErrTaskUnverified, e)
	}
	r := TaskParallelDecisionDeliveryPhysicalReceiptV1{Version: 1, Dispatch: pin.Payload, DispatchEventHash: pin.EventHash, ResponseAnchor: anchor, Semantic: sem, Physical: rows[0]}
	raw, e := canonicaljson.Marshal(r)
	if e != nil {
		return zero, anch, e
	}
	ab := artifact.Store{Root: manifestArtifactRoot(stateDir, s.WorkspaceHash)}
	ref, e := ab.Put(raw, "application/json")
	ref.TruncatedPreview = ""
	if e != nil {
		return zero, anch, e
	}
	if _, e = readDecisionDeliveryPhysicalV1(stateDir, s, n, events, ref, anchor); e != nil {
		return zero, anch, e
	}
	return ref, anchor, nil
}

func decisionDeliveryAskV1(s *workflow.TaskParallelDecisionDeliverySnapshotV1, n workflow.TaskParallelNodeV2, run domain.RunProjection, events []domain.Event, physical contract.Ref, response workflow.RunAnchor) (workflow.TaskParallelDecisionDeliveryWriterAskPayloadV1, error) {
	var result workflow.TaskParallelDecisionDeliveryWriterAskPayloadV1
	if n.ID != "worker" || n.Claim == nil || run.ID != n.Claim.RunID || run.Terminal() || run.PendingApproval == nil || run.PendingOperation != nil || run.LastMutationSeq != 0 {
		return result, ErrTaskUnverified
	}
	pin, ok := s.Dispatches[n.ID]
	sem, anchor, e := decisionDeliveryResponseV1(s, n, events)
	if e != nil || !ok || anchor != response {
		return result, errors.Join(ErrTaskUnverified, e)
	}
	op := run.PendingApproval.OperationID
	var proposed, policy, ask workflow.RunAnchor
	for _, ev := range events {
		switch ev.Type {
		case domain.EventToolCallProposed:
			var body struct {
				CallID    string          `json:"call_id"`
				Name      string          `json:"tool_name"`
				Arguments json.RawMessage `json:"arguments"`
			}
			if json.Unmarshal(ev.Payload, &body) != nil || ev.OperationID == nil || *ev.OperationID != op || proposed.Sequence != 0 || body.CallID != sem.ToolID {
				return result, ErrTaskUnverified
			}
			h, b, err := decisionDeliveryPatchV1(ports.ToolCall{ID: body.CallID, Name: body.Name, Arguments: body.Arguments}, "fixture-result")
			if err != nil || h != sem.ArgumentsSHA256 || b != sem.ArgumentsBytes {
				return result, ErrTaskUnverified
			}
			proposed = decisionDeliveryAnchorV1(ev)
		case domain.EventPolicyDecided:
			var body struct{ Effect, Fingerprint string }
			if json.Unmarshal(ev.Payload, &body) != nil || ev.OperationID == nil || *ev.OperationID != op || policy.Sequence != 0 || body.Effect != "ask" || body.Fingerprint != run.PendingApproval.Fingerprint {
				return result, ErrTaskUnverified
			}
			policy = decisionDeliveryAnchorV1(ev)
		case domain.EventApprovalRequested:
			var body struct{ Fingerprint string }
			if json.Unmarshal(ev.Payload, &body) != nil || ev.OperationID == nil || *ev.OperationID != op || ask.Sequence != 0 || body.Fingerprint != run.PendingApproval.Fingerprint {
				return result, ErrTaskUnverified
			}
			ask = decisionDeliveryAnchorV1(ev)
		}
	}
	last := decisionDeliveryAnchorV1(events[len(events)-1])
	if proposed.Sequence <= response.Sequence || policy.Sequence <= proposed.Sequence || ask.Sequence <= policy.Sequence || last != ask {
		return result, ErrTaskUnverified
	}
	return workflow.TaskParallelDecisionDeliveryWriterAskPayloadV1{ExecutionDigest: s.Created.ExecutionDigest, DispatchEventHash: pin.EventHash, RunID: n.Claim.RunID, ClaimEventHash: n.ClaimEventHash, RunHead: last, ResponseAnchor: response, Proposed: proposed, PolicyDecided: policy, ApprovalRequested: ask, PhysicalReceiptRef: physical, OperationID: op, ToolName: "apply_patch", Fingerprint: run.PendingApproval.Fingerprint, ArgumentsSHA256: sem.ArgumentsSHA256, ArgumentsBytes: sem.ArgumentsBytes}, nil
}

func (p *taskParallelRunV2) deliveryObserveV1(ctx context.Context, provider *decisionDeliveryProviderV1, audit *taskParallelPilotAuditV1, runErr error) error {
	w := p.wave
	w.mu.Lock()
	defer w.mu.Unlock()
	r, e := w.deliveryReadV1(ctx)
	if e != nil {
		return e
	}
	n, e := decisionDeliveryNodeV1(r.Snapshot, p.node.ID)
	if e != nil || n.Claim == nil || n.State != workflow.TaskParallelBoundV2 {
		return errors.Join(ErrTaskUnverified, e)
	}
	if e = w.deliveryOwnerV1(ctx, r.Snapshot, n); e != nil {
		return e
	}
	events, e := decisionDeliveryReadJournalV1(ctx, w.scope.StateDir, w.hash, n.Claim.RunID)
	if e != nil {
		return e
	}
	run, e := readDecisionDeliveryRunV1(ctx, w.scope.StateDir, r.Snapshot, n, p.prompt, r.Snapshot.Delivery, events)
	if e != nil {
		return e
	}
	ws, _, e := workspaceFor(w.scope.Workspace, w.scope.Config)
	if e != nil {
		return e
	}
	observation, e := ws.ObservationView(nil).Observation()
	if e != nil || observation != n.ClaimObservation || observation != r.Snapshot.RootObservation {
		return errors.Join(ErrVerifierTarget, e)
	}
	physical, response, e := putDecisionDeliveryPhysicalV1(w.scope.StateDir, r.Snapshot, n, events, provider, audit)
	if e != nil {
		return e
	}
	if decisionDeliveryRootRoleV1(n.ID) {
		if runErr != nil || run.State != domain.RunCompleted || !run.Terminal() || run.PendingApproval != nil || run.PendingOperation != nil || decisionDeliveryRootAnswerV1(n.ID, []byte(run.LastAssistantMessage)) != nil {
			return ErrTaskUnverified
		}
		observed, e := workflowObservedRunVersion(run, events)
		if e != nil || observed != observation {
			return errors.Join(ErrVerifierTarget, e)
		}
		raw, e := taskParallelOutputBytesV2(run, events, n.ID, nil)
		if e != nil {
			return e
		}
		ab := artifact.Store{Root: manifestArtifactRoot(w.scope.StateDir, w.hash)}
		ref, e := ab.Put(raw, "application/json")
		if e != nil {
			return e
		}
		ref.TruncatedPreview = ""
		if _, e = verifyTaskParallelRootOutputV2(w.scope.StateDir, w.hash, run, events, ref); e != nil {
			return e
		}
		value := workflow.TaskParallelDecisionDeliveryRootObservedPayloadV1{TaskParallelObservedPayloadV2: workflow.TaskParallelObservedPayloadV2{ClaimEventHash: n.ClaimEventHash, StepID: n.ID, Attempt: 1, RunID: n.Claim.RunID, State: workflow.StepSucceeded, RunHead: decisionDeliveryAnchorV1(events[len(events)-1]), ModelRequests: 1, Output: &ref, WorkspaceObservation: observed}, ExecutionDigest: r.Snapshot.Created.ExecutionDigest, DispatchEventHash: r.Snapshot.Dispatches[n.ID].EventHash, ResponseAnchor: response, PhysicalReceiptRef: physical, OutputTextSHA256: taskParallelEvidenceDigestV2([]byte(run.LastAssistantMessage)), OutputTextBytes: int64(len(run.LastAssistantMessage))}
		return w.gate.WithHostClaimGate(ctx, func() error {
			_, err := appendDecisionDeliveryV1(ctx, w.store, w.id, w.hash, decisionDeliveryHeadV1(r.Snapshot), w.body, workflow.TaskParallelDecisionDeliveryRootObservedV1, value)
			return err
		})
	}
	var pending *ports.WaitingApprovalError
	if !errors.As(runErr, &pending) || run.PendingApproval == nil || pending.RunID != run.ID || pending.OperationID != run.PendingApproval.OperationID || pending.Fingerprint != run.PendingApproval.Fingerprint {
		return ErrTaskUnverified
	}
	value, e := decisionDeliveryAskV1(r.Snapshot, n, run, events, physical, response)
	if e != nil {
		return e
	}
	return w.gate.WithHostClaimGate(ctx, func() error {
		_, err := appendDecisionDeliveryV1(ctx, w.store, w.id, w.hash, decisionDeliveryHeadV1(r.Snapshot), w.body, workflow.TaskParallelDecisionDeliveryWriterAskObservedV1, value)
		return err
	})
}
