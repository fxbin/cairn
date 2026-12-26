//go:build darwin || linux

// [INPUT]: 明确合成夹具、独立目录、私有 SSE 响应端和明确审阅函数。
// [OUTPUT]: 四独立准入、十五个一次性物理请求槽、动态双根/审查的真实 Run 与冷读。
// [POS]: 仅测试构建的离线合同验证；不连接 Provider、不读取凭据、不授予真实模型或任务权限。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
// Author: fxbin
package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"syscall"
	"time"

	"github.com/fxbin/cairn/internal/adapters/provider/anthropicmessages"
	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/ports"
	"github.com/fxbin/cairn/internal/runtime/provider"
	"github.com/fxbin/cairn/internal/runtime/tools"
)

const teamTransportOutputV1 = 2048
const teamTransportRequestCapV1 = 15
const teamTransportBaseURLV1 = "https://dynamic-team-offline.invalid"
const teamTransportModelV1 = "dynamic-team-offline-v1"
const teamTransportFixtureV1 = "SEPARATE_LOCAL_READ_8a4d\n"
const teamTransportIntentV1 = "核对合成资料中的独立事实"

// teamTransportScopeV1 冻结每个合成角色自己的视图、状态和准入身份。
type teamTransportScopeV1 struct {
	Role                                                                      int
	Workspace, StateDir, WorkspaceHash, ConfigFingerprint, ProfileFingerprint string
	Evidence, Decision                                                        string
	WorkspacePin, StatePin                                                    syntheticTeamDirectoryPinV1
	Baseline                                                                  tools.ProjectedGitBaseline
}

// teamTransportReceiptV1 是物理发送前的独占槽及成功关闭后的结算，不是权限。
type teamTransportReceiptV1 struct {
	Role, Ordinal, Limit           int
	BodySHA256, ResponseSHA256     string
	ScopeDigest, AdmissionDecision string
	Usage                          int
	Started, Closed                time.Time
}

// teamTransportLaunchClaimV1 冻结首次领取时外层物理根与完整 Git 基线；不允许改名重派。
type teamTransportLaunchClaimV1 struct {
	Request  SyntheticAgentTeamRequestV1
	Pins     [3]syntheticTeamDirectoryPinV1
	Baseline tools.ProjectedGitBaseline
}

// teamTransportResultV1 记录实际独立 Run 与冷读定位，不表示正式任务完成。
type teamTransportResultV1 struct {
	Request  SyntheticAgentTeamRequestV1
	Baseline tools.ProjectedGitBaseline
	Review   SyntheticAgentTeamReviewV1
	Scopes   [4]teamTransportScopeV1
	Runs     [3]SyntheticAgentTeamRunReceiptV1
	Slots    [15]teamTransportReceiptV1
	State    string
}

// teamTransportReplyV1 只允许内存返回合成响应；没有网络传输类型或 URL 入参。
type teamTransportReplyV1 func(context.Context, int, int, []byte) (int, []byte, error)

// teamTransportReviewV1 是明确合成审阅回调，不能签发真实模型授权。
type teamTransportReviewV1 func(context.Context, string, string) bool

// teamTransportConfigV1 使用独立无凭据协议配置，原合成和默认模式不变。
func teamTransportConfigV1() (config.Config, error) {
	cfg, err := syntheticTeamConfigV1()
	if err != nil {
		return cfg, err
	}
	cfg.Provider.BaseURL = teamTransportBaseURLV1
	cfg.Provider.Model = teamTransportModelV1
	cfg.Provider.ID = "custom"
	cfg.Provider.Protocol = config.ProtocolAnthropicMessages
	cfg.Provider.Admission = config.ProviderAdmissionRequired
	cap := teamTransportOutputV1
	cfg.Provider.Generation = &config.ProviderGenerationConfig{MaxOutputTokens: &cap}
	cfg.Budget.MaxOutputTokens = 2 * cap
	return cfg, config.Validate(cfg)
}

// teamTransportSlotNameV1 固定四个角色的三个或四个不可复用槽。
func teamTransportSlotNameV1(role, ordinal int) string {
	return fmt.Sprintf("role-%d-slot-%d", role, ordinal)
}

// teamTransportPortV1 每角色仅一个串行实际协议客户端；进程重启不恢复领取。
type teamTransportPortV1 struct {
	root          *os.Root
	role, ordinal int
	reply         teamTransportReplyV1
	claim         teamTransportReceiptV1
	closed        bool
	poisoned      bool
	scope         *teamTransportScopeV1
	cfg           config.Config
	attemptPath   string
	attemptPin    syntheticTeamDirectoryPinV1
}

// teamTransportDirectoryPinV1 校验私有非符号链接目录并返回设备/inode。
func teamTransportDirectoryPinV1(path string) (syntheticTeamDirectoryPinV1, error) {
	var pin syntheticTeamDirectoryPinV1
	info, err := projectVerificationPairPrivateDir(path)
	if err != nil {
		return pin, err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Ino == 0 {
		return pin, workflow.ErrConflict
	}
	return syntheticTeamDirectoryPinV1{Device: uint64(stat.Dev), Inode: uint64(stat.Ino)}, nil
}

// teamTransportOpenedRootPinV1 核对实际已打开目录句柄与当前路径，避免冷读选中替代根。
func teamTransportOpenedRootPinV1(root *os.Root, path string) (syntheticTeamDirectoryPinV1, error) {
	var pin syntheticTeamDirectoryPinV1
	info, err := root.Stat(".")
	if err != nil {
		return pin, err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Ino == 0 {
		return pin, workflow.ErrConflict
	}
	pin = syntheticTeamDirectoryPinV1{Device: uint64(stat.Dev), Inode: uint64(stat.Ino)}
	current, err := teamTransportDirectoryPinV1(path)
	if err != nil || current != pin {
		return pin, workflow.ErrConflict
	}
	return pin, nil
}

// teamTransportScopeDigestV1 固定首次审阅的物理身份与基线，准入结算不改变原范围。
func teamTransportScopeDigestV1(s teamTransportScopeV1) (string, error) {
	s.Evidence, s.Decision = "", ""
	return canonicaljson.Fingerprint("cairn.dynamic-team-offline.scope.v1", s)
}

// teamTransportCheckScopeV1 每次实际发送前核对已持久化范围与当前物理目录；业务另复核原准入。
func (p *teamTransportPortV1) checkScope() (string, error) {
	if p.scope == nil || p.role != p.scope.Role {
		return "", workflow.ErrConflict
	}
	s := *p.scope
	attempt, err := teamTransportOpenedRootPinV1(p.root, p.attemptPath)
	if err != nil || attempt != p.attemptPin {
		return "", workflow.ErrConflict
	}
	var frozenAttempt syntheticTeamDirectoryPinV1
	if syntheticTeamReadOnceV1(p.root, "attempt.pin.json", &frozenAttempt) != nil || frozenAttempt != attempt {
		return "", workflow.ErrConflict
	}
	var frozen teamTransportScopeV1
	if syntheticTeamReadOnceV1(p.root, fmt.Sprintf("scope-%d.plan.json", p.role), &frozen) != nil {
		return "", workflow.ErrConflict
	}
	expected, err := teamTransportScopeDigestV1(frozen)
	if err != nil {
		return "", err
	}
	actual, err := teamTransportScopeDigestV1(s)
	if err != nil || actual != expected {
		return "", workflow.ErrConflict
	}
	view, err := teamTransportDirectoryPinV1(s.Workspace)
	if err != nil || view != s.WorkspacePin {
		return "", workflow.ErrConflict
	}
	state, err := teamTransportDirectoryPinV1(s.StateDir)
	if err != nil || state != s.StatePin {
		return "", workflow.ErrConflict
	}
	if p.role != 0 {
		ws, hash, err := workspaceFor(s.Workspace, p.cfg)
		if err != nil || hash != s.WorkspaceHash {
			return "", workflow.ErrConflict
		}
		observation, err := ws.ObservationView(nil).Observation()
		if err != nil || observation != s.Baseline.Observation {
			return "", workflow.ErrConflict
		}
	}
	if p.ordinal > 2 && teamTransportCheckAdmissionV1(p.cfg, s) != nil {
		return "", workflow.ErrConflict
	}
	return actual, nil
}

// teamTransportBodyV1 观察实际 SSE body 关闭，未确认关闭不得结算。
type teamTransportBodyV1 struct {
	*bytes.Reader
	owner *teamTransportPortV1
}

// Close 只记录实际适配器关闭回执。
func (b *teamTransportBodyV1) Close() error { b.owner.closed = true; return nil }

// RoundTrip 先独占持久槽再调用合成响应函数；绝不存在网络 fallback。
func (p *teamTransportPortV1) RoundTrip(r *http.Request) (*http.Response, error) {
	if p.claim.Started.IsZero() == false || p.reply == nil || r.Method != "POST" ||
		r.URL.String() != teamTransportBaseURLV1+"/v1/messages" || r.Header.Get("x-api-key") != "" ||
		r.Header.Get("Authorization") != "" {
		return nil, workflow.ErrConflict
	}
	defer r.Body.Close()
	body, err := io.ReadAll(io.LimitReader(r.Body, 256<<10+1))
	if err != nil || len(body) > 256<<10 {
		return nil, workflow.ErrConflict
	}
	var wire struct {
		Model     string
		MaxTokens int `json:"max_tokens"`
		Stream    bool
	}
	if json.Unmarshal(body, &wire) != nil || wire.Model != teamTransportModelV1 || wire.MaxTokens != teamTransportOutputV1 || !wire.Stream {
		return nil, workflow.ErrConflict
	}
	scopeDigest, err := p.checkScope()
	if err != nil {
		return nil, err
	}
	decision := ""
	if p.ordinal > 2 {
		decision = p.scope.Decision
	}
	p.claim = teamTransportReceiptV1{Role: p.role, Ordinal: p.ordinal, Limit: teamTransportOutputV1, ScopeDigest: scopeDigest, AdmissionDecision: decision, BodySHA256: syntheticTeamHashV1(string(body)), Started: time.Now().UTC()}
	if err = syntheticTeamWriteOnceV1(p.root, teamTransportSlotNameV1(p.role, p.ordinal)+".claim.json", p.claim); err != nil {
		return nil, err
	}
	status, raw, err := p.reply(r.Context(), p.role, p.ordinal, body)
	if err != nil || len(raw) > 256<<10 {
		return nil, workflow.ErrConflict
	}
	p.claim.ResponseSHA256 = syntheticTeamHashV1(string(raw))
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": []string{"text/event-stream"}}, Body: &teamTransportBodyV1{bytes.NewReader(raw), p}, Request: r}, nil
}

// Stream 校验角色逻辑调用、单一工具回执、usage、stop 和物理结算；任何失败消耗槽且停止本角色。
func (p *teamTransportPortV1) Stream(ctx context.Context, req ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	max := 4
	if p.role == 0 {
		max = 3
	}
	if p.poisoned || p.ordinal >= max || req.Model != teamTransportModelV1 || (!p.claim.Started.IsZero() && !p.closed) {
		return workflow.ErrConflict
	}
	p.poisoned = true
	p.ordinal++
	p.claim = teamTransportReceiptV1{}
	p.closed = false
	probe := p.ordinal <= 2
	first := p.ordinal == 1 || p.ordinal == 3 && p.role != 0
	wanted := "read_file"
	args := `{"path":"facts.txt"}`
	if probe {
		wanted = "contract_probe"
		args = `{"value":7}`
	}
	if p.role == 0 && !probe {
		if len(req.Tools) != 0 {
			return workflow.ErrConflict
		}
	} else {
		var chosen []ports.ToolSpec
		for _, t := range req.Tools {
			if t.Name == wanted {
				chosen = append(chosen, t)
			}
		}
		if len(chosen) != 1 {
			return workflow.ErrConflict
		}
		req.Tools = chosen
	}
	if !first && !(p.role == 0 && !probe) {
		if len(req.Messages) < 3 || req.Messages[len(req.Messages)-1].Role != "tool" {
			return workflow.ErrConflict
		}
	}
	if p.ordinal == 4 && p.role != 0 {
		data, _ := json.Marshal(teamTransportFixtureV1)
		result := fmt.Sprintf(`{"ok":true,"code":"ok","data":{"content":%s,"limit":16384,"offset":0,"path":"facts.txt","total_bytes":%d},"preview":%s,"truncated":false,"bytes":%d,"sha256":"%s"}`, data, len(teamTransportFixtureV1), data, len(teamTransportFixtureV1), syntheticTeamHashV1(teamTransportFixtureV1))
		if req.Messages[len(req.Messages)-1].Content != result {
			return workflow.ErrConflict
		}
	}
	if p.ordinal == 2 && req.Messages[len(req.Messages)-1].Content != providerProbeToolResult {
		return workflow.ErrConflict
	}

	client := anthropicmessages.Client{BaseURL: teamTransportBaseURLV1, MaxTokens: teamTransportOutputV1, DisableRetry: true,
		HTTPClient:   &http.Client{Transport: p, CheckRedirect: refuseBuilderRedirect, Timeout: 30 * time.Second},
		Requirements: anthropicmessages.Requirements{RequireUsage: true}}
	var usage, calls, done, textBytes int
	err := client.Stream(ctx, req, func(e ports.ModelEvent) error {
		if done != 0 || len(e.ProtocolBlocks) != 0 {
			return workflow.ErrConflict
		}
		switch e.Kind {
		case ports.UsageEvent:
			if e.Usage == nil || e.Usage.CompletionTokens < 0 || e.Usage.CompletionTokens > teamTransportOutputV1 {
				return workflow.ErrConflict
			}
			usage = e.Usage.CompletionTokens
		case ports.ToolCallEvent:
			calls++
			if !first || calls != 1 || e.ToolCall == nil || e.ToolCall.Name != wanted {
				return workflow.ErrConflict
			}
			var got, expected json.RawMessage
			got = e.ToolCall.Arguments
			expected = json.RawMessage(args)
			var a, b bytes.Buffer
			if json.Compact(&a, got) != nil || json.Compact(&b, expected) != nil || a.String() != b.String() {
				return workflow.ErrConflict
			}
		case ports.TextDelta:
			textBytes += len(e.Text)
			if first || textBytes > syntheticTeamAnswerLimitV1 {
				return workflow.ErrConflict
			}
		case ports.Done:
			done++
			if first && e.StopReason != "tool_use" || !first && e.StopReason != "end_turn" {
				return workflow.ErrConflict
			}
		default:
			return workflow.ErrConflict
		}
		return emit(e)
	})
	if err != nil || !p.closed || done != 1 || usage <= 0 || first && calls != 1 || !first && (calls != 0 || textBytes == 0) {
		p.closed = false
		return workflow.ErrConflict
	}
	p.claim.Usage = usage
	p.claim.Closed = time.Now().UTC()
	if err := syntheticTeamWriteOnceV1(p.root, teamTransportSlotNameV1(p.role, p.ordinal)+".settled.json", p.claim); err != nil {
		p.closed = false
		return err
	}
	p.poisoned = false
	return nil
}

// teamTransportAdmissionV1 必须从该角色原始成功探测经过明确合成确认，不复用旧准入。
func teamTransportAdmissionV1(ctx context.Context, cfg config.Config, s *teamTransportScopeV1, p *teamTransportPortV1, review teamTransportReviewV1) error {
	result, err := (Service{}).checkProviderWithFactory(ctx, CheckProviderOptions{Config: cfg, Workspace: s.Workspace, StateDir: s.StateDir, ProbeTools: true}, func(config.Config, string) (ports.Provider, error) { return p, nil })
	if err != nil || result.Result != ProviderProbePass || result.EvidenceFingerprint == "" || p.ordinal != 2 {
		return workflow.ErrConflict
	}
	s.Evidence = result.EvidenceFingerprint
	digest, err := canonicaljson.Fingerprint("cairn.dynamic-team-offline.admission.v1", *s)
	if err != nil || !review(ctx, "admission", digest) {
		return workflow.ErrConflict
	}
	s.Decision, err = (Service{}).ConfirmProviderAdmission(ctx, ConfirmProviderAdmissionOptions{Workspace: s.Workspace, StateDir: s.StateDir, Config: cfg, ConfigFingerprint: s.ConfigFingerprint, RequestProfileFingerprint: s.ProfileFingerprint, EvidenceFingerprint: s.Evidence, Reason: "isolated synthetic acceptance only"})
	if err != nil {
		return err
	}
	return teamTransportCheckAdmissionV1(cfg, *s)
}

// teamTransportCheckAdmissionV1 冷核独立证据和唯一决定，不认其它 scope 的批准。
func teamTransportCheckAdmissionV1(cfg config.Config, s teamTransportScopeV1) error {
	decisions, err := provider.OpenDecisionStoreReadOnly(s.StateDir, s.WorkspaceHash)
	if err != nil {
		return err
	}
	chain, err := decisions.ListPartition(s.ProfileFingerprint)
	if err != nil || len(chain) != 1 {
		return workflow.ErrConflict
	}
	head, err := provider.ResolveChainHead(chain)
	if err != nil || head.DecisionFingerprint != s.Decision || head.EvidenceFingerprint != s.Evidence {
		return workflow.ErrConflict
	}
	return enforceAdmissionGate(s.StateDir, s.WorkspaceHash, cfg)
}

// teamTransportRunV1 复用真实 Core Run 和冷读；模型仅拥有固定只读工具。
func teamTransportRunV1(ctx context.Context, cfg config.Config, s teamTransportScopeV1, node, prompt, session string, p *teamTransportPortV1, baseline tools.ProjectedGitBaseline) (SyntheticAgentTeamRunReceiptV1, string, error) {
	var zero SyntheticAgentTeamRunReceiptV1
	if err := teamTransportCheckAdmissionV1(cfg, s); err != nil {
		return zero, "", err
	}
	svc := Service{NewProvider: func(c config.Config) (ports.Provider, error) {
		if c.Fingerprint() != cfg.Fingerprint() {
			return nil, workflow.ErrConflict
		}
		return p, nil
	}, isolatedRehearsal: true}
	ws, hash, err := workspaceFor(s.Workspace, cfg)
	if err != nil || hash != s.WorkspaceHash {
		return zero, "", workflow.ErrConflict
	}
	obs, err := ws.ObservationView(nil).Observation()
	if err != nil || obs != baseline.Observation {
		return zero, "", workflow.ErrConflict
	}
	run, err := svc.Run(ctx, RunOptions{Task: prompt, Workspace: s.Workspace, StateDir: s.StateDir, Config: cfg, SessionID: session, DisableUserInstructions: true})
	if err != nil {
		return zero, "", err
	}
	cold, response, err := syntheticTeamColdRunV1(ctx, svc, s.StateDir, hash, node, run.ID, session, cfg.Fingerprint())
	if err != nil || response != run.Response || p.ordinal != 4 {
		return zero, "", workflow.ErrConflict
	}
	obs, err = ws.ObservationView(nil).Observation()
	if err != nil || obs != baseline.Observation {
		return zero, "", workflow.ErrConflict
	}
	return cold, response, nil
}
