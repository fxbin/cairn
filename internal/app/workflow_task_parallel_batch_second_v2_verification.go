// [INPUT]: 实际 B schema4 事件、原四制品及真实 Run Journal 与原操作制品。
// [OUTPUT]: 唯一固定 B Writer/Program、真实有序双根及独立报告的可核来源。
// [POS]: 只读核验，不派发、不审批；历史 A 不替代 B 自身证据。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/cairn/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
	"github.com/fxbin/cairn/internal/runtime/artifact"
	"github.com/fxbin/cairn/internal/runtime/tools"
)

// taskParallelBatchSecondTargetV2 仅接受 B 固定独立标记，不允许替换 A 或任意路径。
func taskParallelBatchSecondTargetV2(t workflow.TaskParallelBatchTargetPinV1) bool {
	return t.Path == "answer-next.txt" && t.ExpectedBeforeSHA256 == "absent" &&
		t.ExpectedAfterSHA256 == taskParallelEvidenceDigestV2([]byte("fixture-result-next\n")) &&
		t.ExpectedAfterBytes == uint64(len("fixture-result-next\n")) && t.CheckID == "check" && validIssueDigest(t.VerificationArgumentsSHA256)
}

// taskParallelBatchSecondPatchV2 核唯一 B create-only 操作及精确预审内容。
func taskParallelBatchSecondPatchV2(raw json.RawMessage, t workflow.TaskParallelBatchTargetPinV1) bool {
	var p tools.PatchArguments
	return taskParallelBatchSecondTargetV2(t) && contract.DecodeToolArguments(raw, &p) == nil &&
		p.Path == t.Path && p.Mode == "create" && p.ExpectedSHA256 == t.ExpectedBeforeSHA256 &&
		p.Content != nil && *p.Content == "fixture-result-next\n" && len(p.Replacements) == 0
}

// taskParallelBatchSecondProgramV2 核原固定 B 命令形状及原脱敏参数摘要，不改写工作目录。
func taskParallelBatchSecondProgramV2(raw json.RawMessage, t workflow.TaskParallelBatchTargetPinV1) bool {
	// 原冻结配置只允许显式空根或点根；解析器对普通工具的 /workspace 别名归一化不能扩大 B 合同。
	var rawRoot struct {
		CWD *string `json:"cwd"`
	}
	if json.Unmarshal(raw, &rawRoot) != nil || rawRoot.CWD == nil || !taskParallelFixtureRootCWDV2(*rawRoot.CWD) {
		return false
	}
	args, err := contract.ParseExecArguments(raw)
	return taskParallelBatchSecondTargetV2(t) && err == nil &&
		slices.Equal(args.Argv, []string{"/usr/bin/grep", "-x", "fixture-result-next", "answer-next.txt"}) &&
		taskParallelFixtureRootCWDV2(args.CWD) && len(args.Env) == 0 && len(args.EnvRefs) == 0 &&
		taskParallelEvidenceDigestV2(contract.RedactJSON(raw)) == t.VerificationArgumentsSHA256
}

// requireTaskParallelBatchSecondMarkerV2 核当前独立 B 叶文件真实内容及打开前后的文件身份。
func requireTaskParallelBatchSecondMarkerV2(scope TaskScope, t workflow.TaskParallelBatchTargetPinV1) error {
	if !taskParallelBatchSecondTargetV2(t) {
		return ErrVerifierTarget
	}
	ws, _, err := workspaceFor(scope.Workspace, scope.Config)
	if err != nil || ws.Root != scope.Workspace {
		return errors.Join(ErrVerifierTarget, err)
	}
	path := filepath.Join(ws.Root, t.Path)
	before, err := os.Lstat(path)
	if err != nil || !before.Mode().IsRegular() || before.Size() != int64(t.ExpectedAfterBytes) {
		return errors.Join(ErrVerifierTarget, err)
	}
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(before, opened) {
		return errors.Join(ErrVerifierTarget, err)
	}
	raw, err := io.ReadAll(io.LimitReader(file, int64(t.ExpectedAfterBytes)+1))
	if err != nil || int64(len(raw)) != int64(t.ExpectedAfterBytes) || taskParallelEvidenceDigestV2(raw) != t.ExpectedAfterSHA256 {
		return errors.Join(ErrVerifierTarget, err)
	}
	after, err := os.Lstat(path)
	if err != nil || !after.Mode().IsRegular() || !os.SameFile(before, after) || after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) {
		return errors.Join(ErrVerifierTarget, err)
	}
	return nil
}

// verifyTaskParallelBatchSecondProgramV2 核原冻结程序、唯一命令及零模型请求。
func verifyTaskParallelBatchSecondProgramV2(stateDir, hash string, s *workflow.TaskParallelBatchSecondSnapshotV2, run domain.RunProjection, events []domain.Event) error {
	if s == nil || !taskParallelBatchSecondTargetV2(s.Created.Batch.Target) {
		return ErrStateCorrupt
	}
	if err := verifyTaskParallelProgramExecutionV2(stateDir, hash, run, events); err != nil {
		return err
	}
	count := 0
	for _, e := range events {
		if e.Type == domain.EventModelRequestStarted {
			return ErrStateCorrupt
		}
		if e.Type != domain.EventVerificationCommandProposed {
			continue
		}
		var body struct {
			Arguments json.RawMessage `json:"arguments"`
		}
		if json.Unmarshal(e.Payload, &body) != nil || !taskParallelBatchSecondProgramV2(body.Arguments, s.Created.Batch.Target) {
			return ErrVerifierTarget
		}
		count++
	}
	if count != 1 {
		return ErrVerifierTarget
	}
	return nil
}

// taskParallelBatchSecondNodeV2 只读独立 B 实际声明节点，不降级至旧模式。
func taskParallelBatchSecondNodeV2(read workflowsqlite.TaskParallelBatchSecondReadV2, id string) (workflow.TaskParallelNodeV2, error) {
	if taskParallelExecutionStateFromSecondV2(read.Snapshot) == nil {
		return workflow.TaskParallelNodeV2{}, ErrStateCorrupt
	}
	for _, n := range read.Snapshot.Nodes {
		if n.ID == id && n.Claim != nil {
			return n, nil
		}
	}
	return workflow.TaskParallelNodeV2{}, ErrStateCorrupt
}

// taskParallelBatchSecondReadV2 从私有真实 ledger 桥取得准确 B 类型，不构造旧快照。
func taskParallelBatchSecondReadV2(r taskParallelExecutionReadV1) workflowsqlite.TaskParallelBatchSecondReadV2 {
	if !r.Snapshot.validSecondV2() {
		return workflowsqlite.TaskParallelBatchSecondReadV2{}
	}
	return workflowsqlite.TaskParallelBatchSecondReadV2{Events: r.Events, Snapshot: r.Snapshot.second}
}

// taskParallelBatchSecondExpectedTaskV2 从真实有序前驱重建尾节点原任务；仅第一根直接应用材料。
func taskParallelBatchSecondExpectedTaskV2(ctx context.Context, stateDir string, read workflowsqlite.TaskParallelBatchSecondReadV2, a taskParallelBatchSecondArtifactsV2, n workflow.TaskParallelNodeV2) (taskParallelBatchSecondExpectedRunV2, string, error) {
	actual, err := taskParallelBatchSecondNodeV2(read, n.ID)
	if err != nil || !reflect.DeepEqual(actual, n) {
		return taskParallelBatchSecondExpectedRunV2{}, "", errors.Join(ErrStateCorrupt, err)
	}
	x, err := taskParallelBatchSecondExpectedRunReferenceV2(read.Events, a, n.ID)
	if err != nil {
		return x, "", err
	}
	var prompt string
	switch n.ID {
	case "research-a", "research-b":
		prompt = x.RootTask
	case "worker":
		prompt, _, err = taskParallelBatchSecondResearchInputV2(ctx, stateDir, read, a)
	case "program":
		prompt = "工作流独立验证：program"
	case "review":
		var src taskParallelReviewSourcesV2
		src, err = taskParallelBatchSecondReviewSourcesV2(ctx, stateDir, read, a)
		if err == nil {
			prompt, err = taskParallelExecutionReviewPromptFromSourcesV1(stateDir, taskParallelExecutionStateFromSecondV2(read.Snapshot), src)
		}
	default:
		return x, "", ErrStateCorrupt
	}
	if err != nil || !taskParallelBatchSecondExactTaskTextV2(prompt) {
		return x, "", errors.Join(ErrVerifierTarget, err)
	}
	if n.ID != "research-a" && (strings.Contains(prompt, taskParallelBatchSecondHistoryOpenV2) || strings.Contains(prompt, taskParallelBatchSecondHistoryCloseV2) || strings.Contains(prompt, string(a.MaterialJSON))) {
		return x, "", ErrVerifierTarget
	}
	return x, prompt, nil
}

// loadTaskParallelBatchSecondRunV2 冷核真实 Journal 与已重放独立链接及准确任务正文。
func loadTaskParallelBatchSecondRunV2(ctx context.Context, stateDir string, read workflowsqlite.TaskParallelBatchSecondReadV2, a taskParallelBatchSecondArtifactsV2, n workflow.TaskParallelNodeV2) (domain.RunProjection, []domain.Event, error) {
	x, prompt, err := taskParallelBatchSecondExpectedTaskV2(ctx, stateDir, read, a, n)
	if err != nil {
		return domain.RunProjection{}, nil, err
	}
	j, err := openReadOnlyJournalContext(ctx, stateDir, read.Snapshot.WorkspaceHash)
	if err != nil {
		return domain.RunProjection{}, nil, err
	}
	events, err := j.Load(ctx, n.Claim.RunID)
	if err = errors.Join(err, j.Close()); err != nil {
		return domain.RunProjection{}, nil, err
	}
	run, err := readTaskParallelExecutionRunWithTaskV2(ctx, stateDir, taskParallelExecutionStateFromSecondV2(read.Snapshot), n, events, &x, prompt)
	return run, events, err
}

// taskParallelBatchSecondCompletedNodeV2 核真实原终态和声明观察，不推断模型已完成。
func taskParallelBatchSecondCompletedNodeV2(ctx context.Context, stateDir string, read workflowsqlite.TaskParallelBatchSecondReadV2, a taskParallelBatchSecondArtifactsV2, id string) (workflow.TaskParallelNodeV2, domain.RunProjection, []domain.Event, error) {
	n, err := taskParallelBatchSecondNodeV2(read, id)
	if err != nil || n.State != workflow.TaskParallelSucceededV2 || n.Output == nil || n.CreationAnchor == nil || n.RunHead == nil {
		return n, domain.RunProjection{}, nil, errors.Join(ErrVerifierTarget, err)
	}
	run, events, err := loadTaskParallelBatchSecondRunV2(ctx, stateDir, read, a, n)
	if err != nil {
		return n, run, nil, err
	}
	version, err := workflowObservedRunVersion(run, events)
	if err != nil || version != n.WorkspaceObservation {
		return n, run, nil, errors.Join(ErrVerifierTarget, err)
	}
	return n, run, events, nil
}

// taskParallelBatchSecondResearchInputV2 冷核真实两个 B 根的有序有界输出及实际来源。
func taskParallelBatchSecondResearchInputV2(ctx context.Context, stateDir string, read workflowsqlite.TaskParallelBatchSecondReadV2, a taskParallelBatchSecondArtifactsV2) (string, *TaskParallelResearchProvenanceV2, error) {
	s := read.Snapshot
	if taskParallelExecutionStateFromSecondV2(s) == nil || s.RootObservation == "" {
		return "", nil, ErrStateCorrupt
	}
	def, err := taskParallelBatchSecondPreparedDefinitionV2(taskParallelBatchSecondIdentityFromCreatedV2(s), a)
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
		n, run, events, err := taskParallelBatchSecondCompletedNodeV2(ctx, stateDir, read, a, id)
		if err != nil {
			return "", nil, err
		}
		if deps[i].StepID != id || deps[i].RunID != run.ID || deps[i].Attempt != n.Claim.Attempt ||
			deps[i].CreationAnchor != *n.CreationAnchor || deps[i].TerminalAnchor != *n.RunHead || deps[i].Output != *n.Output ||
			n.ClaimObservation != s.RootObservation || n.WorkspaceObservation != s.RootObservation ||
			(i == 1 && n.ClaimEventHash != p.Roots[0].ClaimEventHash) {
			return "", nil, fmt.Errorf("%w: task parallel V2 research source identity drift", ErrStateCorrupt)
		}
		output, err := verifyTaskParallelRootOutputV2(stateDir, s.WorkspaceHash, run, events, *n.Output)
		if err != nil {
			return "", nil, err
		}
		excerpt := boundWorkflowOutput(output.Response, min(remaining, workflowInputExcerptBytes))
		// workflowAgentPrompt 会转义原 JSON，必须在插值前拒绝直接回声；正常研究结论仍可交接。
		if !taskParallelBatchSecondDerivedExcerptV2(excerpt, a.MaterialJSON) {
			return "", nil, ErrVerifierTarget
		}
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

// taskParallelBatchSecondReviewSourcesV2 核真实 B Writer 与 Program，而不复用 A 操作证据。
func taskParallelBatchSecondReviewSourcesV2(ctx context.Context, stateDir string, read workflowsqlite.TaskParallelBatchSecondReadV2, a taskParallelBatchSecondArtifactsV2) (taskParallelReviewSourcesV2, error) {
	var source taskParallelReviewSourcesV2
	s := read.Snapshot
	prompt, p, err := taskParallelBatchSecondResearchInputV2(ctx, stateDir, read, a)
	if err != nil {
		return source, err
	}
	def, err := taskParallelBatchSecondPreparedDefinitionV2(taskParallelBatchSecondIdentityFromCreatedV2(s), a)
	if err != nil {
		return source, err
	}
	w, worker, we, err := taskParallelBatchSecondCompletedNodeV2(ctx, stateDir, read, a, "worker")
	if err != nil {
		return source, err
	}
	deps, err := s.Dependencies("worker")
	if err != nil || !slices.Equal(w.Claim.Dependencies, deps) || w.ClaimObservation != s.RootObservation || worker.Task != prompt {
		return source, fmt.Errorf("%w: task parallel V2 writer did not receive exact research input", ErrVerifierTarget)
	}
	if _, err = verifyTaskParallelWriterExecutionForTargetV2(stateDir, s.WorkspaceHash, worker, we, &s.Created.Batch.Target, false); err != nil {
		return source, err
	}
	if _, err = verifyTaskParallelOutputV2(stateDir, s.WorkspaceHash, worker, we, "worker", nil, *w.Output); err != nil {
		return source, err
	}
	p.JoinRunID, p.JoinClaimEventHash, p.JoinCreationAnchor, p.JoinTerminalAnchor = worker.ID, w.ClaimEventHash, *w.CreationAnchor, *w.RunHead
	pr, program, pe, err := taskParallelBatchSecondCompletedNodeV2(ctx, stateDir, read, a, "program")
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
	if err := verifyTaskParallelBatchSecondProgramV2(stateDir, s.WorkspaceHash, s, program, pe); err != nil {
		return source, err
	}
	request := VerifierRequest{TargetRunID: program.ID, StateDir: stateDir, Acceptance: *def.Verification}
	criteria, err := verifierProgramContext(pe, program, w.WorkspaceObservation, request, s.WorkspaceHash)
	if err != nil || len(criteria) == 0 {
		return source, fmt.Errorf("%w: task parallel V2 program criteria unavailable", ErrVerifierTarget)
	}
	return taskParallelReviewSourcesV2{def: def, research: p, worker: worker, workerEvents: we, program: program, programEvents: pe, version: w.WorkspaceObservation, programCriteria: criteria}, nil
}

// taskParallelBatchSecondVerificationV2 独立重建 B 的完整报告与实际审查回执原字节，不写制品。
func taskParallelBatchSecondVerificationV2(ctx context.Context, stateDir string, read workflowsqlite.TaskParallelBatchSecondReadV2, a taskParallelBatchSecondArtifactsV2) (*WorkflowVerificationReport, []byte, error) {
	s := read.Snapshot
	src, err := taskParallelBatchSecondReviewSourcesV2(ctx, stateDir, read, a)
	if err != nil {
		return nil, nil, err
	}
	n, err := taskParallelBatchSecondNodeV2(read, "review")
	if err != nil || n.CreationAnchor == nil || (n.State != workflow.TaskParallelBoundV2 && n.State != workflow.TaskParallelUncertainV2 && n.State != workflow.TaskParallelSucceededV2) {
		return nil, nil, fmt.Errorf("%w: task parallel V2 review not bound", ErrVerifierTarget)
	}
	run, events, err := loadTaskParallelBatchSecondRunV2(ctx, stateDir, read, a, n)
	if err != nil {
		return nil, nil, err
	}
	deps, err := s.Dependencies("review")
	prompt, promptErr := taskParallelExecutionReviewPromptFromSourcesV1(stateDir, taskParallelExecutionStateFromSecondV2(s), src)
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
	_, application, err := taskParallelBatchSecondExpectedRootTaskV2(taskParallelBatchSecondIdentityFromCreatedV2(s), a, "research-a")
	if err != nil || application == nil || application.ExecutionAuthority {
		return nil, nil, errors.Join(ErrStateCorrupt, err)
	}
	report.BatchSecondResearchProvenance = &TaskParallelBatchSecondResearchProvenanceV2{Version: 2, TaskParallelResearchProvenanceV2: *src.research, Batch: s.Created.Batch, ExecutionDigest: s.Created.ExecutionDigest, ResearchAApplication: *application}

	if report.Evaluation.Verdict != contract.VerdictPassed {
		return nil, nil, fmt.Errorf("%w: task parallel V2 independent acceptance is not passed", ErrVerifierTarget)
	}
	return &report, receipt, nil
}

// taskParallelBatchSecondVerifiedReportV2 冷核真实 B Review 输出和原回执、严格两摘要；尚未人审。
func taskParallelBatchSecondVerifiedReportV2(ctx context.Context, stateDir string, read workflowsqlite.TaskParallelBatchSecondReadV2, a taskParallelBatchSecondArtifactsV2) (*WorkflowVerificationReport, error) {
	s := read.Snapshot
	n, run, events, err := taskParallelBatchSecondCompletedNodeV2(ctx, stateDir, read, a, "review")
	if err != nil {
		return nil, err
	}
	report, receipt, err := taskParallelBatchSecondVerificationV2(ctx, stateDir, read, a)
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
	researchDigest, researchErr := taskParallelBatchSecondResearchDigestV2(report)
	if reportErr != nil || researchErr != nil || n.VerificationDigest != reportDigest || n.ResearchProvenanceDigest != researchDigest {
		return nil, fmt.Errorf("%w: task parallel V2 verified report/provenance digest drifted", ErrStateCorrupt)
	}
	return report, nil
}

// taskParallelBatchSecondAcceptedReportV2 仅真实已明确批准且终态的 B 报告；不把历史 A 证明当批准。
func taskParallelBatchSecondAcceptedReportV2(ctx context.Context, stateDir string, read workflowsqlite.TaskParallelBatchSecondReadV2, a taskParallelBatchSecondArtifactsV2) (*WorkflowVerificationReport, error) {
	s := read.Snapshot
	if taskParallelExecutionStateFromSecondV2(s) == nil || s.HeadSeq != 17 || len(read.Events) != 17 || read.Events[15].Type != workflow.TaskParallelBatchSecondGateDecidedV2 || read.Events[16].Type != workflow.TaskParallelBatchSecondFinishedV2 || !s.Finished || s.FinishState != workflow.RunStateCompleted || len(s.Nodes) != 6 {
		return nil, fmt.Errorf("%w: task parallel V2 has no accepted terminal", ErrTaskTransition)
	}
	gate := s.Nodes[5]
	if gate.ID != "accept" || gate.State != workflow.TaskParallelSucceededV2 || gate.GateDecision != workflow.GateApproved {
		return nil, fmt.Errorf("%w: task parallel V2 human gate not approved", ErrTaskTransition)
	}
	report, err := taskParallelBatchSecondVerifiedReportV2(ctx, stateDir, read, a)
	if err != nil {
		return nil, err
	}
	digest, err := workflowVerificationDigest(report)
	if err != nil || gate.GateEvidenceDigest != digest {
		return nil, fmt.Errorf("%w: task parallel V2 accepted report differs from explicit gate", ErrStateCorrupt)
	}
	return report, nil
}

// taskParallelBatchSecondResearchDigestV2 唯一第二项来源域，不能用旧报告替代。
func taskParallelBatchSecondResearchDigestV2(report *WorkflowVerificationReport) (string, error) {
	if report == nil || report.ResearchProvenance != nil || report.BatchResearchProvenance != nil || report.BatchSecondResearchProvenance == nil {
		return "", ErrStateCorrupt
	}
	p := report.BatchSecondResearchProvenance
	if p.Version != 2 || p.PlanMode != workflow.TaskParallelBatchSecondModeV2 || p.Batch.Version != 2 || p.Batch.Ordinal != 2 || p.ResearchAApplication.Version != 1 || p.ResearchAApplication.ExecutionAuthority || p.ResearchAApplication.SourceBinding != p.Batch.Source {
		return "", ErrStateCorrupt
	}
	return canonicaljson.Fingerprint("cairn-task-parallel-batch-second-research-provenance-v2", p)
}

// taskParallelBatchSecondDerivedExcerptV2 只拒绝直接历史材料或其边界；不禁止研究人员自己的结论。
func taskParallelBatchSecondDerivedExcerptV2(excerpt string, material []byte) bool {
	return len(material) != 0 && !strings.Contains(excerpt, string(material)) && !strings.Contains(excerpt, taskParallelBatchSecondHistoryOpenV2) && !strings.Contains(excerpt, taskParallelBatchSecondHistoryCloseV2)
}
