// [INPUT]: 模型、Journal、执行环境和预算。
// [OUTPUT]: 串行运行、恢复入口所需的公共类型和回合推进。
// [POS]: 唯一循环写入者，输入排队由 steering 提供。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Package agent 提供单写入者的通用 Agent 执行引擎。
// Author: fxbin
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
	"github.com/fxbin/cairn/internal/ports"
)

// Loop 协调模型、策略、工具、事件日志、恢复和固定验证流程。
type Loop struct {
	// ObserveProcessStart 由应用注入，仅在运行器建立进程句柄后登记观测。
	ObserveProcessStart func(ports.OperationStart) func()
	// ProcessOwner 由 App 注入，绑定负责记录宿主命令结果的当前执行主体。
	ProcessOwner        domain.OperationProcessOwner
	projectInstructions contract.ProjectInstructions
	Journal             ports.Journal
	Provider            ports.Provider
	Tools               ToolRegistry
	// Gate 是宿主注入的授权端口；Core 不持有 Policy 的具体类型与内部结构。
	Gate  Authorizer
	Model string
	// ProviderKind 是历史 ProviderKind 词表值，写入 model_request_started；
	// 由配置 effective protocol 经闭合映射派生，不再硬编码。
	ProviderKind      string
	ConfigFingerprint string
	MaxTurns          int
	// WorkflowModelRequestAllowance 是扣除其它 Run 已准入次数后的本 Run 总额。
	// nil 表示不限，指向零则只允许结算既有请求及其工具，不再开启下一轮。
	WorkflowModelRequestAllowance *uint64
	// NoReplayOnInterrupt 阻止真实客户端在历史请求结果未知时重新发送。
	NoReplayOnInterrupt bool
	// Guard 阈值：零值回落默认；显式配置经 fingerprintView 进入配置指纹。
	GuardConsecutiveFailures   int
	GuardPeriodicWindow        int
	GuardNoProgressLimit       int
	MaxToolCalls               int
	MaxInputTokens             int
	MaxOutputTokens            int
	MaxCostUSD                 float64
	InputTokenUSD              float64
	OutputTokenUSD             float64
	RequireProviderUsage       bool
	AllowedProviderStopReasons []string
	// ContextProviders 由组合根按固定顺序显式注入；空列表不增加上下文。
	ContextProviders []ContextProvider
	// ResultObservers 由组合根显式注入，按固定顺序恢复并接纳持久化结果。
	ResultObservers []ToolResultObserver
	// LifecycleParticipants 以固定顺序提供本次资源的只读释放提议。
	LifecycleParticipants []LifecycleParticipant
	// contextBlocks 冻结安全点的纯文本投影，供消息重建、预算与压缩共用。
	contextBlocks                  []string
	ContextAutoCompact             bool
	ContextAdaptiveProtectedPrefix bool
	ContextMaxPromptTokens         int
	ContextMaxSummaryBytes         int
	ContextInventoryBudgetPercent  int
	ContextThresholdReservePercent int
	// ContextCheckpointPrefix 由宿主固定，空值使用通用历史提示。
	ContextCheckpointPrefix string
	// DecisionCheckpoint 只允许宿主声明提醒条件，空值关闭。
	DecisionCheckpoint         contract.DecisionCheckpoint
	DecisionCheckpointMinTurns int
	VerificationAutoAfterPatch bool
	Verification               []VerificationCommand
	// Acceptance 是任务冻结的结构化验收合同；nil 表示普通 Run，不触发标准级
	// 证据生成。它由应用层显式注入，Core 不自行发现或放宽标准。
	Acceptance *contract.AcceptanceContract
	// VerificationWorkspace 由宿主注入独立环境观察。文件环境必须使用完整验证视图。
	// 旧装配未指定时，仍支持由原策略实例提供观察。
	VerificationWorkspace ports.EnvironmentObserver
	// Artifacts 是消费方最小制品能力端口；nil 时相关留证与回放降级为跳过。
	Artifacts    ArtifactStore
	OnEvent      EventSink
	SystemPrompt string
	// Hooks 是可选工作区钩子规则的最小视图；pre_tool 效果由 Policy 收紧，
	// post_tool 动作随操作终态记录。
	Hooks []HookRule
	// OnHookActions 接收生命周期钩子动作（不含 pre_tool 效果）；宿主负责
	// 按 queue_followup 合同入队。nil 时动作仅丢弃，不产生副作用。
	OnHookActions func(event HookEvent, actions []HookAction)
	// Delegator 执行 delegate_task 委派：以父运行身份受控启动子 run 并同步
	// 等待终态或审批暂停。nil 表示当前运行不接受委派（子运行不嵌套），调用
	// 失败关闭；回调期间应用层会向本 run Journal 追加 delegated/completed
	// 事实，Loop 在回调返回后先再同步投影再继续追加。
	Delegator DelegatorFunc
	// AsyncDelegateEnabled 显式启用异步委派语义（tools.delegate_async）：
	// 父 Loop 在非终态异步子存在时停靠安全点等待、拒绝父侧副作用工具，并在
	// 安全点把子终态摘要作为 steering 事实一次性交付。默认关闭时行为与既有
	// 同步委派完全一致。
	AsyncDelegateEnabled bool
	// AsyncChildren 登记本进程内活跃异步子运行的完成信号，供停靠等待与
	// 失败关闭判定；由应用层在装配委派回调时注入，nil 时异步停靠不可达。
	AsyncChildren *AsyncChildSet
	// 会话前情（ADR-0018）：调用方显式携带时注入消息首位；前情卡制品引用
	// 同时进入创建事件以支持 resume 回放。
	PriorContext    string
	PriorContextRef *contract.Ref
	// startedOperations 与 startedOperationsKnown 增量维护已启动操作计数，
	// 供工具调用预算检查复用，避免每次工具调用都全量重载事件日志。
	startedOperations      int
	startedOperationsKnown bool
	// boundedContinuationV1 仅当前专属 Writer 真实原操作后同一进程继续内部循环。
	boundedContinuationV1 bool
	// steeringInbox 是安全点 steering 的线程安全投递口；Loop 在工具批次结束
	// 后、下一次模型请求前排空并持久化消费。TUI/回调只投递请求，不直接写
	// Journal，保持单写入者边界。
	steeringInbox    chan SteeringRequest
	steeringConsumed map[string]struct{}
}

// RunInput 是启动或恢复 Loop 所需的运行标识、任务与恢复事实。
type RunInput struct {
	RunID             domain.RunID
	Task              string
	WorkspaceHash     string
	ResumeInvocation  string
	ResumeFromSeq     uint64
	ResumeObservation string
	// 会话链关系（ADR-0018）：调用方显式携带时写入创建事件并作为消息首位
	// 注入前情；空值时运行行为与无会话场景完全一致。
	SessionID       string
	PrevRunID       domain.RunID
	PriorContext    string
	PriorContextRef *contract.Ref
}

// Result 返回 Loop 完成或暂停后的运行标识与最终回复。
type Result struct {
	RunID    domain.RunID
	Response string
}

// Run 从当前事件投影继续执行模型轮次、工具与验证，直至终态或可恢复暂停。
// 返回错误前统一兜底持久化取消，保证中断信号落在事件追加间隙时也能落盘。
func (loop *Loop) Run(ctx context.Context, input RunInput) (Result, error) {
	if loop.steeringInbox == nil {
		loop.steeringInbox = make(chan SteeringRequest, 64)
	}
	result, err := loop.run(ctx, input)
	return result, loop.persistCancellationIfInterrupted(ctx, input, err)
}

// persistCancellationIfInterrupted 在错误为用户取消且 run 仍处 running 时补写
// 持久化取消序列；已处 cancelling 的断点由 Resume 按既有请求确定性收束。
func (loop *Loop) persistCancellationIfInterrupted(ctx context.Context, input RunInput, err error) error {
	if !errors.Is(err, context.Canceled) || ctx.Err() == nil {
		return err
	}
	events, loadErr := loop.Journal.Load(context.WithoutCancel(ctx), input.RunID)
	if loadErr != nil {
		return errors.Join(err, fmt.Errorf("load run while persisting cancellation: %w", loadErr))
	}
	projection, replayErr := domain.Replay(events)
	if replayErr != nil {
		return errors.Join(err, fmt.Errorf("replay run while persisting cancellation: %w", replayErr))
	}
	events, projection, repairErr := loop.repairRecoverableOperationGaps(ctx, input, events, projection)
	if repairErr != nil {
		return errors.Join(err, repairErr)
	}
	verificationRepaired, repairErr := loop.finishVerificationForCancellation(ctx, &projection, input, events)
	if repairErr != nil {
		return errors.Join(err, repairErr)
	}
	if verificationRepaired {
		events, loadErr = loop.Journal.Load(context.WithoutCancel(ctx), input.RunID)
		if loadErr != nil {
			return errors.Join(err, fmt.Errorf("reload run after cancelling unstarted verification: %w", loadErr))
		}
		projection, replayErr = domain.Replay(events)
		if replayErr != nil {
			return errors.Join(err, fmt.Errorf("replay run after cancelling unstarted verification: %w", replayErr))
		}
	}
	if hasRecoverableTerminalGap(events) {
		return errors.Join(err, errors.New("run cancellation still has a recoverable terminal gap"))
	}
	if projection.State != domain.RunRunning {
		return err
	}
	if _, cancelErr := loop.persistCancellation(context.WithoutCancel(ctx), &projection, input, projection.CurrentTurn); cancelErr != nil {
		if cancelErr == context.Canceled {
			return err
		}
		return errors.Join(err, cancelErr)
	}
	return context.Canceled
}

// run 执行模型轮次、工具与验证的主循环，直至终态或可恢复暂停。
func (loop *Loop) run(ctx context.Context, input RunInput) (Result, error) {
	// 会话前情装配（ADR-0018）：输入显式携带优先，供消息组装与创建事件
	// 一致引用；resume 场景在 messagesFromEvents 中按事件回放补齐。
	loop.PriorContext = input.PriorContext
	loop.PriorContextRef = input.PriorContextRef
	if loop.Journal == nil || loop.Provider == nil {
		return Result{}, errors.New("agent loop dependencies and policy gate are required")
	}
	if err := loop.validateEnvironment(); err != nil {
		return Result{}, err
	}
	if input.RunID == "" || input.Task == "" || input.WorkspaceHash == "" {
		return Result{}, errors.New("run ID, task, and workspace hash are required")
	}
	if loop.MaxTurns <= 0 {
		loop.MaxTurns = fallbackMaxTurns
	}
	// 观察点：用户任务进入运行；仅收集动作。
	loop.dispatchLifecycleHooks(HookEventUserPromptSubmit, "")
	events, err := loop.Journal.Load(context.WithoutCancel(ctx), input.RunID)
	if err != nil {
		return Result{}, err
	}
	// 专属新模式不允许普通模型入口重入持久历史。仅全新初始 Agent 或
	// 当前已确认原 Writer 授权后同进程内部续接；Program 从不走模型入口。
	if len(events) > 0 {
		if media := domain.BoundedApprovalCreatedMediaV1(events[0]); media != "" {
			if media != domain.BoundedApprovalRunMediaV1 || (!loop.boundedContinuationV1 && (len(events) != 2 || events[1].Type != domain.EventRunStarted)) {
				return Result{RunID: input.RunID}, errBoundedApprovalV1
			}
		}
	}
	projection, err := domain.Replay(events)
	if err != nil {
		return Result{}, err
	}
	if err := loop.restoreResultProjections(events); err != nil {
		return Result{}, err
	}
	if err := loop.restoreProjectInstructions(events); err != nil {
		return Result{}, err
	}
	if ctx.Err() != nil {
		return loop.persistCancellation(ctx, &projection, input, projection.CurrentTurn)
	}
	if projection.State != domain.RunRunning {
		return Result{}, fmt.Errorf("run %s is not runnable from state %s", input.RunID, projection.State)
	}
	if result, stopped, budgetErr := loop.stopForPersistedResponseBudget(ctx, &projection, input, events); stopped {
		return result, budgetErr
	}
	messages, err := loop.messagesFromEvents(events, input.Task)
	if err != nil {
		return Result{}, err
	}
	loop.steeringConsumed = steeringConsumedFromEvents(events)
	loop.requeueUnconsumedSteering(events)
	messages, err = loop.compactContextIfNeeded(ctx, &projection, input, messages)
	if err != nil {
		return Result{}, err
	}
	usage := budgetUsageFromEvents(events)
	malformedToolArgumentFailures := malformedToolArgumentsFailureCount(events)
	usedTurns := loop.openedTurnCount(events)
	// 恢复可能停在已关闭轮次和反馈写入之间；安全边界补齐检查点，不能多等一次模型请求。
	if usedTurns < loop.MaxTurns {
		messages, err = loop.maybeDecisionCheckpoint(ctx, &projection, input, messages)
		if err != nil {
			return Result{RunID: input.RunID}, err
		}
	}
	for turn := usedTurns; turn < loop.MaxTurns; turn++ {
		if ctx.Err() != nil {
			return loop.persistCancellation(ctx, &projection, input, nil)
		}
		if loop.MaxOutputTokens > 0 && usage.OutputTokens >= loop.MaxOutputTokens {
			return loop.persistBudgetExceeded(ctx, &projection, input, "output_tokens")
		}
		if limit := loop.WorkflowModelRequestAllowance; limit != nil && usage.ModelRequests >= *limit {
			return loop.persistBudgetExceeded(ctx, &projection, input, domain.BudgetWorkflowModelRequests)
		}
		// 安全点：上一模型响应及其工具批次已结束，下一次模型请求之前。
		// 排空并持久化 steering 消费，把补充指导注入消息。
		messages, err = loop.consumeSteeringAtSafetyPoint(ctx, &projection, input, messages)
		if err != nil {
			return Result{RunID: input.RunID}, err
		}
		messages, err = loop.consumeContextMerges(ctx, &projection, input, messages)
		if err != nil {
			return Result{RunID: input.RunID}, err
		}
		// 异步委派开启时，同一安全点吸收子完成事实并交付未交付的终态摘要。
		if loop.AsyncDelegateEnabled {
			messages, err = loop.deliverCompletedAsyncChildren(ctx, &projection, input, messages)
			if err != nil {
				return Result{RunID: input.RunID}, err
			}
		}
		turnID := domain.NewTurnID()
		if err := loop.append(ctx, &projection, domain.EventDraft{RunID: input.RunID, WorkspaceHash: input.WorkspaceHash, Type: domain.EventTurnOpened, TurnID: &turnID, Payload: mustJSON(struct {
			Turn int `json:"turn"`
		}{Turn: turn + 1})}); err != nil {
			return Result{}, err
		}
		// TurnOpened 的 CAS 划定本次请求可见的固定文字，后续追加留到下一轮。
		pins, pinErr := loop.contextPinMessages(&projection)
		if pinErr != nil {
			return loop.persistRunFailure(ctx, &projection, input, &turnID, runFailurePayload{Error: pinErr.Error(), ErrorClass: "context_pin_invalid"}, pinErr)
		}
		requestMessages := withContextPins(messages, pins)
		if len(pins) > 0 && loop.ContextMaxPromptTokens > 0 && loop.estimatePromptTokens(requestMessages) > loop.ContextMaxPromptTokens {
			pinErr = &ports.ContextPinBudgetError{Limit: loop.ContextMaxPromptTokens}
			return loop.persistRunFailure(ctx, &projection, input, &turnID, runFailurePayload{Error: pinErr.Error(), ErrorClass: "context_pin_budget"}, pinErr)
		}
		loop.dispatchLifecycleHooks(HookEventTurnStart, "")
		if ctx.Err() != nil {
			return loop.persistCancellation(ctx, &projection, input, &turnID)
		}
		attemptID := domain.NewAttemptID()
		providerKind := loop.ProviderKind
		if providerKind == "" {
			providerKind = "openai_compatible"
		}
		if err := loop.append(ctx, &projection, domain.EventDraft{RunID: input.RunID, WorkspaceHash: input.WorkspaceHash, Type: domain.EventModelRequestStarted, TurnID: &turnID, AttemptID: &attemptID, Payload: mustJSON(modelRequestPayload{Provider: providerKind, Model: loop.Model})}); err != nil {
			return Result{}, err
		}
		// 仅已落盘的尝试进入传输层。冷恢复从同一日志扣除已结算输出。
		usage.ModelRequests++
		attempt := ports.ModelAttempt{RunID: input.RunID, ID: attemptID}
		if loop.MaxOutputTokens > 0 {
			attempt.RemainingOutput = loop.MaxOutputTokens - usage.OutputTokens
		}
		response, err := loop.callModel(ports.WithModelAttempt(ctx, attempt), requestMessages)
		if err != nil {
			if ctx.Err() != nil {
				return loop.persistCancellation(ctx, &projection, input, &turnID)
			}
			if errors.Is(err, errSensitiveToolArguments) {
				failure := modelRequestFailedPayload{Error: errSensitiveToolArguments.Error(), ErrorClass: "sensitive_tool_arguments"}
				cause := fmt.Errorf("model request: %w", errSensitiveToolArguments)
				if appendErr := loop.append(ctx, &projection, domain.EventDraft{RunID: input.RunID, WorkspaceHash: input.WorkspaceHash, Type: domain.EventModelRequestFailed, TurnID: &turnID, AttemptID: &attemptID, Payload: mustJSON(failure)}); appendErr != nil {
					return Result{RunID: input.RunID}, errors.Join(cause, appendErr)
				}
				return loop.persistRunFailure(ctx, &projection, input, &turnID, runFailurePayload{Error: failure.Error, ErrorClass: failure.ErrorClass}, cause)
			}
			if errors.Is(err, ports.ErrMalformedToolCallArguments) {
				cause := fmt.Errorf("model request: %w", ports.ErrMalformedToolCallArguments)
				if appendErr := loop.append(ctx, &projection, domain.EventDraft{RunID: input.RunID, WorkspaceHash: input.WorkspaceHash, Type: domain.EventModelRequestFailed, TurnID: &turnID, AttemptID: &attemptID, Payload: mustJSON(struct {
					Error      string `json:"error"`
					ErrorClass string `json:"error_class"`
					Retryable  bool   `json:"retryable"`
				}{Error: ports.ErrMalformedToolCallArguments.Error(), ErrorClass: malformedToolArgumentsErrorClass, Retryable: malformedToolArgumentFailures == 0})}); appendErr != nil {
					return Result{RunID: input.RunID}, errors.Join(cause, appendErr)
				}
				if malformedToolArgumentFailures == 0 {
					malformedToolArgumentFailures++
					messages = append(messages, ports.Message{Role: "user", Content: malformedToolArgumentsFeedback})
					messages, err = loop.closeTurnAndCompact(ctx, &projection, input, turnID, messages)
					if err != nil {
						return Result{}, err
					}
					continue
				}
				return loop.persistRunFailure(ctx, &projection, input, &turnID, runFailurePayload{Error: ports.ErrMalformedToolCallArguments.Error(), ErrorClass: malformedToolArgumentsErrorClass}, cause)
			}
			// 提供方失败按分类分叉：瞬态失败只关闭当前轮次、保持 run 非终态，
			// 已完成的对话与工具上下文留给 resume 续跑；永久失败才终态化 run。
			var classified ports.ClassifiedError
			errorClass, retryable := "", false
			if errors.As(err, &classified) {
				errorClass, retryable = classified.ErrorClass(), classified.IsRetryable()
			}
			failure := modelRequestFailedPayload{Error: err.Error(), ErrorClass: errorClass, Retryable: retryable}
			cause := fmt.Errorf("model request: %w", err)
			if appendErr := loop.append(ctx, &projection, domain.EventDraft{RunID: input.RunID, WorkspaceHash: input.WorkspaceHash, Type: domain.EventModelRequestFailed, TurnID: &turnID, AttemptID: &attemptID, Payload: mustJSON(failure)}); appendErr != nil {
				return Result{RunID: input.RunID}, errors.Join(cause, appendErr)
			}
			if retryable {
				if appendErr := loop.append(ctx, &projection, domain.EventDraft{RunID: input.RunID, WorkspaceHash: input.WorkspaceHash, Type: domain.EventTurnClosed, TurnID: &turnID, Payload: mustJSON(domain.TurnClosedPayload{Outcome: "failed"})}); appendErr != nil {
					return Result{RunID: input.RunID}, errors.Join(cause, appendErr)
				}
				return Result{RunID: input.RunID}, cause
			}
			return loop.persistRunFailure(ctx, &projection, input, &turnID, runFailurePayload{Error: failure.Error, ErrorClass: failure.ErrorClass}, cause)
		}
		// 提供方未回报 usage 时以字节估算兜底并显式标记：token 与成本上限
		// 在不合规端点上仍近似生效，且估算随事件持久化、resume 重建预算时
		// 可复算，不与提供方回报值混淆。
		usageEstimated := false
		if response.Usage == nil {
			usageEstimated = true
			response.Usage = &ports.Usage{PromptTokens: loop.estimatePromptTokens(requestMessages), CompletionTokens: estimateResponseTokens(response)}
			response.Usage.TotalTokens = response.Usage.PromptTokens + response.Usage.CompletionTokens
		}
		// 连续性块（thinking 签名等）写入受保护制品，事件只带引用；正文不进普通事件。
		var protocolBlocksRef *contract.Ref
		if len(response.ProtocolBlocks) > 0 && loop.Artifacts != nil {
			encoded, err := json.Marshal(response.ProtocolBlocks)
			if err != nil {
				return Result{}, fmt.Errorf("encode protocol blocks: %w", err)
			}
			ref, err := loop.Artifacts.Put(encoded, "application/json")
			if err != nil {
				return Result{}, fmt.Errorf("store protocol blocks: %w", err)
			}
			protocolBlocksRef = &ref
		}
		if err := loop.append(ctx, &projection, domain.EventDraft{RunID: input.RunID, WorkspaceHash: input.WorkspaceHash, Type: domain.EventModelResponseFinished, TurnID: &turnID, AttemptID: &attemptID, Payload: mustJSON(modelResponsePayload{Text: response.Text, ToolCalls: response.ToolCalls, Usage: response.Usage, UsageEstimated: usageEstimated, StopReason: response.StopReason, ProtocolBlocksRef: protocolBlocksRef})}); err != nil {
			return Result{}, err
		}
		usage.add(response.Usage)
		if exceeded := loop.responseBudgetExceeded(usage); exceeded != nil {
			return loop.persistBudgetExceeded(ctx, &projection, input, exceeded.Dimension)
		}
		// 先持久化原响应和用量，再拒绝空截断；不追加空助手消息或触发验证。
		if failure, found := emptyModelTruncation(response.Text, response.StopReason, len(response.ToolCalls)); found {
			return loop.persistRunFailure(ctx, &projection, input, &turnID, failure, nil)
		}
		messages = append(messages, ports.Message{Role: "assistant", Content: response.Text, ToolCalls: response.ToolCalls, ProtocolBlocks: response.ProtocolBlocks})
		if len(response.ToolCalls) == 0 {
			// 异步委派开启时：存在非终态子或未交付完成子则停靠安全点，
			// 不终态化 run、不进入验证与最终回复；全子收束后按既有流程收尾。
			if loop.AsyncDelegateEnabled {
				parked, parkErr := loop.parkForPendingAsyncChildren(ctx, &projection, input, turnID, response.Text)
				if parkErr != nil {
					return Result{RunID: input.RunID}, parkErr
				}
				if parked {
					parkedEvents, loadErr := loop.Journal.Load(context.WithoutCancel(ctx), input.RunID)
					if loadErr != nil {
						return Result{RunID: input.RunID}, loadErr
					}
					messages, err = loop.messagesFromEvents(parkedEvents, input.Task)
					if err != nil {
						return Result{RunID: input.RunID}, err
					}
					continue
				}
			}
			if err := loop.append(ctx, &projection, domain.EventDraft{RunID: input.RunID, WorkspaceHash: input.WorkspaceHash, Type: domain.EventAssistantMessageAppended, TurnID: &turnID, Payload: mustJSON(domain.AssistantMessagePayload{Text: response.Text})}); err != nil {
				return Result{}, err
			}
			if err := loop.runVerification(ctx, &projection, input, turnID); err != nil {
				var persistence *verificationPersistenceError
				if errors.As(err, &persistence) {
					return Result{RunID: input.RunID}, err
				}
				if errors.Is(err, ports.ErrWaitingReconcile) {
					return Result{RunID: input.RunID}, err
				}
				if ctx.Err() != nil {
					return loop.persistCancellation(ctx, &projection, input, &turnID)
				}
				var waiting *ports.WaitingApprovalError
				if errors.As(err, &waiting) {
					return Result{RunID: input.RunID}, waiting
				}
				var budget *ports.BudgetExceededError
				if errors.As(err, &budget) {
					return loop.persistBudgetExceeded(ctx, &projection, input, budget.Dimension)
				}
				var guard *ports.LoopGuardExceededError
				if errors.As(err, &guard) {
					return Result{RunID: input.RunID}, loop.persistLoopGuardExceeded(ctx, &projection, input, guard.Reason)
				}
				var verificationFailure *ports.VerificationFailureError
				if errors.As(err, &verificationFailure) {
					messages = append(messages, ports.Message{Role: "user", Content: verificationFailure.Feedback})
					messages, err = loop.closeTurnAndCompact(ctx, &projection, input, turnID, messages)
					if err != nil {
						return Result{RunID: input.RunID}, err
					}
					continue
				}
				return loop.failCurrentTurn(ctx, &projection, input, turnID, err)
			}
			if err := loop.append(ctx, &projection, domain.EventDraft{RunID: input.RunID, WorkspaceHash: input.WorkspaceHash, Type: domain.EventTurnClosed, TurnID: &turnID, Payload: mustJSON(domain.TurnClosedPayload{Outcome: "final"})}); err != nil {
				return Result{}, err
			}
			if err := loop.append(ctx, &projection, domain.EventDraft{RunID: input.RunID, WorkspaceHash: input.WorkspaceHash, Type: domain.EventRunCompleted, Payload: mustJSON(domain.RunCompletedPayload{FinalResponse: response.Text})}); err != nil {
				return Result{}, err
			}
			return Result{RunID: input.RunID, Response: response.Text}, nil
		}
		patched := false
		allToolCallsSucceeded := true
		outcomes, batchErr := loop.executeToolCalls(ctx, &projection, input, turnID, response.ToolCalls)
		if batchErr != nil {
			// 批次错误统一分类并保留原始错误树；准备失败与已启动项的
			// 收尾错误可能同时存在，不能只返回其中一个暂停或预算原因。
			if special := classifyBatchSpecialError(batchErr); special != nil {
				return Result{RunID: input.RunID}, special
			}
			var waiting *ports.WaitingApprovalError
			if errors.As(batchErr, &waiting) {
				return Result{RunID: input.RunID}, batchErr
			}
			var budget *ports.BudgetExceededError
			if errors.As(batchErr, &budget) {
				result, persistErr := loop.persistBudgetExceeded(ctx, &projection, input, budget.Dimension)
				return result, errors.Join(batchErr, persistErr)
			}
			var guard *ports.LoopGuardExceededError
			if errors.As(batchErr, &guard) {
				return Result{RunID: input.RunID}, errors.Join(batchErr, loop.persistLoopGuardExceeded(ctx, &projection, input, guard.Reason))
			}
			if ctx.Err() != nil {
				result, cancelErr := loop.persistCancellation(ctx, &projection, input, &turnID)
				return result, errors.Join(batchErr, cancelErr)
			}
			return loop.failCurrentTurn(ctx, &projection, input, turnID, batchErr)
		}
		for index, call := range response.ToolCalls {
			if index < len(outcomes) && outcomes[index].err != nil {
				err := outcomes[index].err
				var persistence *toolResultPersistenceError
				if errors.As(err, &persistence) {
					return Result{RunID: input.RunID}, err
				}
				if errors.Is(err, ports.ErrWaitingReconcile) {
					return Result{RunID: input.RunID}, err
				}
				if ctx.Err() != nil {
					return loop.persistCancellation(ctx, &projection, input, &turnID)
				}
				var budget *ports.BudgetExceededError
				if errors.As(err, &budget) {
					return loop.persistBudgetExceeded(ctx, &projection, input, budget.Dimension)
				}
				var guard *ports.LoopGuardExceededError
				if errors.As(err, &guard) {
					return Result{RunID: input.RunID}, loop.persistLoopGuardExceeded(ctx, &projection, input, guard.Reason)
				}
				var waiting *ports.WaitingApprovalError
				if errors.As(err, &waiting) {
					return Result{RunID: input.RunID}, waiting
				}
				return loop.failCurrentTurn(ctx, &projection, input, turnID, err)
			}
			if ctx.Err() != nil {
				return loop.persistCancellation(ctx, &projection, input, &turnID)
			}
			var toolResult contract.ToolResult
			if index < len(outcomes) {
				toolResult = outcomes[index].result
			}
			encoded, err := json.Marshal(loop.Tools.ModelResult(call.Name, toolResult))
			if err != nil {
				return Result{}, err
			}
			patched = patched || call.Name == "apply_patch" && toolResult.OK
			allToolCallsSucceeded = allToolCallsSucceeded && toolResult.OK
			messages = append(messages, ports.Message{Role: "tool", ToolCallID: call.ID, Content: string(encoded)})
		}
		if loop.VerificationAutoAfterPatch && patched && allToolCallsSucceeded {
			result, feedback, err := loop.finishAutomaticVerification(ctx, &projection, input, turnID)
			if err != nil || feedback == "" {
				return result, err
			}
			messages = append(messages, ports.Message{Role: "user", Content: feedback})
			messages, err = loop.closeTurnAndCompact(ctx, &projection, input, turnID, messages)
			if err != nil {
				return Result{}, err
			}
			continue
		}
		messages, err = loop.closeTurnAndCompact(ctx, &projection, input, turnID, messages)
		if err != nil {
			return Result{RunID: input.RunID}, err
		}
	}
	if ctx.Err() != nil {
		return loop.persistCancellation(ctx, &projection, input, nil)
	}
	return loop.persistBudgetExceeded(ctx, &projection, input, "turns")
}

// closeTurnAndCompact 写入继续轮次的关闭事件，并在需要时生成上下文检查点。
func (loop *Loop) closeTurnAndCompact(ctx context.Context, projection *domain.RunProjection, input RunInput, turnID domain.TurnID, messages []ports.Message) ([]ports.Message, error) {
	if err := loop.closeContinuationTurn(ctx, projection, input, turnID); err != nil {
		return nil, err
	}
	changed, err := loop.refreshContextProviders()
	if err != nil {
		return nil, err
	}
	if changed || len(loop.contextBlocks) != 0 {
		events, loadErr := loop.Journal.Load(context.WithoutCancel(ctx), input.RunID)
		if loadErr != nil {
			return nil, loadErr
		}
		rebuilt, rebuildErr := loop.rebuildMessagesFromEvents(events, input.Task, true)
		if rebuildErr != nil {
			return nil, rebuildErr
		}
		messages = rebuilt
	}
	messages, err = loop.compactContextIfNeeded(ctx, projection, input, messages)
	if err != nil {
		return nil, err
	}
	return loop.maybeDecisionCheckpoint(ctx, projection, input, messages)
}
