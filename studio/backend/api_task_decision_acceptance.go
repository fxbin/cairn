// [INPUT]: 仅原生明确选择的非密钥冻结验收包与当前工作区、原审阅和人工选择。
// [OUTPUT]: 专属实际冷核报告与 Task 完成回执，不提供普通运行或其他 Task 的控制。
// [POS]: 不查默认配置、不扫描状态、不解析凭据、不启动 Host/模型；HTTP 在解析前拒绝。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package desktop

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/runtime/credential"
)

const (
	studioDecisionBundleMax  = 512 << 10
	studioDecisionReviewMax  = 256 << 10
	studioDecisionHandoffMax = 64 << 10
	studioDecisionPathMax    = 4096
	studioDecisionTimeout    = 30 * time.Second
)

// DecisionAcceptanceBundleRequest 由用户显式提供完整冻结包；外层工作区为当前工作台选择。
type DecisionAcceptanceBundleRequest struct {
	Workspace  string "json:\"workspace\""
	BundleJSON string "json:\"bundle_json\""
}

// DecisionAcceptanceCommitRequest 只提交同一次已核实审阅和明确人工接受/完成当前 Task 的选择。
type DecisionAcceptanceCommitRequest struct {
	Workspace         string "json:\"workspace\""
	BundleJSON        string "json:\"bundle_json\""
	ReviewJSON        string "json:\"review_json\""
	ReviewDigest      string "json:\"review_digest\""
	TaskID            string "json:\"task_id\""
	TaskRevision      uint64 "json:\"task_revision\""
	AcceptAndComplete bool   "json:\"accept_and_complete\""
}

// studioDecisionAcceptanceBundle 保留原 handoff 字节串和原启动审阅；不允许从路径或默认配置补齐。
type studioDecisionAcceptanceBundle struct {
	Version          int           "json:\"version\""
	Workspace        string        "json:\"workspace\""
	StateDir         string        "json:\"state_dir\""
	Config           config.Config "json:\"config\""
	HandoffJSON      string        "json:\"handoff_json\""
	LaunchReviewJSON string        "json:\"launch_review_json\""
	HostID           string        "json:\"host_id\""
}

// DecisionAcceptanceRef 只暴露制品摘要、大小和媒体类型，不返回原制品预览。
type DecisionAcceptanceRef struct {
	SHA256    string "json:\"sha256\""
	Bytes     int64  "json:\"bytes\""
	MediaType string "json:\"media_type\""
}

// DecisionAcceptanceRunView 为冷核后的五个实际 Run 提供精确来源；不附带通用控制。
type DecisionAcceptanceRunView struct {
	StepID           string                "json:\"step_id\""
	RunID            string                "json:\"run_id\""
	CreationAnchor   workflow.RunAnchor    "json:\"creation_anchor\""
	RunHead          workflow.RunAnchor    "json:\"run_head\""
	ModelRequests    uint64                "json:\"model_requests\""
	PhysicalRequests uint64                "json:\"physical_requests\""
	OutputRef        DecisionAcceptanceRef "json:\"output_ref\""
}

// DecisionAcceptanceView 只呈现实际核验的等待人工/已人工完成回执；不推断 Goal 或原 Workflow 终态。
type DecisionAcceptanceView struct {
	Version                  int                            "json:\"version\""
	Status                   string                         "json:\"status\""
	TaskID                   string                         "json:\"task_id\""
	TaskRevision             uint64                         "json:\"task_revision\""
	ReviewedTaskRevision     uint64                         "json:\"reviewed_task_revision\""
	GoalID                   string                         "json:\"goal_id\""
	GoalRevision             uint64                         "json:\"goal_revision\""
	WorkflowID               string                         "json:\"workflow_id\""
	WorkspaceHash            string                         "json:\"workspace_hash\""
	WorkflowHeadSequence     uint64                         "json:\"workflow_head_sequence\""
	WorkflowHeadHash         string                         "json:\"workflow_head_hash\""
	ReviewDigest             string                         "json:\"review_digest\""
	AcceptanceDigest         string                         "json:\"acceptance_digest\""
	VerificationDigest       string                         "json:\"verification_digest\""
	ResearchProvenanceDigest string                         "json:\"research_provenance_digest\""
	WorkspaceObservation     string                         "json:\"workspace_observation\""
	MarkerSHA256             string                         "json:\"marker_sha256\""
	MarkerBytes              int64                          "json:\"marker_bytes\""
	ActualModelRequests      uint64                         "json:\"actual_model_requests\""
	ReportRef                DecisionAcceptanceRef          "json:\"report_ref\""
	Report                   app.WorkflowVerificationReport "json:\"report\""
	Runs                     []DecisionAcceptanceRunView    "json:\"runs\""
	HumanAccepted            bool                           "json:\"human_accepted\""
	TaskCompleted            bool                           "json:\"task_completed\""
	GoalAdvanced             bool                           "json:\"goal_advanced\""
	WorkflowFinished         bool                           "json:\"workflow_finished\""
	ReviewJSON               string                         "json:\"review_json,omitempty\""
	TaskDigest               string                         "json:\"task_digest,omitempty\""
}

func studioDecisionHash(s string) bool {
	b, err := hex.DecodeString(s)
	return err == nil && len(b) == 32 && hex.EncodeToString(b) == s && strings.Trim(s, "0") != ""
}

func studioDecisionDigest(s string) bool {
	tail, ok := strings.CutPrefix(s, "sha256:")
	return ok && studioDecisionHash(tail)
}

func studioDecisionJSON(raw string, limit int, target any) bool {
	if len(raw) == 0 || len(raw) > limit || !utf8.ValidString(raw) {
		return false
	}
	// 拒绝重复键、未知字段和大小写别名，保留冻结数值及原字符串值。
	norm, err := canonicaljson.NormalizeObjectMembers([]byte(raw))
	if err != nil {
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(norm))
	dec.DisallowUnknownFields()
	if dec.Decode(target) != nil {
		return false
	}
	reencoded, err := json.Marshal(target)
	if err != nil {
		return false
	}
	typed, err := canonicaljson.NormalizeObjectMembers(reencoded)
	return err == nil && bytes.Equal(norm, typed)
}

func studioDecisionPath(v string) bool {
	return len(v) > 0 && len(v) <= studioDecisionPathMax && utf8.ValidString(v) && !strings.ContainsRune(v, 0) &&
		filepath.IsAbs(v) && filepath.Clean(v) == v
}

func studioDecisionScope(req DecisionAcceptanceBundleRequest) (studioDecisionAcceptanceBundle, app.TaskScope, app.WorkerDecisionThroughReviewLaunchReviewV2, error) {
	var bundle studioDecisionAcceptanceBundle
	var scope app.TaskScope
	var launch app.WorkerDecisionThroughReviewLaunchReviewV2
	bad := errInvalid("explicit frozen nonsecret acceptance bundle required")
	if !studioDecisionPath(req.Workspace) || !studioDecisionJSON(req.BundleJSON, studioDecisionBundleMax, &bundle) ||
		bundle.Version != 1 || bundle.Workspace != req.Workspace || !studioDecisionPath(bundle.StateDir) ||
		filepath.Base(bundle.Workspace) != "workspace" || filepath.Base(bundle.StateDir) != "state" ||
		filepath.Dir(bundle.Workspace) != filepath.Dir(bundle.StateDir) ||
		!app.ValidRuntimeHostControlID(bundle.HostID) || len(bundle.HandoffJSON) == 0 || len(bundle.HandoffJSON) > studioDecisionHandoffMax ||
		!studioDecisionJSON(bundle.LaunchReviewJSON, studioDecisionReviewMax, &launch) {
		return bundle, scope, launch, bad
	}
	rawHandoff := []byte(bundle.HandoffJSON)
	norm, err := canonicaljson.NormalizeObjectMembers(rawHandoff)
	if err != nil || !bytes.Equal(norm, rawHandoff) || fmt.Sprintf("sha256:%x", sha256.Sum256(rawHandoff)) != launch.Prepared.HandoffSHA256 ||
		launch.Version != 2 || !studioDecisionDigest(launch.Digest) || launch.ModelRequestCap != 6 ||
		!workflow.IsTaskParallelDecisionDeliveryWorkflowIDV2(launch.Prepared.WorkflowID) {
		return bundle, scope, launch, bad
	}
	cfg := bundle.Config
	u, err := url.Parse(cfg.Provider.BaseURL)
	// 名称是原凭据引用，而非实际密钥。此处不通过任何凭据/环境装载器访问它。
	if err != nil || u == nil || u.Scheme != "https" || u.Hostname() == "" || net.ParseIP(u.Hostname()) != nil ||
		u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawFragment != "" || u.RawPath != "" || u.Opaque != "" ||
		credential.ValidateEnvReference(cfg.Provider.APIKeyEnv) != nil || len(cfg.Resolution) != 0 || len(cfg.Modes) != 0 ||
		cfg.Provider.Use != "" || len(cfg.Provider.Presets) != 0 || cfg.MCP != nil || cfg.Skills != nil ||
		len(cfg.Policy.EnvAllow) != 0 || len(cfg.Hooks) != 0 || cfg.Prompt != (config.PromptConfig{}) ||
		config.Validate(cfg) != nil || cfg.Fingerprint() != launch.Provider.ConfigFingerprint ||
		cfg.Fingerprint() != launch.Prepared.Identity.BaseConfigFingerprint ||
		(launch.Provider.Route != app.TaskParallelModelPilotDirectV1 && launch.Provider.Route != app.TaskParallelDecisionThroughReviewDirectV2) {
		return bundle, scope, launch, bad
	}
	// App 再独立查证固定私有 sibling、配置/原手工交接摘要、报告、宿主和 Task/Goal。
	return bundle, app.TaskScope{Workspace: bundle.Workspace, StateDir: bundle.StateDir, Config: cfg}, launch, nil
}

func studioDecisionRef(r contract.Ref) (DecisionAcceptanceRef, bool) {
	return DecisionAcceptanceRef{SHA256: r.SHA256, Bytes: r.Bytes, MediaType: r.MediaType},
		studioDecisionDigest(r.SHA256) && r.Bytes > 0 && r.MediaType != "" && r.TruncatedPreview == ""
}

func studioDecisionReviewView(b studioDecisionAcceptanceBundle, launch app.WorkerDecisionThroughReviewLaunchReviewV2, r app.WorkerDecisionThroughReviewAcceptanceReviewV3) (DecisionAcceptanceView, error) {
	var out DecisionAcceptanceView
	if r.Version != 1 || r.VisibleStatus != "waiting_human" || r.TaskRevision != 3 || r.GoalRevision != 1 ||
		r.TaskID != app.TaskID(launch.Prepared.Identity.TaskID) || r.GoalID != app.TaskID(launch.Prepared.Identity.GoalID) ||
		r.WorkflowID != launch.Prepared.WorkflowID || r.WorkspaceHash != launch.Prepared.Identity.WorkspaceHash ||
		r.StateScopeHash != launch.Prepared.Identity.StateScopeHash || r.ProviderReviewDigest != launch.Provider.Digest ||
		r.LaunchReviewDigest != launch.Digest || r.HostID != b.HostID || !r.HostClosed || r.WorkflowHeadSequence != 29 ||
		!studioDecisionHash(r.WorkflowHeadHash) || !studioDecisionDigest(r.ReviewDigest) ||
		!studioDecisionDigest(r.WorkspaceHash) || !studioDecisionDigest(r.WorkspaceObservation) ||
		!studioDecisionDigest(r.ResearchProvenanceDigest) || r.VerificationDigest != r.ReportRef.SHA256 ||
		r.Report.Evaluation.Verdict != contract.VerdictPassed || len(r.Report.Evaluation.Criteria) == 0 ||
		r.Evidence.AcceptanceDigest != launch.Prepared.Identity.AcceptanceDigest ||
		r.Report.Evaluation.AcceptanceDigest != r.Evidence.AcceptanceDigest ||
		r.Evidence.EvidenceRef == nil || *r.Evidence.EvidenceRef != r.ReportRef ||
		r.Evidence.WorkflowID != string(r.WorkflowID) || r.RunCount != 5 || len(r.Runs) != 5 || r.ActualModelRequests != 6 {
		return out, errInvalid("verified task acceptance evidence unavailable")
	}
	markerSHA, markerBytes := workflow.TaskParallelDecisionDeliveryExpectedMarkerV2()
	ref, ok := studioDecisionRef(r.ReportRef)
	if !ok || ref.MediaType != "application/json" || ref.Bytes > 64<<10 || r.MarkerSHA256 != markerSHA || r.MarkerBytes != markerBytes {
		return out, errInvalid("verified task acceptance evidence unavailable")
	}
	roles := [5]string{"research-a", "research-b", "worker", "program", "review"}
	counts := [5]uint64{1, 1, 2, 0, 2}
	seen := make(map[string]bool)
	runs := make([]DecisionAcceptanceRunView, 0, 5)
	for i, row := range r.Runs {
		runID := string(row.RunID)
		output, ok := studioDecisionRef(row.OutputRef)
		if !ok || row.StepID != roles[i] || runID == "" || seen[runID] || row.ModelRequests != counts[i] ||
			row.PhysicalRequests != counts[i] || row.CreationAnchor.Sequence != 1 || !studioDecisionHash(row.CreationAnchor.EventHash) ||
			row.RunHead.Sequence <= 1 || !studioDecisionHash(row.RunHead.EventHash) {
			return out, errInvalid("verified task acceptance evidence unavailable")
		}
		seen[runID] = true
		runs = append(runs, DecisionAcceptanceRunView{StepID: row.StepID, RunID: runID, CreationAnchor: row.CreationAnchor, RunHead: row.RunHead,
			ModelRequests: row.ModelRequests, PhysicalRequests: row.PhysicalRequests, OutputRef: output})
	}
	if r.Report.WorkerRunID != r.Runs[2].RunID || r.Report.ProgramRunID != r.Runs[3].RunID ||
		r.Report.ReviewRunID != r.Runs[4].RunID || r.Evidence.RunID != r.Report.ReviewRunID {
		return out, errInvalid("verified task acceptance evidence unavailable")
	}
	raw, err := json.Marshal(r)
	if err != nil || len(raw) == 0 || len(raw) > studioDecisionReviewMax {
		return out, errInvalid("verified task acceptance evidence unavailable")
	}
	return DecisionAcceptanceView{Version: 1, Status: "waiting_human", TaskID: string(r.TaskID), TaskRevision: r.TaskRevision,
		ReviewedTaskRevision: r.TaskRevision, GoalID: string(r.GoalID), GoalRevision: r.GoalRevision, WorkflowID: string(r.WorkflowID),
		WorkspaceHash: r.WorkspaceHash, WorkflowHeadSequence: r.WorkflowHeadSequence, WorkflowHeadHash: r.WorkflowHeadHash,
		ReviewDigest: r.ReviewDigest, AcceptanceDigest: r.Evidence.AcceptanceDigest, VerificationDigest: r.VerificationDigest,
		ResearchProvenanceDigest: r.ResearchProvenanceDigest, WorkspaceObservation: r.WorkspaceObservation, MarkerSHA256: r.MarkerSHA256,
		MarkerBytes: r.MarkerBytes, ActualModelRequests: r.ActualModelRequests, ReportRef: ref, Report: r.Report, Runs: runs, ReviewJSON: string(raw)}, nil
}

func studioDecisionAcceptedView(b studioDecisionAcceptanceBundle, launch app.WorkerDecisionThroughReviewLaunchReviewV2, r app.WorkerDecisionThroughReviewAcceptanceResultV3) (DecisionAcceptanceView, error) {
	var zero DecisionAcceptanceView
	v, err := studioDecisionReviewView(b, launch, r.Review)
	if err != nil || r.Version != 1 || r.TaskID != r.Review.TaskID || r.TaskRevision != 4 || string(r.TaskState) != "completed" ||
		r.GoalID != r.Review.GoalID || r.GoalRevision != 1 || r.AcceptedPrefix != 1 || r.Total != 1 ||
		!r.HumanAccepted || !r.TaskCompleted || r.GoalAdvanced || r.WorkflowFinished ||
		!studioDecisionDigest(r.TaskDigest) || !r.Acceptance.Accepted || r.Acceptance.ReviewDigest != r.Review.ReviewDigest {
		return zero, errInvalid("verified completion receipt unavailable")
	}
	v.Status = "completed"
	v.TaskRevision = r.TaskRevision
	v.ReviewJSON = ""
	v.TaskDigest = r.TaskDigest
	v.HumanAccepted = true
	v.TaskCompleted = true
	return v, nil
}

// DecisionAcceptanceAvailable 只报告原生 macOS 专属桥可用性；不触碰任何路径或 Task。
func (service *Service) DecisionAcceptanceAvailable(ctx context.Context) bool {
	return nativeDecisionAcceptanceEnabled && service != nil && service.api != nil && ctx.Err() == nil
}

// ReadDecisionAcceptance 只核验当前明确提供的原 Task 与报告；已完成则另读专属原回执。
func (service *Service) ReadDecisionAcceptance(ctx context.Context, req DecisionAcceptanceBundleRequest) (DecisionAcceptanceView, error) {
	if !service.DecisionAcceptanceAvailable(ctx) {
		return DecisionAcceptanceView{}, errInvalid("team acceptance is available only in native macOS Studio")
	}
	b, scope, launch, err := studioDecisionScope(req)
	if err != nil {
		return DecisionAcceptanceView{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, studioDecisionTimeout)
	defer cancel()
	r, err := service.api.service.ReviewWorkerDecisionThroughReviewAcceptanceV3(ctx, scope, []byte(b.HandoffJSON), launch, b.HostID)
	if err == nil && ctx.Err() == nil {
		return studioDecisionReviewView(b, launch, r)
	}
	// 原 Task4 另由独立只读 API 核验。并不尝试任何写入来判断先前结果。
	if ctx.Err() != nil {
		return DecisionAcceptanceView{}, errInvalid("verified task acceptance evidence unavailable")
	}
	accepted, err := service.api.service.ReadWorkerDecisionThroughReviewAcceptedV3(ctx, scope, []byte(b.HandoffJSON), launch, b.HostID)
	if err != nil || ctx.Err() != nil {
		return DecisionAcceptanceView{}, errInvalid("verified task acceptance evidence unavailable")
	}
	return studioDecisionAcceptedView(b, launch, accepted)
}

// AcceptDecisionAndComplete 仅由明确人工点击发送；App 在原锁内复核同一审阅并原子完成此 Task。
func (service *Service) AcceptDecisionAndComplete(ctx context.Context, req DecisionAcceptanceCommitRequest) (DecisionAcceptanceView, error) {
	if !service.DecisionAcceptanceAvailable(ctx) {
		return DecisionAcceptanceView{}, errInvalid("team acceptance is available only in native macOS Studio")
	}
	if !req.AcceptAndComplete || req.TaskRevision != 3 || !studioDecisionDigest(req.ReviewDigest) {
		return DecisionAcceptanceView{}, errInvalid("explicit acceptance and completion of the exact reviewed task required")
	}
	b, scope, launch, err := studioDecisionScope(DecisionAcceptanceBundleRequest{Workspace: req.Workspace, BundleJSON: req.BundleJSON})
	if err != nil {
		return DecisionAcceptanceView{}, err
	}
	var review app.WorkerDecisionThroughReviewAcceptanceReviewV3
	if !studioDecisionJSON(req.ReviewJSON, studioDecisionReviewMax, &review) || review.ReviewDigest != req.ReviewDigest ||
		string(review.TaskID) != req.TaskID || review.TaskRevision != req.TaskRevision {
		return DecisionAcceptanceView{}, errInvalid("the exact original task acceptance review is required")
	}
	if _, err = studioDecisionReviewView(b, launch, review); err != nil {
		return DecisionAcceptanceView{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, studioDecisionTimeout)
	defer cancel()
	choice := app.WorkerDecisionThroughReviewAcceptanceDecisionV3{Review: review, AcceptAndComplete: true,
		Reason: "用户在原生 Studio 明确验收此核验报告并仅完成当前任务。", AcceptedAt: time.Now().UTC()}
	result, err := service.api.service.AcceptAndCompleteWorkerDecisionThroughReviewV3(ctx, scope, []byte(b.HandoffJSON), launch, choice)
	if err != nil || ctx.Err() != nil || result.Review.ReviewDigest != req.ReviewDigest {
		// 不显示底层路径、配置或错误正文；不重复写入。用户另行冷核。
		return DecisionAcceptanceView{}, errInvalid("completion receipt not confirmed; inspect the original task without retrying")
	}
	return studioDecisionAcceptedView(b, launch, result)
}
