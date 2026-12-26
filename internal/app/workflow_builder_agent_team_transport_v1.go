//go:build darwin || linux

// [INPUT]: 明确合成夹具、独立目录、私有 SSE 响应端和明确审阅函数。
// [OUTPUT]: 四独立准入、十五个一次性物理请求槽、动态双根/审查的真实 Run 与冷读。
// [POS]: 仅离线合同验证；不连接 Provider、不读取凭据、不授予真实模型或任务权限。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
// Author: fxbin
package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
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

// runDynamicTeamTransportOfflineV1 是私有合成验收入口；源只能是固定公开夹具，全部调用经 SSE 内存响应。
func runDynamicTeamTransportOfflineV1(ctx context.Context, req SyntheticAgentTeamRequestV1, reply teamTransportReplyV1, confirm teamTransportReviewV1) (_ teamTransportResultV1, err error) {
	var result teamTransportResultV1
	if reply == nil || confirm == nil || req.Intent != teamTransportIntentV1 {
		return result, workflow.ErrConflict
	}
	cfg, err := teamTransportConfigV1()
	if err != nil {
		return result, err
	}
	pins, err := syntheticTeamPinsV1(req)
	if err != nil {
		return result, err
	}
	ws, hash, err := workspaceFor(req.Workspace, cfg)
	if err != nil {
		return result, err
	}
	lock, err := acquireWorkspaceLock(req.StateDir, hash)
	if err != nil {
		return result, err
	}
	defer func() { err = errors.Join(err, lock.Release()) }()
	baseline, err := ws.ObservationView(nil).CheckProjectedGitBaseline(ctx, req.Base)
	if err != nil || baseline.Files != 1 || baseline.Omitted != 0 || baseline.Bytes != int64(len(teamTransportFixtureV1)) {
		return result, workflow.ErrConflict
	}
	src, err := os.ReadFile(filepath.Join(req.Workspace, "facts.txt"))
	if err != nil || string(src) != teamTransportFixtureV1 {
		return result, workflow.ErrConflict
	}
	state, err := os.OpenRoot(req.StateDir)
	if err != nil {
		return result, err
	}
	defer state.Close()
	opened, err := state.Stat(".")
	if err != nil {
		return result, err
	}
	currentInfo, err := os.Lstat(req.StateDir)
	if err != nil || !os.SameFile(opened, currentInfo) {
		return result, workflow.ErrConflict
	}
	current, err := syntheticTeamPinsV1(req)
	if err != nil || current != pins {
		return result, workflow.ErrConflict
	}
	name := "dynamic-team-offline-v1-" + req.LaunchID
	if err = syntheticTeamWriteOnceV1(state, name+".claim.json", teamTransportLaunchClaimV1{Request: req, Pins: pins, Baseline: baseline}); err != nil {
		return result, err
	}
	if err = state.Mkdir(name, 0700); err != nil {
		return result, err
	}
	root, err := state.OpenRoot(name)
	if err != nil {
		return result, err
	}
	defer root.Close()
	attemptPath := filepath.Join(req.StateDir, name)
	attemptPin, err := teamTransportOpenedRootPinV1(root, attemptPath)
	if err != nil {
		return result, err
	}
	if err = syntheticTeamWriteOnceV1(root, "attempt.pin.json", attemptPin); err != nil {
		return result, err
	}
	result.Request, result.Baseline = req, baseline
	var views [3]*tools.ProjectedRunView
	defer func() {
		for _, v := range views {
			if v != nil {
				err = errors.Join(err, v.Close())
			}
		}
	}()
	coordinator, err := os.MkdirTemp(req.ViewParent, "coordinator-")
	if err != nil {
		return result, err
	}
	coordinatorPin, err := teamTransportDirectoryPinV1(coordinator)
	if err != nil {
		return result, err
	}
	// 仅清理原始空目录，若路径换成另一实体则保留、失败关闭。
	cleanupCoordinator := func() error {
		current, err := teamTransportDirectoryPinV1(coordinator)
		if err != nil || current != coordinatorPin {
			return workflow.ErrConflict
		}
		return os.Remove(coordinator)
	}
	defer func() {
		if coordinator != "" {
			err = errors.Join(err, cleanupCoordinator())
		}
	}()
	for i := range views {
		views[i], err = ws.MaterializeProjectedRunView(ctx, req.ViewParent, baseline)
		if err != nil {
			return result, err
		}
	}
	paths := [4]string{coordinator, views[0].Path(), views[1].Path(), views[2].Path()}
	_, profile, err := admissionProfile(cfg)
	if err != nil {
		return result, err
	}
	var portsByRole [4]*teamTransportPortV1
	var infos [4]os.FileInfo
	for i, path := range paths {
		infos[i], err = os.Lstat(path)
		if err != nil {
			return result, err
		}
		for _, prev := range infos[:i] {
			if os.SameFile(prev, infos[i]) {
				return result, workflow.ErrConflict
			}
		}
		stateName := fmt.Sprintf("scope-%d", i)
		if err = root.Mkdir(stateName, 0700); err != nil {
			return result, err
		}
		_, h, e := workspaceFor(path, cfg)
		if e != nil {
			return result, e
		}
		result.Scopes[i] = teamTransportScopeV1{Role: i, Workspace: path, StateDir: filepath.Join(req.StateDir, name, stateName), WorkspaceHash: h, ConfigFingerprint: cfg.Fingerprint(), ProfileFingerprint: profile}
		result.Scopes[i].Baseline = baseline
		result.Scopes[i].WorkspacePin, err = teamTransportDirectoryPinV1(path)
		if err != nil {
			return result, err
		}
		result.Scopes[i].StatePin, err = teamTransportDirectoryPinV1(result.Scopes[i].StateDir)
		if err != nil {
			return result, err
		}
		if err = syntheticTeamWriteOnceV1(root, fmt.Sprintf("scope-%d.plan.json", i), result.Scopes[i]); err != nil {
			return result, err
		}
		portsByRole[i] = &teamTransportPortV1{root: root, role: i, reply: reply, scope: &result.Scopes[i], cfg: cfg, attemptPath: attemptPath, attemptPin: attemptPin}
	}
	for i := range paths {
		if err = teamTransportAdmissionV1(ctx, cfg, &result.Scopes[i], portsByRole[i], confirm); err != nil {
			return result, err
		}
	}
	if err = syntheticTeamWriteOnceV1(root, "scopes.json", result.Scopes); err != nil {
		return result, err
	}
	draft := providerBuilderDrafter{provider: portsByRole[0], model: teamTransportModelV1, instructions: builderAgentDraftInstructions + "\n恰好两个不同 analyse 根、summarize 汇合两根、human 仅依赖 summarize，不排期。"}
	raw, err := draft.DraftWorkflow(ctx, req.Intent)
	if err != nil {
		return result, err
	}
	result.Review, err = syntheticTeamReviewV1(ctx, req, raw)
	if err != nil || result.Review.Baseline != baseline || result.Review.DirectoryPins != pins || !confirm(ctx, "draft", result.Review.Digest) {
		return result, workflow.ErrConflict
	}
	if err = syntheticTeamWriteOnceV1(root, "draft.json", result.Review); err != nil {
		return result, err
	}
	fresh, err := ws.ObservationView(nil).CheckProjectedGitBaseline(ctx, req.Base)
	if err != nil || fresh != baseline {
		return result, workflow.ErrConflict
	}
	for i, p := range portsByRole {
		if _, err = p.checkScope(); err != nil {
			return result, err
		}
		if err = teamTransportCheckAdmissionV1(cfg, result.Scopes[i]); err != nil {
			return result, err
		}
	}
	var wg sync.WaitGroup
	var faults [2]error
	var responses [3]string
	nodes := result.Review.Draft.Draft.Nodes
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			n := nodes[i]
			result.Runs[i], responses[i], faults[i] = teamTransportRunV1(ctx, cfg, result.Scopes[i+1], n.ID, syntheticTeamRootPromptV1(n.Goal), syntheticTeamSessionV1(result.Review.Digest, n.ID), portsByRole[i+1], baseline)
		}(i)
	}
	wg.Wait()
	if err = errors.Join(faults[:]...); err != nil {
		return result, err
	}
	n := nodes[2]
	prompt, err := syntheticTeamReviewerPromptV1(n.Goal, result.Runs, responses)
	if err != nil {
		return result, err
	}
	result.Runs[2], _, err = teamTransportRunV1(ctx, cfg, result.Scopes[3], n.ID, prompt, syntheticTeamSessionV1(result.Review.Digest, n.ID), portsByRole[3], baseline)
	if err != nil {
		return result, err
	}
	currentBase, err := ws.ObservationView(nil).CheckProjectedGitBaseline(ctx, req.Base)
	if err != nil || currentBase != baseline {
		return result, workflow.ErrConflict
	}
	for i, v := range views {
		if err = v.Close(); err != nil {
			return result, err
		}
		views[i] = nil
	}
	if err = cleanupCoordinator(); err != nil {
		return result, err
	}
	coordinator = ""
	result.Slots, err = teamTransportReadSlotsV1(root)
	if err != nil {
		return result, err
	}
	result.State = "waiting_human"
	if err = syntheticTeamWriteOnceV1(root, "result.json", result); err != nil {
		return result, err
	}
	return readDynamicTeamTransportOfflineV1(ctx, req)
}

// teamTransportReadSlotsV1 必须存在十五个完全结算槽，失败或未知不补发；预算按最坏保留额计算。
func teamTransportReadSlotsV1(root *os.Root) (out [15]teamTransportReceiptV1, err error) {
	idx, total := 0, 0
	for r := 0; r < 4; r++ {
		max := 4
		if r == 0 {
			max = 3
		}
		for o := 1; o <= max; o++ {
			var claim, done teamTransportReceiptV1
			name := teamTransportSlotNameV1(r, o)
			if syntheticTeamReadOnceV1(root, name+".claim.json", &claim) != nil || syntheticTeamReadOnceV1(root, name+".settled.json", &done) != nil {
				return out, workflow.ErrConflict
			}
			if claim.Role != r || claim.Ordinal != o || claim.Limit != teamTransportOutputV1 || claim.Started.IsZero() || !claim.Closed.IsZero() || claim.ResponseSHA256 != "" || claim.Usage != 0 || !validIssueDigest(claim.BodySHA256) || !validIssueDigest(claim.ScopeDigest) {
				return out, workflow.ErrConflict
			}
			if done.Role != r || done.Ordinal != o || done.Limit != claim.Limit || done.BodySHA256 != claim.BodySHA256 || done.ScopeDigest != claim.ScopeDigest || done.AdmissionDecision != claim.AdmissionDecision || !done.Started.Equal(claim.Started) || !done.Started.Before(done.Closed) || done.Usage <= 0 || done.Usage > done.Limit || !validIssueDigest(done.ResponseSHA256) {
				return out, workflow.ErrConflict
			}
			out[idx] = done
			idx++
			total += done.Limit
		}
	}
	if idx != teamTransportRequestCapV1 || total > 32768 {
		return out, workflow.ErrConflict
	}
	return out, nil
}

// readDynamicTeamTransportOfflineV1 只重读同一合成领取、证据及实际终态；无重新装配、网络或派发。
func readDynamicTeamTransportOfflineV1(ctx context.Context, req SyntheticAgentTeamRequestV1) (teamTransportResultV1, error) {
	var result teamTransportResultV1
	if syntheticTeamDirectoriesV1(req) != nil {
		return result, workflow.ErrConflict
	}
	state, err := os.OpenRoot(req.StateDir)
	if err != nil {
		return result, err
	}
	defer state.Close()
	name := "dynamic-team-offline-v1-" + req.LaunchID
	var claim teamTransportLaunchClaimV1
	pins, err := syntheticTeamPinsV1(req)
	if err != nil {
		return result, err
	}
	actualStatePin, err := teamTransportOpenedRootPinV1(state, req.StateDir)
	if err != nil || actualStatePin != pins[1] {
		return result, workflow.ErrConflict
	}
	if syntheticTeamReadOnceV1(state, name+".claim.json", &claim) != nil || claim.Request != req || claim.Pins != pins {
		return result, workflow.ErrConflict
	}
	root, err := state.OpenRoot(name)
	if err != nil {
		return result, err
	}
	defer root.Close()
	attemptPath := filepath.Join(req.StateDir, name)
	attemptPin, err := teamTransportOpenedRootPinV1(root, attemptPath)
	if err != nil {
		return result, err
	}
	var frozenAttempt syntheticTeamDirectoryPinV1
	if syntheticTeamReadOnceV1(root, "attempt.pin.json", &frozenAttempt) != nil || frozenAttempt != attemptPin {
		return result, workflow.ErrConflict
	}
	if syntheticTeamReadOnceV1(root, "result.json", &result) != nil || result.Request != req || result.Baseline != claim.Baseline || result.State != "waiting_human" {
		return result, workflow.ErrConflict
	}
	slots, err := teamTransportReadSlotsV1(root)
	if err != nil || slots != result.Slots {
		return result, workflow.ErrConflict
	}
	var scopes [4]teamTransportScopeV1
	if syntheticTeamReadOnceV1(root, "scopes.json", &scopes) != nil || scopes != result.Scopes {
		return result, workflow.ErrConflict
	}
	var stored SyntheticAgentTeamReviewV1
	if syntheticTeamReadOnceV1(root, "draft.json", &stored) != nil || stored.Digest != result.Review.Digest {
		return result, workflow.ErrConflict
	}
	raw, err := json.Marshal(stored.Draft.Draft)
	if err != nil {
		return result, err
	}
	review, err := syntheticTeamReviewV1(ctx, req, raw)
	if err != nil || review.Digest != stored.Digest || review.DirectoryPins != claim.Pins || review.Baseline != result.Baseline {
		return result, workflow.ErrConflict
	}
	// 完整审阅对象必须与重算一致；仅保留旧 Digest 不足以证明其它字段。
	canonical, err := json.Marshal(review)
	if err != nil {
		return result, err
	}
	storedBytes, err := json.Marshal(stored)
	if err != nil || !bytes.Equal(canonical, storedBytes) {
		return result, workflow.ErrConflict
	}
	returnedBytes, err := json.Marshal(result.Review)
	if err != nil || !bytes.Equal(canonical, returnedBytes) {
		return result, workflow.ErrConflict
	}
	cfg, err := teamTransportConfigV1()
	if err != nil {
		return result, err
	}
	_, profile, err := admissionProfile(cfg)
	if err != nil {
		return result, err
	}
	for i, s := range scopes {
		if s.Role != i || s.StateDir != filepath.Join(req.StateDir, name, fmt.Sprintf("scope-%d", i)) || s.ConfigFingerprint != cfg.Fingerprint() || s.ProfileFingerprint != profile || teamTransportCheckAdmissionV1(cfg, s) != nil {
			return result, workflow.ErrConflict
		}
		var frozen teamTransportScopeV1
		if syntheticTeamReadOnceV1(root, fmt.Sprintf("scope-%d.plan.json", i), &frozen) != nil || frozen.Evidence != "" || frozen.Decision != "" || s.Baseline != result.Baseline {
			return result, workflow.ErrConflict
		}
		a, err := teamTransportScopeDigestV1(frozen)
		b, e := teamTransportScopeDigestV1(s)
		if err != nil || e != nil || a != b {
			return result, workflow.ErrConflict
		}
		statePin, err := teamTransportDirectoryPinV1(s.StateDir)
		if err != nil || statePin != s.StatePin {
			return result, workflow.ErrConflict
		}
		if _, err = os.Lstat(s.Workspace); !os.IsNotExist(err) {
			return result, workflow.ErrConflict
		}
		for _, slot := range slots {
			if slot.Role == i {
				if slot.ScopeDigest != a || slot.Ordinal <= 2 && slot.AdmissionDecision != "" || slot.Ordinal > 2 && slot.AdmissionDecision != s.Decision {
					return result, workflow.ErrConflict
				}
			}
		}
		for _, previous := range scopes[:i] {
			if s.WorkspaceHash == previous.WorkspaceHash || s.StateDir == previous.StateDir {
				return result, workflow.ErrConflict
			}
		}
	}
	var responses [3]string
	for i, r := range result.Runs {
		n := review.Draft.Draft.Nodes[i]
		if r.WorkspaceHash != scopes[i+1].WorkspaceHash || r.NodeID != n.ID || r.SessionID != syntheticTeamSessionV1(review.Digest, n.ID) {
			return result, workflow.ErrConflict
		}
		cold, response, e := syntheticTeamColdRunV1(ctx, Service{}, scopes[i+1].StateDir, r.WorkspaceHash, r.NodeID, r.RunID, r.SessionID, cfg.Fingerprint())
		if e != nil || cold != r {
			return result, workflow.ErrConflict
		}
		responses[i] = response
		prompt := syntheticTeamRootPromptV1(n.Goal)
		if i == 2 {
			prompt, e = syntheticTeamReviewerPromptV1(n.Goal, result.Runs, responses)
			if e != nil {
				return result, e
			}
		}
		if r.TaskSHA256 != syntheticTeamHashV1(prompt) {
			return result, workflow.ErrConflict
		}
	}
	currentAttempt, err := teamTransportOpenedRootPinV1(root, attemptPath)
	if err != nil || currentAttempt != attemptPin {
		return result, workflow.ErrConflict
	}
	currentState, err := teamTransportOpenedRootPinV1(state, req.StateDir)
	if err != nil || currentState != actualStatePin {
		return result, workflow.ErrConflict
	}
	return result, nil
}
