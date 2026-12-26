// [INPUT]: 明确原生工作区及非密钥冻结启动包、进程内选定 Host 与独立挑战。
// [OUTPUT]: 实际本机同意审阅、签发、只读状态和撤销；启动由独立专属入口负责。
// [POS]: 只使用 App 受信原生控制器；HTTP/server/非 cgo 无入口，前端不提交认证真值。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package desktop

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net"
	"net/url"
	"path/filepath"
	"sync"
	"time"

	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/runtime/credential"
)

// NativeBoundedConsentBundleRequest 仅承载明确选择的原冻结包，不接受 Host 或权力声明。
type NativeBoundedConsentBundleRequest struct {
	Workspace  string "json:\"workspace\""
	BundleJSON string "json:\"bundle_json\""
}

// NativeBoundedConsentChoiceRequest 只标识同进程的原审阅与挑战，不承载审批布尔值、认证证明或秘密。
type NativeBoundedConsentChoiceRequest struct {
	Workspace    string "json:\"workspace\""
	ChallengeID  string "json:\"challenge_id\""
	ReviewDigest string "json:\"review_digest\""
}

// studioNativeBoundedBundle 为新 schema7 独立版本，不信任旧包或外部的 Host ID。
type studioNativeBoundedBundle struct {
	Version          int           "json:\"version\""
	Workspace        string        "json:\"workspace\""
	StateDir         string        "json:\"state_dir\""
	Config           config.Config "json:\"config\""
	HandoffJSON      string        "json:\"handoff_json\""
	LaunchReviewJSON string        "json:\"launch_review_json\""
}

// NativeBoundedConsentView 只显示原审阅与同进程签发状态，不把签发、消耗或实际执行混为一谈。
type NativeBoundedConsentView struct {
	Version            int                                       "json:\"version\""
	State              string                                    "json:\"state\""
	Workspace          string                                    "json:\"workspace\""
	ChallengeID        string                                    "json:\"challenge_id,omitempty\""
	ReviewDigest       string                                    "json:\"review_digest,omitempty\""
	HostID             string                                    "json:\"host_id,omitempty\""
	WorkflowID         string                                    "json:\"workflow_id,omitempty\""
	TaskID             string                                    "json:\"task_id,omitempty\""
	TaskRevision       uint64                                    "json:\"task_revision,omitempty\""
	GoalID             string                                    "json:\"goal_id,omitempty\""
	GoalRevision       uint64                                    "json:\"goal_revision,omitempty\""
	WorkspaceHash      string                                    "json:\"workspace_hash,omitempty\""
	HostLaunchSHA256   string                                    "json:\"host_launch_sha256,omitempty\""
	ProcessEpochDigest string                                    "json:\"process_epoch_digest,omitempty\""
	LaunchReviewDigest string                                    "json:\"launch_review_digest,omitempty\""
	PreparedTaskDigest string                                    "json:\"prepared_task_digest,omitempty\""
	GoalDigest         string                                    "json:\"goal_digest,omitempty\""
	StartAttempted     bool                                      `json:"start_attempted,omitempty"`
	GrantDigest        string                                    "json:\"grant_digest,omitempty\""
	IssuedAt           string                                    "json:\"issued_at,omitempty\""
	ExpiresAt          string                                    "json:\"expires_at,omitempty\""
	Slots              []workflow.BoundedWorkflowOperationSlotV1 "json:\"slots,omitempty\""
}

// nativeBoundedConsentSelection 固定一次明确 Studio 选择；失败也不自动重新准备 Host。
type nativeBoundedConsentSelection struct {
	workspace        string
	bundleHash       [32]byte
	review           *app.NativeBoundedConsentReviewV2
	requestAttempted bool
	cancelAttempted  bool
	revokeAttempted  bool
	run              *nativeBoundedRunAttempt
}

// nativeBoundedConsentBridge 保留当前进程唯一明确选择；不把历史数据库回执恢复为权限。
type nativeBoundedConsentBridge struct {
	mu              sync.Mutex
	controller      *app.NativeBoundedConsentControllerV2
	selection       *nativeBoundedConsentSelection
	acceptReview    *studioBoundedAcceptanceAnchor
	acceptAttempted bool
	coldObserved    bool
	preparation     *nativeBoundedPreparationSelection
}

// AttachNativeBoundedConsent 仅由启动的原生桌面壳注入控制器，不绑定到 Wails。
func (api *API) AttachNativeBoundedConsent(controller *app.NativeBoundedConsentControllerV2) {
	if !nativeBoundedConsentEnabled || api == nil || controller == nil {
		return
	}
	api.boundedConsent.mu.Lock()
	defer api.boundedConsent.mu.Unlock()
	if api.boundedConsent.controller == nil {
		api.boundedConsent.controller = controller
	}
}

// nativeBoundedConsentController 只返回当前实际原生控制器。
func (service *Service) nativeBoundedConsentController() (*nativeBoundedConsentBridge, *app.NativeBoundedConsentControllerV2) {
	if !nativeBoundedConsentEnabled || service == nil || service.api == nil {
		return nil, nil
	}
	b := &service.api.boundedConsent
	b.mu.Lock()
	defer b.mu.Unlock()
	return b, b.controller
}

// NativeBoundedConsentAvailable 查询是否真实安装可信原生入口，不打开工作区或触发认证。
func (service *Service) NativeBoundedConsentAvailable(ctx context.Context) bool {
	_, c := service.nativeBoundedConsentController()
	return c != nil && ctx != nil && ctx.Err() == nil
}

// studioNativeBoundedScope 核对明确的非密钥新版本冻结包，App 还须独立复核实际私有工作区及准入。
func studioNativeBoundedScope(req NativeBoundedConsentBundleRequest) (studioNativeBoundedBundle, app.TaskScope, app.WorkerDecisionThroughReviewBoundedLaunchReviewV3, error) {
	var b studioNativeBoundedBundle
	var launch app.WorkerDecisionThroughReviewBoundedLaunchReviewV3
	bad := errInvalid("explicit frozen nonsecret bounded consent bundle required")
	if !studioDecisionPath(req.Workspace) || !studioDecisionJSON(req.BundleJSON, studioDecisionBundleMax, &b) ||
		b.Version != 3 || b.Workspace != req.Workspace || !studioDecisionPath(b.StateDir) ||
		filepath.Base(b.Workspace) != "workspace" || filepath.Base(b.StateDir) != "state" || filepath.Dir(b.Workspace) != filepath.Dir(b.StateDir) ||
		len(b.HandoffJSON) == 0 || len(b.HandoffJSON) > studioDecisionHandoffMax ||
		!studioDecisionJSON(b.LaunchReviewJSON, studioDecisionReviewMax, &launch) {
		return b, app.TaskScope{}, launch, bad
	}
	raw := []byte(b.HandoffJSON)
	norm, err := canonicaljson.NormalizeObjectMembers(raw)
	id := launch.Prepared.Identity
	if err != nil || !bytes.Equal(norm, raw) || fmt.Sprintf("sha256:%x", sha256.Sum256(raw)) != launch.Prepared.HandoffSHA256 ||
		launch.Version != 3 || launch.Prepared.Version != 3 || !studioDecisionDigest(launch.Digest) || launch.ModelRequestCap != 6 ||
		!workflow.IsTaskParallelDecisionDeliveryWorkflowIDV3(launch.Prepared.WorkflowID) || id.AuthorizedRevision != 1 || id.GoalRevision != 1 ||
		launch.Provider.Route != app.TaskParallelDecisionThroughReviewDirectV2 ||
		launch.Provider.WorkspaceHash != fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(b.Workspace))) ||
		launch.Provider.WorkspaceHash != id.WorkspaceHash ||
		launch.Provider.StateScopeSHA256 != fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(b.StateDir))) {
		return b, app.TaskScope{}, launch, bad
	}
	cfg := b.Config
	if !studioNativeBoundedConfigValid(cfg) || cfg.Fingerprint() != launch.Provider.ConfigFingerprint || cfg.Fingerprint() != id.BaseConfigFingerprint {
		return b, app.TaskScope{}, launch, bad
	}
	return b, app.TaskScope{Workspace: b.Workspace, StateDir: b.StateDir, Config: cfg}, launch, nil
}

// studioNativeBoundedConfigValid 限定明确非密钥配置，禁止默认配置加载或扩展能力。
func studioNativeBoundedConfigValid(cfg config.Config) bool {
	u, err := url.Parse(cfg.Provider.BaseURL)
	return err == nil && u != nil && u.Scheme == "https" && u.Hostname() != "" && net.ParseIP(u.Hostname()) == nil &&
		u.User == nil && u.RawQuery == "" && !u.ForceQuery && u.Fragment == "" && u.RawFragment == "" && u.RawPath == "" && u.Opaque == "" &&
		credential.ValidateEnvReference(cfg.Provider.APIKeyEnv) == nil && len(cfg.Resolution) == 0 && len(cfg.Modes) == 0 && cfg.Provider.Use == "" &&
		len(cfg.Provider.Presets) == 0 && cfg.MCP == nil && cfg.Skills == nil && len(cfg.Policy.EnvAllow) == 0 && len(cfg.Hooks) == 0 && cfg.Prompt == (config.PromptConfig{}) &&
		config.Validate(cfg) == nil
}

// studioNativeBoundedReviewValid 核对来自同一实际 App 控制器的审阅；不接受前端构造的 review。
func studioNativeBoundedReviewValid(r app.NativeBoundedConsentReviewV2, workspace, host string, launch app.WorkerDecisionThroughReviewBoundedLaunchReviewV3) bool {
	d, err := r.Scope.ReviewDigest()
	challenge, ce := hex.DecodeString(r.ChallengeID)
	return err == nil && ce == nil && len(challenge) == 32 &&
		r.Scope.ChallengeSHA256 == fmt.Sprintf("sha256:%x", sha256.Sum256(challenge)) &&
		r.Scope.HostLaunch.LaunchSHA256 == fmt.Sprintf("sha256:%x", sha256.Sum256([]byte("cairn-host-launch-v1:"+host))) &&
		r.Scope.WorkspaceHash == fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(workspace))) && d == r.ReviewDigest && studioDecisionHash(r.ChallengeID) && r.Workspace == workspace &&
		r.HostID == host && app.ValidRuntimeHostControlID(host) && r.Intent == "grant" &&
		r.Scope.Identity == launch.Prepared.Identity && r.Scope.WorkflowID == launch.Prepared.WorkflowID && r.Scope.LaunchReviewDigest == launch.Digest &&
		r.Scope.GoalDigest == launch.Prepared.GoalDigest && r.Scope.AdmissionDecisionFingerprint == launch.AdmissionDecision &&
		r.Scope.AdmissionEvidenceFingerprint == launch.AdmissionEvidence
}

// studioNativeBoundedView 投影真实 App 状态，签发不等于已消费或执行。
func studioNativeBoundedView(r app.NativeBoundedConsentReviewV2, s app.NativeBoundedConsentStatusV2) (NativeBoundedConsentView, error) {
	if s.ChallengeID != r.ChallengeID || s.ReviewDigest != r.ReviewDigest || s.HostID != r.HostID || !s.ExpiresAt.Equal(r.Scope.ExpiresAt) ||
		(s.GrantDigest != "" && !studioDecisionDigest(s.GrantDigest)) || (s.State == "issued" && s.GrantDigest == "") {
		return NativeBoundedConsentView{}, errInvalid("exact native consent status unavailable")
	}
	state := s.State
	// App 的撤销交互保留原授权摘要；不得将其误显示为初次同意等待。
	if state == "authenticating" && s.GrantDigest != "" {
		state = "revoking"
	}
	switch state {
	case "pending", "authenticating", "issued", "cancelled", "revoked", "burned", "revoking", "expired":
	default:
		return NativeBoundedConsentView{}, errInvalid("unknown native consent status")
	}
	if !time.Now().UTC().Before(r.Scope.ExpiresAt) && (state == "pending" || state == "authenticating" || state == "issued" || state == "revoking") {
		state = "expired"
	}
	scope := r.Scope
	return NativeBoundedConsentView{Version: 3, State: state, Workspace: r.Workspace, ChallengeID: r.ChallengeID, ReviewDigest: r.ReviewDigest,
		HostID: r.HostID, WorkflowID: string(scope.WorkflowID), TaskID: scope.Identity.TaskID, TaskRevision: scope.HostLaunch.PreparedRevision,
		GoalID: scope.Identity.GoalID, GoalRevision: scope.Identity.GoalRevision, WorkspaceHash: scope.WorkspaceHash, HostLaunchSHA256: scope.HostLaunch.LaunchSHA256,
		ProcessEpochDigest: scope.ProcessEpochDigest, LaunchReviewDigest: scope.LaunchReviewDigest, PreparedTaskDigest: scope.PreparedTaskDigest,
		GoalDigest: scope.GoalDigest, GrantDigest: s.GrantDigest, IssuedAt: scope.IssuedAt.Format(time.RFC3339Nano), ExpiresAt: scope.ExpiresAt.Format(time.RFC3339Nano),
		Slots: append([]workflow.BoundedWorkflowOperationSlotV1(nil), scope.Slots[:]...)}, nil
}

// PrepareNativeBoundedConsent 明确准备唯一 App 所有的同进程 Host，生成待原生决定挑战；不启动模型或工作流。
func (service *Service) PrepareNativeBoundedConsent(ctx context.Context, req NativeBoundedConsentBundleRequest) (NativeBoundedConsentView, error) {
	bridge, c := service.nativeBoundedConsentController()
	if c == nil || ctx == nil || ctx.Err() != nil {
		return NativeBoundedConsentView{}, errInvalid("trusted native consent unavailable")
	}
	b, scope, launch, err := studioNativeBoundedScope(req)
	if err != nil {
		return NativeBoundedConsentView{}, err
	}
	selected := &nativeBoundedConsentSelection{workspace: b.Workspace, bundleHash: sha256.Sum256([]byte(req.BundleJSON))}
	bridge.mu.Lock()
	if bridge.selection != nil || bridge.coldObserved || bridge.preparation != nil && (!bridge.preparation.attempted || bridge.preparation.bundleHash != selected.bundleHash) {
		bridge.mu.Unlock()
		return NativeBoundedConsentView{}, errInvalid("native selection already exists; inspect it without preparing again")
	}
	// 即使准备回执未知也保留本次选择；不可自动换 Host 或重试。
	bridge.selection = selected
	bridge.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, studioDecisionTimeout)
	defer cancel()
	host, err := c.PrepareNativeBoundedHostV2(ctx, scope, []byte(b.HandoffJSON), launch)
	if err != nil {
		return NativeBoundedConsentView{}, errInvalid("native host preparation unconfirmed; stop and inspect")
	}
	review, err := c.Review(ctx, scope, []byte(b.HandoffJSON), launch, host)
	if err != nil || !studioNativeBoundedReviewValid(review, b.Workspace, host, launch) {
		return NativeBoundedConsentView{}, errInvalid("native review unconfirmed; stop and inspect")
	}
	bridge.mu.Lock()
	selected.review = &review
	bridge.mu.Unlock()
	s, err := c.ReadNativeConsentStatus(review.ChallengeID, review.ReviewDigest)
	if err != nil {
		return NativeBoundedConsentView{}, errInvalid("native review status unconfirmed; stop and inspect")
	}
	return studioNativeBoundedView(review, s)
}

// ReadNativeBoundedConsent 显式读取同进程完全相同冻结选择，允许 WebView 重载后检查未知回执，但不重建 Host 或授权。
func (service *Service) ReadNativeBoundedConsent(ctx context.Context, req NativeBoundedConsentBundleRequest) (NativeBoundedConsentView, error) {
	bridge, c := service.nativeBoundedConsentController()
	if c == nil || ctx == nil || ctx.Err() != nil {
		return NativeBoundedConsentView{}, errInvalid("trusted native consent unavailable")
	}
	if _, _, _, err := studioNativeBoundedScope(req); err != nil {
		return NativeBoundedConsentView{}, err
	}
	bridge.mu.Lock()
	selected := bridge.selection
	if selected == nil {
		if bridge.coldObserved {
			bridge.mu.Unlock()
			return NativeBoundedConsentView{Version: 3, State: "unconfirmed", Workspace: req.Workspace}, nil
		}
		bridge.mu.Unlock()
		return NativeBoundedConsentView{Version: 3, State: "unselected", Workspace: req.Workspace}, nil
	}
	if selected.workspace != req.Workspace || selected.bundleHash != sha256.Sum256([]byte(req.BundleJSON)) {
		bridge.mu.Unlock()
		return NativeBoundedConsentView{}, errInvalid("another native selection exists; restore exact original bundle")
	}
	r := selected.review
	bridge.mu.Unlock()
	if r == nil {
		return NativeBoundedConsentView{Version: 3, State: "unconfirmed", Workspace: req.Workspace}, nil
	}
	s, err := c.ReadNativeConsentStatus(r.ChallengeID, r.ReviewDigest)
	if err != nil {
		return NativeBoundedConsentView{}, errInvalid("native status unavailable; do not retry authorization")
	}
	// 状态读取之后再次核对同一选择的尝试记录，避免异步状态旧快照。
	bridge.mu.Lock()
	if bridge.selection != selected || selected.review != r {
		bridge.mu.Unlock()
		return NativeBoundedConsentView{}, errInvalid("native selection changed; stop and inspect")
	}
	requested, cancelled, revoked := selected.requestAttempted, selected.cancelAttempted, selected.revokeAttempted
	started := selected.run != nil
	bridge.mu.Unlock()
	// 传输回执未知而原生状态尚未前进时，不再允许同一动作。
	if s.State == "pending" && (requested || cancelled) || s.State == "issued" && revoked {
		return NativeBoundedConsentView{Version: 3, State: "unconfirmed", Workspace: req.Workspace}, nil
	}
	v, e := studioNativeBoundedView(*r, s)
	v.StartAttempted = started
	return v, e
}

// nativeBoundedConsentChoice 只查当前同进程持有的挑战，拒绝任何外部 Host、审阅或认证结果。
func (service *Service) nativeBoundedConsentChoice(ctx context.Context, req NativeBoundedConsentChoiceRequest) (*app.NativeBoundedConsentControllerV2, app.NativeBoundedConsentReviewV2, error) {
	bridge, c := service.nativeBoundedConsentController()
	bad := errInvalid("exact current native consent challenge required")
	if c == nil || ctx == nil || ctx.Err() != nil || !studioDecisionPath(req.Workspace) {
		return nil, app.NativeBoundedConsentReviewV2{}, bad
	}
	bridge.mu.Lock()
	defer bridge.mu.Unlock()
	selected := bridge.selection
	if selected == nil || selected.review == nil || selected.workspace != req.Workspace ||
		selected.review.ChallengeID != req.ChallengeID || selected.review.ReviewDigest != req.ReviewDigest {
		return nil, app.NativeBoundedConsentReviewV2{}, bad
	}
	return c, *selected.review, nil
}

// claimNativeBoundedConsentAttempt 在实际调用之前耗掉本桥接的唯一尝试；丢失前端回执也不能重复提交。
func (service *Service) claimNativeBoundedConsentAttempt(r app.NativeBoundedConsentReviewV2, kind string) bool {
	b := &service.api.boundedConsent
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.selection
	if s == nil || s.review == nil || s.review.ChallengeID != r.ChallengeID || s.review.ReviewDigest != r.ReviewDigest {
		return false
	}
	switch kind {
	case "request":
		if s.requestAttempted || s.cancelAttempted || s.revokeAttempted {
			return false
		}
		s.requestAttempted = true
	case "cancel":
		if s.cancelAttempted || s.revokeAttempted {
			return false
		}
		s.cancelAttempted = true
	case "revoke":
		// 若取消迟到而原生已签发，独立的明确撤销不能被旧取消尝试阻断。
		if s.revokeAttempted || s.run != nil && !s.run.active {
			return false
		}
		s.revokeAttempted = true
	default:
		return false
	}
	return true
}

// RequestNativeBoundedConsent 只向已核验挑战请求原生交互；前端不能传同意真值。
func (service *Service) RequestNativeBoundedConsent(ctx context.Context, req NativeBoundedConsentChoiceRequest) (NativeBoundedConsentView, error) {
	c, r, err := service.nativeBoundedConsentChoice(ctx, req)
	if err != nil {
		return NativeBoundedConsentView{}, err
	}
	if !service.claimNativeBoundedConsentAttempt(r, "request") {
		return NativeBoundedConsentView{}, errInvalid("native consent attempt already recorded; inspect without retry")
	}
	current, e := c.ReadNativeConsentStatus(r.ChallengeID, r.ReviewDigest)
	if e != nil || current.State != "pending" || !time.Now().UTC().Before(r.Scope.ExpiresAt) {
		return NativeBoundedConsentView{}, errInvalid("native consent no longer pending; stop and inspect")
	}
	s, e := c.RequestNativeConsent(ctx, r.ChallengeID, r.ReviewDigest)
	if e != nil {
		return NativeBoundedConsentView{}, errInvalid("native consent not confirmed; inspect without retry")
	}
	return studioNativeBoundedView(r, s)
}

// CancelNativeBoundedConsent 取消待决原生交互，无授权、无重新请求。
func (service *Service) CancelNativeBoundedConsent(ctx context.Context, req NativeBoundedConsentChoiceRequest) (NativeBoundedConsentView, error) {
	c, r, err := service.nativeBoundedConsentChoice(ctx, req)
	if err != nil {
		return NativeBoundedConsentView{}, err
	}
	if !service.claimNativeBoundedConsentAttempt(r, "cancel") {
		return NativeBoundedConsentView{}, errInvalid("native cancellation attempt already recorded")
	}
	current, e := c.ReadNativeConsentStatus(r.ChallengeID, r.ReviewDigest)
	if e != nil || current.GrantDigest != "" || (current.State != "pending" && current.State != "authenticating") {
		return NativeBoundedConsentView{}, errInvalid("native review no longer cancellable; stop and inspect")
	}
	s, e := c.CancelNativeConsent(r.ChallengeID, r.ReviewDigest)
	if e != nil {
		return NativeBoundedConsentView{}, errInvalid("native cancellation unconfirmed; stop and inspect")
	}
	return studioNativeBoundedView(r, s)
}

// RevokeNativeBoundedConsent 明确请求原授权的本机撤销交互，不恢复普通审批或重试。
func (service *Service) RevokeNativeBoundedConsent(ctx context.Context, req NativeBoundedConsentChoiceRequest) (NativeBoundedConsentView, error) {
	c, r, err := service.nativeBoundedConsentChoice(ctx, req)
	if err != nil {
		return NativeBoundedConsentView{}, err
	}
	current, e := c.ReadNativeConsentStatus(r.ChallengeID, r.ReviewDigest)
	observed, viewErr := studioNativeBoundedView(r, current)
	if e != nil || viewErr != nil || observed.State != "issued" || !time.Now().UTC().Before(r.Scope.ExpiresAt) {
		return NativeBoundedConsentView{}, errInvalid("native grant not active; stop and inspect")
	}
	// 未签发状态的过早撤销不消耗唯一尝试；实际调用仍由 App 重新核对并原生认证。
	if !service.claimNativeBoundedConsentAttempt(r, "revoke") {
		return NativeBoundedConsentView{}, errInvalid("native revocation attempt already recorded; inspect without retry")
	}
	s, e := c.RevokeNativeConsent(ctx, r.ChallengeID, r.ReviewDigest)
	if e != nil {
		return NativeBoundedConsentView{}, errInvalid("native revocation unconfirmed; stop and inspect")
	}
	return studioNativeBoundedView(r, s)
}
