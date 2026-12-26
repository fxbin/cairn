// [INPUT]: 同一个实际 V2 Host 的工作区租约、已成功的双研究 Run、冻结定义及显式操作决定。
// [OUTPUT]: 唯一写入 Run、原固定程序验证、独立 Review 及等待人工验收；不自动批准或下一任务。
// [POS]: 仅固定响应私有 fixture，复用真实 Core 策略、审批、Journal 与独立报告；无通用恢复。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/fxbin/cairn/internal/capabilities/task"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/cairn/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/core/agent"
	"github.com/fxbin/cairn/internal/domain"
	"github.com/fxbin/cairn/internal/ports"
	"github.com/fxbin/cairn/internal/runtime/lock"
	"github.com/fxbin/cairn/internal/runtime/tools"
)

// TaskParallelToolApprovalRequestV2 只展示同一实际待审批操作的固定身份与有界摘要。
type TaskParallelToolApprovalRequestV2 struct {
	StepID          string             `json:"step_id"`
	RunID           domain.RunID       `json:"run_id"`
	OperationID     domain.OperationID `json:"operation_id"`
	Fingerprint     string             `json:"fingerprint"`
	Summary         string             `json:"summary"`
	ToolName        string             `json:"tool_name"`
	ArgumentsSHA256 string             `json:"arguments_sha256"`
}

// TaskParallelToolApprovalDecisionV2 必须由显式操作者指定真实 Run、操作和指纹；不能作为通用执行许可。
type TaskParallelToolApprovalDecisionV2 struct {
	RunID       domain.RunID       `json:"run_id"`
	OperationID domain.OperationID `json:"operation_id"`
	Fingerprint string             `json:"fingerprint"`
	Approve     bool               `json:"approve"`
	Reason      string             `json:"reason"`
}

// TaskParallelToolApproverV2 仅在当前前台持锁的真实待审批点被调用；缺失或取消不会启动操作。
type TaskParallelToolApproverV2 func(context.Context, TaskParallelToolApprovalRequestV2) (TaskParallelToolApprovalDecisionV2, error)

// TaskParallelGateDecisionV2 固定人审时所见的独立审查及研究来源摘要和当前链头。
type TaskParallelGateDecisionV2 struct {
	WorkflowID               workflow.ID `json:"workflow_id"`
	Sequence                 uint64      `json:"sequence"`
	HeadHash                 string      `json:"head_hash"`
	VerificationDigest       string      `json:"verification_digest"`
	ResearchProvenanceDigest string      `json:"research_provenance_digest"`
	WorkspaceObservation     string      `json:"workspace_observation"`
	Decision                 string      `json:"decision"`
	Reason                   string      `json:"reason"`
}

// taskParallelFixtureRootCWDV2 与原 Workspace.Resolve 的空根语义一致；不接受任意目录或绝对路径。
func taskParallelFixtureRootCWDV2(cwd string) bool {
	return cwd == "" || cwd == "."
}

// checkTaskParallelTailFixtureV2 仅允许本次明确隔离验收的单一固定程序命令，不把任意脚本作为 V2 能力。
func checkTaskParallelTailFixtureV2(scope TaskScope) error {
	commands := scope.Config.Verification.Commands
	if len(commands) != 1 || commands[0].ID != "check" || !slices.Equal(commands[0].Argv, []string{"/usr/bin/grep", "-x", "fixture-result", "answer.txt"}) ||
		!taskParallelFixtureRootCWDV2(commands[0].CWD) || len(commands[0].Env) != 0 {
		return fmt.Errorf("%w: task parallel V2 through-review requires its fixed isolated marker check", ErrTaskTransition)
	}
	return nil
}

// requireTaskParallelFixtureMarkerAbsentV2 只核本次 create-only 标记缺失，不读取、移除或改写已有目标。
func requireTaskParallelFixtureMarkerAbsentV2(scope TaskScope) error {
	ws, _, err := workspaceFor(scope.Workspace, scope.Config)
	if err != nil {
		return err
	}
	if ws.Root != scope.Workspace {
		return ErrTaskConflict
	}
	// Lstat 不跟随链接；包含悬空链接在内的任何现有目录项均拒绝。
	_, err = os.Lstat(filepath.Join(ws.Root, "answer.txt"))
	if err == nil {
		return fmt.Errorf("%w: task parallel V2 through-review requires absent answer.txt; target already exists", ErrTaskTransition)
	}
	if !errors.Is(err, os.ErrNotExist) {
		return errors.Join(ErrTaskTransition, err)
	}
	return nil
}

// taskParallelFixturePatchV2 限制唯一写入角色的本次 fixture 操作形状；原 Policy 决定和人工确认仍必需。
func taskParallelFixturePatchV2(raw json.RawMessage) bool {
	var p tools.PatchArguments
	return contract.DecodeToolArguments(raw, &p) == nil && p.Path == "answer.txt" && p.Mode == "create" && p.ExpectedSHA256 == "absent" &&
		p.Content != nil && len(*p.Content) > 0 && len(*p.Content) <= 4096 && len(p.Replacements) == 0 && string(contract.Redact([]byte(*p.Content))) == *p.Content
}

// taskParallelFixtureProgramV2 核对真实待审批验证提议仍为明确同意的固定命令。
func taskParallelFixtureProgramV2(raw json.RawMessage) bool {
	args, err := contract.ParseExecArguments(raw)
	return err == nil && slices.Equal(args.Argv, []string{"/usr/bin/grep", "-x", "fixture-result", "answer.txt"}) &&
		taskParallelFixtureRootCWDV2(args.CWD) && len(args.Env) == 0 && len(args.EnvRefs) == 0
}

// taskParallelPendingRequestV2 只由真实 Journal 的同一 Operation 提议及审批事件生成请求。
func taskParallelPendingRequestV2(ctx context.Context, p *taskParallelRunV2, boot *Boot, pending *ports.WaitingApprovalError) (TaskParallelToolApprovalRequestV2, domain.RunProjection, []domain.Event, error) {
	var empty TaskParallelToolApprovalRequestV2
	w := p.wave
	if pending == nil || !p.exactApproverV2() || pending.RunID != p.node.Claim.RunID || pending.OperationID == "" || pending.Fingerprint == "" ||
		(p.node.ID != "worker" && p.node.ID != "program") {
		return empty, domain.RunProjection{}, nil, ErrTaskConflict
	}
	if err := w.gate.check(ctx); err != nil {
		return empty, domain.RunProjection{}, nil, err
	}
	read, err := w.read(ctx)
	if err != nil {
		return empty, domain.RunProjection{}, nil, err
	}
	n, err := w.executionNodeV2(read.Snapshot, p.node.ID)
	if err != nil || n.State != workflow.TaskParallelBoundV2 || n.Claim.RunID != pending.RunID || n.ClaimEventHash != p.node.ClaimEventHash {
		return empty, domain.RunProjection{}, nil, errors.Join(ErrTaskConflict, err)
	}
	events, err := boot.Journal.Load(ctx, pending.RunID)
	if err != nil {
		return empty, domain.RunProjection{}, nil, err
	}
	run, err := w.readRunV2(ctx, read, n, events)
	if err != nil || run.PendingApproval == nil || run.PendingOperation != nil || run.PendingApproval.OperationID != pending.OperationID ||
		run.PendingApproval.Fingerprint != pending.Fingerprint || run.PendingApproval.Summary != pending.Summary ||
		len(pending.Summary) > 4096 || string(contract.Redact([]byte(pending.Summary))) != pending.Summary {
		return empty, run, nil, errors.Join(ErrStateCorrupt, err)
	}
	request := TaskParallelToolApprovalRequestV2{StepID: n.ID, RunID: run.ID, OperationID: pending.OperationID, Fingerprint: pending.Fingerprint, Summary: pending.Summary}
	found := 0
	for _, e := range events {
		if e.OperationID == nil || *e.OperationID != pending.OperationID {
			continue
		}
		switch e.Type {
		case domain.EventToolCallProposed:
			var body struct {
				ToolName  string          `json:"tool_name"`
				Arguments json.RawMessage `json:"arguments"`
			}
			if p.node.ID != "worker" || json.Unmarshal(e.Payload, &body) != nil || body.ToolName != "apply_patch" || !w.patchAllowed(body.Arguments) {
				return empty, run, nil, ErrTaskConflict
			}
			request.ToolName, request.ArgumentsSHA256 = body.ToolName, taskParallelEvidenceDigestV2(body.Arguments)
			found++
		case domain.EventVerificationCommandProposed:
			var body struct {
				Arguments json.RawMessage `json:"arguments"`
			}
			commands, commandErr := verificationCommands(p.config.Verification)
			if p.node.ID != "program" || json.Unmarshal(e.Payload, &body) != nil || !w.programAllowed(body.Arguments) ||
				commandErr != nil || len(commands) != 1 || !bytes.Equal(contract.RedactJSON(body.Arguments), contract.RedactJSON(commands[0].Arguments)) {
				return empty, run, nil, errors.Join(ErrTaskConflict, commandErr)
			}
			request.ToolName, request.ArgumentsSHA256 = "exec_command", taskParallelEvidenceDigestV2(body.Arguments)
			found++
		}
	}
	if found != 1 {
		return empty, run, nil, ErrStateCorrupt
	}
	return request, run, events, nil
}

// approveTaskParallelPendingV2 接受当前 Host 操作者的明确一次决定并重新验证未漂移的真实待审批点。
func (p *taskParallelRunV2) approveTaskParallelPendingV2(ctx context.Context, boot *Boot, runErr error) (ports.Approval, domain.RunProjection, error) {
	var pending *ports.WaitingApprovalError
	if !errors.As(runErr, &pending) {
		return ports.Approval{}, domain.RunProjection{}, runErr
	}
	request, run, events, err := taskParallelPendingRequestV2(ctx, p, boot, pending)
	if err != nil {
		return ports.Approval{}, run, err
	}
	var decision TaskParallelToolApprovalDecisionV2
	if p.wave.second != nil {
		want := TaskParallelBatchSecondToolApprovalRequestV2{TaskParallelToolApprovalRequestV2: request, WorkflowID: p.wave.id, ExecutionDigest: p.wave.second.created.ExecutionDigest}
		got, e := p.secondApprove(ctx, want)
		if e != nil {
			return ports.Approval{}, run, e
		}
		if !taskParallelBatchSecondApprovalMatchesV2(want, got) {
			return ports.Approval{}, run, ErrTaskConflict
		}
		decision = got.TaskParallelToolApprovalDecisionV2
	} else {
		decision, err = p.approve(ctx, request)
	}
	if err != nil {
		return ports.Approval{}, run, err
	}
	if decision.RunID != request.RunID || decision.OperationID != request.OperationID || decision.Fingerprint != request.Fingerprint ||
		strings.TrimSpace(decision.Reason) == "" || len(decision.Reason) > 1024 || string(contract.Redact([]byte(decision.Reason))) != decision.Reason {
		return ports.Approval{}, run, ErrTaskConflict
	}
	again, actual, actualEvents, err := taskParallelPendingRequestV2(ctx, p, boot, pending)
	if err != nil || again != request || actual.LastSeq != run.LastSeq || actualEvents[len(actualEvents)-1].EventHash != events[len(events)-1].EventHash {
		return ports.Approval{}, run, errors.Join(ErrTaskConflict, err)
	}
	if err := requireMatchingConfig(actualEvents, p.config); err != nil {
		return ports.Approval{}, run, err
	}
	if err := enforceAdmissionGate(p.wave.scope.StateDir, p.wave.hash, p.config); err != nil {
		return ports.Approval{}, run, err
	}
	if err := requireWorkflowVerificationVersion(boot, p.node.ClaimObservation); err != nil {
		return ports.Approval{}, run, err
	}
	if p.wave.second != nil {
		if e := p.checkSecondPendingTargetV2(ctx); e != nil {
			return ports.Approval{}, run, e
		}
	}
	if p.plan != nil && p.plan.SubjectVersion != p.node.ClaimObservation {
		return ports.Approval{}, run, ErrVerifierTarget
	}
	return ports.Approval{Fingerprint: decision.Fingerprint, Approve: decision.Approve, Reason: decision.Reason}, actual, nil
}

// resumeTaskParallelModelApprovalV2 仅当前已绑定 Writer 的原 Boot 可通过既有 Loop.Resume 处理一次真实审批。
func (p *taskParallelRunV2) resumeTaskParallelModelApprovalV2(ctx context.Context, boot *Boot, result agent.Result, runErr error) (agent.Result, error) {
	if p.wave.deliveryBoundedReview != nil {
		return p.resumeDecisionThroughReviewBoundedWriterApprovalV3(ctx, boot, result, runErr)
	}
	if p.wave.deliveryReview != nil {
		return p.resumeDecisionThroughReviewWriterApprovalV2(ctx, boot, result, runErr)
	}
	// 新决策交付只到原 Ask，永无自动批准或续跑；保留原真实等待错误。
	if p.wave.delivery != nil {
		return result, runErr
	}
	var pending *ports.WaitingApprovalError
	if p.node.ID != "worker" || !errors.As(runErr, &pending) {
		return result, runErr
	}
	approval, actual, err := p.approveTaskParallelPendingV2(ctx, boot, runErr)
	if err != nil {
		return result, err
	}
	observation, err := boot.Loop.VerificationWorkspace.Observation()
	if err != nil {
		return result, err
	}
	input := agent.RunInput{RunID: actual.ID, WorkspaceHash: boot.WorkspaceHash, ResumeInvocation: domain.NewID(rangeCompactInvocationPrefix), ResumeFromSeq: actual.LastSeq, ResumeObservation: observation}
	// 不循环批准：本次固定 fixture 只允许一次写入审批。
	return boot.Loop.Resume(ctx, input, approval)
}

// resumeTaskParallelProgramApprovalV2 仅原已绑定 Program 的原 Boot 与冻结脚本调用既有审批执行路径。
func (p *taskParallelRunV2) resumeTaskParallelProgramApprovalV2(ctx context.Context, service Service, boot *Boot, first domain.Event, result RunResult, runErr error, calls []ports.ToolCall) (RunResult, error) {
	if p.wave.deliveryBoundedReview != nil {
		return p.resumeDecisionThroughReviewBoundedProgramApprovalV3(ctx, service, boot, first, result, runErr, calls)
	}
	if p.wave.deliveryReview != nil {
		return p.resumeDecisionThroughReviewProgramApprovalV2(ctx, service, boot, first, result, runErr, calls)
	}
	var pending *ports.WaitingApprovalError
	if p.node.ID != "program" || p.plan == nil || !errors.As(runErr, &pending) {
		return result, runErr
	}
	budget, stop, err := runBudgetContext(ctx, first.OccurredAt, p.config)
	if err != nil {
		return result, err
	}
	defer stop()
	approval, _, err := p.approveTaskParallelPendingV2(budget, boot, runErr)
	if err != nil {
		return result, err
	}
	// 同样只处理本次冻结单命令的一个审批，不启动新 Run。
	return service.driveWorkflowScriptRun(budget, boot, first, ResumeOptions{StateDir: p.wave.scope.StateDir, Config: p.config, Approval: approval}, calls)
}

// driveTaskParallelThroughReviewV2 明确 opt-in 在同一真实 Host 内执行后续三个角色，停在人工门。
func (service Service) driveTaskParallelThroughReviewV2(ctx context.Context, scope TaskScope, view TaskView, gate *RuntimeHostParallelV2ClaimGate, handoff []byte, goalSeq string, onEvent EventSink, approve TaskParallelToolApproverV2) (TaskView, error) {
	if approve == nil {
		return view, ErrTaskConflict
	}
	if err := checkTaskParallelTailFixtureV2(scope); err != nil {
		return view, err
	}
	return service.driveTaskParallelV2(ctx, scope, view, gate, handoff, goalSeq, onEvent, approve)
}

// driveTaskParallelTailV2 复用同一 Host、Task、实例与工作区租约。每一步以真实前序终态和原领取门决定，不允许恢复其它 Host。
func (service Service) driveTaskParallelTailV2(ctx context.Context, scope TaskScope, current TaskView, def WorkflowDefinition, body []byte, store *workflowsqlite.Store, lease *lock.Lock, gate *RuntimeHostParallelV2ClaimGate, handoff []byte, goalSeq string, configs map[string]config.Config, onEvent EventSink, approve TaskParallelToolApproverV2) error {
	id, hash := workflow.ID(current.WorkflowBinding.WorkflowID), current.WorkspaceHash
	if lease == nil || gate == nil || approve == nil {
		return ErrTaskConflict
	}
	if err := checkTaskParallelTailFixtureV2(scope); err != nil {
		return err
	}
	for _, step := range []string{"worker", "program", "review"} {
		if err := gate.check(ctx); err != nil {
			return err
		}
		read, err := store.ReadTaskParallelV2(ctx, id, body)
		if err != nil {
			return err
		}
		s := read.Snapshot
		if s.Finished || s.Created.HostLaunch != gate.LaunchRecord() || s.Created.GoalSequenceDigest != goalSeq || !slices.Equal(s.ReadyNodes, []string{step}) {
			return ErrTaskConflict
		}
		latest, err := service.GetTask(ctx, scope, current.ID)
		if err != nil || latest.Revision != current.Revision || latest.State != task.Active || !reflect.DeepEqual(latest.WorkflowBinding, current.WorkflowBinding) {
			return errors.Join(ErrTaskConflict, err)
		}
		scan, err := service.scanGoalParallelHandoffV2(ctx, scope, handoff)
		if err != nil || scan.preview.Status != goalNextBlocked || scan.preview.TaskID != current.ID || scan.preview.SequenceDigest != goalSeq ||
			string(scan.preview.GoalTaskID) != s.Created.GoalID || scan.preview.GoalRevision != s.Created.GoalRevision {
			return errors.Join(ErrTaskConflict, err)
		}
		j, err := openReadOnlyJournalContext(ctx, scope.StateDir, hash)
		if err != nil {
			return err
		}
		active, loadErr := j.NonTerminalRuns(ctx, hash)
		closeErr := j.Close()
		if loadErr != nil || closeErr != nil {
			return errors.Join(loadErr, closeErr)
		}
		if len(active) != 0 {
			return ErrActiveRun
		}
		workspace, _, err := workspaceFor(scope.Workspace, scope.Config)
		if err != nil {
			return err
		}
		observation, err := workspace.ObservationView(scope.Config.Verification.VolatilePaths).Observation()
		if err != nil {
			return err
		}
		var prompt string
		var allowance uint64
		switch step {
		case "worker":
			allowance = def.ParallelBudgets.Worker
			if observation != s.RootObservation {
				return ErrVerifierTarget
			}
			prompt, err = taskParallelJoinPromptV2(ctx, scope.StateDir, s)
		case "program":
			if observation != s.Nodes[2].WorkspaceObservation {
				return ErrVerifierTarget
			}
			prompt = "工作流独立验证：program"
		case "review":
			allowance = def.ParallelBudgets.Review
			if observation != s.Nodes[2].WorkspaceObservation {
				return ErrVerifierTarget
			}
			prompt, err = taskParallelReviewPromptV2(ctx, scope.StateDir, s)
		}
		if err != nil || prompt == "" {
			return errors.Join(ErrStateCorrupt, err)
		}
		cfg := configs[step]
		if err := enforceAdmissionGate(scope.StateDir, hash, cfg); err != nil {
			return err
		}
		deps, err := s.Dependencies(step)
		if err != nil {
			return err
		}
		session := domain.NewID("session")
		if step == "review" {
			session = ""
		}
		claim := workflow.TaskParallelClaimV2{StepID: step, Attempt: 1, RunID: domain.NewRunID(), CreationEventID: domain.NewID("evt"), SessionID: session, ConfigFingerprint: cfg.Fingerprint(), Allowance: allowance, Dependencies: deps}
		wave := workflow.TaskParallelWavePayloadV2{AttachedRevision: current.Revision, WorkspaceObservation: observation, Claims: []workflow.TaskParallelClaimV2{claim}}
		wave.ClaimDigest, err = s.WaveDigestV2(wave)
		if err != nil {
			return err
		}
		if err := gate.WithHostClaimGate(ctx, func() error {
			return appendTaskParallelV2(ctx, store, id, hash, taskParallelHeadV2(s), body, workflow.TaskParallelWaveClaimedV2, wave)
		}); err != nil {
			return err
		}
		claimed, err := store.ReadTaskParallelV2(ctx, id, body)
		if err != nil {
			return err
		}
		w := &taskParallelWaveV2{scope: scope, hash: hash, id: id, body: body, store: store, gate: gate, lease: lease, active: true, members: map[domain.RunID]*taskParallelRunV2{}, bootsReady: make(chan struct{}), boundReady: make(chan struct{})}
		state, runErr, settleErr, observe, stop, setupErr := service.runTaskParallelClaimedMemberV1(ctx, w, taskParallelExecutionStateFromV2(claimed.Snapshot), claim, prompt, cfg, onEvent, approve)
		if setupErr != nil {
			return setupErr
		}
		if settleErr == nil && state != workflow.StepSucceeded {
			fresh, err := store.ReadTaskParallelV2(observe, id, body)
			if err != nil {
				settleErr = err
			} else {
				terminal := workflow.RunStateFailed
				if state == workflow.StepCancelled {
					terminal = workflow.RunStateCancelled
				}
				settleErr = appendTaskParallelV2(observe, store, id, hash, taskParallelHeadV2(fresh.Snapshot), body, workflow.TaskParallelFinishedV2, workflow.TaskParallelFinishedPayloadV2{State: terminal, Reason: "后续角色已有真实结算失败或取消"})
			}
			runErr = errors.Join(runErr, ErrTaskTransition)
		}
		stop()
		if runErr != nil || settleErr != nil {
			return errors.Join(runErr, settleErr)
		}
	}
	final, err := store.ReadTaskParallelV2(ctx, id, body)
	if err != nil || !final.Snapshot.HumanReview || final.Snapshot.Finished {
		return errors.Join(ErrStateCorrupt, err)
	}
	_, err = taskParallelVerifiedReportV2(ctx, scope.StateDir, final.Snapshot)
	return err
}

// DecideTaskParallelGateV2 只在明确原 Goal/Task、当前链头、真实证据和工作区版本一致时写入人工决定。
// 它不在 Host 内自动调用、不批准任何工具、不完成 Task 或推进下一任务。
func (service Service) DecideTaskParallelGateV2(ctx context.Context, scope TaskScope, id TaskID, revision uint64, handoff []byte, goalSeq string, decision TaskParallelGateDecisionV2) (TaskView, error) {
	scope, hash, err := taskParallelExecutionScopeV2(scope)
	if err != nil || revision == 0 || !workflow.IsTaskParallelWorkflowIDV2(decision.WorkflowID) {
		return TaskView{}, errors.Join(ErrTaskConflict, err)
	}
	instance, err := lockWorkflowInstance(scope.StateDir, hash, decision.WorkflowID)
	if err != nil {
		return TaskView{}, err
	}
	defer instance.Release()
	lease, err := acquireWorkspaceLock(scope.StateDir, hash)
	if err != nil {
		return TaskView{}, err
	}
	defer lease.Release()
	current, err := service.GetTask(ctx, scope, id)
	if err != nil {
		return TaskView{}, err
	}
	if current.Revision != revision || current.State != task.Active || current.WorkflowBinding == nil || current.WorkflowBinding.WorkflowID != string(decision.WorkflowID) ||
		current.WorkflowBinding.GoalSequenceDigest != goalSeq || current.WorkflowBinding.ConfigFingerprint != scope.Config.Fingerprint() {
		return current, ErrTaskConflict
	}
	_, body, read, err := taskParallelOwnedReadV2(ctx, scope.StateDir, hash, current.Task)
	if err != nil {
		return current, err
	}
	s := read.Snapshot
	if !s.HumanReview || s.Finished || s.HeadSeq != decision.Sequence || s.HeadHash != decision.HeadHash || s.Created.GoalSequenceDigest != goalSeq {
		return current, ErrTaskConflict
	}
	scan, err := service.scanGoalParallelHandoffV2(ctx, scope, handoff)
	if err != nil || scan.preview.Status != goalNextBlocked || scan.preview.TaskID != id || scan.preview.SequenceDigest != goalSeq ||
		string(scan.preview.GoalTaskID) != s.Created.GoalID || scan.preview.GoalRevision != s.Created.GoalRevision {
		return current, errors.Join(ErrTaskConflict, err)
	}
	report, err := taskParallelVerifiedReportV2(ctx, scope.StateDir, s)
	if err != nil {
		return current, err
	}
	reportDigest, err := workflowVerificationDigest(report)
	if err != nil || reportDigest != decision.VerificationDigest {
		return current, errors.Join(ErrTaskConflict, err)
	}
	researchDigest, err := taskParallelResearchDigestV2(report)
	if err != nil || researchDigest != decision.ResearchProvenanceDigest {
		return current, errors.Join(ErrTaskConflict, err)
	}
	if decision.WorkspaceObservation != s.Nodes[2].WorkspaceObservation {
		return current, ErrVerifierTarget
	}
	if err := requireCurrentWorkflowVerification(scope.Workspace, scope.Config, report); err != nil {
		return current, err
	}
	deps, err := s.Dependencies("accept")
	if err != nil {
		return current, err
	}
	payload := workflow.TaskParallelGatePayloadV2{StepID: "accept", Attempt: 1, Decision: decision.Decision, Reason: decision.Reason, Dependencies: deps,
		WorkspaceObservation: decision.WorkspaceObservation, VerificationDigest: decision.VerificationDigest, ResearchProvenanceDigest: decision.ResearchProvenanceDigest}
	payload.ReviewDigest, err = s.GateDigestV2(payload)
	if err != nil {
		return current, err
	}
	store, err := openWorkflowStoreExisting(scope.StateDir, hash)
	if err != nil {
		return current, err
	}
	defer store.Close()
	if err := appendTaskParallelV2(ctx, store, s.WorkflowID, hash, taskParallelHeadV2(s), body, workflow.TaskParallelGateDecidedV2, payload); err != nil {
		return current, err
	}
	after, err := store.ReadTaskParallelV2(ctx, s.WorkflowID, body)
	if err != nil {
		return current, err
	}
	state := workflow.RunStateCompleted
	if decision.Decision == workflow.GateRejected {
		state = workflow.RunStateFailed
	}
	if err := appendTaskParallelV2(ctx, store, s.WorkflowID, hash, taskParallelHeadV2(after.Snapshot), body, workflow.TaskParallelFinishedV2, workflow.TaskParallelFinishedPayloadV2{State: state, Reason: "明确原任务人工审阅决定已持久化"}); err != nil {
		return current, err
	}
	return service.GetTask(ctx, scope, id)
}

// runTaskParallelClaimedMemberV1 只运行已持久领取的一个原尾节点，审批仍通过既有原 Boot/Loop。
// 返回原收束观察上下文，调用方应在结算/整链终态追加后关闭。
func (service Service) runTaskParallelClaimedMemberV1(ctx context.Context, w *taskParallelWaveV2, claimed *taskParallelExecutionStateV1, claim workflow.TaskParallelClaimV2, prompt string, cfg config.Config, onEvent EventSink, approve TaskParallelToolApproverV2) (workflow.StepState, error, error, context.Context, context.CancelFunc, error) {
	if w == nil || !claimed.valid() || approve == nil {
		return "", nil, nil, nil, nil, ErrTaskConflict
	}
	n, err := taskParallelExecutionNodeV1(claimed, claim.StepID)
	if err != nil || n.State != workflow.TaskParallelClaimedV2 || n.Claim == nil || !reflect.DeepEqual(*n.Claim, claim) {
		return "", nil, nil, nil, nil, errors.Join(ErrStateCorrupt, err)
	}
	p := &taskParallelRunV2{wave: w, node: n, config: cfg, prompt: prompt}
	if claim.StepID == "worker" || claim.StepID == "program" {
		p.approve = approve
	}
	if claim.StepID == "program" {
		plan, err := expectedTaskParallelExecutionReferenceV1(w.scope.StateDir, claimed, n)
		if err != nil || plan.script == nil {
			return "", nil, nil, nil, nil, errors.Join(ErrStateCorrupt, err)
		}
		p.plan = plan.script
	}
	return service.runTaskParallelPreparedMemberV2(ctx, w, p, claim, prompt, cfg, onEvent)
}

// runTaskParallelPreparedMemberV2 保留原真实 Boot/Loop 单成员执行，仅接受专属已核波次成员。
func (service Service) runTaskParallelPreparedMemberV2(ctx context.Context, w *taskParallelWaveV2, p *taskParallelRunV2, claim workflow.TaskParallelClaimV2, prompt string, cfg config.Config, onEvent EventSink) (workflow.StepState, error, error, context.Context, context.CancelFunc, error) {
	w.members[claim.RunID] = p
	runner := service
	runner.goalWorkerMemory = nil
	runner.NewProvider = func(c config.Config) (ports.Provider, error) {
		if c.Fingerprint() != p.config.Fingerprint() {
			return nil, ErrConfigDrift
		}
		provider, err := (Service{}).providerWithRequestPolicy(c, w.scope.Workspace, refuseBuilderRedirect, true, true)
		if err != nil {
			return nil, err
		}
		return taskParallelRootProviderV2{run: p, Provider: provider}, nil
	}
	options := RunOptions{Task: prompt, Workspace: w.scope.Workspace, StateDir: w.scope.StateDir, Config: cfg, DisableUserInstructions: true, SessionID: claim.SessionID, PreassignedRunID: claim.RunID, taskParallelV2: p, OnEvent: onEvent}
	if p.plan != nil {
		options.workflowScript = p.plan
		options.Acceptance = p.plan.Acceptance
	}
	if err := w.gate.check(ctx); err != nil {
		return "", nil, nil, nil, nil, err
	}
	_, runErr := runner.run(ctx, options, nil)
	observe, stop := context.WithTimeout(context.WithoutCancel(ctx), workflowCommitTimeout)
	state, settleErr := p.settle(observe)
	w.mu.Lock()
	w.active = false
	w.mu.Unlock()

	return state, runErr, settleErr, observe, stop, nil
}
