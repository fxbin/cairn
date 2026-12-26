// [INPUT]: 新通过审阅实例真实原 Boot、唯一已绑定 Writer/Program、原待批准 Journal 与独立显式操作者答复。
// [OUTPUT]: 一次确切持久审批意图 CAS 及同一原 Core 批准入口；结果和后续事实另由实际 Journal 核验。
// [POS]: 不签发默认许可，不恢复旧实例，不重试、不扩大工具或批准范围，不自动验收。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/cairn/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/core/agent"
	"github.com/fxbin/cairn/internal/domain"
	"github.com/fxbin/cairn/internal/ports"
	"github.com/fxbin/cairn/internal/runtime/tools"
)

// TaskParallelDecisionThroughReviewBoundedApprovalRequestV3 是本次唯一实际 Ask 的完整领域声明。
type TaskParallelDecisionThroughReviewBoundedApprovalRequestV3 = workflow.TaskParallelDecisionDeliveryApprovalRequestV3

// cloneDecisionThroughReviewBoundedApprovalRequestV3 不让外部回调改写原请求中的指针子对象。
func cloneDecisionThroughReviewBoundedApprovalRequestV3(r TaskParallelDecisionThroughReviewBoundedApprovalRequestV3) TaskParallelDecisionThroughReviewBoundedApprovalRequestV3 {
	if r.Ask.ResponseAnchor != nil {
		v := *r.Ask.ResponseAnchor
		r.Ask.ResponseAnchor = &v
	}
	if r.Ask.PhysicalReceiptRef != nil {
		v := *r.Ask.PhysicalReceiptRef
		r.Ask.PhysicalReceiptRef = &v
	}
	if r.Ask.PlanRef != nil {
		v := *r.Ask.PlanRef
		r.Ask.PlanRef = &v
	}
	return r
}

// decisionThroughReviewBoundedApprovalMarkerV3 核对实际 create-only 目标或已结算 Writer 的完整私有标记。
func decisionThroughReviewBoundedApprovalMarkerV3(p *taskParallelRunV2, boot *Boot, expected os.FileInfo) (os.FileInfo, error) {
	if p.node.ID == "worker" {
		return nil, requireTaskParallelFixtureMarkerAbsentV2(p.wave.scope)
	}
	if p.node.ID != "program" || boot == nil || boot.Workspace.Root != p.wave.scope.Workspace {
		return nil, ErrTaskConflict
	}
	if err := requireDecisionDeliveryThroughReviewProgramConfinementV2(p.wave.scope); err != nil {
		return nil, err
	}
	// 核实际 Boot 已装配收紧后端，不能仅凭 preflight 推测实际命令不会退化为普通 host。
	exec := boot.ExecTool
	if !exec.HostConfined || !exec.HostWrite || exec.Backend != tools.ExecBackendHost || len(exec.EnvAllow) != 0 || exec.Workspace.Root != boot.Workspace.Root {
		return nil, ErrDecisionDeliveryThroughReviewPlatformUnavailableV2
	}
	path := filepath.Join(boot.Workspace.Root, "answer.txt")
	info, err := os.Lstat(path)
	sha, size := workflow.TaskParallelDecisionDeliveryExpectedMarkerV2()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() != size ||
		expected != nil && (!os.SameFile(expected, info) || !info.ModTime().Equal(expected.ModTime())) {
		return nil, errors.Join(ErrTaskConflict, err)
	}
	root, err := os.OpenRoot(boot.Workspace.Root)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	f, err := root.Open("answer.txt")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(opened, info) || opened.Size() != size || !opened.ModTime().Equal(info.ModTime()) {
		return nil, errors.Join(ErrTaskConflict, err)
	}
	raw, err := io.ReadAll(io.LimitReader(f, size+1))
	if err != nil || int64(len(raw)) != size || taskParallelEvidenceDigestV2(raw) != sha {
		return nil, errors.Join(ErrTaskConflict, err)
	}
	openedAgain, err := f.Stat()
	if err != nil || !os.SameFile(info, openedAgain) || openedAgain.Size() != size || !openedAgain.ModTime().Equal(info.ModTime()) {
		return nil, errors.Join(ErrTaskConflict, err)
	}
	again, err := root.Lstat("answer.txt")
	if err != nil || !os.SameFile(info, again) || again.Size() != size || !again.ModTime().Equal(info.ModTime()) {
		return nil, errors.Join(ErrTaskConflict, err)
	}
	return info, nil
}

// decisionThroughReviewBoundedPendingArgumentsV3 冷到原提议行核对未经改写的完整参数、冻结命令与实际批准坐标。
func decisionThroughReviewBoundedPendingArgumentsV3(p *taskParallelRunV2, ask workflow.TaskParallelDecisionDeliveryAskPayloadV3, events []domain.Event) error {
	if ask.Proposed.Sequence == 0 || ask.Proposed.Sequence > uint64(len(events)) {
		return ErrStateCorrupt
	}
	e := events[ask.Proposed.Sequence-1]
	if e.EventHash != ask.Proposed.EventHash || e.OperationID == nil || *e.OperationID != ask.OperationID {
		return ErrStateCorrupt
	}
	var body struct {
		ToolName       string          `json:"tool_name"`
		Arguments      json.RawMessage `json:"arguments"`
		PlanRef        *contract.Ref   `json:"plan_ref"`
		VerificationID string          `json:"verification_id"`
		CommandIndex   int             `json:"command_index"`
	}
	if json.Unmarshal(e.Payload, &body) != nil || int64(len(body.Arguments)) != ask.ArgumentsBytes || taskParallelEvidenceDigestV2(body.Arguments) != ask.ArgumentsSHA256 {
		return ErrTaskConflict
	}
	switch p.node.ID {
	case "worker":
		expected, err := workflow.WorkerDecisionDeliveryPatchArgumentsV2()
		if err != nil || e.Type != domain.EventToolCallProposed || body.ToolName != "apply_patch" || ask.ToolName != "apply_patch" || !bytes.Equal(body.Arguments, expected) || ask.PlanRef != nil {
			return errors.Join(ErrTaskConflict, err)
		}
	case "program":
		// 调用方先从实际原 Journal/制品重建 Ask；仅将派生 PlanRef 的展示 preview 清空再比较。
		// 保持实际事件、SHA、大小和媒体全不变。
		var normalizedPlan *contract.Ref
		if body.PlanRef != nil {
			v := *body.PlanRef
			v.TruncatedPreview = ""
			normalizedPlan = &v
		}
		expected, err := workflow.WorkerDecisionDeliveryProgramArgumentsV2()
		commands, e2 := verificationCommands(p.config.Verification)
		if err != nil || e2 != nil || e.Type != domain.EventVerificationCommandProposed || ask.ToolName != "exec_command" || ask.PlanRef == nil || !reflect.DeepEqual(normalizedPlan, ask.PlanRef) || body.VerificationID != ask.VerificationID || body.CommandIndex != 0 || ask.CommandIndex != 0 || len(commands) != 1 || commands[0].ID != "check" || !bytes.Equal(body.Arguments, expected) || !bytes.Equal(body.Arguments, contract.RedactJSON(commands[0].Arguments)) {
			return errors.Join(ErrTaskConflict, err, e2)
		}
	default:
		return ErrTaskConflict
	}
	return nil
}

// decisionThroughReviewBoundedPendingV3 读取同一实际未开始的操作、唯一 owner、冻结配置与现时目标。
// approved 非 nil 时只接受刚提交的精确审批意图头，Journal 仍必须保持原未批准 Ask。
func (p *taskParallelRunV2) decisionThroughReviewBoundedPendingV3(ctx context.Context, boot *Boot, pending *ports.WaitingApprovalError, approved *workflow.TaskParallelDecisionDeliveryApprovalPayloadV3, marker os.FileInfo) (TaskParallelDecisionThroughReviewBoundedApprovalRequestV3, domain.RunProjection, os.FileInfo, error) {
	var empty TaskParallelDecisionThroughReviewBoundedApprovalRequestV3
	var run domain.RunProjection
	w := p.wave
	if !decisionDeliveryThroughReviewPlatformSupportedV2() || w == nil || w.deliveryBoundedReview == nil || !p.deliveryBoundedReviewRoleV3() || pending == nil || boot == nil || p.node.Claim == nil || (p.node.ID != "worker" && p.node.ID != "program") ||
		pending.RunID != p.node.Claim.RunID || pending.OperationID == "" || pending.Fingerprint == "" || boot.Config.Fingerprint() != p.config.Fingerprint() || boot.WorkspaceHash != w.hash || boot.Workspace.Root != w.scope.Workspace {
		return empty, run, nil, ErrTaskConflict
	}
	step := p.node.ID
	if err := w.gate.check(ctx); err != nil {
		return empty, run, nil, err
	}
	if err := w.deliveryBoundedReviewScopeCurrentV3(ctx, step == "program"); err != nil {
		return empty, run, nil, err
	}
	r, err := w.deliveryBoundedReviewReadV3(ctx)
	if err != nil || r.Snapshot == nil {
		return empty, run, nil, errors.Join(ErrTaskConflict, err)
	}
	s := r.Snapshot
	seq, ask, askHash, actualApproval, approvalHash := uint64(15), s.WriterAsk, s.WriterAskEventHash, s.WriterApproval, s.WriterApprovalEventHash
	if step == "program" {
		seq, ask, askHash, actualApproval, approvalHash = 21, s.ProgramAsk, s.ProgramAskEventHash, s.ProgramApproval, s.ProgramApprovalEventHash
	}
	if ask == nil || askHash == "" || s.Created.HostLaunch != w.gate.LaunchRecord() || s.WorkflowID != w.id || s.WorkspaceHash != w.hash ||
		ask.RunID != pending.RunID || ask.OperationID != pending.OperationID || ask.Fingerprint != pending.Fingerprint || ask.StepID != step || ask.Attempt != 1 || ask.ClaimEventHash != p.node.ClaimEventHash || ask.ExecutionDigest != s.Created.ExecutionDigest {
		return empty, run, nil, ErrTaskConflict
	}
	if approved == nil {
		if s.HeadSeq != seq || s.HeadHash != askHash || actualApproval != nil {
			return empty, run, nil, ErrTaskConflict
		}
	} else {
		if s.HeadSeq != seq+1 || s.HeadHash != approvalHash || actualApproval == nil || !reflect.DeepEqual(*actualApproval, *approved) {
			return empty, run, nil, ErrTaskConflict
		}
	}
	var n *workflow.TaskParallelNodeV2
	for i := range s.Nodes {
		if s.Nodes[i].ID == step {
			n = &s.Nodes[i]
			break
		}
	}
	if n == nil || n.State != workflow.TaskParallelBoundV2 || n.Claim == nil || n.CreationAnchor == nil || *n.CreationAnchor != ask.CreationAnchor || !reflect.DeepEqual(n.Claim, p.node.Claim) || n.ClaimEventHash != ask.ClaimEventHash || n.ClaimObservation != ask.ClaimObservation || ask.ConfigFingerprint != p.config.Fingerprint() {
		return empty, run, nil, ErrTaskConflict
	}
	owner, err := w.store.ReadTaskParallelDecisionDeliveryRunOwnerV3(ctx, w.hash, ask.RunID, w.body)
	if err != nil || owner.WorkflowID != s.WorkflowID || owner.Head != (workflowsqlite.TaskParallelHeadV2{Sequence: s.HeadSeq, Hash: s.HeadHash}) || !reflect.DeepEqual(owner.Node, *n) || !reflect.DeepEqual(owner.Created, s.Created) {
		return empty, run, nil, errors.Join(ErrTaskConflict, err)
	}
	events, err := boot.Journal.Load(ctx, ask.RunID)
	if err != nil || len(events) == 0 || events[0].EventID != n.Claim.CreationEventID || events[0].EventHash != ask.CreationAnchor.EventHash || events[len(events)-1].Seq != ask.RunHead.Sequence || events[len(events)-1].EventHash != ask.RunHead.EventHash {
		return empty, run, nil, errors.Join(ErrStateCorrupt, err)
	}
	var pin *workflow.WorkerDecisionDeliveryPinV3
	if step == "worker" {
		pin = s.Delivery
	}
	run, err = readDecisionThroughReviewBoundedRunV3(ctx, w.scope.StateDir, s, w.deliveryBoundedReview.definition, *n, p.prompt, pin, events, w.deliveryBoundedReview.choice.Provider)
	if err != nil || run.State != domain.RunRunning || run.PendingOperation != nil || run.PendingApproval == nil || run.CurrentTurn == nil || run.PendingApproval.OperationID != pending.OperationID || run.PendingApproval.Fingerprint != pending.Fingerprint || run.PendingApproval.Summary != pending.Summary || len(pending.Summary) > 4096 || string(contract.Redact([]byte(pending.Summary))) != pending.Summary {
		return empty, run, nil, errors.Join(ErrTaskConflict, err)
	}
	var physical contract.Ref
	var response workflow.RunAnchor
	if ask.PhysicalReceiptRef != nil {
		physical = *ask.PhysicalReceiptRef
	}
	if ask.ResponseAnchor != nil {
		response = *ask.ResponseAnchor
	}
	actual, err := decisionThroughReviewBoundedAskFromJournalV3(s, *n, run, events, physical, response, w.deliveryBoundedReview.choice.Provider)
	if err != nil || !reflect.DeepEqual(actual, *ask) {
		return empty, run, nil, errors.Join(ErrTaskConflict, err)
	}
	if step == "worker" {
		if ask.PhysicalReceiptRef == nil || ask.ResponseAnchor == nil {
			return empty, run, nil, ErrTaskConflict
		}
		if _, err = readDecisionThroughReviewBoundedPhysicalV3(w.scope.StateDir, s, *n, events, 1, physical, response, w.deliveryBoundedReview.choice.Provider); err != nil {
			return empty, run, nil, err
		}
	} else if step == "program" {
		if err = validateDecisionThroughReviewBoundedProgramPlanV3(w.scope.StateDir, w.hash, s, actual, events); err != nil {
			return empty, run, nil, err
		}
	}
	if err = decisionThroughReviewBoundedPendingArgumentsV3(p, actual, events); err != nil {
		return empty, run, nil, err
	}
	if err = requireMatchingConfig(events, p.config); err != nil {
		return empty, run, nil, err
	}
	if err = enforceAdmissionGate(w.scope.StateDir, w.hash, p.config); err != nil {
		return empty, run, nil, err
	}
	if err = requireWorkflowVerificationVersion(boot, n.ClaimObservation); err != nil {
		return empty, run, nil, err
	}
	if step == "program" && (p.plan == nil || p.plan.SubjectVersion != n.ClaimObservation) {
		return empty, run, nil, ErrVerifierTarget
	}
	markerInfo, err := decisionThroughReviewBoundedApprovalMarkerV3(p, boot, marker)
	if err != nil {
		return empty, run, nil, err
	}
	scopeDigest, err := w.deliveryBoundedReview.approvalScopeDigest(step)
	pureScope, e2 := workflow.TaskParallelDecisionDeliveryApprovalScopeDigestV2(step)
	frozenScope := s.Created.WriterApprovalScopeDigest
	if step == "program" {
		frozenScope = s.Created.ProgramApprovalScopeDigest
	}
	if err != nil || e2 != nil || scopeDigest != pureScope || scopeDigest != frozenScope {
		return empty, run, nil, errors.Join(ErrTaskConflict, err, e2)
	}
	targetSHA, targetBytes := workflow.TaskParallelDecisionDeliveryExpectedMarkerV2()
	req := TaskParallelDecisionThroughReviewBoundedApprovalRequestV3{WorkflowID: s.WorkflowID, HostLaunch: s.Created.HostLaunch, WorkflowHead: workflow.WorkerDecisionHandoffHeadV1{Sequence: seq, Hash: askHash}, Ask: actual, ApprovalScopeDigest: scopeDigest, ExpectedTargetSHA256: targetSHA, ExpectedTargetBytes: targetBytes}
	return req, run, markerInfo, nil
}

// beginBoundedApprovalV3 is installed only for the already reserved original Run.
// M3's process-owned authority owns the short Host/revocation arbitration; the
// Core callback commits its new event and OperationStarted inside the same guard.
func (p *taskParallelRunV2) beginBoundedApprovalV3(boot *Boot, pending *ports.WaitingApprovalError) ports.BoundedApprovalBeginV1 {
	return func(ctx context.Context, observed ports.BoundedApprovalPendingV1, commit func(domain.BoundedApprovalGrantedPayloadV1, time.Time) error) error {
		w := p.wave
		if w == nil || w.deliveryBoundedReview == nil || w.deliveryBoundedReview.authorization == nil || commit == nil {
			return ErrTaskConflict
		}
		w.mu.Lock()
		defer w.mu.Unlock()
		if p.deliveryBoundedReviewApprovalUsed {
			return ErrTaskConflict
		}
		req, run, marker, e := p.decisionThroughReviewBoundedPendingV3(ctx, boot, pending, nil, nil)
		if e != nil {
			return e
		}
		checkObserved := func(r TaskParallelDecisionThroughReviewBoundedApprovalRequestV3, actual domain.RunProjection) bool {
			a := r.Ask
			plan := ""
			if a.PlanRef != nil {
				plan = a.PlanRef.SHA256
			}
			return observed.RunID == a.RunID && observed.OperationID == a.OperationID && observed.WorkspaceHash == w.hash && observed.CreationEventHash == a.CreationAnchor.EventHash && observed.RunHeadSequence == a.RunHead.Sequence && observed.RunHeadHash == a.RunHead.EventHash &&
				observed.ConfigFingerprint == a.ConfigFingerprint && observed.ToolName == a.ToolName && observed.Fingerprint == a.Fingerprint && observed.ArgumentsSHA256 == a.ArgumentsSHA256 && observed.ArgumentsBytes == a.ArgumentsBytes && observed.WorkspaceObservation == a.ClaimObservation && observed.VerificationID == a.VerificationID && observed.PlanSHA256 == plan && observed.CommandIndex == a.CommandIndex && actual.ID == a.RunID && actual.LastSeq == a.RunHead.Sequence && actual.CurrentTurn != nil && observed.TurnID == *actual.CurrentTurn
		}
		if !checkObserved(req, run) {
			return ErrTaskConflict
		}
		gate, ok := w.gate.(*RuntimeHostParallelV2ClaimGate)
		if !ok || gate == nil {
			return ErrTaskConflict
		}
		// Burn process-local attempt before durable consumption; any failure stops, never falls back.
		p.deliveryBoundedReviewApprovalUsed = true
		derive := func(c context.Context) (workflow.TaskParallelDecisionDeliveryApprovalRequestV3, []workflow.Event, []byte, error) {
			current, actual, _, err := p.decisionThroughReviewBoundedPendingV3(c, boot, pending, nil, marker)
			if err != nil || !reflect.DeepEqual(current, req) || !checkObserved(current, actual) {
				return workflow.TaskParallelDecisionDeliveryApprovalRequestV3{}, nil, nil, errors.Join(ErrTaskConflict, err)
			}
			if err = boundedWorkflowCurrentPolicyV3(boot, current); err != nil {
				return workflow.TaskParallelDecisionDeliveryApprovalRequestV3{}, nil, nil, err
			}
			r, err := w.deliveryBoundedReviewReadV3(c)
			if err != nil || r.Snapshot == nil || r.Snapshot.HeadSeq != current.WorkflowHead.Sequence || r.Snapshot.HeadHash != current.WorkflowHead.Hash {
				return workflow.TaskParallelDecisionDeliveryApprovalRequestV3{}, nil, nil, errors.Join(ErrTaskConflict, err)
			}
			if current.Ask.StepID == "program" {
				snap := r.Snapshot
				if snap.WriterAsk == nil || snap.WriterObserved == nil || snap.WriterApproval == nil || snap.WriterAsk.PhysicalReceiptRef == nil || snap.WriterAsk.ResponseAnchor == nil {
					return workflow.TaskParallelDecisionDeliveryApprovalRequestV3{}, nil, nil, ErrTaskUnverified
				}
				n, wr, events, err := decisionThroughReviewBoundedCompletedV3(c, w.scope.StateDir, snap, w.deliveryBoundedReview.definition, "worker", r.Events, w.body, w.deliveryBoundedReview.choice.Provider)
				if err != nil {
					return workflow.TaskParallelDecisionDeliveryApprovalRequestV3{}, nil, nil, err
				}
				if err = w.deliveryBoundedReviewOwnerV3(c, snap, n); err != nil {
					return workflow.TaskParallelDecisionDeliveryApprovalRequestV3{}, nil, nil, err
				}
				proof, err := decisionThroughReviewBoundedWriterPatchV3(w.scope.StateDir, w.hash, snap, wr, events)
				o := snap.WriterObserved
				if err != nil || proof.Granted != o.ApprovalGranted || proof.Started != o.OperationStarted || proof.Succeeded != o.OperationSucceeded || proof.Appended != o.ToolResult || proof.Ref != o.ToolResultRef {
					return workflow.TaskParallelDecisionDeliveryApprovalRequestV3{}, nil, nil, errors.Join(ErrTaskUnverified, err)
				}
				if _, err = readDecisionThroughReviewBoundedPhysicalV3(w.scope.StateDir, snap, n, events, 1, *snap.WriterAsk.PhysicalReceiptRef, *snap.WriterAsk.ResponseAnchor, w.deliveryBoundedReview.choice.Provider); err != nil {
					return workflow.TaskParallelDecisionDeliveryApprovalRequestV3{}, nil, nil, err
				}
				if _, err = readDecisionThroughReviewBoundedPhysicalV3(w.scope.StateDir, snap, n, events, 2, o.PhysicalReceiptRef, o.ResponseAnchor, w.deliveryBoundedReview.choice.Provider); err != nil {
					return workflow.TaskParallelDecisionDeliveryApprovalRequestV3{}, nil, nil, err
				}
				if err = requireDecisionThroughReviewBoundedCurrentMarkerV3(w.scope, o.WorkspaceObservation); err != nil {
					return workflow.TaskParallelDecisionDeliveryApprovalRequestV3{}, nil, nil, err
				}
			}
			return current, r.Events, w.body, nil
		}
		return w.deliveryBoundedReview.authorization.consumeBoundedWorkflowGrantV2(ctx, gate, derive, func(ctx context.Context, deadline time.Time, consumed workflow.BoundedWorkflowOperationGrantEventV2) error {
			// 本回调仅使用消费门提供的短 context，实际原期限保留 monotonic 值。
			if ctx == nil || ctx.Err() != nil {
				return ErrTaskConflict
			}
			short, ok := ctx.Deadline()
			now := time.Now()
			expires := w.deliveryBoundedReview.created.GrantPin.ExpiresAt
			if !ok || short.After(deadline) || deadline == deadline.Round(0) || deadline.UTC() != expires || !now.Before(deadline) || !now.UTC().Before(expires) {
				return ErrTaskConflict
			}
			// This callback runs under the same exclusive Host gate as exact consume.
			if consumed.Consumption == nil || consumed.GrantDigest != w.deliveryBoundedReview.created.GrantPin.GrantDigest {
				return ErrTaskConflict
			}
			digest, err := consumed.Consumption.Digest()
			if err != nil {
				return err
			}
			current, actual, _, err := deriveCurrentBoundedPendingV3(ctx, p, boot, pending, req, marker)
			if err != nil || !checkObserved(current, actual) {
				return errors.Join(ErrTaskConflict, err)
			}
			rd, err := w.deliveryBoundedReviewReadV3(ctx)
			if err != nil || rd.Snapshot == nil {
				return errors.Join(ErrTaskConflict, err)
			}
			snap := rd.Snapshot
			slot := 1
			kind := workflow.TaskParallelDecisionDeliveryWriterApprovalPinnedV3
			if req.Ask.StepID == "program" {
				slot = 2
				kind = workflow.TaskParallelDecisionDeliveryProgramApprovalPinnedV3
			}
			if consumed.Sequence != uint64(slot) || consumed.Consumption.SlotIndex != slot || !reflect.DeepEqual(consumed.Consumption.Request, req) {
				return ErrTaskConflict
			}
			payload := workflow.TaskParallelDecisionDeliveryApprovalPayloadV3{ExecutionDigest: snap.Created.ExecutionDigest, StepID: req.Ask.StepID, AskEventHash: req.WorkflowHead.Hash, Request: req, GrantDigest: consumed.GrantDigest, SlotIndex: slot, GrantEventSequence: consumed.Sequence, GrantEventHash: consumed.EventHash, ConsumptionDigest: digest}
			ev, err := appendDecisionThroughReviewBoundedV3(ctx, w.store, snap, w.id, w.hash, w.body, kind, payload)
			if err != nil {
				return err
			}
			post, projection, _, err := p.decisionThroughReviewBoundedPendingV3(ctx, boot, pending, &payload, marker)
			if err != nil || !reflect.DeepEqual(post, req) || !checkObserved(post, projection) || boundedWorkflowCurrentPolicyV3(boot, post) != nil || gate.check(ctx) != nil {
				return errors.Join(ErrTaskConflict, err)
			}
			if err = w.deliveryBoundedReview.authorization.checkBoundedWorkflowGrantBeforeCoreV2(ctx, gate, payload, consumed); err != nil {
				return err
			}
			grant := snap.Created.GrantPin
			a := req.Ask
			plan := ""
			if a.PlanRef != nil {
				plan = a.PlanRef.SHA256
			}
			proof := domain.BoundedApprovalGrantedPayloadV1{AuthorizationSource: "bounded-user-grant", UserDecisionID: grant.UserDecisionID, UserDecisionProofSHA256: grant.UserDecisionProofSHA256, ConsentReviewDigest: grant.ConsentReviewDigest, GrantDigest: grant.GrantDigest, WorkflowID: string(w.id), ExecutionDigest: snap.Created.ExecutionDigest, HostLaunchSHA256: snap.Created.HostLaunch.LaunchSHA256, ClaimEventHash: a.ClaimEventHash, ApprovalScopeDigest: req.ApprovalScopeDigest, WorkflowAskEventHash: req.WorkflowHead.Hash, WorkflowApprovalEventHash: ev.EventHash, GrantConsumeEventHash: consumed.EventHash, Fingerprint: a.Fingerprint, ArgumentsSHA256: a.ArgumentsSHA256, ConfigFingerprint: a.ConfigFingerprint, WorkspaceObservation: a.ClaimObservation, RunAskEventHash: a.ApprovalRequested.EventHash, ToolName: a.ToolName, VerificationID: a.VerificationID, PlanSHA256: plan, SlotIndex: slot, WorkflowApprovalSequence: ev.Seq, GrantConsumeSequence: consumed.Sequence, RunAskSequence: a.ApprovalRequested.Sequence, ArgumentsBytes: a.ArgumentsBytes, CommandIndex: a.CommandIndex, StoreDevice: grant.StoreDevice, StoreInode: grant.StoreInode, GrantExpiresAt: grant.ExpiresAt}
			return commit(proof, deadline)
		})
	}
}
func deriveCurrentBoundedPendingV3(ctx context.Context, p *taskParallelRunV2, boot *Boot, pending *ports.WaitingApprovalError, expected workflow.TaskParallelDecisionDeliveryApprovalRequestV3, marker os.FileInfo) (workflow.TaskParallelDecisionDeliveryApprovalRequestV3, domain.RunProjection, os.FileInfo, error) {
	r, run, info, e := p.decisionThroughReviewBoundedPendingV3(ctx, boot, pending, nil, marker)
	if e != nil || !reflect.DeepEqual(r, expected) {
		return r, run, info, errors.Join(ErrTaskConflict, e)
	}
	return r, run, info, nil
}
func boundedWorkflowCurrentPolicyV3(boot *Boot, request workflow.TaskParallelDecisionDeliveryApprovalRequestV3) error {
	if boot == nil || boot.Gate == nil {
		return ErrTaskConflict
	}
	a := request.Ask
	var d contract.AuthorizationDecision
	raw, e := workflow.WorkerDecisionDeliveryPatchArgumentsV2()
	if e != nil {
		return e
	}
	switch a.StepID {
	case "worker":
		d, e = boot.Gate.Decide("apply_patch", raw)
	case "program":
		if a.PlanRef == nil {
			return ErrTaskConflict
		}
		raw, e = workflow.WorkerDecisionDeliveryProgramArgumentsV2()
		if e != nil {
			return e
		}
		d, e = boot.Gate.DecideVerificationWithObservation(raw, a.PlanRef.SHA256, a.CommandIndex, a.ConfigFingerprint, a.ClaimObservation)
	default:
		return ErrTaskConflict
	}
	if e != nil || d.Effect != contract.AuthorizationAsk || d.Fingerprint != a.Fingerprint {
		return errors.Join(ErrTaskConflict, e)
	}
	return nil
}
func (p *taskParallelRunV2) resumeDecisionThroughReviewBoundedWriterApprovalV3(ctx context.Context, boot *Boot, result agent.Result, runErr error) (agent.Result, error) {
	var pending *ports.WaitingApprovalError
	if p.node.ID != "worker" || !errors.As(runErr, &pending) {
		return result, runErr
	}
	if _, e := p.deliveryBoundedReviewObserveAskV3(ctx, boot, runErr); e != nil {
		return result, e
	}
	observation, e := boot.Loop.VerificationWorkspace.Observation()
	if e != nil || observation != p.node.ClaimObservation {
		return result, errors.Join(ErrTaskConflict, e)
	}
	p.wave.mu.Lock()
	_, actual, _, e := p.decisionThroughReviewBoundedPendingV3(ctx, boot, pending, nil, nil)
	p.wave.mu.Unlock()
	if e != nil {
		return result, e
	}
	input := agent.RunInput{RunID: actual.ID, WorkspaceHash: boot.WorkspaceHash, ResumeInvocation: domain.NewID(rangeCompactInvocationPrefix), ResumeFromSeq: actual.LastSeq, ResumeObservation: observation}
	return boot.Loop.ResumeBoundedApprovalV1(ctx, input, p.beginBoundedApprovalV3(boot, pending))
}
func (p *taskParallelRunV2) resumeDecisionThroughReviewBoundedProgramApprovalV3(ctx context.Context, service Service, boot *Boot, first domain.Event, result RunResult, runErr error, calls []ports.ToolCall) (RunResult, error) {
	var pending *ports.WaitingApprovalError
	if p.node.ID != "program" || p.plan == nil || !errors.As(runErr, &pending) {
		return result, runErr
	}
	if _, e := p.deliveryBoundedReviewObserveAskV3(ctx, boot, runErr); e != nil {
		return result, e
	}
	budget, stop, e := runBudgetContext(ctx, first.OccurredAt, p.config)
	if e != nil {
		return result, e
	}
	defer stop()
	if e = requireDecisionDeliveryThroughReviewProgramConfinementV2(p.wave.scope); e != nil {
		return result, e
	}
	observation, e := boot.Loop.VerificationWorkspace.Observation()
	if e != nil || observation != p.node.ClaimObservation {
		return result, errors.Join(ErrTaskConflict, e)
	}
	p.wave.mu.Lock()
	_, actual, _, e := p.decisionThroughReviewBoundedPendingV3(budget, boot, pending, nil, nil)
	p.wave.mu.Unlock()
	if e != nil {
		return result, e
	}
	input := agent.RunInput{RunID: actual.ID, WorkspaceHash: boot.WorkspaceHash, ResumeInvocation: domain.NewID(rangeCompactInvocationPrefix), ResumeFromSeq: actual.LastSeq, ResumeObservation: observation}
	out, e := boot.Loop.ResumeScriptedBoundedApprovalV1(budget, input, p.beginBoundedApprovalV3(boot, pending))
	return projectedRunOutcome(boot.Journal, p.wave.scope.StateDir, boot.WorkspaceHash, actual.ID, out.Response, e)
}
