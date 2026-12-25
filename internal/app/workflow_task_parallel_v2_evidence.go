// [INPUT]: 实际 Task V2 Run Journal、冻结角色、前序输出与独立验证制品。
// [OUTPUT]: 确定性的有界共享产物、唯一写入节点的实际输入来源与冷验收报告。
// [POS]: 不装配模型或工具，不用独立演练作为任务来源，不签发任务权限。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
	"github.com/fxbin/cairn/internal/runtime/artifact"
)

// taskParallelOutputBytesV2 从实际终态重建输出，不读取调用者自报的正文。
func taskParallelOutputBytesV2(run domain.RunProjection, events []domain.Event, stepID string, report *WorkflowVerificationReport) ([]byte, error) {
	if len(events) == 0 || run.State != domain.RunCompleted || events[len(events)-1].Type != domain.EventRunCompleted || run.LastSeq != uint64(len(events)) {
		return nil, fmt.Errorf("%w: task parallel V2 output has no completed run", ErrStateCorrupt)
	}
	var terminal domain.RunCompletedPayload
	if json.Unmarshal(events[len(events)-1].Payload, &terminal) != nil || strings.TrimSpace(terminal.FinalResponse) == "" {
		return nil, fmt.Errorf("%w: task parallel V2 terminal response missing", ErrStateCorrupt)
	}
	switch stepID {
	case "research-a", "research-b", "worker", "review":
		if terminal.FinalResponse != run.LastAssistantMessage || (stepID == "review") != (report != nil) {
			return nil, fmt.Errorf("%w: task parallel V2 model output or report binding mismatch", ErrStateCorrupt)
		}
	case "program":
		if report != nil {
			return nil, ErrStateCorrupt
		}
		for _, event := range events {
			if event.Type == domain.EventModelRequestStarted {
				return nil, ErrStateCorrupt
			}
		}
	default:
		return nil, ErrStateCorrupt
	}
	response := boundWorkflowOutput(terminal.FinalResponse, workflowOutputMaxBytes)
	return contract.RedactJSON(contract.MustEncodeRedactedJSON(workflowRunOutput{
		RunID: run.ID, Response: response, Truncated: response != terminal.FinalResponse, Verification: report,
	})), nil
}

// taskParallelRootOutputV2 仅保留真实只读根的受限结果，不携带验收报告。
func taskParallelRootOutputV2(run domain.RunProjection, events []domain.Event) ([]byte, error) {
	if run.LastMutationSeq != 0 {
		return nil, ErrStateCorrupt
	}
	return taskParallelOutputBytesV2(run, events, "research-a", nil)
}

// verifyTaskParallelOutputV2 逐字节对照 Journal 重建结果，不接受制品自报 RunID。
func verifyTaskParallelOutputV2(stateDir, hash string, run domain.RunProjection, events []domain.Event, stepID string, report *WorkflowVerificationReport, ref contract.Ref) (workflowRunOutput, error) {
	var output workflowRunOutput
	if ref.MediaType != "application/json" || ref.Bytes <= 0 || ref.Bytes > 8*workflowOutputMaxBytes || ref.TruncatedPreview != "" {
		return output, ErrStateCorrupt
	}
	store := artifact.Store{Root: manifestArtifactRoot(stateDir, hash)}
	raw, err := store.OpenBounded(ref, 8*workflowOutputMaxBytes)
	if err != nil || int64(len(raw)) != ref.Bytes {
		return output, fmt.Errorf("%w: task parallel V2 output reference mismatch", ErrStateCorrupt)
	}
	want, err := taskParallelOutputBytesV2(run, events, stepID, report)
	if err != nil || !bytes.Equal(raw, want) || json.Unmarshal(raw, &output) != nil || output.RunID != run.ID {
		return workflowRunOutput{}, fmt.Errorf("%w: task parallel V2 output differs from actual journal", ErrStateCorrupt)
	}
	return output, nil
}

// verifyTaskParallelRootOutputV2 冷核对只读根的实际输出，不接独立 proof 的声明。
func verifyTaskParallelRootOutputV2(stateDir, hash string, run domain.RunProjection, events []domain.Event, ref contract.Ref) (workflowRunOutput, error) {
	if run.LastMutationSeq != 0 {
		return workflowRunOutput{}, ErrStateCorrupt
	}
	return verifyTaskParallelOutputV2(stateDir, hash, run, events, "research-a", nil, ref)
}

// TaskParallelResearchSourceV2 记录一个真实只读前驱及实际送入 Join 的有界片段摘要。
// 不保存第二份正文，不将研究结果提升为验收证据。
type TaskParallelResearchSourceV2 struct {
	StepID            string             `json:"step_id"`
	Attempt           int                `json:"attempt"`
	RunID             domain.RunID       `json:"run_id"`
	CreationEventID   string             `json:"creation_event_id"`
	SessionID         string             `json:"session_id"`
	ConfigFingerprint string             `json:"config_fingerprint"`
	ClaimEventHash    string             `json:"claim_event_hash"`
	CreationAnchor    workflow.RunAnchor `json:"creation_anchor"`
	TerminalAnchor    workflow.RunAnchor `json:"terminal_anchor"`
	Output            contract.Ref       `json:"output"`
	ExcerptSHA256     string             `json:"excerpt_sha256"`
	ExcerptBytes      int                `json:"excerpt_bytes"`
	ExcerptTruncated  bool               `json:"excerpt_truncated"`
}

// TaskParallelResearchProvenanceV2 固定同一任务的两条研究来源和唯一写入节点的实际输入。
type TaskParallelResearchProvenanceV2 struct {
	PlanMode           string                         `json:"plan_mode"`
	TaskID             string                         `json:"task_id"`
	WorkflowID         workflow.ID                    `json:"workflow_id"`
	WorkspaceHash      string                         `json:"workspace_hash"`
	GoalSequenceDigest string                         `json:"goal_sequence_digest"`
	ReviewedPlanDigest string                         `json:"reviewed_plan_digest"`
	DefinitionSHA256   string                         `json:"definition_sha256"`
	HostLaunchSHA256   string                         `json:"host_launch_sha256"`
	RootObservation    string                         `json:"root_observation"`
	Roots              []TaskParallelResearchSourceV2 `json:"roots"`
	JoinRunID          domain.RunID                   `json:"join_run_id"`
	JoinClaimEventHash string                         `json:"join_claim_event_hash"`
	JoinCreationAnchor workflow.RunAnchor             `json:"join_creation_anchor"`
	JoinTerminalAnchor workflow.RunAnchor             `json:"join_terminal_anchor"`
	JoinPromptSHA256   string                         `json:"join_prompt_sha256"`
}

// taskParallelResearchDigestV2 是 V2 人工门单独固定的双根及 Join 输入摘要。
func taskParallelResearchDigestV2(report *WorkflowVerificationReport) (string, error) {
	if report == nil || report.ResearchProvenance == nil || report.BatchResearchProvenance != nil || report.BatchSecondResearchProvenance != nil {
		return "", ErrStateCorrupt
	}
	return canonicaljson.Fingerprint("cairn-task-parallel-research-provenance-v2", report.ResearchProvenance)
}

// taskParallelExecutionNodeEvidenceV1 只从实际投影中的固定节点读取已领取身份。
func taskParallelExecutionNodeEvidenceV1(s *taskParallelExecutionStateV1, id string) (workflow.TaskParallelNodeV2, error) {
	if s.valid() {
		for _, n := range s.Nodes {
			if n.ID == id && n.Claim != nil {
				return n, nil
			}
		}
	}
	return workflow.TaskParallelNodeV2{}, fmt.Errorf("%w: task parallel V2 node %s missing", ErrStateCorrupt, id)
}

// taskParallelExecutionCompletedNodeV1 复核已有成功观察、实际终态及工作区版本。
func taskParallelExecutionCompletedNodeV1(ctx context.Context, stateDir string, s *taskParallelExecutionStateV1, id string) (workflow.TaskParallelNodeV2, domain.RunProjection, []domain.Event, error) {
	n, err := taskParallelExecutionNodeEvidenceV1(s, id)
	if err != nil || n.State != workflow.TaskParallelSucceededV2 || n.Output == nil || n.CreationAnchor == nil || n.RunHead == nil {
		return n, domain.RunProjection{}, nil, fmt.Errorf("%w: task parallel V2 source %s not settled successfully", ErrVerifierTarget, id)
	}
	run, events, err := loadTaskParallelExecutionRunV1(ctx, stateDir, s, n)
	if err != nil {
		return n, run, nil, err
	}
	version, err := workflowObservedRunVersion(run, events)
	if err != nil || version != n.WorkspaceObservation {
		return n, run, nil, fmt.Errorf("%w: task parallel V2 source %s observed version differs", ErrVerifierTarget, id)
	}
	return n, run, events, nil
}

// taskParallelExecutionResearchInputV1 按冻结有序依赖重建真实双根输入，不读取任意外部 proof。
func taskParallelExecutionResearchInputV1(ctx context.Context, stateDir string, s *taskParallelExecutionStateV1) (string, *TaskParallelResearchProvenanceV2, error) {
	if !s.valid() || s.RootObservation == "" {
		return "", nil, ErrStateCorrupt
	}
	def, err := readWorkflowDefinitionArtifact(stateDir, s.WorkspaceHash, s.Created.Definition)
	if err != nil {
		return "", nil, err
	}
	if def.ValidateTaskParallelV2() != nil || def.Verification.Digest != s.Created.AcceptanceDigest {
		return "", nil, ErrStateCorrupt
	}
	deps, err := s.Dependencies("worker")
	if err != nil || len(deps) != 2 {
		return "", nil, fmt.Errorf("%w: task parallel V2 requires both real roots", ErrVerifierTarget)
	}
	p := &TaskParallelResearchProvenanceV2{
		PlanMode: s.Created.PlanMode, TaskID: s.Created.TaskID, WorkflowID: s.WorkflowID, WorkspaceHash: s.WorkspaceHash,
		GoalSequenceDigest: s.Created.GoalSequenceDigest, ReviewedPlanDigest: s.Created.ReviewedPlanDigest,
		DefinitionSHA256: s.Created.Definition.Artifact.SHA256, HostLaunchSHA256: s.Created.HostLaunch.LaunchSHA256, RootObservation: s.RootObservation,
	}
	refs := make([]workflow.Dependency, 0, 2)
	outputs := make([]workflowRunOutput, 0, 2)
	remaining := workflowInputBudgetBytes
	for i, id := range []string{"research-a", "research-b"} {
		n, run, events, err := taskParallelExecutionCompletedNodeV1(ctx, stateDir, s, id)
		if err != nil {
			return "", nil, err
		}
		if deps[i].StepID != id || deps[i].RunID != run.ID || deps[i].Attempt != n.Claim.Attempt ||
			deps[i].CreationAnchor != *n.CreationAnchor || deps[i].TerminalAnchor != *n.RunHead || deps[i].Output != *n.Output ||
			n.ClaimObservation != s.RootObservation || n.WorkspaceObservation != s.RootObservation ||
			run.Task != def.Nodes[i].Prompt || (i == 1 && n.ClaimEventHash != p.Roots[0].ClaimEventHash) {
			return "", nil, fmt.Errorf("%w: task parallel V2 research source identity drift", ErrStateCorrupt)
		}
		output, err := verifyTaskParallelRootOutputV2(stateDir, s.WorkspaceHash, run, events, *n.Output)
		if err != nil {
			return "", nil, err
		}
		excerpt := boundWorkflowOutput(output.Response, min(remaining, workflowInputExcerptBytes))
		remaining -= len(excerpt)
		refs = append(refs, workflow.Dependency{StepID: id, Attempt: n.Claim.Attempt, Output: workflow.StepIO{Ref: n.Output.SHA256, SHA: n.Output.SHA256}})
		outputs = append(outputs, output)
		p.Roots = append(p.Roots, TaskParallelResearchSourceV2{
			StepID: id, Attempt: n.Claim.Attempt, RunID: run.ID, CreationEventID: n.Claim.CreationEventID,
			SessionID: run.SessionID, ConfigFingerprint: run.ConfigFingerprint, ClaimEventHash: n.ClaimEventHash,
			CreationAnchor: *n.CreationAnchor, TerminalAnchor: *n.RunHead, Output: *n.Output,
			ExcerptSHA256: taskParallelEvidenceDigestV2([]byte(excerpt)), ExcerptBytes: len(excerpt), ExcerptTruncated: output.Truncated || excerpt != output.Response,
		})
	}
	prompt := workflowAgentPrompt(def.Nodes[2].Prompt, refs, outputs)
	// 提示正文必须与实际将落进 RunCreated 的脱敏任务字节相同，不能只证明脱敏后的另一份文本。
	var safe struct {
		Task string `json:"task"`
	}
	if json.Unmarshal(contract.MustEncodeRedactedJSON(struct {
		Task string `json:"task"`
	}{prompt}), &safe) != nil || safe.Task != prompt {
		return "", nil, fmt.Errorf("%w: task parallel V2 join prompt redaction differs", ErrVerifierTarget)
	}
	p.JoinPromptSHA256 = taskParallelEvidenceDigestV2([]byte(prompt))
	return prompt, p, nil
}

// taskParallelExecutionJoinPromptV1 只在两条前驱已经各自真实结算后返回唯一有界 Join 输入。
func taskParallelExecutionJoinPromptV1(ctx context.Context, stateDir string, s *taskParallelExecutionStateV1) (string, error) {
	prompt, _, err := taskParallelExecutionResearchInputV1(ctx, stateDir, s)
	return prompt, err
}

// taskParallelReviewSourcesV2 从同一链定位唯一写入节点、实际程序及其有界研究来源。
type taskParallelReviewSourcesV2 struct {
	def             WorkflowDefinition
	research        *TaskParallelResearchProvenanceV2
	worker          domain.RunProjection
	workerEvents    []domain.Event
	program         domain.RunProjection
	programEvents   []domain.Event
	version         string
	programCriteria []contract.CriterionEvidence
}

// readTaskParallelExecutionReviewSourcesV1 完整核对 Join 输入和实际冻结程序执行，不只相信 Verify 结论字段。
func readTaskParallelExecutionReviewSourcesV1(ctx context.Context, stateDir string, s *taskParallelExecutionStateV1) (taskParallelReviewSourcesV2, error) {
	var source taskParallelReviewSourcesV2
	prompt, p, err := taskParallelExecutionResearchInputV1(ctx, stateDir, s)
	if err != nil {
		return source, err
	}
	def, err := readWorkflowDefinitionArtifact(stateDir, s.WorkspaceHash, s.Created.Definition)
	if err != nil {
		return source, err
	}
	w, worker, we, err := taskParallelExecutionCompletedNodeV1(ctx, stateDir, s, "worker")
	if err != nil {
		return source, err
	}
	deps, err := s.Dependencies("worker")
	if err != nil || !slices.Equal(w.Claim.Dependencies, deps) || w.ClaimObservation != s.RootObservation || worker.Task != prompt {
		return source, fmt.Errorf("%w: task parallel V2 writer did not receive exact research input", ErrVerifierTarget)
	}
	if _, err = verifyTaskParallelExecutionWriterV1(stateDir, s.WorkspaceHash, s, worker, we); err != nil {
		return source, err
	}
	if _, err = verifyTaskParallelOutputV2(stateDir, s.WorkspaceHash, worker, we, "worker", nil, *w.Output); err != nil {
		return source, err
	}
	p.JoinRunID, p.JoinClaimEventHash, p.JoinCreationAnchor, p.JoinTerminalAnchor = worker.ID, w.ClaimEventHash, *w.CreationAnchor, *w.RunHead
	pr, program, pe, err := taskParallelExecutionCompletedNodeV1(ctx, stateDir, s, "program")
	if err != nil {
		return source, err
	}
	prereqs, err := s.Dependencies("program")
	if err != nil || !slices.Equal(pr.Claim.Dependencies, prereqs) || pr.WorkspaceObservation != w.WorkspaceObservation ||
		pr.ClaimObservation != w.WorkspaceObservation || program.LastMutationSeq != 0 || !program.VerificationSucceeded || pr.ModelRequests != 0 {
		return source, fmt.Errorf("%w: task parallel V2 program does not verify writer version", ErrVerifierTarget)
	}
	if _, err = verifyTaskParallelOutputV2(stateDir, s.WorkspaceHash, program, pe, "program", nil, *pr.Output); err != nil {
		return source, err
	}
	if err := verifyTaskParallelExecutionProgramV1(stateDir, s.WorkspaceHash, s, program, pe); err != nil {
		return source, err
	}
	request := VerifierRequest{TargetRunID: program.ID, StateDir: stateDir, Acceptance: *def.Verification}
	criteria, err := verifierProgramContext(pe, program, w.WorkspaceObservation, request, s.WorkspaceHash)
	if err != nil || len(criteria) == 0 {
		return source, fmt.Errorf("%w: task parallel V2 program criteria unavailable", ErrVerifierTarget)
	}
	return taskParallelReviewSourcesV2{def: def, research: p, worker: worker, workerEvents: we, program: program, programEvents: pe, version: w.WorkspaceObservation, programCriteria: criteria}, nil
}

// verifyTaskParallelProgramExecutionV2 在实际 Program 成功收束前及冷读时共用完整冻结命令证据核验。
// 不改变旧 V1 报告路径，不仅信任 verification_finished 的 OK 字段。
func verifyTaskParallelProgramExecutionV2(stateDir, hash string, program domain.RunProjection, events []domain.Event) error {
	if program.State != domain.RunCompleted || !program.VerificationSucceeded || program.LastMutationSeq != 0 {
		return fmt.Errorf("%w: task parallel V2 program has no completed verification", ErrVerifierTarget)
	}
	frozenRaw, err := readFrozenRunConfig(events, stateDir, hash)
	if err != nil {
		return err
	}
	var frozen contract.FrozenRunConfig
	if json.Unmarshal(frozenRaw, &frozen) != nil {
		return ErrStateCorrupt
	}
	plan, err := readLatestVerificationPlan(events, program.LastVerificationSeq, stateDir, hash)
	if err != nil {
		return err
	}
	if !contract.VerificationCommandsSucceeded(events, contract.VerificationEvidenceSpec{
		Plan: plan, Commands: frozen.Projection.Verification.Commands, Fingerprint: frozen.Projection.Verification.Fingerprint,
		ConfigFingerprint: program.ConfigFingerprint, FinishedSeq: program.LastVerificationSeq, LastMutationSeq: program.LastMutationSeq,
	}) {
		return fmt.Errorf("%w: task parallel V2 frozen program execution evidence incomplete", ErrVerifierTarget)
	}
	return nil
}

// taskParallelExecutionReviewPromptV1 由原有独立审查上下文规则构造真实 Join 与 Program 的冻结审查任务。
func taskParallelExecutionReviewPromptV1(ctx context.Context, stateDir string, s *taskParallelExecutionStateV1) (string, error) {
	src, err := readTaskParallelExecutionReviewSourcesV1(ctx, stateDir, s)
	if err != nil {
		return "", err
	}
	return taskParallelExecutionReviewPromptFromSourcesV1(stateDir, s, src)
}

func taskParallelExecutionReviewPromptFromSourcesV1(stateDir string, s *taskParallelExecutionStateV1, src taskParallelReviewSourcesV2) (string, error) {
	if len(src.programCriteria) == 0 {
		return "", fmt.Errorf("%w: task parallel V2 program criteria unavailable", ErrVerifierTarget)
	}
	acceptance := src.def.Verification
	artifacts, limited, err := verifierTargetArtifacts(src.workerEvents, manifestArtifactRoot(stateDir, s.WorkspaceHash))
	if err != nil {
		return "", err
	}
	terminal := src.workerEvents[len(src.workerEvents)-1]
	return verifierTaskPrompt(verifierContext{
		TargetRunID: src.worker.ID, TerminalSequence: terminal.Seq, TargetVersion: terminal.EventHash, WorkspaceObservation: src.version,
		AcceptanceDigest: acceptance.Digest, Criteria: acceptance.Criteria, ProgramCriteria: src.programCriteria, Artifacts: artifacts, ArtifactsLimited: limited,
	})
}

// taskParallelExecutionVerificationV1 从实际 Review 终态重建报告及确切审查回执字节。
// 调用方只可在已有锁和原派发/验收授权后存放此回执；本函数不写任何状态。
func taskParallelExecutionVerificationV1(ctx context.Context, stateDir string, s *taskParallelExecutionStateV1) (*WorkflowVerificationReport, []byte, error) {
	src, err := readTaskParallelExecutionReviewSourcesV1(ctx, stateDir, s)
	if err != nil {
		return nil, nil, err
	}
	n, err := taskParallelExecutionNodeEvidenceV1(s, "review")
	if err != nil || n.CreationAnchor == nil || (n.State != workflow.TaskParallelBoundV2 && n.State != workflow.TaskParallelUncertainV2 && n.State != workflow.TaskParallelSucceededV2) {
		return nil, nil, fmt.Errorf("%w: task parallel V2 review not bound", ErrVerifierTarget)
	}
	run, events, err := loadTaskParallelExecutionRunV1(ctx, stateDir, s, n)
	if err != nil {
		return nil, nil, err
	}
	deps, err := s.Dependencies("review")
	prompt, promptErr := taskParallelExecutionReviewPromptFromSourcesV1(stateDir, s, src)
	if err != nil || promptErr != nil || !slices.Equal(n.Claim.Dependencies, deps) || n.ClaimObservation != src.version ||
		run.Task != prompt || run.State != domain.RunCompleted || (n.State == workflow.TaskParallelSucceededV2 && n.WorkspaceObservation != src.version) {
		return nil, nil, fmt.Errorf("%w: task parallel V2 independent review source drift", ErrVerifierTarget)
	}
	input := workflowVerificationInputs{Acceptance: *src.def.Verification, WorkerRunID: src.worker.ID, ProgramRunID: src.program.ID,
		ReviewRunID: run.ID, WorkspaceVersion: src.version}
	execution := workflowExecution{stateDir: stateDir, workspaceHash: s.WorkspaceHash}
	input.ProgramEvidence, input.ProgramRef, err = execution.workflowProgramEvidence(src.program, src.programEvents, input)
	if err != nil || input.ProgramEvidence == nil {
		return nil, nil, fmt.Errorf("%w: task parallel V2 verified program evidence missing", ErrVerifierTarget)
	}
	verdict, err := verifiedWorkflowReview(run, events, src.workerEvents, input)
	if err != nil || verdict == nil {
		return nil, nil, fmt.Errorf("%w: task parallel V2 independent full-file review evidence missing", ErrVerifierTarget)
	}
	terminal := events[len(events)-1]
	receipt := contract.RedactJSON(contract.MustEncodeRedactedJSON(workflowReviewReceipt{
		RunID: run.ID, Terminal: workflow.RunAnchor{Sequence: terminal.Seq, EventHash: terminal.EventHash}, SubjectVersion: src.version, Findings: *verdict,
	}))
	reviewRef := contract.Ref{SHA256: taskParallelEvidenceDigestV2(receipt), Bytes: int64(len(receipt)), MediaType: "application/json"}
	input.ReviewRef, input.Findings = &reviewRef, *verdict
	report, err := buildWorkflowVerificationReport(input)
	if err != nil {
		return nil, nil, err
	}
	if s.batch != nil {
		report.BatchResearchProvenance = &TaskParallelBatchResearchProvenanceV1{Version: 1, TaskParallelResearchProvenanceV2: *src.research, Batch: s.batch.Created.Batch, ExecutionDigest: s.batch.Created.ExecutionDigest}
	} else {
		report.ResearchProvenance = src.research
	}
	if report.Evaluation.Verdict != contract.VerdictPassed {
		return nil, nil, fmt.Errorf("%w: task parallel V2 independent acceptance is not passed", ErrVerifierTarget)
	}
	return &report, receipt, nil
}

// taskParallelExecutionVerifiedReportV1 冷核对原 Review 输出、实际回执和两种冻结摘要。
// 已通过的报告不表示人门已经裁决。
func taskParallelExecutionVerifiedReportV1(ctx context.Context, stateDir string, s *taskParallelExecutionStateV1) (*WorkflowVerificationReport, error) {
	n, run, events, err := taskParallelExecutionCompletedNodeV1(ctx, stateDir, s, "review")
	if err != nil {
		return nil, err
	}
	report, receipt, err := taskParallelExecutionVerificationV1(ctx, stateDir, s)
	if err != nil {
		return nil, err
	}
	if _, err = verifyTaskParallelOutputV2(stateDir, s.WorkspaceHash, run, events, "review", report, *n.Output); err != nil {
		return nil, err
	}
	store := artifact.Store{Root: manifestArtifactRoot(stateDir, s.WorkspaceHash)}
	ref := contract.Ref{SHA256: taskParallelEvidenceDigestV2(receipt), Bytes: int64(len(receipt)), MediaType: "application/json"}
	raw, err := store.OpenBounded(ref, 8*workflowOutputMaxBytes)
	if err != nil || !bytes.Equal(raw, receipt) {
		return nil, fmt.Errorf("%w: task parallel V2 review receipt missing or drifted", ErrStateCorrupt)
	}
	reportDigest, reportErr := workflowVerificationDigest(report)
	researchDigest, researchErr := taskParallelExecutionResearchDigestV1(s, report)
	if reportErr != nil || researchErr != nil || n.VerificationDigest != reportDigest || n.ResearchProvenanceDigest != researchDigest {
		return nil, fmt.Errorf("%w: task parallel V2 verified report/provenance digest drifted", ErrStateCorrupt)
	}
	return report, nil
}

// taskParallelExecutionAcceptedReportV1 仅在同一原实例真实完成、明确人门批准和完整冷证据一致时返回报告。
// 上层仍须锁内核对原 Task/Goal 的精确绑定及当前工作区版本，不得据此签发授权。
func taskParallelExecutionAcceptedReportV1(ctx context.Context, stateDir string, s *taskParallelExecutionStateV1) (*WorkflowVerificationReport, error) {
	if !s.valid() || !s.Finished || s.FinishState != workflow.RunStateCompleted || len(s.Nodes) != 6 {
		return nil, fmt.Errorf("%w: task parallel V2 has no accepted terminal", ErrTaskTransition)
	}
	gate := s.Nodes[5]
	if gate.ID != "accept" || gate.State != workflow.TaskParallelSucceededV2 || gate.GateDecision != workflow.GateApproved {
		return nil, fmt.Errorf("%w: task parallel V2 human gate not approved", ErrTaskTransition)
	}
	report, err := taskParallelExecutionVerifiedReportV1(ctx, stateDir, s)
	if err != nil {
		return nil, err
	}
	digest, err := workflowVerificationDigest(report)
	if err != nil || gate.GateEvidenceDigest != digest {
		return nil, fmt.Errorf("%w: task parallel V2 accepted report differs from explicit gate", ErrStateCorrupt)
	}
	return report, nil
}

// taskParallelNodeEvidenceV2 旧单任务专属节点事实入口，不接受批次世代。
func taskParallelNodeEvidenceV2(s *workflow.TaskParallelSnapshotV2, id string) (workflow.TaskParallelNodeV2, error) {
	return taskParallelExecutionNodeEvidenceV1(taskParallelExecutionStateFromV2(s), id)
}

// taskParallelCompletedNodeV2 保留旧单任务原真实冷结算核验。
func taskParallelCompletedNodeV2(ctx context.Context, stateDir string, s *workflow.TaskParallelSnapshotV2, id string) (workflow.TaskParallelNodeV2, domain.RunProjection, []domain.Event, error) {
	return taskParallelExecutionCompletedNodeV1(ctx, stateDir, taskParallelExecutionStateFromV2(s), id)
}

// taskParallelResearchInputV2 仅返回旧单任务实际双根来源。
func taskParallelResearchInputV2(ctx context.Context, stateDir string, s *workflow.TaskParallelSnapshotV2) (string, *TaskParallelResearchProvenanceV2, error) {
	return taskParallelExecutionResearchInputV1(ctx, stateDir, taskParallelExecutionStateFromV2(s))
}

// taskParallelJoinPromptV2 保留旧真实双根 Join 输入规则。
func taskParallelJoinPromptV2(ctx context.Context, stateDir string, s *workflow.TaskParallelSnapshotV2) (string, error) {
	return taskParallelExecutionJoinPromptV1(ctx, stateDir, taskParallelExecutionStateFromV2(s))
}

// readTaskParallelReviewSourcesV2 仅核旧单任务 Writer 与 Program 实际证据。
func readTaskParallelReviewSourcesV2(ctx context.Context, stateDir string, s *workflow.TaskParallelSnapshotV2) (taskParallelReviewSourcesV2, error) {
	return readTaskParallelExecutionReviewSourcesV1(ctx, stateDir, taskParallelExecutionStateFromV2(s))
}

// taskParallelReviewPromptV2 旧单任务独立审查提示。
func taskParallelReviewPromptV2(ctx context.Context, stateDir string, s *workflow.TaskParallelSnapshotV2) (string, error) {
	return taskParallelExecutionReviewPromptV1(ctx, stateDir, taskParallelExecutionStateFromV2(s))
}

// taskParallelReviewPromptFromSourcesV2 保留旧单任务已核来源入口。
func taskParallelReviewPromptFromSourcesV2(stateDir string, s *workflow.TaskParallelSnapshotV2, src taskParallelReviewSourcesV2) (string, error) {
	st := taskParallelExecutionStateFromV2(s)
	if !st.valid() {
		return "", ErrStateCorrupt
	}
	return taskParallelExecutionReviewPromptFromSourcesV1(stateDir, st, src)
}

// taskParallelVerificationV2 保留旧双根来源报告的编码及实际 Review 核验。
func taskParallelVerificationV2(ctx context.Context, stateDir string, s *workflow.TaskParallelSnapshotV2) (*WorkflowVerificationReport, []byte, error) {
	return taskParallelExecutionVerificationV1(ctx, stateDir, taskParallelExecutionStateFromV2(s))
}

// taskParallelVerifiedReportV2 严格旧单任务独立报告回读。
func taskParallelVerifiedReportV2(ctx context.Context, stateDir string, s *workflow.TaskParallelSnapshotV2) (*WorkflowVerificationReport, error) {
	return taskParallelExecutionVerifiedReportV1(ctx, stateDir, taskParallelExecutionStateFromV2(s))
}

// taskParallelAcceptedReportV2 严格旧单任务人工门及全部真实证据。
func taskParallelAcceptedReportV2(ctx context.Context, stateDir string, s *workflow.TaskParallelSnapshotV2) (*WorkflowVerificationReport, error) {
	return taskParallelExecutionAcceptedReportV1(ctx, stateDir, taskParallelExecutionStateFromV2(s))
}
