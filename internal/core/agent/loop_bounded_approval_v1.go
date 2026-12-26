// [INPUT]: 专属 schema7 当前真实 pending Run 与受信 App 注入的短宿主门。
// [OUTPUT]: 一次真实来源授权、原策略及 started 事实，确认后只执行原固定操作。
// [POS]: 不恢复旧 Host，不修复/重放未知提交，不接受普通 Approval 或模型声明。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
package agent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"reflect"
	"sync"
	"time"

	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
	"github.com/fxbin/cairn/internal/ports"
)

var errBoundedApprovalV1 = errors.New("bounded approval unavailable or unconfirmed; stop without retry")

// boundedPendingV1 聚合本次授权前重新核验的原事件和操作身份。
type boundedPendingV1 struct {
	pins                ports.BoundedApprovalPendingV1
	events              []domain.Event
	projection          domain.RunProjection
	call                ports.ToolCall
	proposal            verificationProposalPayload
	command             VerificationCommand
	commandsFingerprint string
	startObservation    string
	mutationSeq         uint64
	decision            AuthorizationDecision
	started             operationPayload
	grantExpiresAt      time.Time
	grantDeadline       time.Time
}

// boundedApprovalDeadlineCurrentV1 同时要求真实进程单调时间和原持久 UTC 范围。
// Round(0) 清除 Go monotonic reading；外部序列化时间无法代替原进程期限。
func boundedApprovalDeadlineCurrentV1(now, deadline, utc time.Time) bool {
	return !deadline.IsZero() && deadline != deadline.Round(0) && !utc.IsZero() && utc.Location() == time.UTC && deadline.UTC().Equal(utc) && now.Before(deadline) && now.UTC().Before(utc)
}

// boundedApprovalHashV1 返回原始授权字节的规范摘要。
func boundedApprovalHashV1(raw []byte) string {
	h := sha256.Sum256(raw)
	return "sha256:" + hex.EncodeToString(h[:])
}

// loadBoundedPendingV1 仅读取活的原 Ask；不进入普通 Resume 的补写、重派或取消修复。
func (loop *Loop) loadBoundedPendingV1(ctx context.Context, input RunInput, script bool) (boundedPendingV1, error) {
	var out boundedPendingV1
	if ctx.Err() != nil || loop.Journal == nil || loop.Gate == nil || loop.Tools == nil || (!script && loop.Provider == nil) || input.RunID == "" || input.WorkspaceHash == "" {
		return out, errBoundedApprovalV1
	}
	events, e := loop.Journal.Load(ctx, input.RunID)
	if e != nil || len(events) < 5 {
		return out, errors.Join(errBoundedApprovalV1, e)
	}
	media := domain.BoundedApprovalCreatedMediaV1(events[0])
	if (script && media != domain.BoundedApprovalProgramMediaV1) || (!script && media != domain.BoundedApprovalRunMediaV1) {
		return out, errBoundedApprovalV1
	}
	p, e := domain.Replay(events)
	last := events[len(events)-1]
	if e != nil || p.ID != input.RunID || p.WorkspaceHash != input.WorkspaceHash || p.ConfigFingerprint != loop.ConfigFingerprint || p.State != domain.RunRunning || p.PendingApproval == nil || p.PendingOperation != nil || p.CurrentTurn == nil || len(p.StartedOperations()) != 0 || p.RequiresFreshApproval(p.PendingApproval.Fingerprint) ||
		last.Type != domain.EventApprovalRequested || last.OperationID == nil || last.TurnID == nil || *last.OperationID != p.PendingApproval.OperationID || *last.TurnID != *p.CurrentTurn || input.ResumeFromSeq != last.Seq || input.ResumeObservation == "" || (!script && input.ResumeInvocation == "") {
		return out, errors.Join(errBoundedApprovalV1, e)
	}
	var props, requests, responses int
	for _, ev := range events {
		switch ev.Type {
		case domain.EventToolCallProposed, domain.EventVerificationCommandProposed:
			props++
		case domain.EventModelRequestStarted:
			requests++
		case domain.EventModelResponseFinished:
			responses++
		case domain.EventOperationStarted, domain.EventApprovalGranted, domain.EventApprovalGrantedBoundedV1, domain.EventApprovalDenied, domain.EventOperationReconciled, domain.EventRunResumed:
			return out, errBoundedApprovalV1
		}
	}
	if props != 1 || script && (requests != 0 || responses != 0) || !script && (requests != 1 || responses != 1) {
		return out, errBoundedApprovalV1
	}
	op, turn := p.PendingApproval.OperationID, *p.CurrentTurn
	obs, e := loop.verificationObservation()
	if e != nil || obs != input.ResumeObservation {
		return out, errors.Join(errBoundedApprovalV1, e)
	}
	out.events, out.projection = events, p
	out.pins = ports.BoundedApprovalPendingV1{RunID: p.ID, TurnID: turn, OperationID: op, WorkspaceHash: p.WorkspaceHash, CreationEventHash: events[0].EventHash, RunHeadHash: last.EventHash, RunHeadSequence: last.Seq, ConfigFingerprint: p.ConfigFingerprint, Fingerprint: p.PendingApproval.Fingerprint, WorkspaceObservation: obs}
	if script {
		v, ok := proposedVerificationCommand(events, op)
		// 固定新模式只允许这一条已冻结的原命令；绝不转入工具或剩余命令执行。
		if !ok || v.PlanRef == nil || v.CommandIndex != 0 || !bytes.Equal(v.Arguments, domain.BoundedApprovalArgumentsV1(2)) {
			return boundedPendingV1{}, errBoundedApprovalV1
		}
		fp, e := persistedVerificationCommandsFingerprint(events, turn, v.VerificationID)
		if e != nil {
			return boundedPendingV1{}, e
		}
		cmds, _, e := loop.verificationCommands(v.VerificationID, v.PlanRef, fp)
		if e != nil || len(cmds) != 1 || cmds[0].ID != "check" || !equalVerificationArguments(cmds[0].Arguments, v.Arguments) {
			return boundedPendingV1{}, errors.Join(errBoundedApprovalV1, e)
		}
		start, mutation, e := verificationStartBinding(events, turn, v.VerificationID)
		if e != nil || start != obs {
			return boundedPendingV1{}, errors.Join(errBoundedApprovalV1, e)
		}
		if e = loop.verificationEnvironmentReady(ctx, cmds[0].Arguments); e != nil {
			return boundedPendingV1{}, e
		}
		decision, e := loop.decideVerification(v.Arguments, v.PlanRef.SHA256, v.CommandIndex, obs)
		if e != nil || decision.Effect != AuthorizationAsk || decision.Fingerprint != out.pins.Fingerprint {
			return boundedPendingV1{}, errors.Join(errBoundedApprovalV1, e)
		}
		out.call = ports.ToolCall{Name: "exec_command", Arguments: v.Arguments}
		out.proposal, out.command, out.commandsFingerprint, out.startObservation, out.mutationSeq, out.decision = v, cmds[0], fp, start, mutation, decision
		out.pins.ToolName, out.pins.VerificationID, out.pins.PlanSHA256, out.pins.CommandIndex = "exec_command", v.VerificationID, v.PlanRef.SHA256, v.CommandIndex
		out.started = loop.startedOperationPayload("exec_command", contract.SideEffectProcess, false)
	} else {
		call, ok := proposedToolCall(events, op)
		if !ok || call.Name != "apply_patch" || !bytes.Equal(call.Arguments, domain.BoundedApprovalArgumentsV1(1)) {
			return boundedPendingV1{}, errBoundedApprovalV1
		}
		response, found := completedModelResponseForTurn(events, turn)
		if !found || len(response.ToolCalls) != 1 || !reflect.DeepEqual(response.ToolCalls[0], call) || loop.VerificationAutoAfterPatch {
			return boundedPendingV1{}, errBoundedApprovalV1
		}
		decision, e := loop.Gate.Decide(call.Name, call.Arguments)
		if e != nil || decision.Effect != AuthorizationAsk || decision.Fingerprint != out.pins.Fingerprint || loop.Tools.SideEffect(call.Name) != contract.SideEffectWorkspace {
			return boundedPendingV1{}, errors.Join(errBoundedApprovalV1, e)
		}
		if e = loop.validateResultObservers(call.Name); e != nil {
			return boundedPendingV1{}, e
		}
		plan, e := loop.planPatch(call.Arguments)
		if e != nil || plan.Path != "answer.txt" || plan.Mode != "create" || plan.Exists || plan.BeforeHash != "absent" || plan.AfterHash != boundedApprovalHashV1([]byte("fixture-result\n")) || (plan.After != nil && !bytes.Equal(plan.After, []byte("fixture-result\n"))) {
			return boundedPendingV1{}, errors.Join(errBoundedApprovalV1, e)
		}
		out.call, out.decision = call, decision
		out.pins.ToolName = call.Name
		out.started = loop.startedOperationPayload(call.Name, contract.SideEffectWorkspace, false)
		out.started.PlannedPath, out.started.PlannedBefore, out.started.PlannedAfter = plan.Path, plan.BeforeHash, plan.AfterHash
	}
	if e = loop.ensureToolBudget(ctx, input.RunID); e != nil {
		return boundedPendingV1{}, e
	}
	out.pins.ArgumentsSHA256 = boundedApprovalHashV1(out.call.Arguments)
	out.pins.ArgumentsBytes = int64(len(out.call.Arguments))
	return out, nil
}

// boundedApprovalMatchesPendingV1 逐项核对原挑战和未决操作，不接受跨槽授权。
func boundedApprovalMatchesPendingV1(p domain.BoundedApprovalGrantedPayloadV1, n ports.BoundedApprovalPendingV1, script bool) bool {
	slot := 1
	if script {
		slot = 2
	}
	return p.Validate() == nil && p.SlotIndex == slot && p.Fingerprint == n.Fingerprint && p.ToolName == n.ToolName && p.ArgumentsSHA256 == n.ArgumentsSHA256 && p.ArgumentsBytes == n.ArgumentsBytes && p.ConfigFingerprint == n.ConfigFingerprint && p.WorkspaceObservation == n.WorkspaceObservation && p.RunAskSequence == n.RunHeadSequence && p.RunAskEventHash == n.RunHeadHash && p.VerificationID == n.VerificationID && p.PlanSHA256 == n.PlanSHA256 && p.CommandIndex == n.CommandIndex
}

// appendBoundedBeginV1 不使用旧 append 的冲突重试或锁内 sink。每条原始
// Journal CAS 必须返回与预生成事件全相等；任何错误保留事实且不向后执行。
func (loop *Loop) appendBoundedBeginV1(ctx context.Context, p *boundedPendingV1, d domain.EventDraft) (domain.Event, error) {
	var zero domain.Event
	if ctx.Err() != nil {
		return zero, ctx.Err()
	}
	d.EventID = domain.NewID("evt")
	now := time.Now()
	d.OccurredAt = now.UTC()
	if !boundedApprovalDeadlineCurrentV1(now, p.grantDeadline, p.grantExpiresAt) {
		return zero, errBoundedApprovalV1
	}
	if e := p.projection.ValidateDraft(d); e != nil {
		return zero, e
	}
	want, e := domain.NewEvent(d, p.projection.LastSeq+1, p.events[len(p.events)-1].EventHash)
	if e != nil {
		return zero, e
	}
	actual, e := loop.Journal.Append(ctx, p.projection.LastSeq, d)
	if e != nil || !reflect.DeepEqual(actual, want) {
		return zero, errors.Join(errBoundedApprovalV1, e)
	}
	if e = p.projection.Apply(actual); e != nil {
		return zero, e
	}
	p.events = append(p.events, actual)
	return actual, nil
}

// beginBoundedApprovalV1 在受信宿主短门里重读原 Ask、Policy ASK、预授来源，
// 一次写真实 grant/policy/started；短门返回后再执行工具，撤销不能回滚已开始事实。
func (loop *Loop) beginBoundedApprovalV1(ctx context.Context, input RunInput, script bool, begin ports.BoundedApprovalBeginV1) (boundedPendingV1, []domain.Event, error) {
	initial, e := loop.loadBoundedPendingV1(ctx, input, script)
	if e != nil || begin == nil {
		return boundedPendingV1{}, nil, errors.Join(errBoundedApprovalV1, e)
	}
	var mu sync.Mutex
	var closed, attempted, confirmed, invalid bool
	var started boundedPendingV1
	var emitted []domain.Event
	e = begin(ctx, initial.pins, func(payload domain.BoundedApprovalGrantedPayloadV1, deadline time.Time) error {
		mu.Lock()
		defer mu.Unlock()
		if closed || attempted {
			invalid = true
			return errBoundedApprovalV1
		}
		attempted = true
		if payload.Validate() != nil || !boundedApprovalDeadlineCurrentV1(time.Now(), deadline, payload.GrantExpiresAt) {
			return errBoundedApprovalV1
		}
		// 期限仅约束真实启动前的短 CAS，不传给已开始的物理操作。
		shortCtx, cancel := context.WithDeadline(ctx, deadline)
		defer cancel()
		p, e := loop.loadBoundedPendingV1(shortCtx, input, script)
		if e != nil || p.pins != initial.pins || !reflect.DeepEqual(p.events, initial.events) || !boundedApprovalMatchesPendingV1(payload, p.pins, script) {
			return errors.Join(errBoundedApprovalV1, e)
		}
		p.grantExpiresAt = payload.GrantExpiresAt
		p.grantDeadline = deadline
		turn, op := p.pins.TurnID, p.pins.OperationID
		drafts := []domain.EventDraft{
			{RunID: input.RunID, WorkspaceHash: input.WorkspaceHash, Type: domain.EventApprovalGrantedBoundedV1, TurnID: &turn, OperationID: &op, Payload: mustJSON(payload)},
		}
		if !script {
			drafts = append(drafts, domain.EventDraft{RunID: input.RunID, WorkspaceHash: input.WorkspaceHash, Type: domain.EventRunResumed, Payload: mustJSON(struct {
				Invocation           string `json:"invocation"`
				FromSeq              uint64 `json:"from_seq"`
				WorkspaceObservation string `json:"workspace_observation"`
			}{input.ResumeInvocation, input.ResumeFromSeq, input.ResumeObservation})})
		}
		drafts = append(drafts, domain.EventDraft{RunID: input.RunID, WorkspaceHash: input.WorkspaceHash, Type: domain.EventPolicyDecided, TurnID: &turn, OperationID: &op, Payload: mustJSON(struct {
			Effect      string `json:"effect"`
			Rule        string `json:"rule"`
			Fingerprint string `json:"fingerprint"`
		}{"allow", domain.BoundedApprovalPolicyRuleV1, p.pins.Fingerprint})},
			domain.EventDraft{RunID: input.RunID, WorkspaceHash: input.WorkspaceHash, Type: domain.EventOperationStarted, TurnID: &turn, OperationID: &op, Payload: mustJSON(p.started)})
		for _, draft := range drafts {
			ev, x := loop.appendBoundedBeginV1(shortCtx, &p, draft)
			if x != nil {
				return x
			}
			emitted = append(emitted, ev)
		}
		actual, x := loop.Journal.Load(shortCtx, input.RunID)
		if x != nil || shortCtx.Err() != nil || !boundedApprovalDeadlineCurrentV1(time.Now(), p.grantDeadline, p.grantExpiresAt) || !reflect.DeepEqual(actual, p.events) {
			return errors.Join(errBoundedApprovalV1, x)
		}
		replay, x := domain.Replay(actual)
		if x != nil || replay.PendingOperation == nil || replay.PendingOperation.ID != op || replay.PendingApproval != nil {
			return errors.Join(errBoundedApprovalV1, x)
		}
		started = p
		confirmed = true
		return nil
	})
	mu.Lock()
	closed = true
	good := attempted && confirmed && !invalid
	mu.Unlock()
	if e != nil || !good || ctx.Err() != nil || !boundedApprovalDeadlineCurrentV1(time.Now(), started.grantDeadline, started.grantExpiresAt) {
		return boundedPendingV1{}, nil, errors.Join(errBoundedApprovalV1, e, ctx.Err())
	}
	// 宿主同步门已经返回。锁内绝不触及任意 sink、工具、模型或用户等待。
	if loop.startedOperationsKnown {
		loop.startedOperations++
	}
	return started, emitted, nil
}

// ResumeBoundedApprovalV1 只接受专属 Writer 的同一真实 pending Ask。
func (loop *Loop) ResumeBoundedApprovalV1(ctx context.Context, input RunInput, begin ports.BoundedApprovalBeginV1) (Result, error) {
	p, events, e := loop.beginBoundedApprovalV1(ctx, input, false, begin)
	if e != nil {
		return Result{RunID: input.RunID}, e
	}
	for _, ev := range events {
		if loop.OnEvent != nil {
			loop.OnEvent(ev)
		}
	}
	if ctx.Err() != nil {
		return Result{RunID: input.RunID}, ctx.Err()
	}
	input.Task = p.projection.Task
	input.ResumeInvocation = ""
	loop.boundedContinuationV1 = true
	defer func() { loop.boundedContinuationV1 = false }()
	return loop.settleResumedApprovedToolV1(ctx, &p.projection, input, p.pins.TurnID, p.pins.OperationID, p.call, p.decision, true, p.grantExpiresAt, p.grantDeadline)
}

// ResumeScriptedBoundedApprovalV1 只接受唯一固定 Program 验证原 Ask。
// 不进入普通 script 恢复或剩余命令派发。
func (loop *Loop) ResumeScriptedBoundedApprovalV1(ctx context.Context, input RunInput, begin ports.BoundedApprovalBeginV1) (Result, error) {
	p, events, e := loop.beginBoundedApprovalV1(ctx, input, true, begin)
	if e != nil {
		return Result{RunID: input.RunID}, e
	}
	for _, ev := range events {
		if loop.OnEvent != nil {
			loop.OnEvent(ev)
		}
	}
	if ctx.Err() != nil {
		return Result{RunID: input.RunID}, ctx.Err()
	}
	input.Task = p.projection.Task
	input.ResumeInvocation = ""
	if e = loop.executeStartedVerificationCommandV1(ctx, &p.projection, input, p.pins.TurnID, p.pins.OperationID, p.command, p.pins.WorkspaceObservation, p.proposal, p.grantExpiresAt, p.grantDeadline); e != nil {
		return Result{RunID: input.RunID}, e
	}
	// 已核实的一项固定计划，索引1直接收束原验收，不执行下一条。
	cmds, _, e := loop.verificationCommands(p.proposal.VerificationID, p.proposal.PlanRef, p.commandsFingerprint)
	if e != nil || len(cmds) != 1 || !equalVerificationArguments(cmds[0].Arguments, p.command.Arguments) {
		return Result{RunID: input.RunID}, errors.Join(errBoundedApprovalV1, e)
	}
	if e = loop.runVerificationCommands(ctx, &p.projection, input, p.pins.TurnID, p.proposal.VerificationID, p.proposal.PlanRef, p.commandsFingerprint, 1, p.startObservation, p.mutationSeq); e != nil {
		return Result{RunID: input.RunID}, e
	}
	return loop.completeScriptedRun(ctx, &p.projection, input, p.pins.TurnID)
}
