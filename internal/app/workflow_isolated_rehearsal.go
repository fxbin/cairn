// [INPUT]: 显式离线排练请求，全部输入由宿主在合成工作区内冻结。
// [OUTPUT]: 等待人工门的独立核验结果，显式保留时先冻结独立合成候选及其核验锚点。
// [POS]: 复用普通 Workflow / Run；不改变只读 Builder，不连接实际 Provider。
// Author: fxbin
package app

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/ports"
	"github.com/fxbin/cairn/internal/runtime/sandboxeval"
)

// isolatedRehearsalDefinition 是一期合成定义的固定标识。
const isolatedRehearsalDefinition = "local-isolated-rehearsal"

// isolatedRehearsalWorkerPrompt 将原始批准正文冻结在合成流程定义中。
const isolatedRehearsalWorkerPrompt = "只更新固定合成文件。已确认的单次操作："

// isolatedRehearsalRevision 是首个冻结定义修订；每次排练使用空状态库。
const isolatedRehearsalRevision = 1

// IsolatedRehearsalApproval 是待确认的单次合成操作，不包含宿主路径。
type IsolatedRehearsalApproval struct {
	Kind          string   `json:"kind"`
	Digest        string   `json:"digest"`
	LaunchID      string   `json:"launch_id"`
	WorkspaceHash string   `json:"workspace_hash"`
	BaseCommit    string   `json:"base_commit"`
	DefinitionID  string   `json:"definition_id"`
	Revision      uint64   `json:"revision"`
	Path          string   `json:"path"`
	BeforeSHA     string   `json:"before_sha256"`
	AfterSHA      string   `json:"after_sha256"`
	OldLine       string   `json:"old_line"`
	NewLine       string   `json:"new_line"`
	CheckID       string   `json:"check_id"`
	CheckArgv     []string `json:"check_argv"`

	CreateCandidate bool `json:"create_candidate,omitempty"`
}

// IsolatedWorkflowRehearsal 记录清理前读回的合成证据，不表示真实工作区可写。
type IsolatedWorkflowRehearsal struct {
	LaunchID         string `json:"launch_id,omitempty"`
	ApprovalDigest   string `json:"approval_digest"`
	BaseCommit       string `json:"base_commit"`
	Phase            string `json:"phase"`
	Sequence         uint64 `json:"sequence"`
	WorkflowID       string `json:"workflow_id"`
	WorkerRunID      string `json:"worker_run_id"`
	ProgramRunID     string `json:"program_run_id"`
	ReviewRunID      string `json:"review_run_id"`
	WorkspaceCleaned bool   `json:"workspace_cleaned"`

	Candidate *IsolatedRehearsalCandidate `json:"candidate,omitempty"`
}

// RehearseIsolatedWorkflow 在 Runtime 新建的合成工作树内执行单次冻结流程，
// 用离线脚本化模型，不接受真实项目、外部 Provider、任意 argv 或验收指令。
func RehearseIsolatedWorkflow(ctx context.Context, confirm func(context.Context, IsolatedRehearsalApproval) (string, error)) (result IsolatedWorkflowRehearsal, err error) {
	return rehearseIsolatedWorkflow(ctx, false, false, confirm)
}

// RetainIsolatedWorkflowRehearsal 显式保存已到人工门的合成排练。
func RetainIsolatedWorkflowRehearsal(ctx context.Context, confirm func(context.Context, IsolatedRehearsalApproval) (string, error)) (IsolatedWorkflowRehearsal, error) {
	return rehearseIsolatedWorkflow(ctx, true, false, confirm)
}

// RetainIsolatedWorkflowCandidate 只在显式批准的本次排练中生成独立合成提交。
func RetainIsolatedWorkflowCandidate(ctx context.Context, confirm func(context.Context, IsolatedRehearsalApproval) (string, error)) (IsolatedWorkflowRehearsal, error) {
	return rehearseIsolatedWorkflow(ctx, true, true, confirm)
}

// rehearseIsolatedWorkflow 复用相同冻结路径，只有通过内建校核的显式选项可保留。
func rehearseIsolatedWorkflow(ctx context.Context, retain, createCandidate bool, confirm func(context.Context, IsolatedRehearsalApproval) (string, error)) (result IsolatedWorkflowRehearsal, err error) {
	if createCandidate && !retain {
		return result, errors.New("isolated candidate requires a retained rehearsal")
	}
	if confirm == nil {
		return result, errors.New("explicit isolated rehearsal approval is required")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return result, err
	}
	launch := fmt.Sprintf("%x", nonce)
	fixture, err := newIsolatedRehearsalFixture(ctx, retain, launch)
	if err != nil {
		return result, err
	}
	defer func() {
		if retain && err == nil {
			return
		}
		cleanErr := fixture.Close()
		if cleanErr != nil {
			err = errors.Join(err, fmt.Errorf("retain isolated fixture: %w", cleanErr))
			return
		}
		result.WorkspaceCleaned = true
	}()
	scope := WorkflowScope{Workspace: fixture.Workspace(), StateDir: fixture.StateDir(), Config: isolatedRehearsalConfig()}
	scope, workspaceHash, err := scope.resolve()
	if err != nil {
		return result, err
	}
	permit, err := newIsolatedRehearsalApproval(fixture, workspaceHash, scope.Config.Verification.Commands[0], launch, createCandidate)
	if err != nil {
		return result, err
	}
	offered := permit
	offered.CheckArgv = append([]string(nil), permit.CheckArgv...)
	answer, err := confirm(ctx, offered)
	if err != nil {
		return result, err
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if answer != permit.Digest {
		return result, errors.New("isolated rehearsal approval does not match this launch")
	}
	if err := fixture.VerifyBaseline(ctx); err != nil {
		return result, err
	}
	worker := &isolatedRehearsalProvider{permit: permit, fixture: fixture}
	reviewer := &isolatedRehearsalProvider{review: true}
	// 正文随定义冻结并由实例日志引用；摘要本身不是通用工具权限。
	receipt, err := json.Marshal(permit)
	if err != nil {
		return result, err
	}
	service := Service{isolatedRehearsal: true, NewProvider: func(cfg config.Config) (ports.Provider, error) {
		if cfg.Provider.Model != scope.Config.Provider.Model || cfg.Provider.BaseURL != scope.Config.Provider.BaseURL {
			return nil, errors.New("isolated rehearsal provider changed")
		}
		if cfg.Tools.VerificationFilesOnly {
			return reviewer, nil
		}
		return worker, nil
	}}
	acceptance, err := contract.NewAcceptanceContract([]contract.AcceptanceCriterion{{ID: "fixture", Statement: "只更新固定的合成文件；校验预期内容。", Required: true, Checks: []string{"fixture-content"}}})
	if err != nil {
		return result, err
	}
	definition, err := service.SaveWorkflowDefinition(ctx, scope, WorkflowDefinitionDraft{
		ID: workflow.DefinitionID(permit.DefinitionID), Name: "本地隔离合成排练", Verification: &acceptance, Nodes: []WorkflowNode{
			{ID: "worker", Kind: workflow.StepKindExecute, Prompt: isolatedRehearsalWorkerPrompt + string(receipt), MaxAttempts: 1},
			{ID: "check", Kind: workflow.StepKindVerify, MaxAttempts: 1},
			{ID: "review", Kind: workflow.StepKindReview, MaxAttempts: 1},
			{ID: "human", Kind: workflow.StepKindAccept, MaxAttempts: 1},
		},
	}, 0)
	if err != nil {
		return result, err
	}
	if uint64(definition.Revision) != permit.Revision || string(definition.ID) != permit.DefinitionID {
		return result, errors.New("isolated rehearsal definition does not match the approval")
	}
	out, err := service.StartWorkflow(ctx, StartWorkflowOptions{Scope: scope, DefinitionID: definition.ID, Revision: definition.Revision})
	if err != nil {
		return result, err
	}
	if err := fixture.VerifyResult(ctx); err != nil {
		return result, err
	}
	cold := Service{}
	view, err := cold.WorkflowStatus(ctx, scope.Workspace, scope.StateDir, scope.Config, workflow.ID(out.View.WorkflowID))
	if err != nil {
		return result, err
	}
	if worker.calls != 2 || reviewer.calls != 2 {
		for _, step := range view.Steps {
			if step.ErrorClass != "" {
				return result, fmt.Errorf("isolated rehearsal step %s failed: %s", step.ID, step.ErrorClass)
			}
		}
		return result, fmt.Errorf("unexpected isolated rehearsal model count (worker %d, reviewer %d, phase %s)", worker.calls, reviewer.calls, view.Phase)
	}
	report := view.Verification
	if view.Phase != "waiting_human" || view.Finished || report == nil || report.Evaluation.Verdict != contract.VerdictPassed ||
		report.WorkerRunID == "" || report.ProgramRunID == "" || report.ReviewRunID == "" ||
		report.WorkerRunID == report.ProgramRunID || report.WorkerRunID == report.ReviewRunID || report.ProgramRunID == report.ReviewRunID {
		return result, errors.New("isolated rehearsal failed the read-back boundary")
	}
	var candidate *IsolatedRehearsalCandidate
	if createCandidate {
		if view.WorkflowID != out.View.WorkflowID || view.Sequence != out.View.Sequence {
			return result, errors.New("isolated candidate workflow moved since execution")
		}
		candidate, err = createIsolatedCandidate(ctx, fixture, scope, permit, view)
		if err != nil {
			return result, err
		}
	}
	var retainedLaunch string
	if retain {
		retainedLaunch = launch
		if err := writeIsolatedRehearsalReceipt(fixture.Root(), permit, view.WorkflowID); err != nil {
			return result, err
		}
	}
	return IsolatedWorkflowRehearsal{LaunchID: retainedLaunch, Candidate: candidate, ApprovalDigest: permit.Digest, BaseCommit: fixture.BaseCommit(), Phase: view.Phase, Sequence: view.Sequence, WorkflowID: view.WorkflowID,
		WorkerRunID: string(report.WorkerRunID), ProgramRunID: string(report.ProgramRunID), ReviewRunID: string(report.ReviewRunID)}, nil
}

// IsolatedRehearsalCandidate 绑定本次实测结果与独立合成提交，不代表人审或发布。
type IsolatedRehearsalCandidate struct {
	ParentCommit   string `json:"parent_commit"`
	FileMode       string `json:"file_mode"`
	Tree           string `json:"tree"`
	Commit         string `json:"commit"`
	Observation    string `json:"observation"`
	EvidenceDigest string `json:"evidence_digest"`
	Binding        string `json:"binding_sha256"`
}

// createIsolatedCandidate 在原实例与工作区锁内将本次证据绑定到新建的隔离对象。
// 只在首轮显式排练中调用，不从旧回执或任何查询入口触发。
func createIsolatedCandidate(ctx context.Context, fixture *sandboxeval.WorkflowFixture, scope WorkflowScope, permit IsolatedRehearsalApproval, original WorkflowStatusView) (*IsolatedRehearsalCandidate, error) {
	if !permit.CreateCandidate || permit.BaseCommit != fixture.BaseCommit() || original.WorkspaceHash != permit.WorkspaceHash {
		return nil, errors.New("isolated candidate approval mismatch")
	}
	instance, err := lockWorkflowInstance(scope.StateDir, permit.WorkspaceHash, workflow.ID(original.WorkflowID))
	if err != nil {
		return nil, err
	}
	defer instance.Release()
	workspace, err := acquireWorkspaceLock(scope.StateDir, permit.WorkspaceHash)
	if err != nil {
		return nil, err
	}
	defer workspace.Release()
	digest, err := workflowVerificationDigest(original.Verification)
	if err != nil {
		return nil, err
	}
	program, checked := original.Verification.Scope.Object(workflowProgramCoverageID)
	review, reviewed := original.Verification.Scope.Object(workflowReviewCoverageID)
	if !checked || !reviewed || program.Version == "" || program.Version != review.Version {
		return nil, errors.New("isolated candidate needs one tested and reviewed workspace version")
	}
	// 前后均按冻结工作流、序号和完整报告复核，不能只比对工作树内容。
	check := func() error {
		status, err := readIsolatedRehearsal(ctx, scope, isolatedRehearsalReceipt{Permit: permit, WorkflowID: original.WorkflowID})
		if err != nil {
			return err
		}
		view := status.Workflow
		if view.WorkflowID != original.WorkflowID || view.Sequence != original.Sequence || view.Phase != "waiting_human" ||
			view.Finished || view.PendingReconcile != nil || len(view.RequiresReconcile) != 0 || status.EvidenceDigest != digest ||
			view.ResumeIndex < 0 || view.ResumeIndex != len(view.Steps)-1 || view.Steps[view.ResumeIndex].ID != "human" {
			return errors.New("isolated candidate workflow evidence changed")
		}
		return requireCurrentWorkflowVerification(fixture.Workspace(), scope.Config, view.Verification)
	}
	if err := check(); err != nil {
		return nil, err
	}
	// 许可覆盖本次启动和基线，报告覆盖三个 Run 与核验范围；绑定值本身不授予权限。
	binding := isolatedCandidateBinding(permit.Digest, original.WorkflowID, original.Sequence, digest)
	candidate, err := fixture.CreateCandidate(ctx, binding)
	if err != nil {
		return nil, err
	}
	if err := requireCurrentWorkflowVerification(candidate.View, scope.Config, original.Verification); err != nil {
		return nil, err
	}
	if err := fixture.VerifyResult(ctx); err != nil {
		return nil, err
	}
	if err := check(); err != nil {
		return nil, err
	}
	result := IsolatedRehearsalCandidate{ParentCommit: candidate.Parent, Tree: candidate.Tree, Commit: candidate.Commit,
		Observation: review.Version, FileMode: candidate.FileMode, EvidenceDigest: digest, Binding: fmt.Sprintf("sha256:%x", binding)}
	if err := writeIsolatedCandidate(fixture.Root(), permit, original, result); err != nil {
		return nil, err
	}
	return &result, nil
}

// newIsolatedRehearsalApproval 固定检查、工作树和变更内容，再生成不可复用的摘要。
func newIsolatedRehearsalApproval(fixture *sandboxeval.WorkflowFixture, workspaceHash string, check config.VerificationCommand, launch string, createCandidate bool) (IsolatedRehearsalApproval, error) {
	permit := IsolatedRehearsalApproval{
		Kind: "isolated_rehearsal_approval_v1", CreateCandidate: createCandidate, LaunchID: launch, WorkspaceHash: workspaceHash,
		BaseCommit: fixture.BaseCommit(), DefinitionID: isolatedRehearsalDefinition, Revision: isolatedRehearsalRevision,
		Path:      sandboxeval.WorkflowFixtureFile,
		BeforeSHA: fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(sandboxeval.WorkflowFixtureBaseline))),
		AfterSHA:  fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(sandboxeval.WorkflowFixtureReviewed))),
		OldLine:   strings.TrimSuffix(sandboxeval.WorkflowFixtureBaseline, "\n"),
		NewLine:   strings.TrimSuffix(sandboxeval.WorkflowFixtureReviewed, "\n"),
		CheckID:   check.ID, CheckArgv: append([]string(nil), check.Argv...),
	}
	raw, err := json.Marshal(permit)
	if err != nil {
		return IsolatedRehearsalApproval{}, err
	}
	permit.Digest = fmt.Sprintf("sha256:%x", sha256.Sum256(raw))
	return permit, nil
}

// isolatedRehearsalConfig 构造固定范围配置，绝不继承用户配置或模型凭据。
func isolatedRehearsalConfig() config.Config {
	c := config.Defaults()
	c.Provider.BaseURL = "https://cairn-fixture.invalid/v1"
	c.Provider.Model = "isolated-fixture"
	c.Provider.Admission = config.ProviderAdmissionOptional
	c.Provider.Capability = &config.ProviderCapabilityConfig{ToolCalls: true, StreamingUsage: true}
	c.Policy.Write = "allow"
	c.Policy.Exec = "allow"
	c.Verification.Commands = []config.VerificationCommand{{ID: "fixture-content", Argv: []string{"/usr/bin/grep", "-Fxq", "reviewed", "./" + sandboxeval.WorkflowFixtureFile}}}
	return c
}

// isolatedRehearsalProvider 只可发出预定的单文件变更或独立只读请求。
type isolatedRehearsalProvider struct {
	review  bool
	calls   int
	permit  IsolatedRehearsalApproval
	fixture *sandboxeval.WorkflowFixture
}

// Stream 返回固定工具调用和最小完成流，不装配任何网络传输。
func (p *isolatedRehearsalProvider) Stream(ctx context.Context, request ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	if p.calls >= 2 {
		return errors.New("unexpected isolated rehearsal model call")
	}
	p.calls++
	if p.review {
		if len(request.Tools) != 3 {
			return errors.New("isolated reviewer capability changed")
		}
		for _, tool := range request.Tools {
			if tool.Name != "read_file" && tool.Name != "list_files" && tool.Name != "search_text" {
				return errors.New("isolated reviewer received unexpected tool")
			}
		}
	}
	if p.calls == 1 {
		call := ports.ToolCall{ID: "review-fixture", Name: "read_file", Arguments: json.RawMessage(`{"path":"fixture.txt","offset":0,"limit":4096}`)}
		if !p.review {
			if p.permit.Digest == "" || p.fixture == nil {
				return errors.New("isolated worker has no confirmed scope")
			}
			if err := p.fixture.VerifyBaseline(ctx); err != nil {
				return err
			}
			call = ports.ToolCall{ID: "patch-fixture", Name: "apply_patch", Arguments: json.RawMessage(fmt.Sprintf(
				`{"path":%q,"mode":"update","expected_sha256":%q,"replacements":[{"old":%q,"new":%q}]}`,
				p.permit.Path, p.permit.BeforeSHA, p.permit.OldLine, p.permit.NewLine))}
		}
		if err := emit(ports.ModelEvent{Kind: ports.ToolCallEvent, ToolCall: &call}); err != nil {
			return err
		}
	} else {
		answer := "仅更新合成文件。"
		if p.review {
			answer = `{"findings":[]}`
		}
		if err := emit(ports.ModelEvent{Kind: ports.TextDelta, Text: answer}); err != nil {
			return err
		}
	}
	if err := emit(ports.ModelEvent{Kind: ports.UsageEvent, Usage: &ports.Usage{PromptTokens: 1, CompletionTokens: 1, TotalTokens: 2}}); err != nil {
		return err
	}
	return emit(ports.ModelEvent{Kind: ports.Done, StopReason: "stop"})
}
