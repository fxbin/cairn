// [INPUT]: Journal、模型、工具授权以及宿主提供的独立观察端口。
// [OUTPUT]: Environment、TextEnvironment 和统一循环构造入口 NewLoop。
// [POS]: 不解析文件路径或装配具体客户端。无工具环境拒绝一切提议。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/ports"
)

// Environment 描述宿主给本次运行的能力。角色、观察与授权彼此独立。
type Environment struct {
	Tools    ToolRegistry
	Gate     Authorizer
	Observer ports.EnvironmentObserver
}

// NewLoop 只绑定运行端口。宿主在首个请求前另行设置预算与显式能力。
func NewLoop(journal ports.Journal, provider ports.Provider, model, prompt string, env Environment) Loop {
	return Loop{Journal: journal, Provider: provider, Model: model, SystemPrompt: prompt, Tools: env.Tools, Gate: env.Gate,
		VerificationWorkspace: env.Observer, NoReplayOnInterrupt: true}
}

// TextEnvironment 不依赖命令、补丁或文件系统。宿主仍须提供可回放的观察。
func TextEnvironment(observer ports.EnvironmentObserver) Environment {
	return Environment{Tools: textOnly{}, Gate: textOnly{}, Observer: observer}
}

// textOnly 提供闭合的空工具面。即使模型返回工具调用也不启动操作。
type textOnly struct{}

// Specs 保留空列表的序列化形状。
func (textOnly) Specs() []ports.ToolSpec { return []ports.ToolSpec{} }

// Decide 将越出工具范围的提议记作策略拒绝，不回显原始参数。
func (textOnly) Decide(name string, raw json.RawMessage) (AuthorizationDecision, error) {
	return AuthorizationDecision{Effect: AuthorizationDeny, RuleID: "no_tools", Summary: "tools are disabled for this run",
		Fingerprint: stableFingerprint([]string{"no_tools", name, string(raw)})}, nil
}

// Execute 即使误调用也只返回失败。
func (textOnly) Execute(context.Context, string, json.RawMessage) contract.ToolResult {
	return contract.ToolFailure("policy_denied", "tools are disabled for this run")
}

// SideEffect 空目录没有可执行操作。
func (textOnly) SideEffect(string) contract.SideEffectClass { return contract.SideEffectNone }

// ModelResult 传递已脱敏的策略拒绝。
func (textOnly) ModelResult(_ string, result contract.ToolResult) contract.ToolResult { return result }

// ReadonlyToolNames 不声明可并发工具。
func (textOnly) ReadonlyToolNames() map[string]bool { return nil }

// RequiresResultObserver 空目录不产生需要投影的状态。
func (textOnly) RequiresResultObserver(string) bool { return false }

// workspaceObservationSource 兼容原先由策略实例提供观察的宿主。
type workspaceObservationSource interface{ WorkspaceObservation() (string, error) }

// verificationObservation 优先使用独立环境观察。观察失败不能退回较窄的工具视图。
func (loop *Loop) verificationObservation() (string, error) {
	if loop.VerificationWorkspace != nil {
		return loop.VerificationWorkspace.Observation()
	}
	if source, ok := loop.Gate.(workspaceObservationSource); ok {
		return source.WorkspaceObservation()
	}
	return "", errors.New("execution environment observation is required")
}

// validateEnvironment 在请求或续跑前拒绝缺失端口，不制造虚假的空观察。
func (loop *Loop) validateEnvironment() error {
	if loop.Tools == nil || loop.Gate == nil {
		return errors.New("agent loop dependencies and policy gate are required")
	}
	if loop.VerificationWorkspace == nil {
		if _, ok := loop.Gate.(workspaceObservationSource); !ok {
			return errors.New("execution environment observation is required")
		}
	}
	if rule := loop.DecisionCheckpoint; rule != (contract.DecisionCheckpoint{}) && (rule.EvidenceTool == "" || rule.StopTool == "" || !strings.HasPrefix(rule.Message, contract.DecisionCheckpointPrefix)) {
		return errors.New("invalid decision checkpoint rule")
	}
	if len(loop.Verification) > 0 {
		if _, ok := loop.Gate.(verificationAuthorizer); !ok {
			return errors.New("frozen verification requires a verification authorizer")
		}
	}
	return nil
}
