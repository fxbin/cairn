// [INPUT]: 已核验的配置、宿主限定的凭据来源及模型发送目录。
// [OUTPUT]: 内置四协议客户端，禁止自动重试和重定向。
// [POS]: 普通发送经独占意图，专属试点仍由专用传输核验。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Provider 构造工厂：按协议装配适配器与能力卡；新通过审阅高输出由独立显式工厂校验。
// Author: fxbin
package app

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/fxbin/cairn/internal/adapters/provider/anthropicmessages"
	"github.com/fxbin/cairn/internal/adapters/provider/geminigen"
	"github.com/fxbin/cairn/internal/adapters/provider/openaicompat"
	"github.com/fxbin/cairn/internal/adapters/provider/openairesponses"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/ports"
	"github.com/fxbin/cairn/internal/runtime/provider"
)

// 时失败关闭校验；显式生成参数原样透传，不在此层引入默认值。
func (service Service) provider(configuration config.Config, workspacePath string) (ports.Provider, error) {
	return service.providerWithRedirectCheck(configuration, workspacePath, nil)
}

// providerWithRedirectCheck 复用协议装配，允许受限调用方收紧 HTTP 重定向。
func (service Service) providerWithRedirectCheck(configuration config.Config, workspacePath string, checkRedirect func(*http.Request, []*http.Request) error) (ports.Provider, error) {
	return service.providerWithSendPolicy(configuration, workspacePath, checkRedirect, false)
}

// providerWithSendPolicy 在窄文本出口禁止适配器重试，其他用例不受影响。
func (service Service) providerWithSendPolicy(configuration config.Config, workspacePath string, checkRedirect func(*http.Request, []*http.Request) error, singleAttempt bool) (ports.Provider, error) {
	return service.providerWithRequestPolicy(configuration, workspacePath, checkRedirect, singleAttempt, false)
}

// providerWithRequestPolicy 使已复核的本机扇出可以明确跳过凭据解析；其他调用的原行为完全不变。
func (service Service) providerWithRequestPolicy(configuration config.Config, workspacePath string, checkRedirect func(*http.Request, []*http.Request) error, singleAttempt, noCredential bool) (ports.Provider, error) {
	return service.providerWithReviewedRequestPolicy(configuration, workspacePath, checkRedirect, singleAttempt, noCredential, nil, nil, "")
}

// providerWithReviewedRequestPolicy 仅专属 pilot 可采用无重试 Anthropic 和精确单一凭据来源。
func (service Service) providerWithReviewedRequestPolicy(configuration config.Config, workspacePath string, checkRedirect func(*http.Request, []*http.Request) error, singleAttempt, noCredential bool, pilot *TaskParallelModelPilotProviderReviewV1, transport http.RoundTripper, pilotSecret string) (ports.Provider, error) {
	return service.providerWithSelectedReviewedRequestPolicyV1(configuration, workspacePath, checkRedirect, singleAttempt, noCredential, pilot, transport, pilotSecret, false)
}

// providerWithDecisionThroughReviewRequestPolicyV2 仅新通过审阅显式入口可选此校验，固定真实直连、单次、无重定向和唯一凭据。
func (service Service) providerWithDecisionThroughReviewRequestPolicyV2(cfg config.Config, review TaskParallelModelPilotProviderReviewV1, transport http.RoundTripper, secret string) (ports.Provider, error) {
	return service.providerWithSelectedReviewedRequestPolicyV1(cfg, "", refuseBuilderRedirect, true, false, &review, transport, secret, true)
}

// providerWithSelectedReviewedRequestPolicyV1 固定单次发送，专属试点保留原有传输边界。
func (service Service) providerWithSelectedReviewedRequestPolicyV1(configuration config.Config, workspacePath string, checkRedirect func(*http.Request, []*http.Request) error, singleAttempt, noCredential bool, pilot *TaskParallelModelPilotProviderReviewV1, transport http.RoundTripper, pilotSecret string, throughReview bool) (ports.Provider, error) {
	validate := validateTaskParallelModelPilotProviderV1
	if throughReview {
		if pilot == nil || noCredential || configuration.Provider.Protocol != config.ProtocolAnthropicMessages {
			return nil, ErrTaskConflict
		}
		validate = validateTaskParallelDecisionThroughReviewProviderV2
	}
	if pilot != nil {
		if err := validate(configuration, *pilot); err != nil || !singleAttempt || transport == nil || checkRedirect == nil || service.NewProvider != nil || noCredential != (pilot.Route == TaskParallelModelPilotLoopbackV1) || noCredential != (pilotSecret == "") {
			return nil, ErrTaskConflict
		}
	}
	if singleAttempt && configuration.Provider.Protocol != config.ProtocolOpenAIChatCompletions && !(pilot != nil && configuration.Provider.Protocol == config.ProtocolAnthropicMessages) {
		return nil, errors.New("single-attempt builder data requires chat completions")
	}
	if service.NewProvider != nil {
		return service.NewProvider(configuration)
	}
	if configuration.Provider.BaseURL == "" || configuration.Provider.Model == "" {
		return nil, errors.New("provider base URL and model are required")
	}
	var apiKey string
	if !noCredential {
		var err error
		if pilot != nil {
			// 已由当前显式授权入口解析唯一进程环境引用，不回退并不重复解析。
			apiKey = pilotSecret
		} else if configuration.Preset == config.PresetAssistant {
			apiKey, err = assistantCredential(configuration.Provider.APIKeyEnv)
		} else {
			apiKey, err = providerCredential(workspacePath, configuration.Provider.APIKeyEnv)
		}
		if err != nil {
			return nil, err
		}
	}
	timeout, err := configuration.RequestTimeout()
	if err != nil {
		return nil, err
	}
	protocol := configuration.Provider.Protocol
	if protocol == "" {
		protocol = config.ProtocolOpenAIChatCompletions
	}
	card, err := resolveProviderCardForProtocol(protocol, configuration.Provider.Model, config.ProviderCapabilityDeclaration(configuration))
	if err != nil {
		return nil, fmt.Errorf("resolve provider card for stream requirements: %w", err)
	}
	if checkRedirect == nil {
		checkRedirect = refuseBuilderRedirect
	}
	if transport == nil && !noCredential {
		transport = modelSendTransport{stateDir: service.modelStateDir, protocol: protocol}
	}
	// 协议静态分派：未知协议失败关闭，不做自动降级或故障转移。
	switch protocol {
	case config.ProtocolOpenAIChatCompletions:
		client := openaicompat.Client{
			BaseURL: configuration.Provider.BaseURL, APIKey: apiKey, DisableRetry: true,
			HTTPClient: &http.Client{Timeout: timeout, CheckRedirect: checkRedirect, Transport: transport},
			Requirements: openaicompat.Requirements{
				RequireUsage:       card.StreamingUsage,
				AllowedStopReasons: append([]string(nil), card.StopReasons...),
			},
		}
		if generation := configuration.Provider.Generation; generation != nil {
			client.Generation = &openaicompat.GenerationOptions{
				TemperatureMilli: generation.TemperatureMilli,
				TopPMilli:        generation.TopPMilli, ReasoningEffort: generation.ReasoningEffort, ToolChoice: generation.ToolChoice,
			}
			if generation.MaxOutputTokens != nil {
				client.Generation.MaxOutputTokens = *generation.MaxOutputTokens
			}
		}
		return client, nil
	case config.ProtocolAnthropicMessages:
		client := anthropicmessages.Client{
			BaseURL: configuration.Provider.BaseURL, APIKey: apiKey, DisableRetry: true,
			HTTPClient:   &http.Client{Timeout: timeout, CheckRedirect: checkRedirect, Transport: transport},
			Requirements: anthropicmessages.Requirements{RequireUsage: card.StreamingUsage, AllowedStopReasons: append([]string(nil), card.StopReasons...)},
		}
		if generation := configuration.Provider.Generation; generation != nil {
			if generation.MaxOutputTokens != nil {
				client.MaxTokens = *generation.MaxOutputTokens
			}
			client.TemperatureMilli = generation.TemperatureMilli
			client.TopPMilli = generation.TopPMilli
			client.ToolChoice = generation.ToolChoice
		}
		return client, nil
	case config.ProtocolOpenAIResponses:
		client := openairesponses.Client{
			BaseURL: configuration.Provider.BaseURL, APIKey: apiKey, DisableRetry: true,
			HTTPClient:   &http.Client{Timeout: timeout, CheckRedirect: checkRedirect, Transport: transport},
			Requirements: openairesponses.Requirements{RequireUsage: card.StreamingUsage, AllowedStopReasons: append([]string(nil), card.StopReasons...)},
		}
		if generation := configuration.Provider.Generation; generation != nil {
			if generation.MaxOutputTokens != nil {
				client.MaxOutputTokens = *generation.MaxOutputTokens
			}
			client.TemperatureMilli = generation.TemperatureMilli
			client.TopPMilli = generation.TopPMilli
			client.ToolChoice = generation.ToolChoice
		}
		return client, nil
	case config.ProtocolGeminiGenerate:
		client := geminigen.Client{
			BaseURL: configuration.Provider.BaseURL, APIKey: apiKey, DisableRetry: true,
			HTTPClient:   &http.Client{Timeout: timeout, CheckRedirect: checkRedirect, Transport: transport},
			Requirements: geminigen.Requirements{RequireUsage: card.StreamingUsage, AllowedStopReasons: append([]string(nil), card.StopReasons...)},
		}
		if generation := configuration.Provider.Generation; generation != nil {
			if generation.MaxOutputTokens != nil {
				client.MaxOutputTokens = *generation.MaxOutputTokens
			}
			client.TemperatureMilli = generation.TemperatureMilli
			client.TopPMilli = generation.TopPMilli
		}
		return client, nil
	default:
		return nil, fmt.Errorf("provider protocol %q is not supported", protocol)
	}
}

// resolveProviderCardForProtocol 按规范协议标识解析能力卡；协议与历史
// ProviderKind 的映射闭合，未知协议失败关闭。
func resolveProviderCardForProtocol(protocol, model string, declared *contract.ProviderCapabilityDeclaration) (contract.ProviderCapabilityCard, error) {
	kind, err := provider.KindFromProtocol(protocol)
	if err != nil {
		return contract.ProviderCapabilityCard{}, err
	}
	return contract.ResolveProviderCard(kind, model, declared)
}

// providerKindForProtocol 把 effective protocol 映射为历史 ProviderKind；
// 缺省协议回退 Chat Completions，未知协议失败关闭。
func providerKindForProtocol(protocol string) string {
	if protocol == "" {
		protocol = config.ProtocolOpenAIChatCompletions
	}
	kind, err := provider.KindFromProtocol(protocol)
	if err != nil {
		return ""
	}
	return kind
}
