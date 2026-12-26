// [INPUT]: App 限定配置校验。明确选中的新 schema7 原已审交接、准入配置与 Task1 定位。
// [OUTPUT]: 只读准备审阅、唯一 Task2 CAS、原冻结启动包及冷核回执。
// [POS]: 原生专属；不请求模型、凭据、Host 或认证，不恢复历史授权。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package desktop

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"path/filepath"

	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/config"
)

// NativeBoundedPreparationRequest 只接受明确当前工作区和既有非密钥准备包。
type NativeBoundedPreparationRequest struct {
	Workspace  string `json:"workspace"`
	PacketJSON string `json:"packet_json"`
}

// NativeBoundedPreparationCommitRequest 独立确认实际同进程原审阅摘要。
type NativeBoundedPreparationCommitRequest struct {
	Workspace    string `json:"workspace"`
	PacketJSON   string `json:"packet_json"`
	ReviewDigest string `json:"review_digest"`
}

// nativeBoundedPreparationPacket 只承载已有唯一真实 Task1、Goal1 和已审核 Provider；不允许 Host 或授权字段。
type nativeBoundedPreparationPacket struct {
	Version        int                                        `json:"version"`
	Workspace      string                                     `json:"workspace"`
	StateDir       string                                     `json:"state_dir"`
	Config         config.Config                              `json:"config"`
	TaskID         string                                     `json:"task_id"`
	HandoffJSON    string                                     `json:"handoff_json"`
	ProviderReview app.TaskParallelModelPilotProviderReviewV1 `json:"provider_review"`
}

// NativeBoundedPreparationView 分开准备审阅与已冷核 Task2；冻结包不携带任何运行许可。
type NativeBoundedPreparationView struct {
	Version              int    `json:"version"`
	State                string `json:"state"`
	Workspace            string `json:"workspace"`
	TaskID               string `json:"task_id"`
	TaskRevision         uint64 `json:"task_revision"`
	GoalID               string `json:"goal_id"`
	GoalRevision         uint64 `json:"goal_revision"`
	WorkflowID           string `json:"workflow_id"`
	ReviewDigest         string `json:"review_digest"`
	ProviderModel        string `json:"provider_model"`
	ProviderReviewDigest string `json:"provider_review_digest"`
	BundleJSON           string `json:"bundle_json,omitempty"`
	LaunchReviewDigest   string `json:"launch_review_digest,omitempty"`
	ColdOnly             bool   `json:"cold_only"`
}

// nativeBoundedPreparationSelection 保存此次明确准备的原字节摘要和只读审阅，不能重放。
type nativeBoundedPreparationSelection struct {
	packetHash [32]byte
	review     app.WorkerDecisionDeliveryBoundedPreparationReviewV3
	attempted  bool
	bundleHash [32]byte
}

// nativeBoundedPreparationScope 只解析严格非密钥包；App 再核物理 scope 与既有计划/准入。
func nativeBoundedPreparationScope(req NativeBoundedPreparationRequest) (nativeBoundedPreparationPacket, app.TaskScope, error) {
	var p nativeBoundedPreparationPacket
	bad := errInvalid("explicit approved bounded preparation packet required")
	if !studioDecisionPath(req.Workspace) || !studioDecisionJSON(req.PacketJSON, studioDecisionBundleMax, &p) ||
		p.Version != 3 || p.Workspace != req.Workspace || !studioDecisionPath(p.StateDir) ||
		filepath.Base(p.Workspace) != "workspace" || filepath.Base(p.StateDir) != "state" || filepath.Dir(p.Workspace) != filepath.Dir(p.StateDir) ||
		!app.WorkflowDefinitionID(p.TaskID).Valid() || len(p.HandoffJSON) == 0 || len(p.HandoffJSON) > studioDecisionHandoffMax ||
		!app.ValidDecisionReviewConfig(p.Config) {
		return p, app.TaskScope{}, bad
	}
	raw := []byte(p.HandoffJSON)
	norm, err := canonicaljson.NormalizeObjectMembers(raw)
	pr := p.ProviderReview
	if err != nil || !bytes.Equal(norm, raw) || pr.Route != app.TaskParallelDecisionThroughReviewDirectV2 ||
		pr.WorkspaceHash != fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(p.Workspace))) ||
		pr.StateScopeSHA256 != fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(p.StateDir))) ||
		pr.ConfigFingerprint != p.Config.Fingerprint() || !studioDecisionDigest(pr.Digest) {
		return p, app.TaskScope{}, bad
	}
	return p, app.TaskScope{Workspace: p.Workspace, StateDir: p.StateDir, Config: p.Config}, nil
}

// boundedPreparationView 只投影实际 App 审阅，不从输入宣称 Task2。
func boundedPreparationView(p nativeBoundedPreparationPacket, r app.WorkerDecisionDeliveryBoundedPreparationReviewV3) (NativeBoundedPreparationView, error) {
	id := r.Identity
	if r.Version != 3 || id.TaskID != p.TaskID || id.AuthorizedRevision != 1 || id.GoalRevision != 1 ||
		id.ProviderReviewDigest != p.ProviderReview.Digest || id.WorkspaceHash != p.ProviderReview.WorkspaceHash ||
		id.BaseConfigFingerprint != p.Config.Fingerprint() || r.HandoffSHA256 != fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(p.HandoffJSON))) ||
		!studioDecisionDigest(r.ReviewDigest) {
		return NativeBoundedPreparationView{}, errInvalid("exact bounded preparation review unavailable")
	}
	return NativeBoundedPreparationView{Version: 3, State: "reviewed", Workspace: p.Workspace, TaskID: p.TaskID, TaskRevision: 1, GoalID: id.GoalID, GoalRevision: 1,
		WorkflowID: string(r.WorkflowID), ReviewDigest: r.ReviewDigest, ProviderModel: p.ProviderReview.Model, ProviderReviewDigest: p.ProviderReview.Digest}, nil
}

// ReviewNativeBoundedPreparation 只读原 Task1 精确审阅；不是准备提交或原生同意。
func (service *Service) ReviewNativeBoundedPreparation(ctx context.Context, req NativeBoundedPreparationRequest) (NativeBoundedPreparationView, error) {
	b, c := service.nativeBoundedConsentController()
	if c == nil || ctx == nil || ctx.Err() != nil {
		return NativeBoundedPreparationView{}, errInvalid("trusted native preparation unavailable")
	}
	p, scope, err := nativeBoundedPreparationScope(req)
	if err != nil {
		return NativeBoundedPreparationView{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, studioDecisionTimeout)
	defer cancel()
	hash := sha256.Sum256([]byte(req.PacketJSON))
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.selection != nil || b.coldObserved || b.preparation != nil && (b.preparation.packetHash != hash || b.preparation.attempted) {
		return NativeBoundedPreparationView{}, errInvalid("native choice already recorded; inspect original without retry")
	}
	r, err := service.api.service.ReviewGoalNextDecisionDeliveryBoundedV3(ctx, scope, []byte(p.HandoffJSON), p.ProviderReview)
	if err != nil {
		return NativeBoundedPreparationView{}, errInvalid("exact Task1 review unavailable; inspect original packet")
	}
	v, err := boundedPreparationView(p, r)
	if err != nil {
		return v, err
	}
	b.preparation = &nativeBoundedPreparationSelection{packetHash: hash, review: r}
	return v, nil
}

// boundedPreparedBundle 先独立读取真实 Task2 和准入启动审阅，再生成原同意入口严格核验的冻结包。
func (service *Service) boundedPreparedBundle(ctx context.Context, p nativeBoundedPreparationPacket, scope app.TaskScope) (NativeBoundedPreparationView, error) {
	r, err := service.api.service.ReadPreparedDecisionDeliveryBoundedV3(ctx, scope, app.TaskID(p.TaskID), []byte(p.HandoffJSON), p.ProviderReview)
	if err != nil {
		return NativeBoundedPreparationView{}, errInvalid("prepared Task2 not confirmed; inspect original without retry")
	}
	v, err := boundedPreparationView(p, r.Review)
	if err != nil || r.Task.ID != app.TaskID(p.TaskID) || r.Task.Revision != 2 || r.Goal.ID != app.TaskID(v.GoalID) || r.Goal.Revision != 1 {
		return NativeBoundedPreparationView{}, errInvalid("exact prepared Task2 unavailable")
	}
	launch, err := service.api.service.ReviewWorkerDecisionThroughReviewBoundedLaunchV3(ctx, scope, app.TaskID(p.TaskID), []byte(p.HandoffJSON), p.ProviderReview)
	if err != nil || launch.Prepared != r.Review || launch.Provider != p.ProviderReview {
		return NativeBoundedPreparationView{}, errInvalid("exact launch review unavailable; inspect original without retry")
	}
	launchJSON, err := json.Marshal(launch)
	if err != nil {
		return NativeBoundedPreparationView{}, errInvalid("launch review encoding unavailable")
	}
	bundle, err := json.Marshal(studioNativeBoundedBundle{Version: 3, Workspace: p.Workspace, StateDir: p.StateDir, Config: p.Config, HandoffJSON: p.HandoffJSON, LaunchReviewJSON: string(launchJSON)})
	if err != nil {
		return NativeBoundedPreparationView{}, errInvalid("launch packet encoding unavailable")
	}
	if _, _, _, err = studioNativeBoundedScope(NativeBoundedConsentBundleRequest{Workspace: p.Workspace, BundleJSON: string(bundle)}); err != nil {
		return NativeBoundedPreparationView{}, err
	}
	v.State, v.TaskRevision, v.BundleJSON, v.LaunchReviewDigest = "prepared", 2, string(bundle), launch.Digest
	return v, nil
}

// PrepareNativeBoundedTask 仅一次确认 CAS；任何未知提交只允许独立冷查。
func (service *Service) PrepareNativeBoundedTask(ctx context.Context, req NativeBoundedPreparationCommitRequest) (NativeBoundedPreparationView, error) {
	b, c := service.nativeBoundedConsentController()
	if c == nil || ctx == nil || ctx.Err() != nil {
		return NativeBoundedPreparationView{}, errInvalid("trusted native preparation unavailable")
	}
	p, scope, err := nativeBoundedPreparationScope(NativeBoundedPreparationRequest{Workspace: req.Workspace, PacketJSON: req.PacketJSON})
	if err != nil {
		return NativeBoundedPreparationView{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, studioDecisionTimeout)
	defer cancel()
	hash := sha256.Sum256([]byte(req.PacketJSON))
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.preparation
	if b.selection != nil || b.coldObserved || s == nil || s.attempted || s.packetHash != hash || s.review.ReviewDigest != req.ReviewDigest {
		return NativeBoundedPreparationView{}, errInvalid("exact current preparation review required; do not retry")
	}
	s.attempted = true
	r, err := service.api.service.PrepareGoalNextDecisionDeliveryBoundedV3(ctx, scope, []byte(p.HandoffJSON), p.ProviderReview, s.review)
	if err != nil || r.Review != s.review {
		return NativeBoundedPreparationView{}, errInvalid("preparation receipt unconfirmed; cold read only")
	}
	v, err := service.boundedPreparedBundle(ctx, p, scope)
	if err != nil {
		return v, err
	}
	s.bundleHash = sha256.Sum256([]byte(v.BundleJSON))
	return v, nil
}

// ReadNativeBoundedPreparation 冷查原 Task2。新进程只读观察，不从历史恢复 Host 准备或同意。
func (service *Service) ReadNativeBoundedPreparation(ctx context.Context, req NativeBoundedPreparationRequest) (NativeBoundedPreparationView, error) {
	b, c := service.nativeBoundedConsentController()
	if c == nil || ctx == nil || ctx.Err() != nil {
		return NativeBoundedPreparationView{}, errInvalid("trusted native preparation unavailable")
	}
	p, scope, err := nativeBoundedPreparationScope(req)
	if err != nil {
		return NativeBoundedPreparationView{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, studioDecisionTimeout)
	defer cancel()
	hash := sha256.Sum256([]byte(req.PacketJSON))
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.preparation
	if s != nil && s.packetHash != hash {
		return NativeBoundedPreparationView{}, errInvalid("exact original preparation packet required")
	}
	v, err := service.boundedPreparedBundle(ctx, p, scope)
	if err != nil {
		return v, err
	}
	if s == nil || !s.attempted {
		b.coldObserved = true
		v.ColdOnly = true
	} else {
		if s.review.ReviewDigest != v.ReviewDigest {
			return NativeBoundedPreparationView{}, errInvalid("prepared review has changed")
		}
		hash := sha256.Sum256([]byte(v.BundleJSON))
		// 一旦原启动包已确认冻结，冷读不得以相同准备审阅替换新准入或启动正文。
		if s.bundleHash != ([32]byte{}) && s.bundleHash != hash {
			return NativeBoundedPreparationView{}, errInvalid("original frozen launch packet changed; cold receipt unconfirmed")
		}
		s.bundleHash = hash
		v.ColdOnly = b.coldObserved
	}
	return v, nil
}
