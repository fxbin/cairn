// [INPUT]: 显式路由、物理预算、空白工作区和专属审阅配置。
// [OUTPUT]: 专属模型客户端与按角色计数的物理回执。
// [POS]: 持久领取和观测由 pilot 提供，普通模型请求不使用此路由。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/fxbin/cairn/internal/app/internal/pilot"
	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/ports"
	"github.com/fxbin/cairn/internal/runtime/credential"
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

// taskParallelModelPilotProviderDigestV1 排除摘要自身后计算版本化审阅指纹。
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

// validateTaskParallelDecisionThroughReviewProviderV2 按高输出模式重算准入事实。
func validateTaskParallelDecisionThroughReviewProviderV2(cfg config.Config, review TaskParallelModelPilotProviderReviewV1) error {
	return validateTaskParallelModelPilotProviderFactsV1(cfg, review, taskParallelDecisionThroughReviewProviderFactsV2)
}

// validateTaskParallelModelPilotProviderFactsV1 比对冻结配置、审阅摘要和工作区身份。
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

// reviewTaskParallelModelPilotProviderSelectedV1 只接受独立空白工作区与收紧配置。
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

// TaskParallelModelPilotTracePhaseV1 保留原试点接收方的阶段类型。
type TaskParallelModelPilotTracePhaseV1 = pilot.Phase

// TaskParallelModelPilotTransportDiagnosticsV1 沿用旧物理回执的 JSON 形状。
type TaskParallelModelPilotTransportDiagnosticsV1 = pilot.Diagnostics

// taskParallelPilotAuditV1 串行记录传输槽。驻留探测另在出网前持久化意图。
type taskParallelPilotAuditV1 struct {
	beforeSend                func(uint64, []byte) error
	probeState, probeProtocol string
	mu                        sync.Mutex
	rows                      []TaskParallelModelPilotPhysicalRequestV1
}

// snapshot 持锁复制物理记录，防止调用方修改原回执。
func (a *taskParallelPilotAuditV1) snapshot() []TaskParallelModelPilotPhysicalRequestV1 {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]TaskParallelModelPilotPhysicalRequestV1{}, a.rows...)
}

// taskParallelPilotTransportV1 绑定固定端点、角色额度与共享审计记录。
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
	observer, initial := pilot.NewObserver(req.Context())
	index := len(t.audit.rows)
	t.audit.rows = append(t.audit.rows, TaskParallelModelPilotPhysicalRequestV1{Role: t.role, Ordinal: count + 1, BodySHA256: digest, BodyBytes: len(raw), StartAt: time.Now().UTC(), Diagnostics: initial})
	t.audit.mu.Unlock()
	// 仅给原物理请求附加无正文观测；保持同一传输、截止、请求身份和一次尝试。
	traced := req.WithContext(httptrace.WithClientTrace(req.Context(), observer.Hooks()))
	next := t.next
	if t.role == "probe" && t.audit.probeState != "" && t.audit.beforeSend == nil {
		next = modelSendTransport{stateDir: t.audit.probeState, protocol: t.audit.probeProtocol, next: next}
	}
	resp, err := next.RoundTrip(traced)
	if err != nil || resp == nil || resp.Body == nil {
		outcome := pilot.RoundTripError
		if err == nil {
			outcome = pilot.MissingResponse
		}
		diagnostics := observer.Snapshot(traced.Context(), outcome, err, true)
		t.audit.mu.Lock()
		t.audit.rows[index].EndAt = time.Now().UTC()
		t.audit.rows[index].Failed = true
		t.audit.rows[index].Diagnostics = diagnostics
		t.audit.mu.Unlock()
		return nil, errors.New("reviewed model pilot transport failed")
	}
	diagnostics := observer.Snapshot(traced.Context(), pilot.ResponseBodyPending, nil, false)
	t.audit.mu.Lock()
	t.audit.rows[index].HTTPStatus = resp.StatusCode
	t.audit.rows[index].Diagnostics = diagnostics
	t.audit.mu.Unlock()
	resp.Body = &taskParallelPilotResponseBodyV1{ReadCloser: resp.Body, closeAudit: func(err error) {
		outcome := pilot.BodyClosed
		if err != nil {
			outcome = pilot.BodyCloseError
		}
		diagnostics := observer.Snapshot(traced.Context(), outcome, err, true)
		t.audit.mu.Lock()
		defer t.audit.mu.Unlock()
		t.audit.rows[index].EndAt = time.Now().UTC()
		t.audit.rows[index].Closed = err == nil
		t.audit.rows[index].Failed = err != nil
		t.audit.rows[index].Diagnostics = diagnostics
	}}
	return resp, nil
}

// taskParallelPilotResponseBodyV1 以流关闭作为物理结束的本机证据。
type taskParallelPilotResponseBodyV1 struct {
	io.ReadCloser
	once       sync.Once
	closeAudit func(error)
	err        error
}

// Close 只结算一次底层流，保留首次关闭结果。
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

// taskParallelPilotRoleRowsV1 按发送顺序筛选同一角色的尝试。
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

// taskParallelPilotPhysicalSuccessV1 核对状态、流关闭、时间和请求体约束。
func taskParallelPilotPhysicalSuccessV1(row TaskParallelModelPilotPhysicalRequestV1) bool {
	return row.Closed && !row.Failed && row.HTTPStatus == http.StatusOK && !row.StartAt.IsZero() && row.StartAt.Before(row.EndAt) && validIssueDigest(row.BodySHA256) && row.BodyBytes > 0 && row.BodyBytes <= taskParallelModelPilotMaxBodyV1
}

// Stream 核对输出预算和唯一的物理传输完成记录。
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

// taskParallelPilotProviderForV1 以审阅配置构造固定端点的单次传输客户端。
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
