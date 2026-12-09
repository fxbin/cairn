// [INPUT]: 显式离线排练请求，全部输入由宿主在合成工作区内冻结。
// [OUTPUT]: Worker、固定程序、独立只读 Reviewer 和等待人工门的投影。
// [POS]: 复用普通 Workflow / Run；不改变只读 Builder，不连接实际 Provider。
// Author: fxbin
package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/ports"
	"github.com/fxbin/cairn/internal/runtime/sandboxeval"
)

// IsolatedWorkflowRehearsal 记录清理前读回的合成证据，不表示真实工作区可写。
type IsolatedWorkflowRehearsal struct {
	BaseCommit       string `json:"base_commit"`
	Phase            string `json:"phase"`
	Sequence         uint64 `json:"sequence"`
	WorkflowID       string `json:"workflow_id"`
	WorkerRunID      string `json:"worker_run_id"`
	ProgramRunID     string `json:"program_run_id"`
	ReviewRunID      string `json:"review_run_id"`
	WorkspaceCleaned bool   `json:"workspace_cleaned"`
}

// RehearseIsolatedWorkflow 在 Runtime 新建的合成工作树内执行单次冻结流程，
// 用离线脚本化模型，不接受真实项目、外部 Provider、任意 argv 或验收指令。
func RehearseIsolatedWorkflow(ctx context.Context) (result IsolatedWorkflowRehearsal, err error) {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	fixture, err := sandboxeval.NewWorkflowFixture(ctx)
	if err != nil {
		return result, err
	}
	defer func() {
		cleanErr := fixture.Close()
		if cleanErr != nil {
			err = errors.Join(err, fmt.Errorf("retain isolated fixture: %w", cleanErr))
			return
		}
		result.WorkspaceCleaned = true
	}()
	scope := WorkflowScope{Workspace: fixture.Workspace(), StateDir: fixture.StateDir(), Config: isolatedRehearsalConfig()}
	worker, reviewer := &isolatedRehearsalProvider{}, &isolatedRehearsalProvider{review: true}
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
		Name: "本地隔离合成排练", Verification: &acceptance, Nodes: []WorkflowNode{
			{ID: "worker", Kind: workflow.StepKindExecute, Prompt: "只更新合成的 fixture.txt。", MaxAttempts: 1},
			{ID: "check", Kind: workflow.StepKindVerify, MaxAttempts: 1},
			{ID: "review", Kind: workflow.StepKindReview, MaxAttempts: 1},
			{ID: "human", Kind: workflow.StepKindAccept, MaxAttempts: 1},
		},
	}, 0)
	if err != nil {
		return result, err
	}
	out, err := service.StartWorkflow(ctx, StartWorkflowOptions{Scope: scope, DefinitionID: definition.ID, Revision: definition.Revision})
	if err != nil {
		return result, err
	}
	if err := fixture.VerifyResult(ctx); err != nil {
		return result, err
	}
	if worker.calls != 2 || reviewer.calls != 2 {
		return result, errors.New("unexpected isolated rehearsal model count")
	}
	cold := Service{}
	view, err := cold.WorkflowStatus(ctx, scope.Workspace, scope.StateDir, scope.Config, workflow.ID(out.View.WorkflowID))
	if err != nil {
		return result, err
	}
	report := view.Verification
	if view.Phase != "waiting_human" || view.Finished || report == nil || report.Evaluation.Verdict != contract.VerdictPassed ||
		report.WorkerRunID == "" || report.ProgramRunID == "" || report.ReviewRunID == "" ||
		report.WorkerRunID == report.ProgramRunID || report.WorkerRunID == report.ReviewRunID || report.ProgramRunID == report.ReviewRunID {
		return result, errors.New("isolated rehearsal failed the read-back boundary")
	}
	return IsolatedWorkflowRehearsal{BaseCommit: fixture.BaseCommit(), Phase: view.Phase, Sequence: view.Sequence, WorkflowID: view.WorkflowID,
		WorkerRunID: string(report.WorkerRunID), ProgramRunID: string(report.ProgramRunID), ReviewRunID: string(report.ReviewRunID)}, nil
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
	review bool
	calls  int
}

// Stream 返回固定工具调用和最小完成流，不装配任何网络传输。
func (p *isolatedRehearsalProvider) Stream(_ context.Context, request ports.ModelRequest, emit func(ports.ModelEvent) error) error {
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
			before := fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(sandboxeval.WorkflowFixtureBaseline)))
			call = ports.ToolCall{ID: "patch-fixture", Name: "apply_patch", Arguments: json.RawMessage(fmt.Sprintf(
				`{"path":"fixture.txt","mode":"update","expected_sha256":%q,"replacements":[{"old":"baseline","new":"reviewed"}]}`, before))}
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
