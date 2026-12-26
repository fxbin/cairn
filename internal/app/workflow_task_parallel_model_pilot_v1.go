// [INPUT]: 明确 MiniMax 路由、空白私有合成工作区、当前准入与已审 V2 首波。
// [OUTPUT]: 可在传输前持久化发送意图的独立准入探测、单次真实双根入口、独立通过审阅高输出试点的准入以及无正文 transport/Journal 复核。
// [POS]: 不替代普通 Provider、原 V2 fixture、Task 验收或通用生产执行权限。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"os"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/capabilities/task"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
	"github.com/fxbin/cairn/internal/ports"
	"github.com/fxbin/cairn/internal/runtime/credential"
	"github.com/fxbin/cairn/internal/runtime/provider"
)

const (
	TaskParallelModelPilotDirectV1    = "direct-anthropic-v1"
	TaskParallelModelPilotLoopbackV1  = "loopback-no-key-v1"
	taskParallelModelPilotModelV1     = "MiniMax-M3.1-Flash"
	taskParallelModelPilotRootCapV1   = uint64(2)
	taskParallelModelPilotProbeCapV1  = uint64(2)
	taskParallelModelPilotMaxOutputV1 = 2048
	taskParallelModelPilotMaxBodyV1   = 256 << 10

	// TaskParallelDecisionThroughReviewDirectV2 是通过审阅模式唯一显式高输出路由，不属于旧 pilot。
	TaskParallelDecisionThroughReviewDirectV2          = "direct-anthropic-through-review-v2"
	taskParallelDecisionThroughReviewMaxOutputV2       = 16384
	taskParallelDecisionThroughReviewAggregateOutputV2 = 2 * taskParallelDecisionThroughReviewMaxOutputV2
)

// TaskParallelModelPilotProviderReviewV1 只描述所选配置，不认证服务端模型身份。
// CredentialRefSHA256 仅为已指定变量名的摘要，不读取或摘要密钥本身。
type TaskParallelModelPilotProviderReviewV1 struct {
	Version                   int    `json:"version"`
	Route                     string `json:"route"`
	WorkspaceHash             string `json:"workspace_hash"`
	StateScopeSHA256          string `json:"state_scope_sha256"`
	ConfigFingerprint         string `json:"config_fingerprint"`
	RequestProfileFingerprint string `json:"request_profile_fingerprint"`
	EndpointIdentity          string `json:"endpoint_identity"`
	BaseURLSHA256             string `json:"base_url_sha256"`
	ProviderID                string `json:"provider_id"`
	Protocol                  string `json:"protocol"`
	Model                     string `json:"model"`
	CredentialRefSHA256       string `json:"credential_ref_sha256"`
	MaxOutputTokens           int    `json:"max_output_tokens"`
	ProbeRequestCap           uint64 `json:"probe_request_cap"`
	RootRequestCap            uint64 `json:"root_request_cap"`
	Digest                    string `json:"digest"`
}

func taskParallelModelPilotProviderDigestV1(review TaskParallelModelPilotProviderReviewV1) (string, error) {
	review.Digest = ""
	return canonicaljson.Fingerprint("cairn.task-parallel-model-pilot.provider.v1", review)
}

// taskParallelModelPilotProviderFactsV1 不读取凭据、网络或默认配置。
func taskParallelModelPilotProviderFactsV1(cfg config.Config, route string) (TaskParallelModelPilotProviderReviewV1, error) {
	return taskParallelModelPilotProviderFactsSelectedV1(cfg, route, false)
}

// taskParallelDecisionThroughReviewProviderFactsV2 保留旧通过审阅低输出证据，仅新精确路由可进入本轮高输出档。
func taskParallelDecisionThroughReviewProviderFactsV2(cfg config.Config, route string) (TaskParallelModelPilotProviderReviewV1, error) {
	switch route {
	case TaskParallelModelPilotDirectV1:
		return taskParallelModelPilotProviderFactsV1(cfg, route)
	case TaskParallelDecisionThroughReviewDirectV2:
		return taskParallelModelPilotProviderFactsSelectedV1(cfg, route, true)
	default:
		return TaskParallelModelPilotProviderReviewV1{}, ErrTaskConflict
	}
}

// 仅显式选择的专属路由可进入固定高输出；所有旧调用保持原 route 和 2048 合同。
func taskParallelModelPilotProviderFactsSelectedV1(cfg config.Config, route string, high bool) (TaskParallelModelPilotProviderReviewV1, error) {
	p := cfg.Provider
	maxOutput := taskParallelModelPilotMaxOutputV1
	if high != (route == TaskParallelDecisionThroughReviewDirectV2) {
		return TaskParallelModelPilotProviderReviewV1{}, ErrTaskConflict
	}
	if high {
		maxOutput = taskParallelDecisionThroughReviewMaxOutputV2
		if p.Generation == nil || p.Generation.MaxOutputTokens == nil ||
			*p.Generation.MaxOutputTokens != maxOutput || cfg.Budget.MaxOutputTokens != taskParallelDecisionThroughReviewAggregateOutputV2 ||
			(p.Capability != nil && p.Capability.MaxOutputTokens != 0 && p.Capability.MaxOutputTokens < taskParallelDecisionThroughReviewAggregateOutputV2) {
			return TaskParallelModelPilotProviderReviewV1{}, ErrTaskConflict
		}
	}
	u, err := url.Parse(p.BaseURL)
	if err != nil || u == nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawFragment != "" || u.RawPath != "" || u.Opaque != "" || p.ID == "" || p.Use != "" || len(p.Presets) != 0 || p.Model != taskParallelModelPilotModelV1 || p.Admission != config.ProviderAdmissionRequired {
		return TaskParallelModelPilotProviderReviewV1{}, ErrTaskConflict
	}
	switch route {
	case TaskParallelModelPilotDirectV1, TaskParallelDecisionThroughReviewDirectV2:
		if u.Scheme != "https" || net.ParseIP(u.Hostname()) != nil || !strings.Contains(u.Hostname(), ".") || strings.HasSuffix(strings.ToLower(u.Hostname()), ".local") || p.Protocol != config.ProtocolAnthropicMessages || p.APIKeyEnv == taskParallelNoCredentialV2 || credential.ValidateEnvReference(p.APIKeyEnv) != nil {
			return TaskParallelModelPilotProviderReviewV1{}, ErrTaskConflict
		}
	case TaskParallelModelPilotLoopbackV1:
		if u.Scheme != "http" || !net.ParseIP(u.Hostname()).IsLoopback() || u.Port() == "" || p.Protocol != config.ProtocolOpenAIChatCompletions || p.APIKeyEnv != taskParallelNoCredentialV2 {
			return TaskParallelModelPilotProviderReviewV1{}, ErrTaskConflict
		}
	default:
		return TaskParallelModelPilotProviderReviewV1{}, ErrTaskConflict
	}
	timeout, err := cfg.RequestTimeout()
	if err != nil || timeout <= 0 || timeout > 120*time.Second || p.Generation == nil || p.Generation.MaxOutputTokens == nil || *p.Generation.MaxOutputTokens <= 0 || *p.Generation.MaxOutputTokens > maxOutput || p.Generation.ToolChoice != "" {
		return TaskParallelModelPilotProviderReviewV1{}, ErrTaskConflict
	}
	if err := config.Validate(cfg); err != nil {
		return TaskParallelModelPilotProviderReviewV1{}, ErrTaskConflict
	}
	_, fingerprint, err := admissionProfile(cfg)
	if err != nil {
		return TaskParallelModelPilotProviderReviewV1{}, ErrTaskConflict
	}
	endpoint, err := contract.BaseURLIdentityDigest(p.BaseURL)
	if err != nil {
		return TaskParallelModelPilotProviderReviewV1{}, ErrTaskConflict
	}
	return TaskParallelModelPilotProviderReviewV1{Version: 1, Route: route, RequestProfileFingerprint: fingerprint, EndpointIdentity: endpoint, BaseURLSHA256: taskParallelEvidenceDigestV2([]byte(p.BaseURL)), ProviderID: p.ID, Protocol: p.Protocol, Model: p.Model, CredentialRefSHA256: taskParallelEvidenceDigestV2([]byte(p.APIKeyEnv)), MaxOutputTokens: *p.Generation.MaxOutputTokens, ProbeRequestCap: taskParallelModelPilotProbeCapV1, RootRequestCap: taskParallelModelPilotRootCapV1}, nil
}

// validateTaskParallelModelPilotProviderV1 用同一事实校验派生只读配置，不借用基准配置替代角色配置。
func validateTaskParallelModelPilotProviderV1(cfg config.Config, review TaskParallelModelPilotProviderReviewV1) error {
	return validateTaskParallelModelPilotProviderFactsV1(cfg, review, taskParallelModelPilotProviderFactsV1)
}

func validateTaskParallelDecisionThroughReviewProviderV2(cfg config.Config, review TaskParallelModelPilotProviderReviewV1) error {
	return validateTaskParallelModelPilotProviderFactsV1(cfg, review, taskParallelDecisionThroughReviewProviderFactsV2)
}

func validateTaskParallelModelPilotProviderFactsV1(cfg config.Config, review TaskParallelModelPilotProviderReviewV1, factsFor func(config.Config, string) (TaskParallelModelPilotProviderReviewV1, error)) error {
	facts, err := factsFor(cfg, review.Route)
	if err != nil {
		return err
	}
	facts.WorkspaceHash, facts.StateScopeSHA256, facts.ConfigFingerprint = review.WorkspaceHash, review.StateScopeSHA256, review.ConfigFingerprint
	facts.Digest, err = taskParallelModelPilotProviderDigestV1(facts)
	if err != nil || facts != review || !validIssueDigest(review.StateScopeSHA256) || !validIssueDigest(review.ConfigFingerprint) || review.WorkspaceHash == "" {
		return ErrTaskConflict
	}
	return nil
}

// ReviewTaskParallelModelPilotProviderV1 仅审阅固定显式路由及空白合成范围；不调用 Provider。
func ReviewTaskParallelModelPilotProviderV1(input TaskScope, route string) (TaskParallelModelPilotProviderReviewV1, error) {
	return reviewTaskParallelModelPilotProviderSelectedV1(input, route, false)
}

// ReviewTaskParallelDecisionThroughReviewProviderV2 只审阅本轮精确高输出、原 native Program 和空白隔离范围；不读取密钥或发请求。
func ReviewTaskParallelDecisionThroughReviewProviderV2(input TaskScope) (TaskParallelModelPilotProviderReviewV1, error) {
	if err := requireDecisionDeliveryThroughReviewProgramConfinementV2(input); err != nil {
		return TaskParallelModelPilotProviderReviewV1{}, err
	}
	if input.Config.Verification.Commands[0].Env != nil {
		return TaskParallelModelPilotProviderReviewV1{}, ErrTaskConflict
	}
	return reviewTaskParallelModelPilotProviderSelectedV1(input, TaskParallelDecisionThroughReviewDirectV2, true)
}

func reviewTaskParallelModelPilotProviderSelectedV1(input TaskScope, route string, high bool) (TaskParallelModelPilotProviderReviewV1, error) {
	cfg := input.Config
	if cfg.Preset != config.PresetCoding || cfg.Policy.Write != "ask" || cfg.Policy.Exec != "ask" || cfg.Tools != (config.ToolsConfig{}) || cfg.MCP != nil || cfg.Skills != nil || len(cfg.Hooks) != 0 || cfg.Telemetry.Enabled || cfg.Context.TaskHandoff != nil || cfg.Prompt != (config.PromptConfig{}) || cfg.Verification.AutoAfterPatch || len(cfg.Verification.VolatilePaths) != 0 {
		return TaskParallelModelPilotProviderReviewV1{}, ErrTaskConflict
	}
	review, err := taskParallelModelPilotProviderFactsSelectedV1(cfg, route, high)
	if err != nil {
		return review, err
	}
	scope, hash, err := taskParallelDisposableScopeV2(input)
	if err != nil {
		return review, err
	}
	// 这个实测仅发送合成 Task 的提示，不读取真实项目或允许工具。空目录包含隐藏项也拒绝。
	entries, err := os.ReadDir(scope.Workspace)
	if err != nil || len(entries) != 0 {
		return TaskParallelModelPilotProviderReviewV1{}, ErrTaskConflict
	}
	review.WorkspaceHash, review.StateScopeSHA256, review.ConfigFingerprint = hash, taskParallelEvidenceDigestV2([]byte(scope.StateDir)), cfg.Fingerprint()
	review.Digest, err = taskParallelModelPilotProviderDigestV1(review)
	return review, err
}

// TaskParallelModelPilotPhysicalRequestV1 是本机真实传输观测，不含端点明文、header、正文或密钥。
// EndAt 表示本机 RoundTrip 失败或流 body 关闭；不能推断服务端 GPU 时间。
type TaskParallelModelPilotPhysicalRequestV1 struct {
	Role        string                                       `json:"role"`
	Ordinal     uint64                                       `json:"ordinal"`
	BodySHA256  string                                       `json:"body_sha256"`
	BodyBytes   int                                          `json:"body_bytes"`
	StartAt     time.Time                                    `json:"start_at"`
	EndAt       time.Time                                    `json:"end_at"`
	HTTPStatus  int                                          `json:"http_status"`
	Closed      bool                                         `json:"closed"`
	Failed      bool                                         `json:"failed"`
	Diagnostics TaskParallelModelPilotTransportDiagnosticsV1 `json:"diagnostics"`
}

// TaskParallelModelPilotTracePhaseV1 仅记录 httptrace 回调确实观察到的事实。
// 全 false 表示未观察，不能解释为未发生。多地址连接等可同时出现成功和失败回调。
type TaskParallelModelPilotTracePhaseV1 struct {
	Started         bool `json:"started"`
	Succeeded       bool `json:"succeeded"`
	Failed          bool `json:"failed"`
	TimeoutObserved bool `json:"timeout_observed"`
}

// TaskParallelModelPilotTransportDiagnosticsV1 是单物理尝试的有界匿名元数据。
// 不含主机/IP、证书、请求头、错误正文或推测的失败阶段；写完请求/首字节不证明服务端接收、执行或计费。
// TerminalOutcome 与既有 HTTP/body 回执并列，ContextState 和 ErrorClass 分别表示实际 context 与错误接口证据。
type TaskParallelModelPilotTransportDiagnosticsV1 struct {
	Version             int                                `json:"version"`
	DNS                 TaskParallelModelPilotTracePhaseV1 `json:"dns"`
	Connect             TaskParallelModelPilotTracePhaseV1 `json:"connect"`
	TLS                 TaskParallelModelPilotTracePhaseV1 `json:"tls"`
	RequestWrite        TaskParallelModelPilotTracePhaseV1 `json:"request_write"`
	ConnectionRequested bool                               `json:"connection_requested"`
	ConnectionAcquired  bool                               `json:"connection_acquired"`
	ConnectionReused    bool                               `json:"connection_reused"`
	HeadersWritten      bool                               `json:"headers_written"`
	FirstResponseByte   bool                               `json:"first_response_byte"`
	ContextState        taskParallelPilotContextStateV1    `json:"context_state"`
	TerminalOutcome     taskParallelPilotTraceOutcomeV1    `json:"terminal_outcome"`
	ErrorClass          taskParallelPilotTraceErrorV1      `json:"error_class"`
	TimeoutObserved     bool                               `json:"timeout_observed"`
}

type taskParallelPilotContextStateV1 string
type taskParallelPilotTraceOutcomeV1 string
type taskParallelPilotTraceErrorV1 string

const (
	pilotTraceContextActiveV1       taskParallelPilotContextStateV1 = "active"
	pilotTraceContextCanceledV1     taskParallelPilotContextStateV1 = "canceled"
	pilotTraceContextDeadlineV1     taskParallelPilotContextStateV1 = "deadline_exceeded"
	pilotTraceContextUnknownV1      taskParallelPilotContextStateV1 = "unknown"
	pilotTracePendingV1             taskParallelPilotTraceOutcomeV1 = "pending"
	pilotTraceResponseBodyPendingV1 taskParallelPilotTraceOutcomeV1 = "response_body_pending"
	pilotTraceRoundTripErrorV1      taskParallelPilotTraceOutcomeV1 = "roundtrip_error"
	pilotTraceMissingResponseV1     taskParallelPilotTraceOutcomeV1 = "missing_response"
	pilotTraceBodyClosedV1          taskParallelPilotTraceOutcomeV1 = "body_closed"
	pilotTraceBodyCloseErrorV1      taskParallelPilotTraceOutcomeV1 = "body_close_error"
	pilotTraceErrorNoneV1           taskParallelPilotTraceErrorV1   = "none"
	pilotTraceErrorCanceledV1       taskParallelPilotTraceErrorV1   = "canceled_error"
	pilotTraceErrorDeadlineV1       taskParallelPilotTraceErrorV1   = "deadline_error"
	pilotTraceErrorTimeoutV1        taskParallelPilotTraceErrorV1   = "timeout_error"
	pilotTraceErrorOtherV1          taskParallelPilotTraceErrorV1   = "other_error"
)

// taskParallelPilotTraceObserverV1 隔离可能并行/延迟到达的回调。
// 收束后永不修改最终值；公开 audit 行只保存值副本，避免观察时持有回调的可变引用。
type taskParallelPilotTraceObserverV1 struct {
	mu     sync.Mutex
	value  TaskParallelModelPilotTransportDiagnosticsV1
	sealed bool
}

func taskParallelPilotContextObservationV1(ctx context.Context) taskParallelPilotContextStateV1 {
	if ctx == nil {
		return pilotTraceContextUnknownV1
	}
	switch ctx.Err() {
	case nil:
		return pilotTraceContextActiveV1
	case context.Canceled:
		return pilotTraceContextCanceledV1
	case context.DeadlineExceeded:
		return pilotTraceContextDeadlineV1
	default:
		return pilotTraceContextUnknownV1
	}
}

// taskParallelPilotTraceErrorObservationV1 只比较类型/哨兵，不读取 Error() 字符串；超时不等于 TLS 超时。
func taskParallelPilotTraceErrorObservationV1(err error) (taskParallelPilotTraceErrorV1, bool) {
	if err == nil {
		return pilotTraceErrorNoneV1, false
	}
	var typed net.Error
	timedOut := errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &typed) && typed.Timeout())
	switch {
	case errors.Is(err, context.Canceled):
		return pilotTraceErrorCanceledV1, timedOut
	case errors.Is(err, context.DeadlineExceeded):
		return pilotTraceErrorDeadlineV1, timedOut
	case timedOut:
		return pilotTraceErrorTimeoutV1, true
	default:
		return pilotTraceErrorOtherV1, false
	}
}
func taskParallelPilotTracePhaseDoneV1(phase *TaskParallelModelPilotTracePhaseV1, err error) {
	if err == nil {
		phase.Succeeded = true
		return
	}
	phase.Failed = true
	_, timeout := taskParallelPilotTraceErrorObservationV1(err)
	phase.TimeoutObserved = phase.TimeoutObserved || timeout
}
func newTaskParallelPilotTraceObserverV1(ctx context.Context) *taskParallelPilotTraceObserverV1 {
	return &taskParallelPilotTraceObserverV1{value: TaskParallelModelPilotTransportDiagnosticsV1{Version: 1, ContextState: taskParallelPilotContextObservationV1(ctx), TerminalOutcome: pilotTracePendingV1, ErrorClass: pilotTraceErrorNoneV1}}
}
func (o *taskParallelPilotTraceObserverV1) change(f func(*TaskParallelModelPilotTransportDiagnosticsV1)) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if !o.sealed {
		f(&o.value)
	}
}
func (o *taskParallelPilotTraceObserverV1) hooks() *httptrace.ClientTrace {
	return &httptrace.ClientTrace{
		DNSStart: func(httptrace.DNSStartInfo) {
			o.change(func(v *TaskParallelModelPilotTransportDiagnosticsV1) { v.DNS.Started = true })
		},
		DNSDone: func(info httptrace.DNSDoneInfo) {
			o.change(func(v *TaskParallelModelPilotTransportDiagnosticsV1) {
				taskParallelPilotTracePhaseDoneV1(&v.DNS, info.Err)
			})
		},
		ConnectStart: func(string, string) {
			o.change(func(v *TaskParallelModelPilotTransportDiagnosticsV1) { v.Connect.Started = true })
		},
		ConnectDone: func(_, _ string, err error) {
			o.change(func(v *TaskParallelModelPilotTransportDiagnosticsV1) {
				taskParallelPilotTracePhaseDoneV1(&v.Connect, err)
			})
		},
		TLSHandshakeStart: func() { o.change(func(v *TaskParallelModelPilotTransportDiagnosticsV1) { v.TLS.Started = true }) },
		TLSHandshakeDone: func(_ tls.ConnectionState, err error) {
			o.change(func(v *TaskParallelModelPilotTransportDiagnosticsV1) { taskParallelPilotTracePhaseDoneV1(&v.TLS, err) })
		},
		GetConn: func(string) {
			o.change(func(v *TaskParallelModelPilotTransportDiagnosticsV1) { v.ConnectionRequested = true })
		},
		GotConn: func(info httptrace.GotConnInfo) {
			o.change(func(v *TaskParallelModelPilotTransportDiagnosticsV1) {
				v.ConnectionAcquired = true
				v.ConnectionReused = v.ConnectionReused || info.Reused
			})
		},
		// 无独立 request-write start 回调；只记录 headers 已写及 WroteRequest 结果，不伪造 Started。
		WroteHeaders: func() { o.change(func(v *TaskParallelModelPilotTransportDiagnosticsV1) { v.HeadersWritten = true }) },
		WroteRequest: func(info httptrace.WroteRequestInfo) {
			o.change(func(v *TaskParallelModelPilotTransportDiagnosticsV1) {
				taskParallelPilotTracePhaseDoneV1(&v.RequestWrite, info.Err)
			})
		},
		GotFirstResponseByte: func() { o.change(func(v *TaskParallelModelPilotTransportDiagnosticsV1) { v.FirstResponseByte = true }) },
	}
}
func (o *taskParallelPilotTraceObserverV1) snapshot(ctx context.Context, outcome taskParallelPilotTraceOutcomeV1, err error, seal bool) TaskParallelModelPilotTransportDiagnosticsV1 {
	o.mu.Lock()
	defer o.mu.Unlock()
	if !o.sealed {
		o.value.ContextState = taskParallelPilotContextObservationV1(ctx)
		o.value.TerminalOutcome = outcome
		o.value.ErrorClass, o.value.TimeoutObserved = taskParallelPilotTraceErrorObservationV1(err)
		o.sealed = seal
	}
	return o.value
}

// taskParallelPilotAuditV1 串行记录传输槽。驻留探测另在出网前持久化意图。
type taskParallelPilotAuditV1 struct {
	beforeSend                func(uint64, []byte) error
	probeState, probeProtocol string
	mu                        sync.Mutex
	rows                      []TaskParallelModelPilotPhysicalRequestV1
}

func (a *taskParallelPilotAuditV1) snapshot() []TaskParallelModelPilotPhysicalRequestV1 {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]TaskParallelModelPilotPhysicalRequestV1{}, a.rows...)
}

type taskParallelPilotTransportV1 struct {
	next           http.RoundTripper
	endpoint, role string
	cap            uint64
	audit          *taskParallelPilotAuditV1
}

// RoundTrip 在同一临界区核对物理次数并保留请求，失败时不访问下游。
func (t *taskParallelPilotTransportV1) RoundTrip(req *http.Request) (*http.Response, error) {
	if req == nil || req.URL == nil || req.Method != http.MethodPost || req.URL.String() != t.endpoint || req.GetBody == nil || t.audit == nil || t.next == nil {
		return nil, ErrTaskConflict
	}
	body, err := req.GetBody()
	if err != nil {
		return nil, ErrTaskConflict
	}
	raw, err := io.ReadAll(io.LimitReader(body, taskParallelModelPilotMaxBodyV1+1))
	closeErr := body.Close()
	if err != nil || closeErr != nil || len(raw) == 0 || len(raw) > taskParallelModelPilotMaxBodyV1 {
		return nil, ErrTaskConflict
	}
	digest := taskParallelEvidenceDigestV2(raw)
	t.audit.mu.Lock()
	var count uint64
	for _, row := range t.audit.rows {
		if row.Role == t.role {
			count++
		}
	}
	if count >= t.cap || (t.audit.beforeSend != nil && (req.Context().Err() != nil || t.audit.beforeSend(count+1, raw) != nil)) {
		t.audit.mu.Unlock()
		return nil, ErrTaskConflict
	}
	observer := newTaskParallelPilotTraceObserverV1(req.Context())
	index := len(t.audit.rows)
	t.audit.rows = append(t.audit.rows, TaskParallelModelPilotPhysicalRequestV1{Role: t.role, Ordinal: count + 1, BodySHA256: digest, BodyBytes: len(raw), StartAt: time.Now().UTC(), Diagnostics: observer.value})
	t.audit.mu.Unlock()
	// 仅给原物理请求附加无正文观测；保持同一传输、截止、请求身份和一次尝试。
	traced := req.WithContext(httptrace.WithClientTrace(req.Context(), observer.hooks()))
	next := t.next
	if t.role == "probe" && t.audit.probeState != "" && t.audit.beforeSend == nil {
		next = modelSendTransport{stateDir: t.audit.probeState, protocol: t.audit.probeProtocol, next: next}
	}
	resp, err := next.RoundTrip(traced)
	if err != nil || resp == nil || resp.Body == nil {
		outcome := pilotTraceRoundTripErrorV1
		if err == nil {
			outcome = pilotTraceMissingResponseV1
		}
		diagnostics := observer.snapshot(traced.Context(), outcome, err, true)
		t.audit.mu.Lock()
		t.audit.rows[index].EndAt = time.Now().UTC()
		t.audit.rows[index].Failed = true
		t.audit.rows[index].Diagnostics = diagnostics
		t.audit.mu.Unlock()
		return nil, errors.New("reviewed model pilot transport failed")
	}
	diagnostics := observer.snapshot(traced.Context(), pilotTraceResponseBodyPendingV1, nil, false)
	t.audit.mu.Lock()
	t.audit.rows[index].HTTPStatus = resp.StatusCode
	t.audit.rows[index].Diagnostics = diagnostics
	t.audit.mu.Unlock()
	resp.Body = &taskParallelPilotResponseBodyV1{ReadCloser: resp.Body, closeAudit: func(err error) {
		outcome := pilotTraceBodyClosedV1
		if err != nil {
			outcome = pilotTraceBodyCloseErrorV1
		}
		diagnostics := observer.snapshot(traced.Context(), outcome, err, true)
		t.audit.mu.Lock()
		defer t.audit.mu.Unlock()
		t.audit.rows[index].EndAt = time.Now().UTC()
		t.audit.rows[index].Closed = err == nil
		t.audit.rows[index].Failed = err != nil
		t.audit.rows[index].Diagnostics = diagnostics
	}}
	return resp, nil
}

type taskParallelPilotResponseBodyV1 struct {
	io.ReadCloser
	once       sync.Once
	closeAudit func(error)
	err        error
}

func (b *taskParallelPilotResponseBodyV1) Close() error {
	b.once.Do(func() { b.err = b.ReadCloser.Close(); b.closeAudit(b.err) })
	return b.err
}

// taskParallelPilotProviderV1 不透传原始传输错误，实际调用采用新连接、无代理/跳转/自动重试。
type taskParallelPilotProviderV1 struct {
	ports.Provider
	audit           *taskParallelPilotAuditV1
	role            string
	maxOutputTokens int
}

func taskParallelPilotRoleRowsV1(a *taskParallelPilotAuditV1, role string) []TaskParallelModelPilotPhysicalRequestV1 {
	if a == nil {
		return nil
	}
	var rows []TaskParallelModelPilotPhysicalRequestV1
	for _, row := range a.snapshot() {
		if row.Role == role {
			rows = append(rows, row)
		}
	}
	return rows
}
func taskParallelPilotPhysicalSuccessV1(row TaskParallelModelPilotPhysicalRequestV1) bool {
	return row.Closed && !row.Failed && row.HTTPStatus == http.StatusOK && !row.StartAt.IsZero() && row.StartAt.Before(row.EndAt) && validIssueDigest(row.BodySHA256) && row.BodyBytes > 0 && row.BodyBytes <= taskParallelModelPilotMaxBodyV1
}
func (p taskParallelPilotProviderV1) Stream(ctx context.Context, req ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	before := len(taskParallelPilotRoleRowsV1(p.audit, p.role))
	if err := p.Provider.Stream(ctx, req, func(e ports.ModelEvent) error {
		if e.Kind == ports.UsageEvent && (e.Usage == nil || e.Usage.CompletionTokens < 0 || e.Usage.CompletionTokens > p.maxOutputTokens) {
			return ErrTaskConflict
		}
		// 仅专属单次 pilot 丢弃不需要的 opaque reasoning；通用协议连续性保持原样。
		e.ProtocolBlocks = nil
		return emit(e)
	}); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("reviewed model pilot provider request failed")
	}
	// Adapter 的成功返回在正常 SSE/Close 后；只要实际 transport 关闭未确认，不能向 Core 或 probe 返回成功。
	rows := taskParallelPilotRoleRowsV1(p.audit, p.role)
	if len(rows) != before+1 || rows[before].Ordinal != uint64(before+1) || !taskParallelPilotPhysicalSuccessV1(rows[before]) {
		return errors.New("reviewed model pilot transport completion unconfirmed")
	}
	return nil
}

func taskParallelPilotProviderForV1(cfg config.Config, review TaskParallelModelPilotProviderReviewV1, role string, cap uint64, audit *taskParallelPilotAuditV1, secret string) (ports.Provider, error) {
	if err := validateTaskParallelModelPilotProviderV1(cfg, review); err != nil {
		return nil, err
	}
	suffix := "/v1/messages"
	if review.Route == TaskParallelModelPilotLoopbackV1 {
		suffix = "/chat/completions"
	}
	endpoint := strings.TrimRight(cfg.Provider.BaseURL, "/") + suffix
	// 不使用默认 HTTP Client/Transport、代理环境、连接复用或替代协议。
	transport := &taskParallelPilotTransportV1{next: &http.Transport{Proxy: nil, DisableKeepAlives: true, TLSHandshakeTimeout: 30 * time.Second}, endpoint: endpoint, role: role, cap: cap, audit: audit}
	client, err := (Service{}).providerWithReviewedRequestPolicy(cfg, "", refuseBuilderRedirect, true, review.Route == TaskParallelModelPilotLoopbackV1, &review, transport, secret)
	if err != nil {
		return nil, errors.New("reviewed model pilot provider unavailable")
	}
	return taskParallelPilotProviderV1{Provider: client, audit: audit, role: role, maxOutputTokens: review.MaxOutputTokens}, nil
}

// taskParallelPilotCredentialV1 只有已显式复核的 actual probe/start 进入此处；不寻找任何默认凭据文件。
func taskParallelPilotCredentialV1(cfg config.Config, review TaskParallelModelPilotProviderReviewV1) (string, error) {
	if err := validateTaskParallelModelPilotProviderV1(cfg, review); err != nil {
		return "", err
	}
	if review.Route == TaskParallelModelPilotLoopbackV1 {
		return "", nil
	}
	secret, err := credential.ResolveEnv(cfg.Provider.APIKeyEnv)
	if err != nil || secret == "" {
		return "", errors.New("reviewed model pilot credential is unavailable")
	}
	return secret, nil
}

// 新通过审阅仅解析已经过精确事实校验的一个显式进程环境引用，不进入旧 loopback 或凭据回退。
func taskParallelDecisionThroughReviewCredentialV2(cfg config.Config, review TaskParallelModelPilotProviderReviewV1) (string, error) {
	if err := validateTaskParallelDecisionThroughReviewProviderV2(cfg, review); err != nil {
		return "", err
	}
	secret, err := credential.ResolveEnv(cfg.Provider.APIKeyEnv)
	if err != nil || secret == "" {
		return "", errors.New("reviewed model pilot credential is unavailable")
	}
	return secret, nil
}

// 高输出准入仍使用同一原传输计数与双请求物理上限，不能借此构造其他角色或旧路由。
func taskParallelDecisionThroughReviewProbeProviderV2(cfg config.Config, review TaskParallelModelPilotProviderReviewV1, role string, cap uint64, audit *taskParallelPilotAuditV1, secret string) (ports.Provider, error) {
	if review.Route != TaskParallelDecisionThroughReviewDirectV2 || role != "probe" || cap != taskParallelModelPilotProbeCapV1 || audit == nil || validateTaskParallelDecisionThroughReviewProviderV2(cfg, review) != nil {
		return nil, ErrTaskConflict
	}
	endpoint := strings.TrimRight(cfg.Provider.BaseURL, "/") + "/v1/messages"
	transport := &taskParallelPilotTransportV1{next: &http.Transport{Proxy: nil, DisableKeepAlives: true, TLSHandshakeTimeout: 30 * time.Second}, endpoint: endpoint, role: role, cap: cap, audit: audit}
	client, err := (Service{}).providerWithDecisionThroughReviewRequestPolicyV2(cfg, review, transport, secret)
	if err != nil {
		return nil, errors.New("reviewed model pilot provider unavailable")
	}
	return taskParallelPilotProviderV1{Provider: client, audit: audit, role: role, maxOutputTokens: review.MaxOutputTokens}, nil
}

const (
	modelPilotProbeClaimFileV1      = "model-pilot-probe-v1.claim.json"
	modelPilotProbeCompletionFileV1 = "model-pilot-probe-v1.completed.json"
	modelPilotProbeReceiptLimitV1   = 4096
)

// 以下仅属于专用空白合成 state 根。先以 O_EXCL 持久取得唯一探测保留；任何部分/未知回执永不删除、修复或补领。
type taskParallelPilotProbeClaimV1 struct {
	Version                   int    `json:"version"`
	ReviewDigest              string `json:"review_digest"`
	WorkspaceHash             string `json:"workspace_hash"`
	StateScopeSHA256          string `json:"state_scope_sha256"`
	ConfigFingerprint         string `json:"config_fingerprint"`
	RequestProfileFingerprint string `json:"request_profile_fingerprint"`
	PhysicalCap               uint64 `json:"physical_cap"`
}
type taskParallelPilotProbeCompletionV1 struct {
	Version             int    `json:"version"`
	ClaimSHA256         string `json:"claim_sha256"`
	EvidenceFingerprint string `json:"evidence_fingerprint"`
	PhysicalRequests    uint64 `json:"physical_requests"`
}

func taskParallelPilotProbeClaimBytesV1(r TaskParallelModelPilotProviderReviewV1) ([]byte, error) {
	digest, err := taskParallelModelPilotProviderDigestV1(r)
	if err != nil || digest != r.Digest || r.ProbeRequestCap != 2 {
		return nil, ErrTaskConflict
	}
	return canonicaljson.Marshal(taskParallelPilotProbeClaimV1{1, r.Digest, r.WorkspaceHash, r.StateScopeSHA256, r.ConfigFingerprint, r.RequestProfileFingerprint, 2})
}
func taskParallelPilotProbeRootCurrentV1(root *os.Root, scope TaskScope) bool {
	if root == nil || root.Name() != scope.StateDir {
		return false
	}
	opened, err := root.Stat(".")
	current, otherErr := os.Lstat(scope.StateDir)
	return err == nil && otherErr == nil && current.IsDir() && current.Mode().Perm() == 0700 && os.SameFile(opened, current)
}
func taskParallelPilotReadReceiptV1(root *os.Root, name string) ([]byte, error) {
	if name != modelPilotProbeClaimFileV1 && name != modelPilotProbeCompletionFileV1 {
		return nil, ErrTaskConflict
	}
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() <= 0 || info.Size() > modelPilotProbeReceiptLimitV1 {
		return nil, ErrTaskConflict
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, ErrTaskConflict
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !os.SameFile(info, actual) || actual.Size() != info.Size() {
		return nil, ErrTaskConflict
	}
	raw, err := io.ReadAll(io.LimitReader(f, modelPilotProbeReceiptLimitV1+1))
	if err != nil || int64(len(raw)) != info.Size() {
		return nil, ErrTaskConflict
	}
	after, err := root.Lstat(name)
	if err != nil || !os.SameFile(info, after) || after.Size() != info.Size() || !after.ModTime().Equal(info.ModTime()) {
		return nil, ErrTaskConflict
	}
	return raw, nil
}
func taskParallelPilotWriteReceiptV1(root *os.Root, name string, raw []byte) error {
	if (name != modelPilotProbeClaimFileV1 && name != modelPilotProbeCompletionFileV1) || len(raw) == 0 || len(raw) > modelPilotProbeReceiptLimitV1 {
		return ErrTaskConflict
	}
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return errors.New("model pilot probe reservation already exists or is uncertain; no repeat")
	}
	n, writeErr := f.Write(raw)
	syncErr := f.Sync()
	closeErr := f.Close()
	if n != len(raw) || writeErr != nil || syncErr != nil || closeErr != nil {
		return ErrTaskConflict
	}
	dir, err := root.Open(".")
	if err != nil {
		return ErrTaskConflict
	}
	syncErr = dir.Sync()
	closeErr = dir.Close()
	if syncErr != nil || closeErr != nil {
		return ErrTaskConflict
	}
	actual, err := taskParallelPilotReadReceiptV1(root, name)
	if err != nil || !bytes.Equal(actual, raw) {
		return ErrTaskConflict
	}
	return nil
}
func reserveTaskParallelPilotProbeV1(scope TaskScope, r TaskParallelModelPilotProviderReviewV1) (*os.Root, []byte, error) {
	return reserveTaskParallelPilotProbeSelectedV1(scope, r, false)
}

// 两种显式审阅模式共享原唯一 O_EXCL 探测槽，不能跨路由重复领取。
func reserveTaskParallelPilotProbeSelectedV1(scope TaskScope, r TaskParallelModelPilotProviderReviewV1, high bool) (*os.Root, []byte, error) {
	actual, err := selectedTaskParallelPilotProviderReviewV1(scope, r.Route, high)
	if err != nil || actual != r {
		return nil, nil, ErrTaskConflict
	}
	raw, err := taskParallelPilotProbeClaimBytesV1(r)
	if err != nil {
		return nil, nil, err
	}
	root, err := os.OpenRoot(scope.StateDir)
	if err != nil {
		return nil, nil, ErrTaskConflict
	}
	if !taskParallelPilotProbeRootCurrentV1(root, scope) {
		root.Close()
		return nil, nil, ErrTaskConflict
	}
	if _, err := root.Lstat(modelPilotProbeCompletionFileV1); !errors.Is(err, os.ErrNotExist) {
		root.Close()
		return nil, nil, ErrTaskConflict
	}
	if err = taskParallelPilotWriteReceiptV1(root, modelPilotProbeClaimFileV1, raw); err != nil || !taskParallelPilotProbeRootCurrentV1(root, scope) {
		root.Close()
		return nil, nil, ErrTaskConflict
	}
	return root, raw, nil
}
func finishTaskParallelPilotProbeV1(root *os.Root, scope TaskScope, claim []byte, evidence string) error {
	if !taskParallelPilotProbeRootCurrentV1(root, scope) || !validIssueDigest(evidence) {
		return ErrTaskConflict
	}
	actual, err := taskParallelPilotReadReceiptV1(root, modelPilotProbeClaimFileV1)
	if err != nil || !bytes.Equal(actual, claim) {
		return ErrTaskConflict
	}
	raw, err := canonicaljson.Marshal(taskParallelPilotProbeCompletionV1{1, taskParallelEvidenceDigestV2(claim), evidence, 2})
	if err != nil {
		return err
	}
	if err = taskParallelPilotWriteReceiptV1(root, modelPilotProbeCompletionFileV1, raw); err != nil || !taskParallelPilotProbeRootCurrentV1(root, scope) {
		return ErrTaskConflict
	}
	return nil
}

// readTaskParallelPilotProbeEvidenceV1 拒绝缺失、未知、陈旧、随意替换或没有完成的探测；不能借其他常规 admission 证据。
func readTaskParallelPilotProbeEvidenceV1(scope TaskScope, r TaskParallelModelPilotProviderReviewV1) (string, error) {
	expected, err := taskParallelPilotProbeClaimBytesV1(r)
	if err != nil {
		return "", err
	}
	root, err := os.OpenRoot(scope.StateDir)
	if err != nil {
		return "", ErrTaskConflict
	}
	defer root.Close()
	if !taskParallelPilotProbeRootCurrentV1(root, scope) {
		return "", ErrTaskConflict
	}
	claim, err := taskParallelPilotReadReceiptV1(root, modelPilotProbeClaimFileV1)
	if err != nil || !bytes.Equal(claim, expected) {
		return "", ErrTaskConflict
	}
	completion, err := taskParallelPilotReadReceiptV1(root, modelPilotProbeCompletionFileV1)
	if err != nil {
		return "", ErrTaskConflict
	}
	var c taskParallelPilotProbeCompletionV1
	if json.Unmarshal(completion, &c) != nil || c.Version != 1 || c.ClaimSHA256 != taskParallelEvidenceDigestV2(claim) || c.PhysicalRequests != 2 || !validIssueDigest(c.EvidenceFingerprint) {
		return "", ErrTaskConflict
	}
	canonical, err := canonicaljson.Marshal(c)
	if err != nil || !bytes.Equal(canonical, completion) || !taskParallelPilotProbeRootCurrentV1(root, scope) {
		return "", ErrTaskConflict
	}
	return c.EvidenceFingerprint, nil
}

// TaskParallelModelPilotProbeV1 单独报告实际准入探测；不替代用户 ConfirmProviderAdmission。
type TaskParallelModelPilotProbeV1 struct {
	Result           ProviderProbeResult                       `json:"result"`
	PhysicalRequests []TaskParallelModelPilotPhysicalRequestV1 `json:"physical_requests"`
}

func (service Service) CheckTaskParallelModelPilotProviderV1(ctx context.Context, scope TaskScope, review TaskParallelModelPilotProviderReviewV1, expectedDigest string) (TaskParallelModelPilotProbeV1, error) {
	return service.checkTaskParallelModelPilotProviderSelectedV1(ctx, scope, review, expectedDigest, false, nil)
}

// CheckTaskParallelDecisionThroughReviewProviderV2 仅新显式高输出路由执行一次原双程准入探测。
// 完成后仍需独立 ConfirmProviderAdmission，探测不授权工作流或工具。
func (service Service) CheckTaskParallelDecisionThroughReviewProviderV2(ctx context.Context, scope TaskScope, review TaskParallelModelPilotProviderReviewV1, expectedDigest string) (TaskParallelModelPilotProbeV1, error) {
	return service.checkTaskParallelModelPilotProviderSelectedV1(ctx, scope, review, expectedDigest, true, nil)
}

func selectedTaskParallelPilotProviderReviewV1(scope TaskScope, route string, high bool) (TaskParallelModelPilotProviderReviewV1, error) {
	if high {
		if route != TaskParallelDecisionThroughReviewDirectV2 {
			return TaskParallelModelPilotProviderReviewV1{}, ErrTaskConflict
		}
		return ReviewTaskParallelDecisionThroughReviewProviderV2(scope)
	}
	return ReviewTaskParallelModelPilotProviderV1(scope, route)
}

// checkTaskParallelModelPilotProviderSelectedV1 仅在独占领取后装配探测器，完成后持久化已核对的两次传输。
func (service Service) checkTaskParallelModelPilotProviderSelectedV1(ctx context.Context, scope TaskScope, review TaskParallelModelPilotProviderReviewV1, expectedDigest string, high bool, wrap func(ports.Provider, *os.Root, *taskParallelPilotAuditV1) ports.Provider) (TaskParallelModelPilotProbeV1, error) {
	// 专属保留状态不能借普通 probe 生成同一入场回执。
	if residentMiniMaxScopeRequiredV1(scope.StateDir) && wrap == nil {
		return TaskParallelModelPilotProbeV1{}, ErrTaskConflict
	}
	actual, err := selectedTaskParallelPilotProviderReviewV1(scope, review.Route, high)
	if err != nil || actual != review || expectedDigest != review.Digest || !validIssueDigest(expectedDigest) || service.NewProvider != nil || ctx.Err() != nil {
		return TaskParallelModelPilotProbeV1{}, ErrTaskConflict
	}
	credentialFor, providerFor := taskParallelPilotCredentialV1, taskParallelPilotProviderForV1
	if high {
		credentialFor, providerFor = taskParallelDecisionThroughReviewCredentialV2, taskParallelDecisionThroughReviewProbeProviderV2
	}
	secret, err := credentialFor(scope.Config, review)
	if err != nil {
		return TaskParallelModelPilotProbeV1{}, err
	}
	reserved, claim, err := reserveTaskParallelPilotProbeSelectedV1(scope, review, high)
	if err != nil {
		return TaskParallelModelPilotProbeV1{}, err
	}
	defer reserved.Close()
	audit := &taskParallelPilotAuditV1{probeState: scope.StateDir, probeProtocol: scope.Config.Provider.Protocol}
	result, err := service.checkProviderWithFactory(ctx, CheckProviderOptions{Config: scope.Config, Workspace: scope.Workspace, StateDir: scope.StateDir, ProbeTools: true}, func(cfg config.Config, _ string) (ports.Provider, error) {
		client, err := providerFor(cfg, review, "probe", taskParallelModelPilotProbeCapV1, audit, secret)
		if err != nil || wrap == nil {
			return client, err
		}
		return wrap(client, reserved, audit), nil
	})
	if result.Error != "" {
		result.Error = "reviewed model pilot probe failed"
	}
	out := TaskParallelModelPilotProbeV1{Result: result, PhysicalRequests: audit.snapshot()}
	if err != nil || result.Result != ProviderProbePass || result.ToolRoundtrip != ToolRoundtripOK || !result.UsageStreamed || result.EvidenceFingerprint == "" || len(out.PhysicalRequests) != 2 {
		return out, ErrTaskConflict
	}
	for i, row := range out.PhysicalRequests {
		if row.Role != "probe" || row.Ordinal != uint64(i+1) || !taskParallelPilotPhysicalSuccessV1(row) {
			return out, ErrTaskConflict
		}
	}
	if out.PhysicalRequests[0].BodySHA256 == out.PhysicalRequests[1].BodySHA256 || finishTaskParallelPilotProbeV1(reserved, scope, claim, result.EvidenceFingerprint) != nil {
		return out, ErrTaskConflict
	}
	return out, nil
}

// TaskParallelModelPilotLaunchReviewV1 仅允许已准入同一原 V2 Task 的前两个研究节点。
// DefinitionCap=4 包含后续两个未获本次授权的角色，AuthorizedRootCap=2 才是实际波次上限。
type TaskParallelModelPilotLaunchReviewV1 struct {
	Provider                 TaskParallelModelPilotProviderReviewV1 `json:"provider"`
	AdmissionDecision        string                                 `json:"admission_decision"`
	AdmissionEvidence        string                                 `json:"admission_evidence"`
	TaskID                   TaskID                                 `json:"task_id"`
	TaskRevision             uint64                                 `json:"task_revision"`
	WorkflowID               workflow.ID                            `json:"workflow_id"`
	DefinitionRevision       uint64                                 `json:"definition_revision"`
	DefinitionSHA256         string                                 `json:"definition_sha256"`
	ReviewedPlanDigest       string                                 `json:"reviewed_plan_digest"`
	GoalSequenceDigest       string                                 `json:"goal_sequence_digest"`
	HandoffSHA256            string                                 `json:"handoff_sha256"`
	WorkspaceObservation     string                                 `json:"workspace_observation"`
	RootPromptSHA256         [2]string                              `json:"root_prompt_sha256"`
	ExpectedRootOutputSHA256 [2]string                              `json:"expected_root_output_sha256"`
	DefinitionCap            uint64                                 `json:"definition_cap"`
	AuthorizedRootCap        uint64                                 `json:"authorized_root_cap"`
	Digest                   string                                 `json:"digest"`
}

func taskParallelModelPilotLaunchDigestV1(r TaskParallelModelPilotLaunchReviewV1) (string, error) {
	r.Digest = ""
	return canonicaljson.Fingerprint("cairn.task-parallel-model-pilot.launch.v1", r)
}

func taskParallelModelPilotAdmissionV1(scope TaskScope, hash string, r TaskParallelModelPilotProviderReviewV1) (string, string, error) {
	profile, fp, err := admissionProfile(scope.Config)
	if err != nil || fp != r.RequestProfileFingerprint {
		return "", "", ErrTaskConflict
	}
	decisions, err := provider.OpenDecisionStoreReadOnly(scope.StateDir, hash)
	if err != nil {
		return "", "", err
	}
	evidence, err := provider.OpenEvidenceStoreReadOnly(scope.StateDir, hash)
	if err != nil {
		return "", "", err
	}
	gate, err := provider.EvaluateAdmissionGate(decisions, evidence, profile, config.ProviderAdmissionRequired)
	if err != nil || !gate.Allowed || gate.Head == nil || gate.Head.Binding.ConfigFingerprint != r.ConfigFingerprint {
		return "", "", ErrTaskConflict
	}
	completed, err := readTaskParallelPilotProbeEvidenceV1(scope, r)
	if err != nil || completed != gate.Head.EvidenceFingerprint {
		return "", "", ErrTaskConflict
	}
	probe, err := evidence.Get(gate.Head.EvidenceFingerprint)
	if err != nil || probe.Outcome != provider.EvidenceOutcomeCompleted || probe.Observations.ToolRoundtrip != provider.RoundtripOK || probe.Observations.UsageStreamed != provider.ObservationObservedTrue {
		return "", "", ErrTaskConflict
	}
	return gate.Head.DecisionFingerprint, gate.Head.EvidenceFingerprint, nil
}
func taskParallelModelPilotBudgetV1(def WorkflowDefinition) bool {
	return def.ValidateTaskParallelV2() == nil && def.ParallelBudgets != nil && *def.ParallelBudgets == (workflow.TaskParallelBudgetsV2{ResearchA: 1, ResearchB: 1, Worker: 1, Review: 1}) && def.MaxModelRequests == 4
}

// 两个独立合成题的预期答案必须是不同、明确的摘要；不从模型答案倒推期望。
func taskParallelModelPilotExpectedOutputsV1(want [2]string) bool {
	return validIssueDigest(want[0]) && validIssueDigest(want[1]) && want[0] != want[1] && want[0] != taskParallelEvidenceDigestV2(nil) && want[1] != taskParallelEvidenceDigestV2(nil)
}

// ReviewTaskParallelModelPilotLaunchV1 冷读实际已准备定义、准入链头及合成工作区；不挂接/领取。
func (service Service) ReviewTaskParallelModelPilotLaunchV1(ctx context.Context, scope TaskScope, providerReview TaskParallelModelPilotProviderReviewV1, id TaskID, options PreparedTaskFirstStartOptions, handoff []byte, goalSeq string, expectedRootOutputSHA256 [2]string) (TaskParallelModelPilotLaunchReviewV1, error) {
	p, err := ReviewTaskParallelModelPilotProviderV1(scope, providerReview.Route)
	if err != nil || p != providerReview || service.NewProvider != nil || !taskParallelModelPilotExpectedOutputsV1(expectedRootOutputSHA256) {
		return TaskParallelModelPilotLaunchReviewV1{}, ErrTaskConflict
	}
	pilot := &taskParallelModelPilotRuntimeV1{review: TaskParallelModelPilotLaunchReviewV1{Provider: p}}
	scope, err = service.checkManualHostPreparedGoalParallelWithPilotV1(ctx, scope, id, options, handoff, goalSeq, pilot)
	if err != nil {
		return TaskParallelModelPilotLaunchReviewV1{}, err
	}
	current, err := service.GetTask(ctx, scope, id)
	if err != nil || current.WorkflowBinding == nil {
		return TaskParallelModelPilotLaunchReviewV1{}, ErrTaskConflict
	}
	ref := taskWorkflowDefinitionRef(*current.WorkflowBinding)
	def, _, err := taskParallelDefinitionBodyV2(scope.StateDir, p.WorkspaceHash, ref)
	if err != nil || !taskParallelModelPilotBudgetV1(def) {
		return TaskParallelModelPilotLaunchReviewV1{}, ErrTaskConflict
	}
	if len(def.Nodes[0].Prompt) > 8192 || len(def.Nodes[1].Prompt) > 8192 || def.Nodes[0].Prompt == def.Nodes[1].Prompt {
		return TaskParallelModelPilotLaunchReviewV1{}, ErrTaskConflict
	}
	decision, evidence, err := taskParallelModelPilotAdmissionV1(scope, p.WorkspaceHash, p)
	if err != nil {
		return TaskParallelModelPilotLaunchReviewV1{}, err
	}
	ws, _, err := workspaceFor(scope.Workspace, scope.Config)
	if err != nil {
		return TaskParallelModelPilotLaunchReviewV1{}, err
	}
	obs, err := ws.ObservationView(nil).Observation()
	if err != nil {
		return TaskParallelModelPilotLaunchReviewV1{}, err
	}
	r := TaskParallelModelPilotLaunchReviewV1{Provider: p, AdmissionDecision: decision, AdmissionEvidence: evidence, TaskID: id, TaskRevision: options.Revision, WorkflowID: options.WorkflowID, DefinitionRevision: options.DefinitionRevision, DefinitionSHA256: ref.Artifact.SHA256, ReviewedPlanDigest: current.WorkflowBinding.ReviewedPlanDigest, GoalSequenceDigest: goalSeq, HandoffSHA256: taskParallelEvidenceDigestV2(handoff), WorkspaceObservation: obs, RootPromptSHA256: [2]string{taskParallelEvidenceDigestV2([]byte(def.Nodes[0].Prompt)), taskParallelEvidenceDigestV2([]byte(def.Nodes[1].Prompt))}, ExpectedRootOutputSHA256: expectedRootOutputSHA256, DefinitionCap: 4, AuthorizedRootCap: taskParallelModelPilotRootCapV1}
	r.Digest, err = taskParallelModelPilotLaunchDigestV1(r)
	return r, err
}

type taskParallelModelPilotRuntimeV1 struct {
	review TaskParallelModelPilotLaunchReviewV1
	audit  *taskParallelPilotAuditV1
	secret string
}

func taskParallelScopeWithPilotV1(scope TaskScope, pilot *taskParallelModelPilotRuntimeV1) (TaskScope, string, error) {
	if pilot == nil {
		return taskParallelExecutionScopeV2(scope)
	}
	actual, err := ReviewTaskParallelModelPilotProviderV1(scope, pilot.review.Provider.Route)
	if err != nil || actual != pilot.review.Provider {
		return TaskScope{}, "", ErrTaskConflict
	}
	return scope, actual.WorkspaceHash, nil
}
func (p *taskParallelModelPilotRuntimeV1) checkLocked(scope TaskScope, hash string, current task.Task, def WorkflowDefinition, ref WorkflowDefinitionRef, goalSeq string, handoff []byte, attached bool) error {
	r := p.review
	actual, err := ReviewTaskParallelModelPilotProviderV1(scope, r.Provider.Route)
	digest, digestErr := taskParallelModelPilotLaunchDigestV1(r)
	b := current.WorkflowBinding
	revision := r.TaskRevision
	if attached {
		revision++
	}
	if err != nil || actual != r.Provider || hash != r.Provider.WorkspaceHash || digestErr != nil || digest != r.Digest || r.DefinitionCap != 4 || r.AuthorizedRootCap != 2 || !taskParallelModelPilotExpectedOutputsV1(r.ExpectedRootOutputSHA256) || current.ID != r.TaskID || current.Revision != revision || current.State != task.Active || current.Completion != nil || b == nil || b.Attached != attached || b.WorkflowID != string(r.WorkflowID) || b.ReviewedPlanDigest != r.ReviewedPlanDigest || ref.Revision != r.DefinitionRevision || ref.Artifact.SHA256 != r.DefinitionSHA256 || !taskParallelModelPilotBudgetV1(def) || goalSeq != r.GoalSequenceDigest || taskParallelEvidenceDigestV2(handoff) != r.HandoffSHA256 || r.RootPromptSHA256 != ([2]string{taskParallelEvidenceDigestV2([]byte(def.Nodes[0].Prompt)), taskParallelEvidenceDigestV2([]byte(def.Nodes[1].Prompt))}) {
		return ErrTaskConflict
	}
	decision, evidence, err := taskParallelModelPilotAdmissionV1(scope, hash, r.Provider)
	if err != nil || decision != r.AdmissionDecision || evidence != r.AdmissionEvidence {
		return ErrTaskConflict
	}
	ws, _, err := workspaceFor(scope.Workspace, scope.Config)
	if err != nil {
		return err
	}
	obs, err := ws.ObservationView(nil).Observation()
	if err != nil || obs != r.WorkspaceObservation {
		return ErrTaskConflict
	}
	return nil
}
func (p *taskParallelModelPilotRuntimeV1) rootProvider(cfg config.Config, run *taskParallelRunV2) (ports.Provider, error) {
	if p.audit == nil || run.node.Claim == nil || run.node.Claim.Allowance != 1 || (run.node.ID != "research-a" && run.node.ID != "research-b") {
		return nil, ErrTaskConflict
	}
	return taskParallelPilotProviderForV1(cfg, p.review.Provider, run.node.ID, 1, p.audit, p.secret)
}
func (p *taskParallelModelPilotRuntimeV1) streamRoot(ctx context.Context, run *taskParallelRunV2, client ports.Provider, request ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	index := 0
	if run.node.ID == "research-b" {
		index = 1
	} else if run.node.ID != "research-a" {
		return ErrTaskConflict
	}
	actual, err := ReviewTaskParallelModelPilotProviderV1(run.wave.scope, p.review.Provider.Route)
	if err != nil || actual != p.review.Provider || run.node.Claim == nil || run.node.Claim.Allowance != 1 || request.Model != p.review.Provider.Model || taskParallelEvidenceDigestV2([]byte(run.prompt)) != p.review.RootPromptSHA256[index] {
		return ErrTaskConflict
	}
	decision, evidence, err := taskParallelModelPilotAdmissionV1(run.wave.scope, actual.WorkspaceHash, actual)
	if err != nil || decision != p.review.AdmissionDecision || evidence != p.review.AdmissionEvidence {
		return ErrTaskConflict
	}
	// 根的系统权限仍是原只读 registry；本次文本实测不向模型暴露任何工具，也永不执行其工具提议。
	if len(request.Tools) != 3 {
		return ErrTaskConflict
	}
	seen := map[string]bool{}
	for _, tool := range request.Tools {
		if !goalFanoutReadTool(tool.Name) || seen[tool.Name] {
			return ErrTaskConflict
		}
		seen[tool.Name] = true
	}
	request.Tools = nil
	return taskParallelModelPilotRootStreamV1(ctx, client, request, p.review.Provider.Route, p.review.ExpectedRootOutputSHA256[index], p.review.Provider.MaxOutputTokens, emit)
}

// taskParallelModelPilotRootStreamV1 在 Core 记录成功响应之前验证固定有界期望、实报 usage 与正常结束。
// 空、交换、截断、工具建议、缺少 usage 的模型输出失败，不写成功根或进入第二次请求。
func taskParallelModelPilotRootStreamV1(ctx context.Context, client ports.Provider, request ports.ModelRequest, route, want string, maxOutputTokens int, emit func(ports.ModelEvent) error) error {
	if !validIssueDigest(want) || len(request.Tools) != 0 || maxOutputTokens <= 0 || maxOutputTokens > taskParallelModelPilotMaxOutputV1 {
		return ErrTaskConflict
	}
	hash := sha256.New()
	size := 0
	done := false
	usageSeen := false
	err := client.Stream(ctx, request, func(e ports.ModelEvent) error {
		if done || e.ToolCall != nil || e.Kind == ports.ToolCallEvent {
			return ErrTaskConflict
		}
		switch e.Kind {
		case ports.TextDelta:
			size += len(e.Text)
			if size > 8192 {
				return ErrTaskConflict
			}
			_, _ = io.WriteString(hash, e.Text)
		case ports.UsageEvent:
			if usageSeen || e.Usage == nil || e.Usage.PromptTokens <= 0 || e.Usage.CompletionTokens <= 0 || e.Usage.CompletionTokens > maxOutputTokens || e.Usage.TotalTokens != e.Usage.PromptTokens+e.Usage.CompletionTokens {
				return ErrTaskConflict
			}
			usageSeen = true
		case ports.Done:
			stop := "end_turn"
			if route == TaskParallelModelPilotLoopbackV1 {
				stop = contract.StopReasonStop
			}
			if !usageSeen || size == 0 || fmt.Sprintf("sha256:%x", hash.Sum(nil)) != want || e.StopReason != stop {
				return ErrTaskConflict
			}
			done = true
			e.ProtocolBlocks = nil
		default:
			return ErrTaskConflict
		}
		return emit(e)
	})
	if err != nil || !done {
		return ErrTaskConflict
	}
	return nil
}

// TaskParallelModelPilotRootEvidenceV1 来自独立冷读 Run/Workflow/制品，不含模型回复或提示正文。
type TaskParallelModelPilotRootEvidenceV1 struct {
	StepID              string             `json:"step_id"`
	RunID               domain.RunID       `json:"run_id"`
	SessionID           string             `json:"session_id"`
	CreationEventID     string             `json:"creation_event_id"`
	ClaimEventHash      string             `json:"claim_event_hash"`
	CreationAnchor      workflow.RunAnchor `json:"creation_anchor"`
	BoundAnchor         workflow.RunAnchor `json:"bound_anchor"`
	TerminalAnchor      workflow.RunAnchor `json:"terminal_anchor"`
	ModelRequestAnchor  workflow.RunAnchor `json:"model_request_anchor"`
	ModelResponseAnchor workflow.RunAnchor `json:"model_response_anchor"`
	ModelRequestAt      time.Time          `json:"model_request_at"`
	ModelResponseAt     time.Time          `json:"model_response_at"`
	AttemptID           string             `json:"attempt_id"`
	TurnID              string             `json:"turn_id"`
	PromptSHA256        string             `json:"prompt_sha256"`
	ResponseSHA256      string             `json:"response_sha256"`
	Output              contract.Ref       `json:"output"`
	Usage               ports.Usage        `json:"usage"`
}
type TaskParallelModelPilotEvidenceV1 struct {
	WorkflowID                    workflow.ID                             `json:"workflow_id"`
	HeadSeq                       uint64                                  `json:"head_seq"`
	HeadHash                      string                                  `json:"head_hash"`
	Roots                         [2]TaskParallelModelPilotRootEvidenceV1 `json:"roots"`
	ModelRequests                 uint64                                  `json:"model_requests"`
	WriterDispatched              bool                                    `json:"writer_dispatched"`
	ProviderInternalModelVerified bool                                    `json:"provider_internal_model_verified"`
}

// taskParallelModelPilotColdResponseV1 短答案必须在实际响应事件中原样存在，禁止借外置正文/opaque reasoning 代替。
func taskParallelModelPilotColdResponseV1(payload []byte, route, want, last string, maxOutputTokens int) (ports.Usage, error) {
	var response struct {
		Text              string           `json:"text"`
		StopReason        string           `json:"stop_reason"`
		ResponseRef       *contract.Ref    `json:"response_ref"`
		ProtocolBlocksRef *contract.Ref    `json:"protocol_blocks_ref"`
		Usage             *ports.Usage     `json:"usage"`
		UsageEstimated    bool             `json:"usage_estimated"`
		ToolCalls         []ports.ToolCall `json:"tool_calls"`
	}
	stop := "end_turn"
	if route == TaskParallelModelPilotLoopbackV1 {
		stop = contract.StopReasonStop
	} else if route != TaskParallelModelPilotDirectV1 {
		return ports.Usage{}, ErrTaskConflict
	}
	if json.Unmarshal(payload, &response) != nil || response.ResponseRef != nil || response.ProtocolBlocksRef != nil || response.StopReason != stop || response.Text != last || last == "" || taskParallelEvidenceDigestV2([]byte(response.Text)) != want || response.Usage == nil || response.UsageEstimated || len(response.ToolCalls) != 0 || response.Usage.PromptTokens <= 0 || response.Usage.CompletionTokens <= 0 || response.Usage.CompletionTokens > maxOutputTokens || response.Usage.TotalTokens != response.Usage.PromptTokens+response.Usage.CompletionTokens {
		return ports.Usage{}, ErrTaskConflict
	}
	return *response.Usage, nil
}

// taskParallelModelPilotColdConfigPinsV1 把实际 Created 配置与原审阅的 Provider 及独立角色配置绑定。
func taskParallelModelPilotColdConfigPinsV1(s *workflow.TaskParallelSnapshotV2, r TaskParallelModelPilotLaunchReviewV1, effective workflow.TaskParallelConfigFingerprintsV2) bool {
	return s != nil && s.Created.BaseConfigFingerprint == r.Provider.ConfigFingerprint && s.Created.EffectiveConfigs == effective
}

// ReadTaskParallelModelPilotEvidenceV1 只认可两根真实成功结算且没有后续领取的原 6 事件前缀。
func (service Service) ReadTaskParallelModelPilotEvidenceV1(ctx context.Context, scope TaskScope, r TaskParallelModelPilotLaunchReviewV1) (TaskParallelModelPilotEvidenceV1, error) {
	p := &taskParallelModelPilotRuntimeV1{review: r}
	actual, err := ReviewTaskParallelModelPilotProviderV1(scope, r.Provider.Route)
	digest, digestErr := taskParallelModelPilotLaunchDigestV1(r)
	if err != nil || actual != r.Provider || digestErr != nil || r.Digest != digest || !taskParallelModelPilotExpectedOutputsV1(r.ExpectedRootOutputSHA256) {
		return TaskParallelModelPilotEvidenceV1{}, ErrTaskConflict
	}
	view, err := service.GetTask(ctx, scope, r.TaskID)
	if err != nil || view.Revision != r.TaskRevision+1 || view.State != task.Active || view.Completion != nil {
		return TaskParallelModelPilotEvidenceV1{}, ErrTaskConflict
	}
	def, _, read, err := taskParallelOwnedReadV2(ctx, scope.StateDir, actual.WorkspaceHash, view.Task)
	if err != nil {
		return TaskParallelModelPilotEvidenceV1{}, err
	}
	s := read.Snapshot
	_, effective, configErr := taskParallelConfigsV2(scope.Config, def)
	decision, evidence, admissionErr := taskParallelModelPilotAdmissionV1(scope, actual.WorkspaceHash, actual)
	if configErr != nil || !taskParallelModelPilotColdConfigPinsV1(s, r, effective) || admissionErr != nil || decision != r.AdmissionDecision || evidence != r.AdmissionEvidence {
		return TaskParallelModelPilotEvidenceV1{}, ErrTaskConflict
	}
	if s == nil || s.HeadSeq != 6 || len(read.Events) != 6 || s.WorkflowID != r.WorkflowID || s.Created.Definition.Artifact.SHA256 != r.DefinitionSHA256 || s.Created.Definition.Revision != r.DefinitionRevision || s.Created.ReviewedPlanDigest != r.ReviewedPlanDigest || s.Created.GoalSequenceDigest != r.GoalSequenceDigest || s.RootObservation != r.WorkspaceObservation || s.Finished || s.HumanReview || len(s.Nodes) != 6 || !taskParallelModelPilotBudgetV1(def) || p.review.AuthorizedRootCap != 2 {
		return TaskParallelModelPilotEvidenceV1{}, ErrTaskConflict
	}
	for _, n := range s.Nodes[2:] {
		if n.Claim != nil || n.State != string(workflow.StepPending) {
			return TaskParallelModelPilotEvidenceV1{}, ErrTaskConflict
		}
	}
	out := TaskParallelModelPilotEvidenceV1{WorkflowID: s.WorkflowID, HeadSeq: s.HeadSeq, HeadHash: s.HeadHash}
	var finalBindAt time.Time
	binds := map[string]workflow.Event{}
	for _, e := range read.Events {
		if e.Type == workflow.TaskParallelRunBoundV2 {
			var b workflow.TaskParallelBoundPayloadV2
			if json.Unmarshal(e.Payload, &b) != nil {
				return out, ErrStateCorrupt
			}
			binds[b.StepID] = e
			if e.OccurredAt.After(finalBindAt) {
				finalBindAt = e.OccurredAt
			}
		}
	}
	if len(binds) != 2 {
		return out, ErrStateCorrupt
	}
	for i, n := range s.Nodes[:2] {
		if n.Claim == nil || n.CreationAnchor == nil || n.RunHead == nil || n.Output == nil || n.State != workflow.TaskParallelSucceededV2 || n.ModelRequests != 1 || n.Claim.Allowance != 1 {
			return out, ErrTaskConflict
		}
		run, events, err := loadTaskParallelRunV2(ctx, scope.StateDir, s, n)
		if err != nil || !run.Terminal() || run.State != domain.RunCompleted || run.LastMutationSeq != 0 || taskParallelEvidenceDigestV2([]byte(run.Task)) != r.RootPromptSHA256[i] || taskParallelEvidenceDigestV2([]byte(run.LastAssistantMessage)) != r.ExpectedRootOutputSHA256[i] {
			return out, ErrTaskConflict
		}
		if _, err = verifyTaskParallelRootOutputV2(scope.StateDir, actual.WorkspaceHash, run, events, *n.Output); err != nil {
			return out, err
		}
		var start, finish *domain.Event
		for j := range events {
			e := &events[j]
			switch e.Type {
			case domain.EventModelRequestStarted:
				if start != nil {
					return out, ErrTaskConflict
				}
				start = e
			case domain.EventModelResponseFinished:
				if finish != nil {
					return out, ErrTaskConflict
				}
				finish = e
			case domain.EventModelRequestFailed, domain.EventToolCallProposed, domain.EventOperationStarted:
				return out, ErrTaskConflict
			}
		}
		if start == nil || finish == nil || start.AttemptID == nil || finish.AttemptID == nil || *start.AttemptID != *finish.AttemptID || start.TurnID == nil || finish.TurnID == nil || *start.TurnID != *finish.TurnID || !start.OccurredAt.Before(finish.OccurredAt) || start.OccurredAt.Before(finalBindAt) {
			return out, ErrTaskConflict
		}
		var request struct {
			Provider string `json:"provider"`
			Model    string `json:"model"`
		}
		usage, responseErr := taskParallelModelPilotColdResponseV1(finish.Payload, actual.Route, r.ExpectedRootOutputSHA256[i], run.LastAssistantMessage, actual.MaxOutputTokens)
		if json.Unmarshal(start.Payload, &request) != nil || request.Model != actual.Model || request.Provider != providerKindForProtocol(actual.Protocol) || responseErr != nil {
			return out, ErrTaskConflict
		}
		bind := binds[n.ID]
		if bind.EventHash == "" {
			return out, ErrStateCorrupt
		}
		out.Roots[i] = TaskParallelModelPilotRootEvidenceV1{StepID: n.ID, RunID: n.Claim.RunID, SessionID: n.Claim.SessionID, CreationEventID: n.Claim.CreationEventID, ClaimEventHash: n.ClaimEventHash, CreationAnchor: *n.CreationAnchor, BoundAnchor: workflow.RunAnchor{Sequence: bind.Seq, EventHash: bind.EventHash}, TerminalAnchor: *n.RunHead, ModelRequestAnchor: workflow.RunAnchor{Sequence: start.Seq, EventHash: start.EventHash}, ModelResponseAnchor: workflow.RunAnchor{Sequence: finish.Seq, EventHash: finish.EventHash}, ModelRequestAt: start.OccurredAt, ModelResponseAt: finish.OccurredAt, AttemptID: string(*start.AttemptID), TurnID: string(*start.TurnID), PromptSHA256: r.RootPromptSHA256[i], ResponseSHA256: taskParallelEvidenceDigestV2([]byte(run.LastAssistantMessage)), Output: *n.Output, Usage: usage}
		out.ModelRequests++
	}
	if out.Roots[0].RunID == out.Roots[1].RunID || out.Roots[0].SessionID == out.Roots[1].SessionID || out.Roots[0].CreationEventID == out.Roots[1].CreationEventID || out.Roots[0].AttemptID == out.Roots[1].AttemptID || out.Roots[0].TurnID == out.Roots[1].TurnID || out.Roots[0].ClaimEventHash != out.Roots[1].ClaimEventHash {
		return out, ErrTaskConflict
	}
	return out, nil
}

type TaskParallelModelPilotResultV1 struct {
	Evidence               *TaskParallelModelPilotEvidenceV1         `json:"evidence,omitempty"`
	PhysicalRequests       []TaskParallelModelPilotPhysicalRequestV1 `json:"physical_requests"`
	ClientIntervalsOverlap bool                                      `json:"client_intervals_overlap"`
}

func taskParallelModelPilotPhysicalPairV1(rows []TaskParallelModelPilotPhysicalRequestV1) (bool, error) {
	if len(rows) != 2 || rows[0].Role == rows[1].Role || rows[0].BodySHA256 == rows[1].BodySHA256 {
		return false, ErrTaskConflict
	}
	for _, row := range rows {
		if (row.Role != "research-a" && row.Role != "research-b") || row.Ordinal != 1 || row.Failed || !row.Closed || row.HTTPStatus != http.StatusOK || row.StartAt.IsZero() || !row.StartAt.Before(row.EndAt) || !validIssueDigest(row.BodySHA256) || row.BodyBytes <= 0 {
			return false, ErrTaskConflict
		}
	}
	return rows[0].StartAt.Before(rows[1].EndAt) && rows[1].StartAt.Before(rows[0].EndAt), nil
}

// StartTaskParallelModelPilotV1 是显式本地 Host 首次双根入口。实际挂接、领取、Journal/双绑定屏障复用 V2；绝不启动尾链。
func (service Service) StartTaskParallelModelPilotV1(ctx context.Context, scope TaskScope, r TaskParallelModelPilotLaunchReviewV1, expectedDigest string, handoff []byte, hostID string, root *os.Root, onEvent EventSink) (TaskParallelModelPilotResultV1, error) {
	options := PreparedTaskFirstStartOptions{Revision: r.TaskRevision, WorkflowID: r.WorkflowID, DefinitionRevision: r.DefinitionRevision, OnEvent: onEvent}
	actual, err := service.ReviewTaskParallelModelPilotLaunchV1(ctx, scope, r.Provider, r.TaskID, options, handoff, r.GoalSequenceDigest, r.ExpectedRootOutputSHA256)
	if err != nil || !reflect.DeepEqual(actual, r) || expectedDigest != r.Digest || !validIssueDigest(expectedDigest) {
		return TaskParallelModelPilotResultV1{}, ErrTaskConflict
	}
	selection := RuntimeHostSelectedTask{Task: r.TaskID, Revision: r.TaskRevision, Workflow: string(r.WorkflowID), DefinitionRevision: r.DefinitionRevision}
	gate, err := OpenRuntimeHostParallelV2ClaimGate(ctx, scope.Workspace, scope.StateDir, hostID, workflow.TaskParallelPlanMode, selection, root)
	if err != nil {
		return TaskParallelModelPilotResultV1{}, err
	}
	secret, err := taskParallelPilotCredentialV1(scope.Config, r.Provider)
	if err != nil {
		return TaskParallelModelPilotResultV1{}, err
	}
	pilot := &taskParallelModelPilotRuntimeV1{review: r, audit: &taskParallelPilotAuditV1{}, secret: secret}
	view, err := service.attachPreparedGoalTaskParallelWithPilotV1(ctx, scope, r.TaskID, options, handoff, r.GoalSequenceDigest, gate, false, pilot)
	if err != nil {
		return TaskParallelModelPilotResultV1{}, err
	}
	_, err = service.driveTaskParallelV2WithPilot(ctx, scope, view, gate, handoff, r.GoalSequenceDigest, onEvent, nil, nil, pilot)
	out := TaskParallelModelPilotResultV1{PhysicalRequests: pilot.audit.snapshot()}
	if err != nil {
		return out, err
	}
	out.ClientIntervalsOverlap, err = taskParallelModelPilotPhysicalPairV1(out.PhysicalRequests)
	if err != nil {
		return out, err
	}
	evidence, err := service.ReadTaskParallelModelPilotEvidenceV1(ctx, scope, r)
	if err != nil {
		return out, err
	}
	for _, physical := range out.PhysicalRequests {
		matched := false
		for _, run := range evidence.Roots {
			if physical.Role == run.StepID && !physical.StartAt.Before(run.ModelRequestAt) && !physical.EndAt.After(run.ModelResponseAt) {
				matched = true
			}
		}
		if !matched {
			return out, ErrTaskConflict
		}
	}
	out.Evidence = &evidence
	return out, nil
}
