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

// TaskParallelDecisionThroughReviewApprovalRequestV2 是本次唯一实际 Ask 的完整领域声明。
type TaskParallelDecisionThroughReviewApprovalRequestV2 = workflow.TaskParallelDecisionDeliveryApprovalRequestV2

// TaskParallelDecisionThroughReviewApprovalDecisionV2 仅是显式操作者对同一实际 Ask 的完整答复，不是 Core 已批准。
type TaskParallelDecisionThroughReviewApprovalDecisionV2 = workflow.TaskParallelDecisionDeliveryApprovalDecisionV2

// TaskParallelDecisionThroughReviewApproverV2 在真实前台 Host 内分别观察 Writer 与 Program 独立待审批点。
type TaskParallelDecisionThroughReviewApproverV2 func(context.Context, TaskParallelDecisionThroughReviewApprovalRequestV2) (TaskParallelDecisionThroughReviewApprovalDecisionV2, error)

// cloneDecisionThroughReviewApprovalRequestV2 不让外部回调改写原请求中的指针子对象。
func cloneDecisionThroughReviewApprovalRequestV2(r TaskParallelDecisionThroughReviewApprovalRequestV2) TaskParallelDecisionThroughReviewApprovalRequestV2 {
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

// decisionThroughReviewApprovalMarkerV2 核对实际 create-only 目标或已结算 Writer 的完整私有标记。
func decisionThroughReviewApprovalMarkerV2(p *taskParallelRunV2, boot *Boot, expected os.FileInfo) (os.FileInfo, error) {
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

// decisionThroughReviewPendingArgumentsV2 冷到原提议行核对未经改写的完整参数、冻结命令与实际批准坐标。
func decisionThroughReviewPendingArgumentsV2(p *taskParallelRunV2, ask workflow.TaskParallelDecisionDeliveryAskPayloadV2, events []domain.Event) error {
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

// decisionThroughReviewPendingV2 读取同一实际未开始的操作、唯一 owner、冻结配置与现时目标。
// approved 非 nil 时只接受刚提交的精确审批意图头，Journal 仍必须保持原未批准 Ask。
func (p *taskParallelRunV2) decisionThroughReviewPendingV2(ctx context.Context, boot *Boot, pending *ports.WaitingApprovalError, approved *workflow.TaskParallelDecisionDeliveryApprovalPayloadV2, marker os.FileInfo) (TaskParallelDecisionThroughReviewApprovalRequestV2, domain.RunProjection, os.FileInfo, error) {
	var empty TaskParallelDecisionThroughReviewApprovalRequestV2
	var run domain.RunProjection
	w := p.wave
	if !decisionDeliveryThroughReviewPlatformSupportedV2() || w == nil || w.deliveryReview == nil || !p.deliveryReviewRoleV2() || pending == nil || boot == nil || p.node.Claim == nil || (p.node.ID != "worker" && p.node.ID != "program") ||
		pending.RunID != p.node.Claim.RunID || pending.OperationID == "" || pending.Fingerprint == "" || boot.Config.Fingerprint() != p.config.Fingerprint() || boot.WorkspaceHash != w.hash || boot.Workspace.Root != w.scope.Workspace {
		return empty, run, nil, ErrTaskConflict
	}
	step := p.node.ID
	if err := w.gate.check(ctx); err != nil {
		return empty, run, nil, err
	}
	if err := w.deliveryReviewScopeCurrentV2(ctx, step == "program"); err != nil {
		return empty, run, nil, err
	}
	r, err := w.deliveryReviewReadV2(ctx)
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
	owner, err := w.store.ReadTaskParallelDecisionDeliveryRunOwnerV2(ctx, w.hash, ask.RunID, w.body)
	if err != nil || owner.WorkflowID != s.WorkflowID || owner.Head != (workflowsqlite.TaskParallelHeadV2{Sequence: s.HeadSeq, Hash: s.HeadHash}) || !reflect.DeepEqual(owner.Node, *n) || !reflect.DeepEqual(owner.Created, s.Created) {
		return empty, run, nil, errors.Join(ErrTaskConflict, err)
	}
	events, err := boot.Journal.Load(ctx, ask.RunID)
	if err != nil || len(events) == 0 || events[0].EventID != n.Claim.CreationEventID || events[0].EventHash != ask.CreationAnchor.EventHash || events[len(events)-1].Seq != ask.RunHead.Sequence || events[len(events)-1].EventHash != ask.RunHead.EventHash {
		return empty, run, nil, errors.Join(ErrStateCorrupt, err)
	}
	var pin *workflow.WorkerDecisionDeliveryPinV2
	if step == "worker" {
		pin = s.Delivery
	}
	run, err = readDecisionThroughReviewRunV2(ctx, w.scope.StateDir, s, w.deliveryReview.definition, *n, p.prompt, pin, events, w.deliveryReview.choice.Provider)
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
	actual, err := decisionThroughReviewAskFromJournalV2(s, *n, run, events, physical, response, w.deliveryReview.choice.Provider)
	if err != nil || !reflect.DeepEqual(actual, *ask) {
		return empty, run, nil, errors.Join(ErrTaskConflict, err)
	}
	if step == "worker" {
		if ask.PhysicalReceiptRef == nil || ask.ResponseAnchor == nil {
			return empty, run, nil, ErrTaskConflict
		}
		if _, err = readDecisionThroughReviewPhysicalV2(w.scope.StateDir, s, *n, events, 1, physical, response, w.deliveryReview.choice.Provider); err != nil {
			return empty, run, nil, err
		}
	} else if step == "program" {
		if err = validateDecisionThroughReviewProgramPlanV2(w.scope.StateDir, w.hash, s, actual, events); err != nil {
			return empty, run, nil, err
		}
	}
	if err = decisionThroughReviewPendingArgumentsV2(p, actual, events); err != nil {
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
	markerInfo, err := decisionThroughReviewApprovalMarkerV2(p, boot, marker)
	if err != nil {
		return empty, run, nil, err
	}
	scopeDigest, err := w.deliveryReview.approvalScopeDigest(step)
	pureScope, e2 := workflow.TaskParallelDecisionDeliveryApprovalScopeDigestV2(step)
	frozenScope := s.Created.WriterApprovalScopeDigest
	if step == "program" {
		frozenScope = s.Created.ProgramApprovalScopeDigest
	}
	if err != nil || e2 != nil || scopeDigest != pureScope || scopeDigest != frozenScope {
		return empty, run, nil, errors.Join(ErrTaskConflict, err, e2)
	}
	targetSHA, targetBytes := workflow.TaskParallelDecisionDeliveryExpectedMarkerV2()
	req := TaskParallelDecisionThroughReviewApprovalRequestV2{WorkflowID: s.WorkflowID, HostLaunch: s.Created.HostLaunch, WorkflowHead: workflow.WorkerDecisionHandoffHeadV1{Sequence: seq, Hash: askHash}, Ask: actual, ApprovalScopeDigest: scopeDigest, ExpectedTargetSHA256: targetSHA, ExpectedTargetBytes: targetBytes}
	return req, run, markerInfo, nil
}

// approveDecisionThroughReviewPendingV2 一次发现真实 Ask，等待独立操作者答复，重新核验并持久化唯一意图。
// 等待时不持 dispatch.lock；停止或回执未知立即停止。意图成功仍须原 Core 后续真实授权和操作。
func (p *taskParallelRunV2) approveDecisionThroughReviewPendingV2(ctx context.Context, boot *Boot, runErr error) (ports.Approval, domain.RunProjection, error) {
	var pending *ports.WaitingApprovalError
	if !errors.As(runErr, &pending) {
		return ports.Approval{}, domain.RunProjection{}, runErr
	}
	w := p.wave
	if w == nil || w.deliveryReview == nil || w.deliveryReview.approve == nil || !p.deliveryReviewRoleV2() {
		return ports.Approval{}, domain.RunProjection{}, ErrTaskConflict
	}
	w.mu.Lock()
	if p.deliveryReviewApprovalUsed {
		w.mu.Unlock()
		return ports.Approval{}, domain.RunProjection{}, ErrTaskConflict
	}
	p.deliveryReviewApprovalUsed = true
	w.mu.Unlock()
	if _, err := p.deliveryReviewObserveAskV2(ctx, boot, runErr); err != nil {
		return ports.Approval{}, domain.RunProjection{}, err
	}
	w.mu.Lock()
	request, run, marker, err := p.decisionThroughReviewPendingV2(ctx, boot, pending, nil, nil)
	w.mu.Unlock()
	if err != nil {
		return ports.Approval{}, run, err
	}
	if err = w.gate.check(ctx); err != nil {
		return ports.Approval{}, run, err
	}
	decision, err := w.deliveryReview.approve(ctx, cloneDecisionThroughReviewApprovalRequestV2(request))
	if err != nil {
		return ports.Approval{}, run, err
	}
	decision.Request = cloneDecisionThroughReviewApprovalRequestV2(decision.Request)
	if !reflect.DeepEqual(decision.Request, request) || !decision.Approve {
		return ports.Approval{}, run, ErrTaskConflict
	}
	digest, err := workflow.TaskParallelDecisionDeliveryApprovalDigestV2(decision)
	if err != nil {
		return ports.Approval{}, run, err
	}
	payload := workflow.TaskParallelDecisionDeliveryApprovalPayloadV2{ExecutionDigest: request.Ask.ExecutionDigest, StepID: p.node.ID, AskEventHash: request.WorkflowHead.Hash, Decision: decision, DecisionDigest: digest}
	kind := workflow.TaskParallelDecisionDeliveryWriterApprovalPinnedV2
	if p.node.ID == "program" {
		kind = workflow.TaskParallelDecisionDeliveryProgramApprovalPinnedV2
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	again, actual, _, err := p.decisionThroughReviewPendingV2(ctx, boot, pending, nil, marker)
	if err != nil || !reflect.DeepEqual(again, request) {
		return ports.Approval{}, run, errors.Join(ErrTaskConflict, err)
	}
	raw, err := workflow.EncodeTaskParallelPayloadV2(payload)
	if err != nil {
		return ports.Approval{}, run, err
	}
	// 仅原短 CAS 持 dispatch.lock，不等待人、不装配模型或执行工具。
	err = w.gate.WithHostClaimGate(ctx, func() error {
		current, _, _, err := p.decisionThroughReviewPendingV2(ctx, boot, pending, nil, marker)
		if err != nil || !reflect.DeepEqual(current, request) {
			return errors.Join(ErrTaskConflict, err)
		}
		receipt, err := w.store.AppendTaskParallelDecisionDeliveryV2(ctx, workflowsqlite.TaskParallelHeadV2{Sequence: request.WorkflowHead.Sequence, Hash: request.WorkflowHead.Hash}, workflow.EventDraft{WorkflowID: w.id, WorkspaceHash: w.hash, Type: kind, OccurredAt: time.Now().UTC(), Payload: raw}, domain.NewID("wfe"), w.body)
		if err != nil {
			return err
		}
		if !receipt.Confirmed || receipt.ReadbackHead != (workflowsqlite.TaskParallelHeadV2{Sequence: request.WorkflowHead.Sequence + 1, Hash: receipt.Attempted.EventHash}) {
			return workflowsqlite.ErrTaskParallelCommitUnconfirmedV2
		}
		return nil
	})
	if err != nil {
		return ports.Approval{}, actual, err
	}
	post, actual, _, err := p.decisionThroughReviewPendingV2(ctx, boot, pending, &payload, marker)
	if err != nil || !reflect.DeepEqual(post, request) {
		return ports.Approval{}, run, errors.Join(ErrTaskConflict, err)
	}
	if err = w.gate.check(ctx); err != nil {
		return ports.Approval{}, actual, err
	}
	return ports.Approval{Fingerprint: request.Ask.Fingerprint, Approve: true, Reason: decision.Reason}, actual, nil
}

// resumeDecisionThroughReviewWriterApprovalV2 只在当前 Writer 原 Boot 真实 pending 时一次调用原 Loop.Resume。
func (p *taskParallelRunV2) resumeDecisionThroughReviewWriterApprovalV2(ctx context.Context, boot *Boot, result agent.Result, runErr error) (agent.Result, error) {
	var pending *ports.WaitingApprovalError
	if p.node.ID != "worker" || !errors.As(runErr, &pending) {
		return result, runErr
	}
	approval, actual, err := p.approveDecisionThroughReviewPendingV2(ctx, boot, runErr)
	if err != nil {
		return result, err
	}
	observation, err := boot.Loop.VerificationWorkspace.Observation()
	if err != nil || observation != p.node.ClaimObservation {
		return result, errors.Join(ErrTaskConflict, err)
	}
	if err = p.wave.gate.check(ctx); err != nil {
		return result, err
	}
	input := agent.RunInput{RunID: actual.ID, WorkspaceHash: boot.WorkspaceHash, ResumeInvocation: domain.NewID(rangeCompactInvocationPrefix), ResumeFromSeq: actual.LastSeq, ResumeObservation: observation}
	// 原 Loop 完成真实 grant/tool result；第二网络请求仍由新 Provider 在实际历史前置声明后守住。
	return boot.Loop.Resume(ctx, input, approval)
}

// resumeDecisionThroughReviewProgramApprovalV2 仅原 Program Boot 的真实固定验证等待一次明确真正批准。
func (p *taskParallelRunV2) resumeDecisionThroughReviewProgramApprovalV2(ctx context.Context, service Service, boot *Boot, first domain.Event, result RunResult, runErr error, calls []ports.ToolCall) (RunResult, error) {
	var pending *ports.WaitingApprovalError
	if p.node.ID != "program" || p.plan == nil || !errors.As(runErr, &pending) {
		return result, runErr
	}
	budget, stop, err := runBudgetContext(ctx, first.OccurredAt, p.config)
	if err != nil {
		return result, err
	}
	defer stop()
	approval, _, err := p.approveDecisionThroughReviewPendingV2(budget, boot, runErr)
	if err != nil {
		return result, err
	}
	if err = requireDecisionDeliveryThroughReviewProgramConfinementV2(p.wave.scope); err != nil {
		return result, err
	}
	if err = p.wave.gate.check(budget); err != nil {
		return result, err
	}
	return service.driveWorkflowScriptRun(budget, boot, first, ResumeOptions{StateDir: p.wave.scope.StateDir, Config: p.config, Approval: approval}, calls)
}
