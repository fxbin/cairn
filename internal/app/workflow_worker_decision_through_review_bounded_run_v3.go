// [INPUT]: 独立 schema7 实际 Store、真实 Run Journal/制品及同一 Host 租约。
// [OUTPUT]: 严格原子领取、派发、真实证据与待审查来源；按 Created 原审阅路由及生成上限校验，不放宽可见字节。
// [POS]: 不借旧工作流身份或通用恢复，不授予审批；观察只使用真实原日志。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/cairn/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
	"github.com/fxbin/cairn/internal/ports"
	"github.com/fxbin/cairn/internal/runtime/artifact"
)

const taskParallelDecisionThroughReviewBoundedRunMediaTypeV3 = "application/vnd.cairn.task-parallel-decision-through-review-bounded-run-v3+json"
const taskParallelDecisionThroughReviewBoundedProgramMediaTypeV3 = "application/vnd.cairn.task-parallel-decision-through-review-bounded-program-v3+json"

// 同一波专属内存桥只在原 Host、真实持锁期间有效，不作为权限或历史事实。
type decisionDeliveryThroughReviewBoundedWaveV3 struct {
	created       workflow.TaskParallelDecisionDeliveryCreatedPayloadV3
	definition    WorkflowDefinition
	choice        WorkerDecisionThroughReviewBoundedLaunchReviewV3
	handoff       []byte
	authorization *BoundedWorkflowGrantAuthorizationV2
	audit         *taskParallelPilotAuditV1
	providers     map[domain.RunID]*decisionDeliveryThroughReviewProviderV2
	dispatchReady chan struct{}
	dispatches    map[workflow.TaskParallelDecisionDeliveryDispatchKeyV3]workflow.TaskParallelDecisionDeliveryDispatchRecordV3
}

// 原冻结的两个不授权审批对象，实际 Ask 后仍必须分别取得明确答复。
func (w *decisionDeliveryThroughReviewBoundedWaveV3) approvalScopeDigest(step string) (string, error) {
	h, e := workflow.TaskParallelDecisionDeliveryApprovalScopeDigestV2(step)
	if e != nil {
		return "", e
	}
	switch step {
	case "worker":
		if h != w.choice.WriterApprovalScopeDigest || h != w.created.WriterApprovalScopeDigest {
			return "", ErrTaskConflict
		}
	case "program":
		if h != w.choice.ProgramApprovalScopeDigest || h != w.created.ProgramApprovalScopeDigest {
			return "", ErrTaskConflict
		}
	default:
		return "", ErrTaskConflict
	}
	return h, nil
}

// 专属实际 Run 创建制品，Program 再绑定原固定脚本。
type decisionThroughReviewBoundedRunLinkV3 struct {
	GrantPin             workflow.BoundedWorkflowOperationGrantPinV2 `json:"grant_pin"`
	Version              int                                         `json:"version"`
	PlanMode             string                                      `json:"plan_mode"`
	WorkflowID           workflow.ID                                 `json:"workflow_id"`
	TaskID               string                                      `json:"task_id"`
	ExecutionDigest      string                                      `json:"execution_digest"`
	LaunchReviewDigest   string                                      `json:"launch_review_digest"`
	WorkspaceHash        string                                      `json:"workspace_hash"`
	StateScopeHash       string                                      `json:"state_scope_hash"`
	ProviderReviewDigest string                                      `json:"provider_review_digest"`
	HostLaunchSHA256     string                                      `json:"host_launch_sha256"`
	DefinitionSHA256     string                                      `json:"definition_sha256"`
	GoalSequenceDigest   string                                      `json:"goal_sequence_digest"`
	ReviewedPlanDigest   string                                      `json:"reviewed_plan_digest"`
	ClaimEventHash       string                                      `json:"claim_event_hash"`
	Claim                workflow.TaskParallelClaimV2                `json:"claim"`
	PromptSHA256         string                                      `json:"prompt_sha256"`
	PromptBytes          int64                                       `json:"prompt_bytes"`
	Delivery             *workflow.WorkerDecisionDeliveryPinV3       `json:"delivery"`
}

type decisionThroughReviewBoundedProgramLinkV3 struct {
	Link   decisionThroughReviewBoundedRunLinkV3 `json:"link"`
	Script workflowScriptPlan                    `json:"script"`
}

// 唯一实际 HTTP 观测；请求及响应摘要绑定原 ordinal、实际模型事件与物理回执。
type TaskParallelDecisionThroughReviewBoundedPhysicalReceiptV3 struct {
	Version           int                                                    `json:"version"`
	Dispatch          workflow.TaskParallelDecisionDeliveryDispatchPayloadV3 `json:"dispatch"`
	DispatchEventHash string                                                 `json:"dispatch_event_hash"`
	ResponseAnchor    workflow.RunAnchor                                     `json:"response_anchor"`
	Semantic          decisionDeliverySemanticV1                             `json:"semantic"`
	Physical          TaskParallelModelPilotPhysicalRequestV1                `json:"physical"`
}

func decisionThroughReviewBoundedHeadV3(s *workflow.TaskParallelDecisionDeliverySnapshotV3) workflowsqlite.TaskParallelHeadV2 {
	return workflowsqlite.TaskParallelHeadV2{Sequence: s.HeadSeq, Hash: s.HeadHash}
}

// 从当前新账本读取真实角色，不另造旧投影。
func decisionThroughReviewBoundedNodeV3(s *workflow.TaskParallelDecisionDeliverySnapshotV3, id string) (workflow.TaskParallelNodeV2, error) {
	if s != nil {
		for _, n := range s.Nodes {
			if n.ID == id {
				return n, nil
			}
		}
	}
	return workflow.TaskParallelNodeV2{}, ErrStateCorrupt
}
func decisionThroughReviewBoundedDispatchKeyV3(step string, ordinal uint64) workflow.TaskParallelDecisionDeliveryDispatchKeyV3 {
	return workflow.TaskParallelDecisionDeliveryDispatchKeyV3{StepID: step, Ordinal: ordinal}
}

// 一次 CAS 的实际读回头必须精确等于尝试；未知永不补发。
func appendDecisionThroughReviewBoundedV3(ctx context.Context, store *workflowsqlite.Store, s *workflow.TaskParallelDecisionDeliverySnapshotV3, id workflow.ID, hash string, body []byte, kind workflow.EventType, value any) (workflow.Event, error) {
	raw, e := canonicaljson.Marshal(value)
	if e != nil {
		return workflow.Event{}, e
	}
	head := workflowsqlite.TaskParallelHeadV2{Sequence: 0, Hash: workflow.GenesisHash}
	if s != nil {
		head = decisionThroughReviewBoundedHeadV3(s)
	}
	r, e := store.AppendTaskParallelDecisionDeliveryV3(ctx, head, workflow.EventDraft{WorkflowID: id, WorkspaceHash: hash, Type: kind, OccurredAt: time.Now().UTC(), Payload: raw}, domain.NewID("wfe"), body)
	if e != nil {
		return r.Attempted, e
	}
	if !r.Confirmed || r.ReadbackHead != (workflowsqlite.TaskParallelHeadV2{Sequence: r.Attempted.Seq, Hash: r.Attempted.EventHash}) {
		return r.Attempted, workflowsqlite.ErrTaskParallelCommitUnconfirmedV2
	}
	return r.Attempted, nil
}

func (w *taskParallelWaveV2) deliveryBoundedReviewReadV3(ctx context.Context) (workflowsqlite.TaskParallelDecisionDeliveryReadV3, error) {
	var zero workflowsqlite.TaskParallelDecisionDeliveryReadV3
	if w.deliveryBoundedReview == nil || w.deliveryReview != nil || w.delivery != nil || w.second != nil || w.pilot != nil || !workflow.IsTaskParallelDecisionDeliveryWorkflowIDV3(w.id) {
		return zero, ErrTaskConflict
	}
	r, e := w.store.ReadTaskParallelDecisionDeliveryV3(ctx, w.id, w.body)
	if e != nil || r.Snapshot == nil || r.Snapshot.WorkflowID != w.id || r.Snapshot.WorkspaceHash != w.hash || !reflect.DeepEqual(r.Snapshot.Created, w.deliveryBoundedReview.created) {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	if _, e = decisionThroughReviewBoundedPinnedProviderV3(r.Snapshot, w.deliveryBoundedReview.choice.Provider); e != nil {
		return zero, e
	}
	return r, nil
}

func (p *taskParallelRunV2) deliveryBoundedReviewRoleV3() bool {
	w := p.wave
	if !decisionDeliveryThroughReviewPlatformSupportedV2() || w == nil || w.deliveryBoundedReview == nil || w.delivery != nil || w.second != nil || w.pilot != nil || w.target != nil || len(w.planBody) != 0 ||
		!workflow.IsTaskParallelDecisionDeliveryWorkflowIDV3(w.id) || p.node.Claim == nil || p.approve != nil || p.secondApprove != nil {
		return false
	}
	if p.node.ID == "program" {
		return p.node.Claim.Allowance == 0 && p.plan != nil && w.deliveryBoundedReview.authorization != nil
	}
	return decisionThroughReviewRoleAllowanceV2(p.node.ID) > 0 && p.node.Claim.Allowance == decisionThroughReviewRoleAllowanceV2(p.node.ID) && p.plan == nil && (p.node.ID != "worker" || w.deliveryBoundedReview.authorization != nil)
}

func (w *taskParallelWaveV2) deliveryBoundedReviewOwnerV3(ctx context.Context, s *workflow.TaskParallelDecisionDeliverySnapshotV3, n workflow.TaskParallelNodeV2) error {
	if n.Claim == nil {
		return ErrTaskConflict
	}
	owner, e := w.store.ReadTaskParallelDecisionDeliveryRunOwnerV3(ctx, w.hash, n.Claim.RunID, w.body)
	if e != nil || owner.WorkflowID != w.id || owner.WorkspaceHash != w.hash || owner.Head != decisionThroughReviewBoundedHeadV3(s) || !reflect.DeepEqual(owner.Created, s.Created) || !reflect.DeepEqual(owner.Node, n) {
		return errors.Join(ErrStateCorrupt, e)
	}
	return nil
}

// 复用冻结脚本的纯值构造；唯一 Program 没有模型请求。
func decisionThroughReviewBoundedScriptV3(s *workflow.TaskParallelDecisionDeliverySnapshotV3, def WorkflowDefinition, n workflow.TaskParallelNodeV2) (workflowScriptPlan, error) {
	if n.ID != "program" || n.Claim == nil || n.Claim.Allowance != 0 || def.Verification == nil || def.Verification.Digest != s.Created.AcceptanceDigest || n.ClaimObservation == "" {
		return workflowScriptPlan{}, ErrTaskConflict
	}
	a := def.Verification.Clone()
	p := workflowScriptPlan{Version: workflowScriptPlanVersion, Kind: workflowVerifyPlanKind, WorkflowID: string(s.WorkflowID), StepID: "program", Acceptance: &a, SubjectVersion: n.ClaimObservation}
	if calls, e := p.calls(); e != nil || len(calls) != 0 {
		return workflowScriptPlan{}, errors.Join(ErrTaskConflict, e)
	}
	return p, nil
}

func decisionThroughReviewBoundedReferenceV3(s *workflow.TaskParallelDecisionDeliverySnapshotV3, def WorkflowDefinition, n workflow.TaskParallelNodeV2, prompt string, pin *workflow.WorkerDecisionDeliveryPinV3) (any, string, error) {
	if n.Claim == nil || prompt == "" || len(prompt) > 64<<10 {
		return nil, "", ErrTaskConflict
	}
	if n.ID == "worker" {
		if pin == nil || s.Delivery == nil || *pin != *s.Delivery || pin.PromptSHA256 != taskParallelEvidenceDigestV2([]byte(prompt)) || pin.PromptBytes != int64(len(prompt)) {
			return nil, "", ErrTaskConflict
		}
	} else if pin != nil {
		return nil, "", ErrTaskConflict
	}
	l := decisionThroughReviewBoundedRunLinkV3{GrantPin: s.Created.GrantPin, Version: 3, PlanMode: workflow.TaskParallelDecisionDeliveryModeV3, WorkflowID: s.WorkflowID, TaskID: s.Created.TaskID, ExecutionDigest: s.Created.ExecutionDigest, LaunchReviewDigest: s.Created.LaunchReviewDigest, WorkspaceHash: s.WorkspaceHash, StateScopeHash: s.Created.Delivery.StateScopeHash, ProviderReviewDigest: s.Created.Delivery.ProviderReviewDigest, HostLaunchSHA256: s.Created.HostLaunch.LaunchSHA256, DefinitionSHA256: s.Created.Definition.Artifact.SHA256, GoalSequenceDigest: s.Created.GoalSequenceDigest, ReviewedPlanDigest: s.Created.ReviewedPlanDigest, ClaimEventHash: n.ClaimEventHash, Claim: *n.Claim, PromptSHA256: taskParallelEvidenceDigestV2([]byte(prompt)), PromptBytes: int64(len(prompt)), Delivery: pin}
	if n.ID == "program" {
		p, e := decisionThroughReviewBoundedScriptV3(s, def, n)
		if e != nil {
			return nil, "", e
		}
		return decisionThroughReviewBoundedProgramLinkV3{Link: l, Script: p}, taskParallelDecisionThroughReviewBoundedProgramMediaTypeV3, nil
	}
	return l, taskParallelDecisionThroughReviewBoundedRunMediaTypeV3, nil
}

// 专属已审 Provider 原值必须与新账本 Created 的完整审阅摘要及基准配置一致。
// 保留历史直连上限；高档只接受独立明确路由的原固定上限，不改变旧 codec。
func decisionThroughReviewBoundedPinnedProviderV3(s *workflow.TaskParallelDecisionDeliverySnapshotV3, review TaskParallelModelPilotProviderReviewV1) (int, error) {
	if s == nil || review.Version != 1 || review.Model != taskParallelModelPilotModelV1 || review.Protocol != config.ProtocolAnthropicMessages ||
		review.WorkspaceHash != s.WorkspaceHash || !validIssueDigest(review.WorkspaceHash) || review.ConfigFingerprint != s.Created.BaseConfigFingerprint ||
		!validIssueDigest(review.ConfigFingerprint) || !validIssueDigest(review.RequestProfileFingerprint) || !validIssueDigest(review.StateScopeSHA256) ||
		review.Digest != s.Created.Delivery.ProviderReviewDigest || review.ProbeRequestCap != taskParallelModelPilotProbeCapV1 || review.RootRequestCap != taskParallelModelPilotRootCapV1 {
		return 0, ErrTaskConflict
	}
	d, e := taskParallelModelPilotProviderDigestV1(review)
	if e != nil || !validIssueDigest(review.Digest) || d != review.Digest {
		return 0, ErrTaskConflict
	}
	switch review.Route {
	case TaskParallelModelPilotDirectV1:
		if review.MaxOutputTokens <= 0 || review.MaxOutputTokens > taskParallelModelPilotMaxOutputV1 {
			return 0, ErrTaskConflict
		}
	case TaskParallelDecisionThroughReviewDirectV2:
		if review.MaxOutputTokens != taskParallelDecisionThroughReviewMaxOutputV2 {
			return 0, ErrTaskConflict
		}
	default:
		return 0, ErrTaskConflict
	}
	return review.MaxOutputTokens, nil
}

// 原真实根、唯一实际 D2、已验证 Program/Writer 决定独立 Review 输入。
func decisionThroughReviewBoundedPromptV3(ctx context.Context, stateDir string, s *workflow.TaskParallelDecisionDeliverySnapshotV3, def WorkflowDefinition, step string, ledger []workflow.Event, body []byte, review TaskParallelModelPilotProviderReviewV1) (string, *workflow.WorkerDecisionDeliveryPinV3, error) {
	if s == nil || len(def.Nodes) != 6 || len(s.Nodes) != 6 || def.ValidateTaskParallelV2() != nil {
		return "", nil, ErrStateCorrupt
	}
	if _, e := decisionThroughReviewBoundedPinnedProviderV3(s, review); e != nil {
		return "", nil, e
	}
	switch step {
	case "research-a":
		return def.Nodes[0].Prompt, nil, nil
	case "research-b":
		return def.Nodes[1].Prompt, nil, nil
	case "program":
		return "工作流独立验证：program", nil, nil
	case "review":
		src, e := decisionThroughReviewBoundedSourcesV3(ctx, stateDir, s, def, ledger, body, review)
		if e != nil {
			return "", nil, e
		}
		p, e := decisionThroughReviewBoundedReviewerPromptV3(stateDir, s.WorkspaceHash, src)
		return p, nil, e
	case "worker":
	default:
		return "", nil, ErrTaskConflict
	}
	var refs []workflow.Dependency
	var outputs []workflowRunOutput
	for _, role := range []string{"research-a", "research-b"} {
		n, r, events, e := decisionThroughReviewBoundedCompletedV3(ctx, stateDir, s, def, role, ledger, body, review)
		if e != nil {
			return "", nil, e
		}
		out, e := verifyTaskParallelRootOutputV2(stateDir, s.WorkspaceHash, r, events, *n.Output)
		ob, ok := s.RootReceipts[role]
		if e != nil || !ok || decisionDeliveryRootAnswerV1(role, []byte(out.Response)) != nil || out.Truncated || ob.OutputTextSHA256 != taskParallelEvidenceDigestV2([]byte(out.Response)) || ob.OutputTextBytes != int64(len(out.Response)) {
			return "", nil, errors.Join(ErrTaskUnverified, e)
		}
		if _, e = readDecisionThroughReviewBoundedPhysicalV3(stateDir, s, n, events, 1, ob.PhysicalReceiptRef, ob.ResponseAnchor, review); e != nil {
			return "", nil, e
		}
		refs = append(refs, workflow.Dependency{StepID: role, Attempt: 1, Output: workflow.StepIO{Ref: n.Output.SHA256, SHA: n.Output.SHA256}})
		outputs = append(outputs, out)
	}
	if len(ledger) < 11 {
		return "", nil, ErrTaskConflict
	}
	prefix, e := workflow.ProjectTaskParallelDecisionDeliveryV3(ledger[:11], body)
	if e != nil {
		return "", nil, e
	}
	p, pin, e := prefix.BuildWriterDeliveryV3(workflowAgentPrompt(def.Nodes[2].Prompt, refs, outputs))
	if e != nil || s.Delivery != nil && pin != *s.Delivery {
		return "", nil, errors.Join(ErrTaskConflict, e)
	}
	return p, &pin, nil
}

// 此固定新模式只观察原有限工具/程序的 JSON 制品。未获准的旁路、外部化回复等
// 引用不进入该路径；相同完整引用只读一次，有界读取并核真实长度及递归键。
func decisionThroughReviewBoundedJournalRefsV3(store *artifact.Store, events []domain.Event) error {
	seen := map[contract.Ref]int64{}
	for _, ev := range events {
		if decisionThroughReviewBoundedJSONV3(ev.Payload) != nil {
			return ErrStateCorrupt
		}
		var p struct {
			Result       *contract.Ref   `json:"result_ref"`
			Plan         *contract.Ref   `json:"plan_ref"`
			Evidence     *contract.Ref   `json:"evidence_ref"`
			Prior        json.RawMessage `json:"prior_context_ref"`
			Instructions json.RawMessage `json:"project_instructions_ref"`
			Content      json.RawMessage `json:"content_ref"`
			Blocks       json.RawMessage `json:"protocol_blocks_ref"`
			Response     json.RawMessage `json:"response_ref"`
			Message      json.RawMessage `json:"message_ref"`
			Arguments    json.RawMessage `json:"arguments_ref"`
			Request      json.RawMessage `json:"request_ref"`
			Before       json.RawMessage `json:"planned_before_ref"`
		}
		if json.Unmarshal(ev.Payload, &p) != nil {
			return ErrStateCorrupt
		}
		for _, raw := range []json.RawMessage{p.Prior, p.Instructions, p.Content, p.Blocks, p.Response, p.Message, p.Arguments, p.Request, p.Before} {
			if len(raw) != 0 && string(raw) != "null" {
				return ErrStateCorrupt
			}
		}
		for _, item := range []struct {
			ref   *contract.Ref
			limit int64
		}{{p.Result, 16 << 10}, {p.Plan, 64 << 10}, {p.Evidence, 64 << 10}} {
			if item.ref == nil {
				continue
			}
			if item.ref.MediaType != "application/json" || item.ref.Bytes <= 0 || item.ref.Bytes > item.limit {
				return ErrStateCorrupt
			}
			if prior, ok := seen[*item.ref]; ok && prior <= item.limit {
				continue
			}
			if _, e := decisionThroughReviewBoundedReadArtifactV3(store, *item.ref, item.limit); e != nil {
				return e
			}
			seen[*item.ref] = item.limit
		}
	}
	return nil
}

// 实际 Journal、创建制品、角色额度、原消息及已存在派发的提示必须同源。
func readDecisionThroughReviewBoundedRunV3(ctx context.Context, stateDir string, s *workflow.TaskParallelDecisionDeliverySnapshotV3, def WorkflowDefinition, n workflow.TaskParallelNodeV2, prompt string, pin *workflow.WorkerDecisionDeliveryPinV3, events []domain.Event, review TaskParallelModelPilotProviderReviewV1) (domain.RunProjection, error) {
	var zero domain.RunProjection
	if ctx.Err() != nil {
		return zero, ctx.Err()
	}
	if _, e := decisionThroughReviewBoundedPinnedProviderV3(s, review); e != nil {
		return zero, e
	}
	want, media, e := decisionThroughReviewBoundedReferenceV3(s, def, n, prompt, pin)
	if e != nil || len(events) == 0 {
		return zero, errors.Join(ErrWorkflowAttemptUnconfirmed, e)
	}
	ab := artifact.Store{Root: manifestArtifactRoot(stateDir, s.WorkspaceHash)}
	if e = decisionThroughReviewBoundedJournalRefsV3(&ab, events); e != nil {
		return zero, e
	}
	run, e := domain.Replay(events)
	first := events[0]
	if e != nil || first.Type != domain.EventRunCreated || first.EventID != n.Claim.CreationEventID || first.Seq != 1 ||
		run.ID != n.Claim.RunID || run.Task != prompt || run.WorkspaceHash != s.WorkspaceHash || taskParallelEvidenceDigestV2([]byte(run.Workspace)) != s.WorkspaceHash ||
		run.ConfigFingerprint != n.Claim.ConfigFingerprint || run.SessionID != n.Claim.SessionID || run.ParentRunID != "" || run.PrevRunID != "" || run.ForkSource != nil ||
		n.ID != "worker" && run.LastMutationSeq != 0 || n.ID == "worker" && s.WriterApproval == nil && run.LastMutationSeq != 0 {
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
		ConfigRef    *contract.Ref   `json:"config_ref"`
		Limit        *uint64         `json:"workflow_max_model_requests"`
		Prior        json.RawMessage `json:"prior_context_ref"`
		Instructions json.RawMessage `json:"project_instructions_ref"`
	}
	if json.Unmarshal(first.Payload, &created) != nil || created.TaskRef == nil || created.ConfigRef == nil || created.ConfigRef.MediaType != "application/json" || n.Claim.Allowance == 0 && created.Limit != nil || n.Claim.Allowance != 0 && (created.Limit == nil || *created.Limit != n.Claim.Allowance) ||
		len(created.Prior) != 0 || len(created.Instructions) != 0 || created.TaskRef.MediaType != media || created.TaskRef.TruncatedPreview != "" {
		return zero, ErrStateCorrupt
	}
	raw, e := decisionThroughReviewBoundedReadArtifactV3(&ab, *created.TaskRef, 64<<10)
	expected, e2 := canonicaljson.Marshal(want)
	if e != nil || e2 != nil || !bytes.Equal(raw, expected) {
		return zero, ErrStateCorrupt
	}
	for ordinal := uint64(1); ordinal <= n.Claim.Allowance; ordinal++ {
		if d, ok := s.Dispatches[decisionThroughReviewBoundedDispatchKeyV3(n.ID, ordinal)]; ok && (d.Payload.UserPromptSHA256 != taskParallelEvidenceDigestV2([]byte(run.Task)) || d.Payload.UserPromptBytes != int64(len(run.Task))) {
			return zero, ErrStateCorrupt
		}
	}
	fr, e := decisionThroughReviewBoundedReadArtifactV3(&ab, *created.ConfigRef, 64<<10)
	var frozen contract.FrozenRunConfig
	if e != nil || contract.ValidateFrozenRunConfig(events, fr) != nil || json.Unmarshal(fr, &frozen) != nil || frozen.ConfigFingerprint != run.ConfigFingerprint {
		return zero, errors.Join(ErrStateCorrupt, e)
	}
	if decisionDeliveryRootRoleV1(n.ID) || n.ID == "review" {
		if frozen.Projection.Preset != config.PresetReadOnly || frozen.Projection.Policy.Write != "deny" || frozen.Projection.Policy.Exec != "deny" || frozen.Projection.Verification.Commands != 0 {
			return zero, ErrStateCorrupt
		}
	} else if frozen.Projection.Preset != config.PresetCoding || frozen.Projection.Policy.Write != "ask" || frozen.Projection.Policy.Exec != "ask" || n.ID == "worker" && frozen.Projection.Verification.Commands != 0 || n.ID == "program" && frozen.Projection.Verification.Commands != 1 {
		return zero, ErrStateCorrupt
	}
	count := uint64(0)
	boundedCount := 0
	for _, ev := range events {
		switch ev.Type {
		case domain.EventApprovalGranted:
			return zero, ErrTaskUnverified
		case domain.EventApprovalGrantedBoundedV1:
			boundedCount++
			if boundedCount != 1 || n.ID != "worker" && n.ID != "program" {
				return zero, ErrTaskUnverified
			}
		case domain.EventModelRequestStarted:
			count++
		case domain.EventSubagentDelegated, domain.EventSteeringInputSubmitted, domain.EventSteeringInputConsumed, domain.EventContextPinAdded, domain.EventContextCompacted, domain.EventOperationReconciled:
			return zero, ErrTaskUnverified
		case domain.EventToolCallProposed, domain.EventOperationStarted, domain.EventOperationSucceeded, domain.EventOperationFailed, domain.EventApprovalRequested, domain.EventApprovalDenied, domain.EventVerificationCommandProposed:
			if decisionDeliveryRootRoleV1(n.ID) {
				return zero, ErrTaskUnverified
			}
		}
	}
	if count > n.Claim.Allowance {
		return zero, ErrTaskUnverified
	}
	return run, nil
}

func decisionThroughReviewBoundedCompletedV3(ctx context.Context, stateDir string, s *workflow.TaskParallelDecisionDeliverySnapshotV3, def WorkflowDefinition, step string, ledger []workflow.Event, body []byte, review TaskParallelModelPilotProviderReviewV1) (workflow.TaskParallelNodeV2, domain.RunProjection, []domain.Event, error) {
	n, e := decisionThroughReviewBoundedNodeV3(s, step)
	var zero domain.RunProjection
	if e != nil || n.Claim == nil || n.CreationAnchor == nil || n.RunHead == nil || n.Output == nil || n.State != workflow.TaskParallelSucceededV2 {
		return n, zero, nil, errors.Join(ErrTaskUnverified, e)
	}
	events, e := decisionDeliveryReadJournalV1(ctx, stateDir, s.WorkspaceHash, n.Claim.RunID)
	if e != nil {
		return n, zero, nil, e
	}
	prompt, pin, e := decisionThroughReviewBoundedPromptV3(ctx, stateDir, s, def, step, ledger, body, review)
	if e != nil {
		return n, zero, nil, e
	}
	r, e := readDecisionThroughReviewBoundedRunV3(ctx, stateDir, s, def, n, prompt, pin, events, review)
	if e != nil || r.State != domain.RunCompleted || !r.Terminal() || decisionDeliveryAnchorV1(events[len(events)-1]) != *n.RunHead {
		return n, zero, nil, errors.Join(ErrTaskUnverified, e)
	}
	ver, e := workflowObservedRunVersion(r, events)
	if e != nil || ver != n.WorkspaceObservation {
		return n, zero, nil, errors.Join(ErrVerifierTarget, e)
	}
	if step != "review" {
		if _, e = verifyTaskParallelOutputV2(stateDir, s.WorkspaceHash, r, events, step, nil, *n.Output); e != nil {
			return n, zero, nil, e
		}
	}
	return n, r, events, nil
}

// 原共享 App 私有组装桥的新独立分流；不调用旧 codec。
func (p *taskParallelRunV2) deliveryBoundedReviewValidateActiveLockedV3(ctx context.Context, boot *Boot, active []domain.RunProjection) error {
	w := p.wave
	r, e := w.deliveryBoundedReviewReadV3(ctx)
	if e != nil {
		return e
	}
	for _, run := range active {
		other := w.members[run.ID]
		if other == nil || other == p {
			return ErrActiveRun
		}
		n, e := decisionThroughReviewBoundedNodeV3(r.Snapshot, other.node.ID)
		if e != nil || n.Claim == nil || n.Claim.RunID != run.ID || n.ClaimEventHash != p.node.ClaimEventHash {
			return errors.Join(ErrActiveRun, e)
		}
		if e = w.deliveryBoundedReviewOwnerV3(ctx, r.Snapshot, n); e != nil {
			return e
		}
		events, e := boot.Journal.Load(ctx, run.ID)
		if e != nil {
			return e
		}
		if _, e = readDecisionThroughReviewBoundedRunV3(ctx, w.scope.StateDir, r.Snapshot, w.deliveryBoundedReview.definition, n, other.prompt, nil, events, w.deliveryBoundedReview.choice.Provider); e != nil {
			return e
		}
	}
	return nil
}
func (p *taskParallelRunV2) deliveryBoundedReviewStoreLinkLockedV3(ctx context.Context, boot *Boot) (contract.Ref, error) {
	w := p.wave
	r, e := w.deliveryBoundedReviewReadV3(ctx)
	if e != nil {
		return contract.Ref{}, e
	}
	n, e := decisionThroughReviewBoundedNodeV3(r.Snapshot, p.node.ID)
	if e != nil || !reflect.DeepEqual(n, p.node) || n.State != workflow.TaskParallelClaimedV2 {
		return contract.Ref{}, errors.Join(ErrTaskConflict, e)
	}
	if e = w.deliveryBoundedReviewOwnerV3(ctx, r.Snapshot, n); e != nil {
		return contract.Ref{}, e
	}
	if e = requireWorkflowVerificationVersion(boot, n.ClaimObservation); e != nil {
		return contract.Ref{}, e
	}
	prompt, pin, e := decisionThroughReviewBoundedPromptV3(ctx, w.scope.StateDir, r.Snapshot, w.deliveryBoundedReview.definition, n.ID, r.Events, w.body, w.deliveryBoundedReview.choice.Provider)
	if e != nil || prompt != p.prompt {
		return contract.Ref{}, errors.Join(ErrTaskConflict, e)
	}
	link, media, e := decisionThroughReviewBoundedReferenceV3(r.Snapshot, w.deliveryBoundedReview.definition, n, prompt, pin)
	if e != nil {
		return contract.Ref{}, e
	}
	raw, e := canonicaljson.Marshal(link)
	if e != nil || !bytes.Equal(raw, contract.RedactJSON(raw)) {
		return contract.Ref{}, ErrStateCorrupt
	}
	ref, e := boot.Artifacts.Put(raw, "application/json")
	ref.MediaType, ref.TruncatedPreview = media, ""
	return ref, e
}
func (p *taskParallelRunV2) deliveryBoundedReviewBindCreatedLockedV3(ctx context.Context, boot *Boot, first domain.Event) error {
	w := p.wave
	r, e := w.deliveryBoundedReviewReadV3(ctx)
	if e != nil {
		return e
	}
	n, e := decisionThroughReviewBoundedNodeV3(r.Snapshot, p.node.ID)
	if e != nil || !reflect.DeepEqual(n, p.node) || n.State != workflow.TaskParallelClaimedV2 {
		return errors.Join(ErrTaskConflict, e)
	}
	if e = w.deliveryBoundedReviewOwnerV3(ctx, r.Snapshot, n); e != nil {
		return e
	}
	events, e := boot.Journal.Load(ctx, n.Claim.RunID)
	if e != nil || len(events) != 1 || events[0].EventHash != first.EventHash {
		return errors.Join(ErrTaskUnverified, e)
	}
	var pin *workflow.WorkerDecisionDeliveryPinV3
	if n.ID == "worker" {
		pin = r.Snapshot.Delivery
	}
	if _, e = readDecisionThroughReviewBoundedRunV3(ctx, w.scope.StateDir, r.Snapshot, w.deliveryBoundedReview.definition, n, p.prompt, pin, events, w.deliveryBoundedReview.choice.Provider); e != nil {
		return e
	}
	if e = requireWorkflowVerificationVersion(boot, n.ClaimObservation); e != nil {
		return e
	}
	payload := workflow.TaskParallelDecisionDeliveryBoundPayloadV3{TaskParallelBoundPayloadV2: workflow.TaskParallelBoundPayloadV2{ClaimEventHash: n.ClaimEventHash, StepID: n.ID, Attempt: 1, RunID: n.Claim.RunID, CreationEventID: n.Claim.CreationEventID, SessionID: n.Claim.SessionID, WorkspaceHash: w.hash, ConfigFingerprint: n.Claim.ConfigFingerprint, CreationAnchor: decisionDeliveryAnchorV1(first)}, ExecutionDigest: r.Snapshot.Created.ExecutionDigest}
	_, e = appendDecisionThroughReviewBoundedV3(ctx, w.store, r.Snapshot, w.id, w.hash, w.body, workflow.TaskParallelDecisionDeliveryRunBoundV3, payload)
	return e
}

// 当前作用域、原 Task/Goal/准入及物理目标必须持续等值；Writer 后不再要求原空白观察。
func (w *taskParallelWaveV2) deliveryBoundedReviewScopeCurrentV3(ctx context.Context, afterWrite bool) error {
	if e := w.gate.check(ctx); e != nil {
		return e
	}
	d := w.deliveryBoundedReview
	a, e := readWorkerDecisionDeliveryBoundedTaskV3(ctx, w.scope, TaskID(d.created.TaskID), d.handoff, d.choice.Provider, true, afterWrite)
	if e != nil || a.Review != d.choice.Prepared || a.WorkspaceHash != w.hash || a.Task.Revision != d.created.PreparedRevision+1 || !decisionThroughReviewBoundedTaskPinMatchesV3(a.Task, d.created.GrantPin) || !bytes.Equal(a.DefinitionJSON, w.body) {
		return errors.Join(ErrTaskConflict, e)
	}
	review, e := decisionThroughReviewBoundedLaunchFromPreparedV3(a, d.choice.Provider)
	if e != nil || review != d.choice || d.choice.Digest != d.created.LaunchReviewDigest {
		return errors.Join(ErrTaskConflict, e)
	}
	return nil
}

// 原实际响应必须对应本次 ordinal 的唯一请求/Turn/Attempt；不依赖任意文本识别。
func decisionThroughReviewBoundedResponseV3(s *workflow.TaskParallelDecisionDeliverySnapshotV3, n workflow.TaskParallelNodeV2, events []domain.Event, ordinal uint64, review TaskParallelModelPilotProviderReviewV1) (decisionDeliverySemanticV1, workflow.RunAnchor, error) {
	var sem decisionDeliverySemanticV1
	var anchor workflow.RunAnchor
	cap, e := decisionThroughReviewBoundedPinnedProviderV3(s, review)
	if e != nil || ordinal == 0 || ordinal > decisionThroughReviewRoleAllowanceV2(n.ID) {
		return sem, anchor, ErrTaskUnverified
	}
	pin, ok := s.Dispatches[decisionThroughReviewBoundedDispatchKeyV3(n.ID, ordinal)]
	if !ok || n.Claim == nil || pin.Payload.RunID != n.Claim.RunID {
		return sem, anchor, ErrTaskUnverified
	}
	started, responses := 0, 0
	for _, ev := range events {
		if ev.Type == domain.EventModelRequestStarted && ev.Seq == pin.Payload.ModelRequestStarted.Sequence {
			started++
			if decisionDeliveryAnchorV1(ev) != pin.Payload.ModelRequestStarted || ev.TurnID == nil || *ev.TurnID != pin.Payload.TurnID || ev.AttemptID == nil || *ev.AttemptID != pin.Payload.AttemptID {
				return sem, anchor, ErrTaskUnverified
			}
		}
		if ev.Type != domain.EventModelResponseFinished || ev.TurnID == nil || *ev.TurnID != pin.Payload.TurnID || ev.AttemptID == nil || *ev.AttemptID != pin.Payload.AttemptID {
			continue
		}
		responses++
		var p struct {
			Text              string           `json:"text"`
			ToolCalls         []ports.ToolCall `json:"tool_calls"`
			Usage             *ports.Usage     `json:"usage"`
			UsageEstimated    bool             `json:"usage_estimated"`
			StopReason        string           `json:"stop_reason"`
			ResponseRef       *contract.Ref    `json:"response_ref"`
			ProtocolBlocksRef *contract.Ref    `json:"protocol_blocks_ref"`
		}
		if decisionThroughReviewBoundedJSONV3(ev.Payload) != nil || json.Unmarshal(ev.Payload, &p) != nil || p.Usage == nil || p.UsageEstimated || p.ResponseRef != nil || p.ProtocolBlocksRef != nil || p.Usage.PromptTokens <= 0 || p.Usage.CompletionTokens <= 0 || p.Usage.CompletionTokens > cap || p.Usage.TotalTokens != p.Usage.PromptTokens+p.Usage.CompletionTokens ||
			len(p.Text) > 8192 || !utf8.ValidString(p.Text) || string(contract.Redact([]byte(p.Text))) != p.Text {
			return sem, anchor, ErrTaskUnverified
		}
		sem = decisionDeliverySemanticV1{TextSHA256: taskParallelEvidenceDigestV2([]byte(p.Text)), TextBytes: int64(len(p.Text)), Usage: *p.Usage, StopReason: p.StopReason}
		if decisionDeliveryRootRoleV1(n.ID) {
			if len(p.ToolCalls) != 0 || p.StopReason != "end_turn" || decisionDeliveryRootAnswerV1(n.ID, []byte(p.Text)) != nil {
				return sem, anchor, ErrTaskUnverified
			}
		} else if ordinal == 1 {
			if len(p.ToolCalls) != 1 || p.StopReason != "tool_use" || len(p.Text) > 1024 {
				return sem, anchor, ErrTaskUnverified
			}
			var e error
			c := p.ToolCalls[0]
			if n.ID == "worker" {
				sem.ArgumentsSHA256, sem.ArgumentsBytes, e = decisionDeliveryPatchV1(c, "fixture-result")
			} else if n.ID == "review" && c.Name == "read_file" && decisionThroughReviewToolIDV2(c.ID) {
				sem.ArgumentsSHA256, sem.ArgumentsBytes, e = decisionThroughReviewReadArgumentsV2(c.Arguments)
			} else {
				e = ErrTaskUnverified
			}
			if e != nil {
				return sem, anchor, e
			}
			sem.ToolID = c.ID
		} else {
			if len(p.ToolCalls) != 0 || p.StopReason != "end_turn" || strings.TrimSpace(p.Text) == "" {
				return sem, anchor, ErrTaskUnverified
			}
			if n.ID == "review" {
				if _, e := decodeVerifierOutput(strings.TrimSpace(p.Text)); e != nil {
					return sem, anchor, ErrTaskUnverified
				}
			}
		}
		anchor = decisionDeliveryAnchorV1(ev)
	}
	if started != 1 || responses != 1 || anchor.Sequence <= pin.Payload.ModelRequestStarted.Sequence {
		return sem, anchor, ErrTaskUnverified
	}
	return sem, anchor, nil
}

func readDecisionThroughReviewBoundedPhysicalV3(stateDir string, s *workflow.TaskParallelDecisionDeliverySnapshotV3, n workflow.TaskParallelNodeV2, events []domain.Event, ordinal uint64, ref contract.Ref, response workflow.RunAnchor, review TaskParallelModelPilotProviderReviewV1) (TaskParallelDecisionThroughReviewBoundedPhysicalReceiptV3, error) {
	var r TaskParallelDecisionThroughReviewBoundedPhysicalReceiptV3
	ab := artifact.Store{Root: manifestArtifactRoot(stateDir, s.WorkspaceHash)}
	raw, e := decisionThroughReviewBoundedReadArtifactV3(&ab, ref, 16<<10)
	if e != nil || ref.MediaType != "application/json" || ref.TruncatedPreview != "" || contract.DecodeToolArguments(raw, &r) != nil {
		return r, errors.Join(ErrTaskUnverified, e)
	}
	canonical, e := canonicaljson.Marshal(r)
	pin, ok := s.Dispatches[decisionThroughReviewBoundedDispatchKeyV3(n.ID, ordinal)]
	sem, anchor, e2 := decisionThroughReviewBoundedResponseV3(s, n, events, ordinal, review)
	if e != nil || e2 != nil || !bytes.Equal(canonical, raw) || !ok || r.Version != 3 || !reflect.DeepEqual(r.Dispatch, pin.Payload) || r.DispatchEventHash != pin.EventHash || r.ResponseAnchor != response || anchor != response || r.Semantic != sem ||
		r.Physical.Role != n.ID || r.Physical.Ordinal != ordinal || !taskParallelPilotPhysicalSuccessV1(r.Physical) || r.Physical.BodySHA256 != pin.Payload.HTTPBodySHA256 || int64(r.Physical.BodyBytes) != pin.Payload.HTTPBodyBytes {
		return r, errors.Join(ErrTaskUnverified, e, e2)
	}
	if pin.Payload.ModelRequestStarted.Sequence > uint64(len(events)) || anchor.Sequence > uint64(len(events)) ||
		r.Physical.StartAt.Before(events[pin.Payload.ModelRequestStarted.Sequence-1].OccurredAt) || r.Physical.EndAt.After(events[anchor.Sequence-1].OccurredAt) {
		return r, ErrTaskUnverified
	}
	return r, nil
}
func putDecisionThroughReviewBoundedPhysicalV3(stateDir string, s *workflow.TaskParallelDecisionDeliverySnapshotV3, n workflow.TaskParallelNodeV2, events []domain.Event, ordinal uint64, provider *decisionDeliveryThroughReviewProviderV2, audit *taskParallelPilotAuditV1) (contract.Ref, workflow.RunAnchor, error) {
	var zero contract.Ref
	var anch workflow.RunAnchor
	pin, ok := s.Dispatches[decisionThroughReviewBoundedDispatchKeyV3(n.ID, ordinal)]
	rows := taskParallelPilotRoleRowsV1(audit, n.ID)
	if provider == nil {
		return zero, anch, ErrTaskUnverified
	}
	sem, anchor, e := decisionThroughReviewBoundedResponseV3(s, n, events, ordinal, provider.review)
	actual, have := provider.semanticAtV2(ordinal)
	if e != nil || !ok || !have || actual != sem || len(rows) != int(ordinal) || rows[ordinal-1].Ordinal != ordinal || !taskParallelPilotPhysicalSuccessV1(rows[ordinal-1]) ||
		rows[ordinal-1].BodySHA256 != pin.Payload.HTTPBodySHA256 || int64(rows[ordinal-1].BodyBytes) != pin.Payload.HTTPBodyBytes {
		return zero, anch, errors.Join(ErrTaskUnverified, e)
	}
	r := TaskParallelDecisionThroughReviewBoundedPhysicalReceiptV3{Version: 3, Dispatch: pin.Payload, DispatchEventHash: pin.EventHash, ResponseAnchor: anchor, Semantic: sem, Physical: rows[ordinal-1]}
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
	if _, e = readDecisionThroughReviewBoundedPhysicalV3(stateDir, s, n, events, ordinal, ref, anchor, provider.review); e != nil {
		return zero, anch, e
	}
	return ref, anchor, nil
}

// 复核第二程逻辑消息确实是原第一响应和实际工具结果；两种 Core 路径的 wire 不混用。
func decisionThroughReviewBoundedPriorMessagesV3(req ports.ModelRequest, ev domain.Event, proof decisionThroughReviewBoundedToolProofV3, writer bool) error {
	if len(req.Messages) != 4 {
		return ErrTaskConflict
	}
	var p struct {
		Text      string           `json:"text"`
		ToolCalls []ports.ToolCall `json:"tool_calls"`
	}
	if json.Unmarshal(ev.Payload, &p) != nil || len(p.ToolCalls) != 1 {
		return ErrTaskConflict
	}
	want := ports.Message{Role: "assistant", Content: p.Text, ToolCalls: p.ToolCalls}
	a, e := canonicaljson.Marshal(want)
	b, e2 := canonicaljson.Marshal(req.Messages[2])
	result := proof.ImmediateWire
	if writer {
		result = proof.VersionedWire
	}
	if e != nil || e2 != nil || !bytes.Equal(a, b) || req.Messages[3].Role != "tool" || req.Messages[3].ToolCallID != p.ToolCalls[0].ID || req.Messages[3].Content != result {
		return ErrTaskConflict
	}
	return nil
}

// 真 Post 前写唯一派发，双根严格全派发确认才发送；第二程绑定真实效果/读取。
func (p *taskParallelRunV2) deliveryBoundedReviewPreSendV3(ctx context.Context, ordinal uint64, req ports.ModelRequest, wire decisionDeliveryWireV1) error {
	w := p.wave
	e := func() error {
		w.mu.Lock()
		defer w.mu.Unlock()
		after := p.node.ID == "review" || p.node.ID == "worker" && ordinal == 2
		if !w.active {
			return ErrTaskConflict
		}
		gate, ok := w.gate.(*RuntimeHostParallelV2ClaimGate)
		if !ok || w.deliveryBoundedReview.authorization == nil || w.deliveryBoundedReview.authorization.checkBoundedWorkflowGrantLiveV2(ctx, gate) != nil {
			return ErrTaskConflict
		}
		if e := w.deliveryBoundedReviewScopeCurrentV3(ctx, after); e != nil {
			return e
		}
		r, e := w.deliveryBoundedReviewReadV3(ctx)
		if e != nil {
			return e
		}
		if e = verifyDecisionThroughReviewBoundedGrantHistoryV3(ctx, w.scope.StateDir, r.Snapshot, false); e != nil {
			return e
		}
		n, e := decisionThroughReviewBoundedNodeV3(r.Snapshot, p.node.ID)
		if e != nil || n.Claim == nil || n.CreationAnchor == nil || n.State != workflow.TaskParallelBoundV2 {
			return errors.Join(ErrTaskConflict, e)
		}
		if e = w.deliveryBoundedReviewOwnerV3(ctx, r.Snapshot, n); e != nil {
			return e
		}
		events, e := decisionDeliveryReadJournalV1(ctx, w.scope.StateDir, w.hash, n.Claim.RunID)
		if e != nil {
			return e
		}
		var pin *workflow.WorkerDecisionDeliveryPinV3
		if n.ID == "worker" {
			pin = r.Snapshot.Delivery
		}
		run, e := readDecisionThroughReviewBoundedRunV3(ctx, w.scope.StateDir, r.Snapshot, w.deliveryBoundedReview.definition, n, p.prompt, pin, events, w.deliveryBoundedReview.choice.Provider)
		if e != nil {
			return e
		}
		last := events[len(events)-1]
		var started struct{ Model, Provider string }
		if last.Type != domain.EventModelRequestStarted || last.TurnID == nil || last.AttemptID == nil || json.Unmarshal(last.Payload, &started) != nil || started.Model != taskParallelModelPilotModelV1 || started.Provider != providerKindForProtocol(config.ProtocolAnthropicMessages) {
			return ErrTaskConflict
		}
		obs, e := decisionThroughReviewBoundedObservationV3(w.scope)
		if e != nil {
			return e
		}
		if after {
			want := ""
			if r.Snapshot.WriterObserved != nil {
				want = r.Snapshot.WriterObserved.WorkspaceObservation
			}
			if e = requireDecisionThroughReviewBoundedCurrentMarkerV3(w.scope, want); e != nil {
				return e
			}
		} else if obs != n.ClaimObservation {
			return ErrVerifierTarget
		}
		v := workflow.TaskParallelDecisionDeliveryDispatchPayloadV3{ExecutionDigest: r.Snapshot.Created.ExecutionDigest, StepID: n.ID, RunID: n.Claim.RunID, ClaimEventHash: n.ClaimEventHash, CreationAnchor: *n.CreationAnchor, ModelRequestStarted: decisionDeliveryAnchorV1(last), TurnID: *last.TurnID, AttemptID: *last.AttemptID, RequestOrdinal: ordinal, UserPromptSHA256: wire.UserPromptSHA256, UserPromptBytes: wire.UserPromptBytes, LogicalRequestSHA256: wire.LogicalRequestSHA256, LogicalRequestBytes: wire.LogicalRequestBytes, HTTPBodySHA256: wire.HTTPBodySHA256, HTTPBodyBytes: wire.HTTPBodyBytes, WorkspaceObservation: obs}
		if after {
			v.MarkerSHA256, v.MarkerBytes = workflow.TaskParallelDecisionDeliveryExpectedMarkerV2()
		}
		if ordinal == 2 {
			first, ok := r.Snapshot.Dispatches[decisionThroughReviewBoundedDispatchKeyV3(n.ID, 1)]
			if !ok {
				return ErrTaskUnverified
			}
			_, response, e := decisionThroughReviewBoundedResponseV3(r.Snapshot, n, events, 1, w.deliveryBoundedReview.choice.Provider)
			if e != nil || response.Sequence > uint64(len(events)) {
				return errors.Join(ErrTaskUnverified, e)
			}
			v.PreviousDispatchEventHash, v.PreviousResponseAnchor = first.EventHash, &response
			var proof decisionThroughReviewBoundedToolProofV3
			if n.ID == "worker" {
				proof, e = decisionThroughReviewBoundedWriterPatchV3(w.scope.StateDir, w.hash, r.Snapshot, run, events)
				if e != nil {
					return e
				}
				v.PreviousApprovalEventHash = r.Snapshot.WriterApprovalEventHash
				v.ApprovalGranted, v.OperationStarted, v.OperationSucceeded = &proof.Granted, &proof.Started, &proof.Succeeded
			} else if n.ID == "review" {
				proof, e = decisionThroughReviewBoundedReadProofV3(w.scope.StateDir, w.hash, run, events)
				if e != nil {
					return e
				}
				physical, anchor, e := putDecisionThroughReviewBoundedPhysicalV3(w.scope.StateDir, r.Snapshot, n, events, 1, w.deliveryBoundedReview.providers[n.Claim.RunID], w.deliveryBoundedReview.audit)
				if e != nil || anchor != response {
					return errors.Join(ErrTaskUnverified, e)
				}
				args, er := workflow.WorkerDecisionDeliveryReviewReadArgumentsV2()
				if er != nil {
					return er
				}
				read := workflow.TaskParallelDecisionDeliveryReviewReadObservedPayloadV3{ExecutionDigest: r.Snapshot.Created.ExecutionDigest, StepID: n.ID, RunID: n.Claim.RunID, ClaimEventHash: n.ClaimEventHash, DispatchEventHash: first.EventHash, WorkspaceObservation: obs, ArgumentsSHA256: taskParallelEvidenceDigestV2(args), ArgumentsBytes: int64(len(args)), ResponseAnchor: response, Proposed: proof.Proposed, PolicyDecided: proof.Policy, OperationStarted: proof.Started, OperationSucceeded: proof.Succeeded, ToolResult: proof.Appended, PhysicalReceiptRef: physical, ToolResultRef: proof.Ref, MarkerSHA256: v.MarkerSHA256, MarkerBytes: v.MarkerBytes}
				if e = w.gate.WithHostClaimGate(ctx, func() error {
					_, x := appendDecisionThroughReviewBoundedV3(ctx, w.store, r.Snapshot, w.id, w.hash, w.body, workflow.TaskParallelDecisionDeliveryReviewReadObservedV3, read)
					return x
				}); e != nil {
					return e
				}
				r, e = w.deliveryBoundedReviewReadV3(ctx)
				if e != nil || r.Snapshot.ReviewRead == nil || !reflect.DeepEqual(*r.Snapshot.ReviewRead, read) {
					return errors.Join(ErrTaskUnverified, e)
				}
			} else {
				return ErrTaskConflict
			}
			if e = decisionThroughReviewBoundedPriorMessagesV3(req, events[response.Sequence-1], proof, n.ID == "worker"); e != nil {
				return e
			}
			v.PreviousToolResultAnchor, v.PreviousToolResultRef = &proof.Appended, &proof.Ref
		}
		key := decisionThroughReviewBoundedDispatchKeyV3(n.ID, ordinal)
		if _, ok := r.Snapshot.Dispatches[key]; ok {
			return ErrTaskConflict
		}
		var ev workflow.Event
		e = w.gate.WithHostClaimGate(ctx, func() error {
			var x error
			ev, x = appendDecisionThroughReviewBoundedV3(ctx, w.store, r.Snapshot, w.id, w.hash, w.body, workflow.TaskParallelDecisionDeliveryDispatchPinnedV3, v)
			return x
		})
		if e != nil {
			return e
		}
		w.deliveryBoundedReview.dispatches[key] = workflow.TaskParallelDecisionDeliveryDispatchRecordV3{Payload: v, EventHash: ev.EventHash}
		if len(w.members) == 2 && len(w.deliveryBoundedReview.dispatches) == 2 {
			close(w.deliveryBoundedReview.dispatchReady)
		}
		return nil
	}()
	if e != nil {
		return e
	}
	if len(w.members) == 2 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-w.deliveryBoundedReview.dispatchReady:
		}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	r, e := w.deliveryBoundedReviewReadV3(ctx)
	if e != nil {
		return e
	}
	for key, prior := range w.deliveryBoundedReview.dispatches {
		if got, ok := r.Snapshot.Dispatches[key]; !ok || !reflect.DeepEqual(got, prior) {
			return ErrTaskConflict
		}
	}
	after := p.node.ID == "review" || p.node.ID == "worker" && ordinal == 2
	gate, ok := w.gate.(*RuntimeHostParallelV2ClaimGate)
	if !ok || w.deliveryBoundedReview.authorization == nil || w.deliveryBoundedReview.authorization.checkBoundedWorkflowGrantLiveV2(ctx, gate) != nil || !w.active || w.deliveryBoundedReviewScopeCurrentV3(ctx, after) != nil {
		return ErrTaskConflict
	}
	got := r.Snapshot.Dispatches[decisionThroughReviewBoundedDispatchKeyV3(p.node.ID, ordinal)].Payload
	if after {
		return requireDecisionThroughReviewBoundedCurrentMarkerV3(w.scope, got.WorkspaceObservation)
	}
	obs, e := decisionThroughReviewBoundedObservationV3(w.scope)
	if e != nil || obs != got.WorkspaceObservation {
		return errors.Join(ErrVerifierTarget, e)
	}
	return nil
}

// 从真实尚未执行 Ask 推导专属审批请求；程序真实 verification ID 与 check index 分开。
func decisionThroughReviewBoundedAskFromJournalV3(s *workflow.TaskParallelDecisionDeliverySnapshotV3, n workflow.TaskParallelNodeV2, run domain.RunProjection, events []domain.Event, physical contract.Ref, response workflow.RunAnchor, review TaskParallelModelPilotProviderReviewV1) (workflow.TaskParallelDecisionDeliveryAskPayloadV3, error) {
	var out workflow.TaskParallelDecisionDeliveryAskPayloadV3
	if _, e := decisionThroughReviewBoundedPinnedProviderV3(s, review); e != nil {
		return out, e
	}
	if n.Claim == nil || n.CreationAnchor == nil || run.ID != n.Claim.RunID || run.Terminal() || run.PendingApproval == nil || run.PendingOperation != nil || len(events) == 0 || run.LastMutationSeq != 0 {
		return out, ErrTaskUnverified
	}
	out = workflow.TaskParallelDecisionDeliveryAskPayloadV3{ExecutionDigest: s.Created.ExecutionDigest, StepID: n.ID, Attempt: 1, RunID: run.ID, ClaimEventHash: n.ClaimEventHash, CreationAnchor: *n.CreationAnchor, OperationID: run.PendingApproval.OperationID, Fingerprint: run.PendingApproval.Fingerprint, ClaimObservation: n.ClaimObservation, ConfigFingerprint: n.Claim.ConfigFingerprint}
	var startedID string
	var startedPlan *contract.Ref
	for _, ev := range events {
		if n.ID == "program" && ev.Type == domain.EventVerificationStarted {
			var p struct {
				ID          string        `json:"verification_id"`
				Plan        *contract.Ref `json:"plan_ref"`
				Observation string        `json:"workspace_observation"`
			}
			if startedID != "" || json.Unmarshal(ev.Payload, &p) != nil || p.ID == "" || p.Plan == nil || p.Observation != n.ClaimObservation {
				return out, ErrTaskUnverified
			}
			startedID, startedPlan = p.ID, p.Plan
		}
		if ev.OperationID == nil || *ev.OperationID != out.OperationID {
			continue
		}
		switch ev.Type {
		case domain.EventToolCallProposed, domain.EventVerificationCommandProposed:
			var p struct {
				CallID    string          `json:"call_id"`
				Name      string          `json:"tool_name"`
				Arguments json.RawMessage `json:"arguments"`
				ID        string          `json:"verification_id"`
				Index     int             `json:"command_index"`
				Plan      *contract.Ref   `json:"plan_ref"`
			}
			if out.Proposed.Sequence != 0 || json.Unmarshal(ev.Payload, &p) != nil {
				return out, ErrTaskUnverified
			}
			want, e := workflow.WorkerDecisionDeliveryPatchArgumentsV2()
			if n.ID == "worker" {
				if ev.Type != domain.EventToolCallProposed || p.Name != "apply_patch" || !decisionThroughReviewToolIDV2(p.CallID) {
					return out, ErrTaskUnverified
				}
				out.ToolName = "apply_patch"
			} else if n.ID == "program" {
				want, e = workflow.WorkerDecisionDeliveryProgramArgumentsV2()
				if ev.Type != domain.EventVerificationCommandProposed || p.ID == "" || p.ID != startedID || p.Index != 0 || p.Plan == nil || !reflect.DeepEqual(p.Plan, startedPlan) {
					return out, ErrTaskUnverified
				}
				normalized := *p.Plan
				normalized.TruncatedPreview = ""
				out.ToolName, out.VerificationID, out.PlanRef = "exec_command", p.ID, &normalized
			} else {
				return out, ErrTaskConflict
			}
			if e != nil || !bytes.Equal(p.Arguments, want) {
				return out, errors.Join(ErrTaskUnverified, e)
			}
			out.ArgumentsSHA256, out.ArgumentsBytes, out.Proposed = taskParallelEvidenceDigestV2(want), int64(len(want)), decisionDeliveryAnchorV1(ev)
		case domain.EventPolicyDecided:
			var p struct{ Effect, Fingerprint string }
			if out.PolicyDecided.Sequence != 0 || json.Unmarshal(ev.Payload, &p) != nil || p.Effect != "ask" || p.Fingerprint != out.Fingerprint {
				return out, ErrTaskUnverified
			}
			out.PolicyDecided = decisionDeliveryAnchorV1(ev)
		case domain.EventApprovalRequested:
			var p struct{ Fingerprint string }
			if out.ApprovalRequested.Sequence != 0 || json.Unmarshal(ev.Payload, &p) != nil || p.Fingerprint != out.Fingerprint {
				return out, ErrTaskUnverified
			}
			out.ApprovalRequested = decisionDeliveryAnchorV1(ev)
		default:
			return out, ErrTaskUnverified
		}
	}
	out.RunHead = decisionDeliveryAnchorV1(events[len(events)-1])
	if out.Proposed.Sequence <= 1 || out.PolicyDecided.Sequence <= out.Proposed.Sequence || out.ApprovalRequested.Sequence <= out.PolicyDecided.Sequence || out.RunHead != out.ApprovalRequested {
		return out, ErrTaskUnverified
	}
	if n.ID == "worker" {
		dispatch, ok := s.Dispatches[decisionThroughReviewBoundedDispatchKeyV3("worker", 1)]
		_, actual, e := decisionThroughReviewBoundedResponseV3(s, n, events, 1, review)
		if !ok || e != nil || actual != response || response.Sequence >= out.Proposed.Sequence || physical.SHA256 == "" {
			return out, errors.Join(ErrTaskUnverified, e)
		}
		out.DispatchEventHash, out.ResponseAnchor, out.PhysicalReceiptRef = dispatch.EventHash, &response, &physical
	} else if n.ID != "program" || physical.SHA256 != "" || response.Sequence != 0 {
		return out, ErrTaskUnverified
	}
	return out, nil
}

func (p *taskParallelRunV2) deliveryBoundedReviewObserveAskV3(ctx context.Context, boot *Boot, runErr error) (workflow.TaskParallelDecisionDeliveryAskPayloadV3, error) {
	var zero workflow.TaskParallelDecisionDeliveryAskPayloadV3
	var pending *ports.WaitingApprovalError
	if !errors.As(runErr, &pending) {
		return zero, runErr
	}
	w := p.wave
	w.mu.Lock()
	defer w.mu.Unlock()
	r, e := w.deliveryBoundedReviewReadV3(ctx)
	if e != nil {
		return zero, e
	}
	n, e := decisionThroughReviewBoundedNodeV3(r.Snapshot, p.node.ID)
	if e != nil || n.Claim == nil || n.Claim.RunID != pending.RunID || n.State != workflow.TaskParallelBoundV2 {
		return zero, errors.Join(ErrTaskUnverified, e)
	}
	if e = w.deliveryBoundedReviewOwnerV3(ctx, r.Snapshot, n); e != nil {
		return zero, e
	}
	events, e := boot.Journal.Load(ctx, n.Claim.RunID)
	if e != nil {
		return zero, e
	}
	var pin *workflow.WorkerDecisionDeliveryPinV3
	if n.ID == "worker" {
		pin = r.Snapshot.Delivery
	}
	run, e := readDecisionThroughReviewBoundedRunV3(ctx, w.scope.StateDir, r.Snapshot, w.deliveryBoundedReview.definition, n, p.prompt, pin, events, w.deliveryBoundedReview.choice.Provider)
	if e != nil || run.PendingApproval == nil || run.PendingApproval.OperationID != pending.OperationID || run.PendingApproval.Fingerprint != pending.Fingerprint {
		return zero, errors.Join(ErrTaskUnverified, e)
	}
	var physical contract.Ref
	var response workflow.RunAnchor
	kind := workflow.TaskParallelDecisionDeliveryProgramAskObservedV3
	if n.ID == "worker" {
		physical, response, e = putDecisionThroughReviewBoundedPhysicalV3(w.scope.StateDir, r.Snapshot, n, events, 1, w.deliveryBoundedReview.providers[n.Claim.RunID], w.deliveryBoundedReview.audit)
		if e != nil {
			return zero, e
		}
		kind = workflow.TaskParallelDecisionDeliveryWriterAskObservedV3
	}
	ask, e := decisionThroughReviewBoundedAskFromJournalV3(r.Snapshot, n, run, events, physical, response, w.deliveryBoundedReview.choice.Provider)
	if e != nil {
		return zero, e
	}
	if n.ID == "program" {
		if e = validateDecisionThroughReviewBoundedProgramPlanV3(w.scope.StateDir, w.hash, r.Snapshot, ask, events); e != nil {
			return zero, e
		}
	}
	e = w.gate.WithHostClaimGate(ctx, func() error {
		_, x := appendDecisionThroughReviewBoundedV3(ctx, w.store, r.Snapshot, w.id, w.hash, w.body, kind, ask)
		return x
	})
	return ask, e
}

// 终态成功的原独立节点必须有实际证据；没有不确定结果的成功补写。
func (p *taskParallelRunV2) deliveryBoundedReviewObserveV3(ctx context.Context, runErr error) error {
	if runErr != nil {
		return runErr
	}
	w := p.wave
	w.mu.Lock()
	defer w.mu.Unlock()
	r, e := w.deliveryBoundedReviewReadV3(ctx)
	if e != nil {
		return e
	}
	s := r.Snapshot
	n, e := decisionThroughReviewBoundedNodeV3(s, p.node.ID)
	if e != nil || n.Claim == nil || n.State != workflow.TaskParallelBoundV2 {
		return errors.Join(ErrTaskUnverified, e)
	}
	if e = w.deliveryBoundedReviewOwnerV3(ctx, s, n); e != nil {
		return e
	}
	events, e := decisionDeliveryReadJournalV1(ctx, w.scope.StateDir, w.hash, n.Claim.RunID)
	if e != nil {
		return e
	}
	var pin *workflow.WorkerDecisionDeliveryPinV3
	if n.ID == "worker" {
		pin = s.Delivery
	}
	run, e := readDecisionThroughReviewBoundedRunV3(ctx, w.scope.StateDir, s, w.deliveryBoundedReview.definition, n, p.prompt, pin, events, w.deliveryBoundedReview.choice.Provider)
	if e != nil || run.State != domain.RunCompleted || !run.Terminal() || run.PendingApproval != nil || run.PendingOperation != nil {
		return errors.Join(ErrTaskUnverified, e)
	}
	obs, e := decisionThroughReviewBoundedObservationV3(w.scope)
	if e != nil {
		return e
	}
	actual, e := workflowObservedRunVersion(run, events)
	if e != nil || actual != obs {
		return errors.Join(ErrVerifierTarget, e)
	}
	if !decisionDeliveryRootRoleV1(n.ID) {
		if e = requireDecisionThroughReviewBoundedCurrentMarkerV3(w.scope, obs); e != nil {
			return e
		}
	} else if obs != s.RootObservation {
		return ErrVerifierTarget
	}
	ab := artifact.Store{Root: manifestArtifactRoot(w.scope.StateDir, w.hash)}
	put := func(raw []byte) (contract.Ref, error) {
		ref, e := ab.Put(raw, "application/json")
		ref.TruncatedPreview = ""
		return ref, e
	}
	b := workflow.TaskParallelObservedPayloadV2{ClaimEventHash: n.ClaimEventHash, StepID: n.ID, Attempt: 1, RunID: run.ID, State: workflow.StepSucceeded, RunHead: decisionDeliveryAnchorV1(events[len(events)-1]), ModelRequests: n.Claim.Allowance, WorkspaceObservation: obs}
	var report *WorkflowVerificationReport
	var reviewEnvelope DecisionThroughReviewBoundedReportV3
	var receipt []byte
	if n.ID == "review" {
		reviewEnvelope, receipt, e = decisionThroughReviewBoundedBuildReportV3(ctx, w.scope.StateDir, s, w.deliveryBoundedReview.definition, r.Events, w.body, run, events, w.deliveryBoundedReview.choice.Provider)
		if e != nil {
			return e
		}
		report = &reviewEnvelope.Report
		if _, e = put(receipt); e != nil {
			return e
		}
	}
	raw, e := taskParallelOutputBytesV2(run, events, n.ID, report)
	if e != nil {
		return e
	}
	ref, e := put(raw)
	if e != nil {
		return e
	}
	b.Output = &ref
	if _, e = verifyTaskParallelOutputV2(w.scope.StateDir, w.hash, run, events, n.ID, report, ref); e != nil {
		return e
	}
	var value any
	var kind workflow.EventType
	switch n.ID {
	case "research-a", "research-b":
		if decisionDeliveryRootAnswerV1(n.ID, []byte(run.LastAssistantMessage)) != nil {
			return ErrTaskUnverified
		}
		physical, response, e := putDecisionThroughReviewBoundedPhysicalV3(w.scope.StateDir, s, n, events, 1, w.deliveryBoundedReview.providers[n.Claim.RunID], w.deliveryBoundedReview.audit)
		if e != nil {
			return e
		}
		value = workflow.TaskParallelDecisionDeliveryRootObservedPayloadV3{TaskParallelObservedPayloadV2: b, ExecutionDigest: s.Created.ExecutionDigest, DispatchEventHash: s.Dispatches[decisionThroughReviewBoundedDispatchKeyV3(n.ID, 1)].EventHash, ResponseAnchor: response, PhysicalReceiptRef: physical, OutputTextSHA256: taskParallelEvidenceDigestV2([]byte(run.LastAssistantMessage)), OutputTextBytes: int64(len(run.LastAssistantMessage))}
		kind = workflow.TaskParallelDecisionDeliveryRootObservedV3
	case "worker":
		proof, e := decisionThroughReviewBoundedWriterPatchV3(w.scope.StateDir, w.hash, s, run, events)
		if e != nil {
			return e
		}
		physical, response, e := putDecisionThroughReviewBoundedPhysicalV3(w.scope.StateDir, s, n, events, 2, w.deliveryBoundedReview.providers[n.Claim.RunID], w.deliveryBoundedReview.audit)
		if e != nil {
			return e
		}
		markerSha, markerBytes := workflow.TaskParallelDecisionDeliveryExpectedMarkerV2()
		value = workflow.TaskParallelDecisionDeliveryWriterObservedPayloadV3{TaskParallelObservedPayloadV2: b, ExecutionDigest: s.Created.ExecutionDigest, DispatchEventHash: s.Dispatches[decisionThroughReviewBoundedDispatchKeyV3(n.ID, 2)].EventHash, ApprovalEventHash: s.WriterApprovalEventHash, ResponseAnchor: response, ApprovalGranted: proof.Granted, OperationStarted: proof.Started, OperationSucceeded: proof.Succeeded, ToolResult: proof.Appended, PhysicalReceiptRef: physical, ToolResultRef: proof.Ref, MarkerSHA256: markerSha, MarkerBytes: markerBytes}
		kind = workflow.TaskParallelDecisionDeliveryWriterObservedV3
	case "program":
		v, e := decisionThroughReviewBoundedProgramProofV3(w.scope.StateDir, w.hash, s, run, events)
		if e != nil {
			return e
		}
		v.TaskParallelObservedPayloadV2 = b
		value = v
		kind = workflow.TaskParallelDecisionDeliveryProgramObservedV3
	case "review":
		physical, response, e := putDecisionThroughReviewBoundedPhysicalV3(w.scope.StateDir, s, n, events, 2, w.deliveryBoundedReview.providers[n.Claim.RunID], w.deliveryBoundedReview.audit)
		if e != nil {
			return e
		}
		rr, e := canonicaljson.Marshal(reviewEnvelope)
		if e != nil {
			return e
		}
		reportRef, e := put(rr)
		if e != nil {
			return e
		}
		b.VerificationDigest = reportRef.SHA256
		b.ResearchProvenanceDigest, e = canonicaljson.Fingerprint("cairn-decision-through-review-provenance-bounded-v3", reviewEnvelope.Delivery)
		if e != nil {
			return e
		}
		value = workflow.TaskParallelDecisionDeliveryReviewerObservedPayloadV3{TaskParallelObservedPayloadV2: b, ExecutionDigest: s.Created.ExecutionDigest, DispatchEventHash: s.Dispatches[decisionThroughReviewBoundedDispatchKeyV3(n.ID, 2)].EventHash, ReadEventHash: s.ReviewReadEventHash, ResponseAnchor: response, PhysicalReceiptRef: physical, ReportRef: reportRef}
		kind = workflow.TaskParallelDecisionDeliveryReviewerObservedV3
	default:
		return ErrTaskConflict
	}
	return w.gate.WithHostClaimGate(ctx, func() error {
		// 证据构造后，在原短 CAS 门内再次核对当前来源和物理目标。
		after := !decisionDeliveryRootRoleV1(n.ID)
		if x := w.deliveryBoundedReviewScopeCurrentV3(ctx, after); x != nil {
			return x
		}
		fresh, x := w.deliveryBoundedReviewReadV3(ctx)
		if x != nil || decisionThroughReviewBoundedHeadV3(fresh.Snapshot) != decisionThroughReviewBoundedHeadV3(s) {
			return errors.Join(ErrTaskConflict, x)
		}
		if after {
			if n.ID != "worker" && (s.WriterObserved == nil || obs != s.WriterObserved.WorkspaceObservation) {
				return ErrVerifierTarget
			}
			if x = requireDecisionThroughReviewBoundedCurrentMarkerV3(w.scope, obs); x != nil {
				return x
			}
		} else {
			now, x := decisionThroughReviewBoundedObservationV3(w.scope)
			if x != nil || now != obs || obs != s.RootObservation {
				return errors.Join(ErrVerifierTarget, x)
			}
		}
		_, x = appendDecisionThroughReviewBoundedV3(ctx, w.store, s, w.id, w.hash, w.body, kind, value)
		return x
	})
}
