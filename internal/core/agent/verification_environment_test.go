// 本文件回归固定验证命令启动前的环境核对：注册表声明环境不可用时，验证命令不启动、
// 不写 operation_started，运行以独立的失败分类收尾，也不把失败反馈给模型继续修复；
// 需要审批的验证命令在审批通过后同样先核对；注册表声明环境就绪时，验证照常执行。
// Author: fxbin
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/fxbin/cairn/internal/adapters/journal/memory"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
	"github.com/fxbin/cairn/internal/ports"
	"github.com/fxbin/cairn/internal/runtime/policy"
	"github.com/fxbin/cairn/internal/runtime/tools"
)

// environmentGuardRegistry 在固定注册表上叠加可选的环境核对端口，记录被调用的次数。
type environmentGuardRegistry struct {
	ToolRegistry
	err         error
	readyChecks int
}

// VerificationEnvironmentReady 返回预设的核对结果，并计数。
func (registry *environmentGuardRegistry) VerificationEnvironmentReady(context.Context, string, json.RawMessage) error {
	registry.readyChecks++
	return registry.err
}

// verificationGuardFixture 是一次零变更验证的完整装配：模型声称完成，随后执行一条
// 会先失败一次的验证命令。execMode 决定验证命令是否需要审批。
type verificationGuardFixture struct {
	loop     *Loop
	input    RunInput
	provider *scriptedProvider
	tool     *flakyVerificationTool
	registry *environmentGuardRegistry
}

// newVerificationGuardFixture 创建运行与验证计划并返回夹具；运行事件由测试自行追加。
func newVerificationGuardFixture(t *testing.T, guardErr error, execMode string) *verificationGuardFixture {
	t.Helper()
	workspace, err := tools.NewWorkspace(t.TempDir(), nil, 1024, 100, 4096)
	if err != nil {
		t.Fatal(err)
	}
	verificationTool := &flakyVerificationTool{}
	static, err := tools.NewRegistry(verificationTool, tools.ApplyPatch{Workspace: workspace})
	if err != nil {
		t.Fatal(err)
	}
	registry := &environmentGuardRegistry{ToolRegistry: static, err: guardErr}
	gate, err := policy.New("allow", execMode, nil, tools.ApplyPatch{Workspace: workspace})
	if err != nil {
		t.Fatal(err)
	}
	provider := &scriptedProvider{scripts: [][]ports.ModelEvent{
		{{Kind: ports.TextDelta, Text: "claimed done"}, {Kind: ports.Done}},
		{{Kind: ports.TextDelta, Text: "done again"}, {Kind: ports.Done}},
	}}
	input := RunInput{RunID: domain.NewRunID(), Task: "verify", WorkspaceHash: "workspace"}
	loop := &Loop{Journal: memory.New(), Provider: provider, Tools: registry, Gate: gate, Model: "fake", MaxTurns: 4,
		Verification: []VerificationCommand{{ID: "verification-1", Arguments: json.RawMessage(`{"argv":["verify"]}`)}}}
	return &verificationGuardFixture{loop: loop, input: input, provider: provider, tool: verificationTool, registry: registry}
}

// start 写入运行创建与开始事件。
func (fixture *verificationGuardFixture) start(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	for index, draft := range []domain.EventDraft{
		{RunID: fixture.input.RunID, WorkspaceHash: "workspace", Type: domain.EventRunCreated, Payload: json.RawMessage(`{"task":"verify","workspace":"/workspace"}`)},
		{RunID: fixture.input.RunID, WorkspaceHash: "workspace", Type: domain.EventRunStarted},
	} {
		if _, err := fixture.loop.Journal.Append(ctx, uint64(index), draft); err != nil {
			t.Fatal(err)
		}
	}
}

// events 返回运行到目前为止的全部事件。
func (fixture *verificationGuardFixture) events(t *testing.T) []domain.Event {
	t.Helper()
	events, err := fixture.loop.Journal.Load(context.Background(), fixture.input.RunID)
	if err != nil {
		t.Fatal(err)
	}
	return events
}

// assertEnvironmentFailure 核对运行确实以环境不可用收尾：没有已启动的验证操作，没有
// 反馈给模型的验证失败，run_failed 带独立的失败分类与原因。
func (fixture *verificationGuardFixture) assertEnvironmentFailure(t *testing.T, runErr error, wantReadyChecks int) []domain.Event {
	t.Helper()
	var environment *ports.VerificationEnvironmentError
	if !errors.As(runErr, &environment) {
		t.Fatalf("运行没有以环境不可用结束: %v", runErr)
	}
	if fixture.tool.calls != 0 || fixture.registry.readyChecks != wantReadyChecks {
		t.Fatalf("验证命令不应启动：calls=%d readyChecks=%d", fixture.tool.calls, fixture.registry.readyChecks)
	}
	events := fixture.events(t)
	failureSeen := false
	for _, event := range events {
		switch event.Type {
		case domain.EventOperationStarted:
			t.Fatalf("环境不可用时不应写 operation_started：%s", event.Payload)
		case domain.EventVerificationFeedbackAppended:
			t.Fatalf("环境不可用是终态失败，不应作为验证反馈交给模型：%s", event.Payload)
		case domain.EventRunFailed:
			var payload struct {
				Error      string `json:"error"`
				ErrorClass string `json:"error_class"`
			}
			if err := json.Unmarshal(event.Payload, &payload); err != nil {
				t.Fatal(err)
			}
			if payload.ErrorClass != contract.FailureVerificationEnvironment || !strings.Contains(payload.Error, "probe reason") {
				t.Fatalf("运行失败的分类或原因不对: %#v", payload)
			}
			failureSeen = true
		}
	}
	if !failureSeen {
		t.Fatal("没有 run_failed 事件")
	}
	if class := contract.ClassifyTerminal(events); class != contract.FailureVerificationEnvironment {
		t.Fatalf("终态分类=%q", class)
	}
	return events
}

// TestVerificationDoesNotStartWhenEnvironmentUnavailable 锁定验证在环境不可用时
// 失败关闭：命令不启动，没有悬挂的已启动操作，运行带着可诊断的失败分类结束，模型
// 不会被要求去修复一个它修不了的环境。
func TestVerificationDoesNotStartWhenEnvironmentUnavailable(t *testing.T) {
	fixture := newVerificationGuardFixture(t, &ports.VerificationEnvironmentError{Reason: "probe reason"}, "allow")
	fixture.start(t)
	_, runErr := fixture.loop.Run(context.Background(), fixture.input)
	fixture.assertEnvironmentFailure(t, runErr, 1)
	if len(fixture.provider.requests) != 1 {
		t.Fatalf("环境不可用不应再调用模型: requests=%d", len(fixture.provider.requests))
	}
}

// TestApprovedVerificationChecksEnvironmentBeforeStart 锁定需要审批的验证命令在
// 审批通过后、启动之前仍然核对环境：默认策略下验证命令都要审批，命令是在续跑里
// 启动的，环境不可用时同样不写 operation_started。
func TestApprovedVerificationChecksEnvironmentBeforeStart(t *testing.T) {
	fixture := newVerificationGuardFixture(t, &ports.VerificationEnvironmentError{Reason: "probe reason"}, "ask")
	fixture.start(t)
	_, runErr := fixture.loop.Run(context.Background(), fixture.input)
	var waiting *ports.WaitingApprovalError
	if !errors.As(runErr, &waiting) {
		t.Fatalf("验证命令应先等待审批: %v", runErr)
	}
	if fixture.registry.readyChecks != 0 || fixture.tool.calls != 0 {
		t.Fatalf("审批之前不应核对也不应启动：readyChecks=%d calls=%d", fixture.registry.readyChecks, fixture.tool.calls)
	}
	_, runErr = fixture.loop.Resume(context.Background(), fixture.input, ports.Approval{Fingerprint: waiting.Fingerprint, Approve: true, Reason: "test"})
	fixture.assertEnvironmentFailure(t, runErr, 1)
}

// TestVerificationRunsWhenEnvironmentReady 锁定环境就绪时验证照常执行：核对不改变
// 原有的“失败反馈给模型、修复后重验”的流程。
func TestVerificationRunsWhenEnvironmentReady(t *testing.T) {
	fixture := newVerificationGuardFixture(t, nil, "allow")
	fixture.start(t)
	_, runErr := fixture.loop.Run(context.Background(), fixture.input)
	if runErr != nil {
		t.Fatalf("运行失败: %v", runErr)
	}
	if fixture.tool.calls != 2 || fixture.registry.readyChecks != 2 {
		t.Fatalf("验证应在每次执行前核对一次并执行：calls=%d readyChecks=%d", fixture.tool.calls, fixture.registry.readyChecks)
	}
	if len(fixture.provider.requests) != 2 {
		t.Fatalf("验证失败应反馈给模型: requests=%d", len(fixture.provider.requests))
	}
	for _, event := range fixture.events(t) {
		if event.Type == domain.EventRunFailed {
			t.Fatalf("环境就绪时运行不应失败: %s", event.Payload)
		}
	}
}
