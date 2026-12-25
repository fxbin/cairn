//go:build darwin || linux

// [INPUT]: 显式任务计划锚、原有效配置、独立 Docker 程序身份和双检查审阅选择。
// [OUTPUT]: 本地双验证命令的一次性领取、两个独立终态证据及只读可核回执。
// [POS]: 不装配 Agent、Provider 或任务验收，不回退通用执行；未知领取不得重派。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/capabilities/task"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/cairn/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/runtime/artifact"
	"github.com/fxbin/cairn/internal/runtime/lock"
	"github.com/fxbin/cairn/internal/runtime/policy"
	"github.com/fxbin/cairn/internal/runtime/tools"
)

const (
	projectVerificationPairReviewDomain  = "cairn.workflow.offline-project-verification-pair.review.v1"
	projectVerificationPairClaimDomain   = "cairn.workflow.offline-project-verification-pair.claim.v1"
	projectVerificationPairResultDomain  = "cairn.workflow.offline-project-verification-pair.result.v1"
	projectVerificationPairStateDomain   = "cairn.workflow.offline-project-verification-pair.state.v1"
	projectVerificationPairRecorded      = "results_recorded"
	projectVerificationPairArtifactLimit = 256 << 10
	projectVerificationPairCommitTimeout = 3 * time.Second
)

// ProjectVerificationPairProgram 供显式本地 App 调用方传入冻结程序身份，不暴露底层存储。
type ProjectVerificationPairProgram = workflow.ProjectVerificationPairProgramV1

// ProjectVerificationPairRequest 只指定原冻结任务计划、唯一领取身份和明确程序档位。
type ProjectVerificationPairRequest struct {
	TaskID      TaskID                         `json:"task_id"`
	Anchor      TaskPlanReviewAnchor           `json:"anchor"`
	LaunchID    string                         `json:"launch_id"`
	Program     ProjectVerificationPairProgram `json:"program"`
	FilePaths   []string                       `json:"file_paths"`
	CriterionID string                         `json:"criterion_id"`
	LocalBase   string                         `json:"local_base,omitempty"`
}

// ProjectVerificationPairAsk 保存原策略计算的独立检查请求，不是审批决定。
type ProjectVerificationPairAsk struct {
	CommandID   string `json:"command_id"`
	Fingerprint string `json:"fingerprint"`
	RuleID      string `json:"rule_id"`
	Effect      string `json:"effect"`
}

// ProjectVerificationPairPreview 列出完全冻结的只读投影、两份命令及其原审批指纹。
type ProjectVerificationPairPreview struct {
	Version      int                                    `json:"version"`
	Plan         workflow.ProjectVerificationPairPlanV1 `json:"plan"`
	Anchor       TaskPlanReviewAnchor                   `json:"anchor"`
	Definition   WorkflowDefinitionRef                  `json:"definition"`
	PlanDigest   string                                 `json:"plan_digest"`
	Approvals    [2]ProjectVerificationPairAsk          `json:"approvals"`
	ReviewDigest string                                 `json:"review_digest"`
	ReviewOnly   bool                                   `json:"review_only"`
}

// ProjectVerificationPairApproval 必须明确确认同一审阅及按原顺序的两个指纹。
type ProjectVerificationPairApproval struct {
	ReviewDigest string    `json:"review_digest"`
	PlanDigest   string    `json:"plan_digest"`
	Fingerprints [2]string `json:"fingerprints"`
}

// ProjectVerificationPairClaim 是两个 Worker 共用的唯一持久领取；结果未知不重领。
type ProjectVerificationPairClaim struct {
	Version          int                           `json:"version"`
	LaunchID         string                        `json:"launch_id"`
	WorkspaceHash    string                        `json:"workspace_hash"`
	StateScopeHash   string                        `json:"state_scope_hash"`
	PlanDigest       string                        `json:"plan_digest"`
	TaskID           string                        `json:"task_id"`
	TaskRevision     uint64                        `json:"task_revision"`
	AcceptanceDigest string                        `json:"acceptance_digest"`
	PlanRef          contract.Ref                  `json:"plan_ref"`
	Anchor           TaskPlanReviewAnchor          `json:"anchor"`
	Definition       WorkflowDefinitionRef         `json:"definition"`
	Approvals        [2]ProjectVerificationPairAsk `json:"approvals"`
	ReviewDigest     string                        `json:"review_digest"`
	StartedAt        time.Time                     `json:"started_at"`
}

// ProjectVerificationPairCommandResult 绑定一次独立程序的真实退出、输出制品和原领取。
type ProjectVerificationPairCommandResult struct {
	Version             int                                        `json:"version"`
	LaunchID            string                                     `json:"launch_id"`
	WorkspaceHash       string                                     `json:"workspace_hash"`
	StateScopeHash      string                                     `json:"state_scope_hash"`
	PlanDigest          string                                     `json:"plan_digest"`
	ClaimDigest         string                                     `json:"claim_digest"`
	CommandIndex        int                                        `json:"command_index"`
	CommandID           string                                     `json:"command_id"`
	ApprovalFingerprint string                                     `json:"approval_fingerprint"`
	Receipt             tools.ProjectedProgramPairCommandReceiptV1 `json:"receipt"`
	OutputRef           contract.Ref                               `json:"output_ref"`
}

// ProjectVerificationPairTerminal 只记录两个各自可核终态和实际清理；不宣告任务通过。
type ProjectVerificationPairTerminal struct {
	Version          int             `json:"version"`
	LaunchID         string          `json:"launch_id"`
	WorkspaceHash    string          `json:"workspace_hash"`
	StateScopeHash   string          `json:"state_scope_hash"`
	PlanDigest       string          `json:"plan_digest"`
	ClaimDigest      string          `json:"claim_digest"`
	ClaimRef         contract.Ref    `json:"claim_ref"`
	ResultRefs       [2]contract.Ref `json:"result_refs"`
	StartedAt        time.Time       `json:"started_at"`
	FinishedAt       time.Time       `json:"finished_at"`
	CleanupConfirmed bool            `json:"cleanup_confirmed"`
	State            string          `json:"state"`
}

// ProjectVerificationPairRun 保留领取身份；失败或未知可能只有领取而没有终态。
type ProjectVerificationPairRun struct {
	Claim       ProjectVerificationPairClaim     `json:"claim"`
	ClaimDigest string                           `json:"claim_digest"`
	ClaimRef    contract.Ref                     `json:"claim_ref"`
	Terminal    *ProjectVerificationPairTerminal `json:"terminal,omitempty"`
}

// projectVerificationPairPrivateDir 核对已存在私有规范目录，不修正调用者权限。
func projectVerificationPairPrivateDir(path string) (os.FileInfo, error) {
	info, err := os.Lstat(path)
	canonical, resolveErr := filepath.EvalSymlinks(path)
	if err != nil || resolveErr != nil || canonical != path || !info.IsDir() || info.Mode().Perm() != 0700 || info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
		return nil, ErrTaskConflict
	}
	owner, ok := info.Sys().(*syscall.Stat_t)
	if !ok || owner.Uid != uint32(os.Geteuid()) {
		return nil, ErrTaskConflict
	}
	return info, nil
}

// projectVerificationPairScope 拒绝默认工作区、状态目录、附带可选策略及非原审批档位。
func projectVerificationPairScope(input TaskScope) (scope TaskScope, hash, stateScopeHash string, err error) {
	cfg := input.Config
	if !filepath.IsAbs(input.Workspace) || filepath.Clean(input.Workspace) != input.Workspace ||
		!filepath.IsAbs(input.StateDir) || filepath.Clean(input.StateDir) != input.StateDir ||
		config.Validate(cfg) != nil || cfg.Policy.Exec != "ask" || cfg.Sandbox.Backend != string(tools.ExecBackendDocker) ||
		len(cfg.Hooks) != 0 || cfg.MCP != nil || cfg.Skills != nil || cfg.Telemetry.Enabled || cfg.Tools != (config.ToolsConfig{}) ||
		cfg.Context.TaskHandoff != nil || len(cfg.Verification.VolatilePaths) != 0 || cfg.Verification.AutoAfterPatch {
		return TaskScope{}, "", "", ErrTaskTransition
	}
	scope, hash, err = input.resolve()
	if err != nil || scope.Workspace != input.Workspace || scope.StateDir != input.StateDir ||
		requireIsolatedVerificationState(scope.Workspace, scope.StateDir) != nil {
		return TaskScope{}, "", "", ErrTaskConflict
	}
	rel, err := filepath.Rel(scope.StateDir, scope.Workspace)
	if err != nil || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))) {
		return TaskScope{}, "", "", ErrTaskConflict
	}
	info, err := projectVerificationPairPrivateDir(scope.StateDir)
	if err != nil {
		return TaskScope{}, "", "", err
	}
	for _, dir := range []string{filepath.Join(scope.StateDir, "workspaces"), filepath.Dir(scope.databasePath(hash))} {
		if _, err := projectVerificationPairPrivateDir(dir); err != nil {
			return TaskScope{}, "", "", err
		}
	}
	identity, ok := info.Sys().(*syscall.Stat_t)
	if !ok || identity.Ino == 0 {
		return TaskScope{}, "", "", ErrTaskConflict
	}
	stateScopeHash, err = canonicaljson.Fingerprint(projectVerificationPairStateDomain, struct {
		Path   string `json:"path"`
		Device uint64 `json:"device"`
		Inode  uint64 `json:"inode"`
	}{scope.StateDir, uint64(identity.Dev), uint64(identity.Ino)})
	return scope, hash, stateScopeHash, err
}

// projectVerificationPairCommands 从原配置的冻结检查生成恰好两份完整规范参数。
func projectVerificationPairCommands(cfg config.Config) ([]contract.VerificationCommandSpec, error) {
	if len(cfg.Verification.Commands) != workflow.ProjectVerificationPairMaxCommandsV1 {
		return nil, ErrTaskTransition
	}
	commands, err := verificationCommands(cfg.Verification)
	if err != nil {
		return nil, ErrTaskConflict
	}
	specs := make([]contract.VerificationCommandSpec, len(commands))
	for i, command := range commands {
		original := cfg.Verification.Commands[i]
		if original.ID == "" || original.ID != command.ID || original.CWD != "." || len(original.Env) != 0 {
			return nil, ErrTaskConflict
		}
		args, err := contract.ParseExecArguments(command.Arguments)
		if err != nil || len(args.Env) != 0 || len(args.EnvRefs) != 0 {
			return nil, ErrTaskConflict
		}
		args.Env = nil
		args.EnvRefs = nil
		body, err := canonicaljson.Marshal(args)
		if err != nil {
			return nil, ErrTaskConflict
		}
		specs[i] = contract.VerificationCommandSpec{ID: command.ID, Arguments: body}
		if _, err := workflow.ProjectVerificationPairCommandArgumentsV1(specs[i]); err != nil {
			return nil, err
		}
	}
	if specs[0].ID == specs[1].ID {
		return nil, ErrTaskConflict
	}
	return specs, nil
}

// projectVerificationPairBaseline 无损转换已保存计划中的原 Git 基线。
func projectVerificationPairBaseline(b workflow.ProjectedPlanBaseline) tools.ProjectedGitBaseline {
	return tools.ProjectedGitBaseline{Base: b.Base, Tree: b.Tree, Observation: b.Observation, Files: b.Files, Bytes: b.Bytes, Projection: b.Projection, Omitted: b.Omitted, ProtectedDigest: b.ProtectedDigest}
}

// ValidateProjectVerificationPairFilePaths 只核显式有界 POSIX 路径清单的规范形状；不是文件可读权限。
func ValidateProjectVerificationPairFilePaths(paths []string) error {
	const maxPaths, maxPathBytes, maxSegments = 64, 1024, 32
	if len(paths) == 0 || len(paths) > maxPaths {
		return ErrTaskConflict
	}
	folded := make(map[string]bool, len(paths))
	for i, name := range paths {
		key := strings.ToLower(name)
		if name == "" || !utf8.ValidString(name) || len(name) > maxPathBytes || strings.TrimSpace(name) != name ||
			path.IsAbs(name) || path.Clean(name) != name || name == "." || name == ".." || strings.HasPrefix(name, "../") ||
			strings.ContainsAny(name, "\\:") || strings.ContainsFunc(name, unicode.IsControl) || strings.Count(name, "/") >= maxSegments ||
			folded[key] || (i > 0 && paths[i-1] >= name) {
			return ErrTaskConflict
		}
		folded[key] = true
	}
	return nil
}

// projectVerificationPairFiles 重读完整冻结 Git 库存，仅返回显式选择的证据坐标；不裁剪进程读取范围。
func projectVerificationPairFiles(ctx context.Context, scope TaskScope, baseline workflow.ProjectedPlanBaseline, paths []string) ([]workflow.ProjectVerificationPairFileV1, error) {
	if err := ValidateProjectVerificationPairFilePaths(paths); err != nil {
		return nil, err
	}
	ws, _, err := workspaceFor(scope.Workspace, scope.Config)
	if err != nil {
		return nil, err
	}
	observed, err := tools.InspectProjectedProgramSourceFilesV1(ctx, ws.ObservationView(scope.Config.Verification.VolatilePaths), projectVerificationPairBaseline(baseline))
	if err != nil {
		return nil, err
	}
	return projectVerificationPairSelectFilePins(observed, paths)
}

// projectVerificationPairSelectFilePins 从已经完整核验的实际可见库存选出确切坐标，不猜测缺失文件。
func projectVerificationPairSelectFilePins(observed []tools.ProjectedProgramPairFileV1, paths []string) ([]workflow.ProjectVerificationPairFileV1, error) {
	if err := ValidateProjectVerificationPairFilePaths(paths); err != nil {
		return nil, err
	}
	inventory := make(map[string]tools.ProjectedProgramPairFileV1, len(observed))
	for _, f := range observed {
		if _, ok := inventory[f.Path]; ok {
			return nil, ErrStateCorrupt
		}
		inventory[f.Path] = f
	}
	files := make([]workflow.ProjectVerificationPairFileV1, len(paths))
	for i, name := range paths {
		f, ok := inventory[name]
		if !ok {
			return nil, ErrTaskConflict
		}
		files[i] = workflow.ProjectVerificationPairFileV1{Path: f.Path, SHA256: f.SHA256, Bytes: f.Bytes, Mode: f.Mode}
	}
	return files, nil
}

// projectVerificationPairPinPaths 保留原冻结证据文件的确切顺序供后续重读。
func projectVerificationPairPinPaths(pins []workflow.ProjectVerificationPairFileV1) []string {
	paths := make([]string, len(pins))
	for i, p := range pins {
		paths[i] = p.Path
	}
	return paths
}

// projectVerificationPairCriterion 只接受明确指定且精确绑定两个不同检查 ID 的原验收标准。
func projectVerificationPairCriterion(acceptance contract.AcceptanceContract, criterionID string, commands []contract.VerificationCommandSpec) error {
	if !contract.ValidAcceptanceIdentifier(criterionID) || len(commands) != 2 || commands[0].ID == commands[1].ID {
		return ErrTaskConflict
	}
	for _, criterion := range acceptance.Criteria {
		if criterion.ID != criterionID {
			continue
		}
		if len(criterion.Checks) == 2 && ((criterion.Checks[0] == commands[0].ID && criterion.Checks[1] == commands[1].ID) || (criterion.Checks[1] == commands[0].ID && criterion.Checks[0] == commands[1].ID)) {
			return nil
		}
		return ErrTaskConflict
	}
	return ErrTaskConflict
}

// projectVerificationPairProfile 将冻结程序和两份参数转换成 Runtime 明确隔离档位。
func projectVerificationPairProfile(p workflow.ProjectVerificationPairPlanV1) (tools.ProjectedProgramPairProfileV1, error) {
	fingerprint, err := contract.FingerprintVerificationCommands(p.Commands)
	if err != nil {
		return tools.ProjectedProgramPairProfileV1{}, err
	}
	program := p.Program
	return tools.ProjectedProgramPairProfileV1{
		ProjectedProgramProfile: tools.ProjectedProgramProfile{Backend: tools.ExecBackendDocker, ImageID: program.ImageID, MaxPIDs: program.MaxPIDs,
			UID: program.UID, GID: program.GID, Network: "none", PullPolicy: "never", ReadOnlyRoot: true, WorkspaceMode: "git-free-recursive-readonly", Fallback: "deny", CommandsFingerprint: fingerprint},
		DockerBinaryPath: program.DockerBinaryPath, DockerBinarySHA256: program.DockerBinarySHA256, DockerSocketPath: program.DockerSocketPath, DockerDaemonID: program.DockerDaemonID, DockerSocketDevice: program.DockerSocketDevice, DockerSocketInode: program.DockerSocketInode,
	}, nil
}

// projectVerificationPairSHA 对真实规范字节生成与制品一致的内容摘要。
func projectVerificationPairSHA(body []byte) string {
	return fmt.Sprintf("sha256:%x", sha256.Sum256(body))
}

// projectVerificationPairAsks 借用原验证策略和完整工作区观察，不为普通命令生成等价许可。
func projectVerificationPairAsks(scope TaskScope, hash string, plan workflow.ProjectVerificationPairPlanV1) ([2]ProjectVerificationPairAsk, error) {
	var asks [2]ProjectVerificationPairAsk
	if plan.Validate() != nil || plan.WorkspaceHash != hash || plan.Baseline.ConfigFingerprint != scope.Config.Fingerprint() ||
		plan.Program.ImageID != scope.Config.Sandbox.DockerImage || plan.Program.MaxPIDs != scope.Config.Sandbox.MaxPIDs {
		return asks, ErrTaskConflict
	}
	body, err := workflow.EncodeProjectVerificationPairPlanV1(plan)
	if err != nil {
		return asks, err
	}
	ws, actual, err := workspaceFor(scope.Workspace, scope.Config)
	if err != nil || actual != hash {
		return asks, ErrTaskConflict
	}
	gate, err := policy.New(scope.Config.Policy.Write, scope.Config.Policy.Exec, scope.Config.Policy.ProtectedPaths, tools.ApplyPatch{Workspace: ws})
	if err != nil {
		return asks, ErrTaskConflict
	}
	for i, spec := range plan.Commands {
		d, err := gate.DecideVerificationWithObservation(spec.Arguments, projectVerificationPairSHA(body), i, plan.Baseline.ConfigFingerprint, plan.Baseline.Observation)
		if err != nil || d.Effect != policy.Ask || d.RuleID != "verification_process_execution" || !validIssueDigest(d.Fingerprint) || d.WorkspaceObservation != plan.Baseline.Observation {
			return asks, ErrTaskTransition
		}
		asks[i] = ProjectVerificationPairAsk{CommandID: spec.ID, Fingerprint: d.Fingerprint, RuleID: d.RuleID, Effect: string(d.Effect)}
	}
	if asks[0].Fingerprint == asks[1].Fingerprint {
		return asks, ErrTaskConflict
	}
	return asks, nil
}

// projectVerificationPairReviewDigest 绑定整个独立审阅及有序审批指纹，不把自摘要作为输入。
func projectVerificationPairReviewDigest(preview ProjectVerificationPairPreview) (string, error) {
	preview.ReviewDigest = ""
	return canonicaljson.Fingerprint(projectVerificationPairReviewDomain, preview)
}

// projectVerificationPairApprovalMatches 只接受完整且有序的明确审批选择。
func projectVerificationPairApprovalMatches(preview ProjectVerificationPairPreview, approval ProjectVerificationPairApproval) bool {
	return preview.ReviewOnly && validIssueDigest(preview.PlanDigest) && validIssueDigest(preview.ReviewDigest) &&
		validIssueDigest(preview.Approvals[0].Fingerprint) && validIssueDigest(preview.Approvals[1].Fingerprint) &&
		preview.Approvals[0].Fingerprint != preview.Approvals[1].Fingerprint && preview.Approvals[0].Effect == "ask" && preview.Approvals[1].Effect == "ask" &&
		approval.ReviewDigest == preview.ReviewDigest && approval.PlanDigest == preview.PlanDigest &&
		approval.Fingerprints == [2]string{preview.Approvals[0].Fingerprint, preview.Approvals[1].Fingerprint}
}

// projectVerificationPairView 拥有独立可见副本和临时父目录；未知容器保留对应副本。
type projectVerificationPairView struct {
	view       *tools.ProjectedRunView
	parent     string
	parentInfo os.FileInfo
}

// projectVerificationPairCloseView 只清理所持身份和空父目录，不递归删除任意路径。
func (v *projectVerificationPairView) close() error {
	if v.parent == "" {
		return nil
	}
	parent, info, view := v.parent, v.parentInfo, v.view
	v.parent, v.parentInfo, v.view = "", nil, nil
	actual, err := os.Lstat(parent)
	if err != nil || !os.SameFile(info, actual) {
		return ErrStateCorrupt
	}
	if view != nil {
		if err := view.Close(); err != nil {
			return ErrStateCorrupt
		}
	}
	actual, err = os.Lstat(parent)
	if err != nil || !os.SameFile(info, actual) {
		return ErrStateCorrupt
	}
	if err := os.Remove(parent); err != nil {
		return ErrStateCorrupt
	}
	return nil
}

// projectVerificationPairNewView 在固定系统临时根创建单独副本并实测可见库存。
func projectVerificationPairNewView(ctx context.Context, ws tools.Workspace, baseline tools.ProjectedGitBaseline, paths []string) (result projectVerificationPairView, files []workflow.ProjectVerificationPairFileV1, err error) {
	parent, err := os.MkdirTemp("/tmp", "cairn-project-verification-pair-")
	if err != nil {
		return result, nil, err
	}
	info, statErr := os.Lstat(parent)
	if statErr != nil {
		return result, nil, ErrStateCorrupt
	}
	result = projectVerificationPairView{parent: parent, parentInfo: info}
	defer func() {
		if err != nil {
			err = errors.Join(err, result.close())
		}
	}()
	result.view, err = ws.MaterializeProjectedRunView(ctx, parent, baseline)
	if err != nil {
		return result, nil, err
	}
	observed, err := tools.InspectProjectedProgramPairFilesV1(ctx, result.view, baseline)
	if err != nil {
		return result, nil, err
	}
	files, err = projectVerificationPairSelectFilePins(observed, paths)
	return result, files, err
}

// projectVerificationPairPrepare 在原锁内重读冷任务与已保存计划，准备独立投影，不执行程序。
func (service Service) projectVerificationPairPrepare(ctx context.Context, scope TaskScope, hash, stateHash string, req ProjectVerificationPairRequest, count int) (preview ProjectVerificationPairPreview, views []projectVerificationPairView, err error) {
	if !workflow.DefinitionID(req.LaunchID).Valid() || req.TaskID == "" || req.Anchor.TaskRevision == 0 || req.Anchor.DefinitionRevision == 0 ||
		!validIssueDigest(req.Anchor.Digest) || !contract.ValidAcceptanceIdentifier(req.CriterionID) || ValidateProjectVerificationPairFilePaths(req.FilePaths) != nil || (count != 0 && count != 2) {
		return preview, nil, ErrTaskConflict
	}
	ready, current, err := readProjectVerificationPairPlan(ctx, scope, req.TaskID, req.Anchor, req.LocalBase)
	if err != nil {
		return preview, nil, err
	}
	if current.State != task.Active || ready.ProjectedBaseline == nil || ready.Definition.Validate() != nil || ready.ProjectedBaseline.ConfigFingerprint != scope.Config.Fingerprint() ||
		req.Program.ImageID != scope.Config.Sandbox.DockerImage || req.Program.MaxPIDs != scope.Config.Sandbox.MaxPIDs {
		return preview, nil, ErrTaskTransition
	}
	acceptance, ok, err := current.Definition.Contract()
	if err != nil || !ok {
		return preview, nil, ErrTaskConflict
	}
	commands, err := projectVerificationPairCommands(scope.Config)
	if err != nil {
		return preview, nil, err
	}
	if err := projectVerificationPairCriterion(acceptance, req.CriterionID, commands); err != nil {
		return preview, nil, err
	}
	ws, actual, err := workspaceFor(scope.Workspace, scope.Config)
	if err != nil || actual != hash {
		return preview, nil, ErrTaskConflict
	}
	ws = ws.ObservationView(scope.Config.Verification.VolatilePaths)
	baseline := projectVerificationPairBaseline(*ready.ProjectedBaseline)
	views = make([]projectVerificationPairView, 0, count)
	defer func() {
		if err != nil {
			for i := range views {
				err = errors.Join(err, views[i].close())
			}
		}
	}()
	files, err := projectVerificationPairFiles(ctx, scope, *ready.ProjectedBaseline, req.FilePaths)
	if err != nil {
		return preview, views, err
	}
	for i := 0; i < count; i++ {
		view, observed, viewErr := projectVerificationPairNewView(ctx, ws, baseline, req.FilePaths)
		if viewErr != nil {
			return preview, views, viewErr
		}
		views = append(views, view)
		if !reflect.DeepEqual(files, observed) {
			return preview, views, ErrTaskConflict
		}
	}
	if count == 2 {
		a, e1 := os.Stat(views[0].view.Path())
		b, e2 := os.Stat(views[1].view.Path())
		if e1 != nil || e2 != nil || os.SameFile(a, b) {
			return preview, views, ErrTaskConflict
		}
	}
	mode := workflow.ProjectVerificationPairModeV1
	if req.LocalBase != "" {
		mode = workflow.ProjectVerificationPairLocalModeV1
	}
	plan := workflow.ProjectVerificationPairPlanV1{Version: workflow.ProjectVerificationPairVersionV1, Mode: mode, LaunchID: req.LaunchID,
		WorkspaceHash: hash, StateScopeHash: stateHash, TaskID: string(req.TaskID), TaskRevision: current.Revision, AcceptanceDigest: acceptance.Digest, CriterionID: req.CriterionID,
		ReadScope: workflow.ProjectVerificationPairReadScopeV1, Baseline: *ready.ProjectedBaseline, Program: req.Program, Commands: commands, Files: files, MaxCommands: workflow.ProjectVerificationPairMaxCommandsV1}
	planDigest, err := plan.Digest()
	if err != nil {
		return preview, views, err
	}
	profile, err := projectVerificationPairProfile(plan)
	if err != nil {
		return preview, views, err
	}
	if err := tools.ValidateProjectedProgramPairProfileV1(profile, profile, commands); err != nil {
		return preview, views, err
	}
	asks, err := projectVerificationPairAsks(scope, hash, plan)
	if err != nil {
		return preview, views, err
	}
	last, taskNow, err := readProjectVerificationPairPlan(ctx, scope, req.TaskID, req.Anchor, req.LocalBase)
	if err != nil || !reflect.DeepEqual(last, ready) || !reflect.DeepEqual(taskNow.Task, current.Task) {
		return preview, views, ErrTaskConflict
	}
	preview = ProjectVerificationPairPreview{Version: 1, Plan: plan, Anchor: req.Anchor, Definition: ready.Definition, PlanDigest: planDigest, Approvals: asks, ReviewOnly: true}
	preview.ReviewDigest, err = projectVerificationPairReviewDigest(preview)
	return preview, views, err
}

// PreviewWorkflowProjectVerificationPair 只复核原冻结 Git 库存与审批指纹，不物化、不创建领取。
func (service Service) PreviewWorkflowProjectVerificationPair(ctx context.Context, input TaskScope, req ProjectVerificationPairRequest) (preview ProjectVerificationPairPreview, err error) {
	scope, hash, stateHash, err := projectVerificationPairScope(input)
	if err != nil {
		return preview, err
	}
	lease, err := lock.AcquireExisting(workspaceLockPath(scope.StateDir, hash))
	if err != nil {
		return preview, err
	}
	defer func() {
		if e := lease.Release(); e != nil {
			preview = ProjectVerificationPairPreview{}
			err = errors.Join(err, e)
		}
	}()
	preview, views, err := service.projectVerificationPairPrepare(ctx, scope, hash, stateHash, req, 0)
	if err != nil {
		return ProjectVerificationPairPreview{}, err
	}
	for i := range views {
		if e := views[i].close(); e != nil {
			return ProjectVerificationPairPreview{}, e
		}
	}
	return preview, ctx.Err()
}

// projectVerificationPairArtifactRoot 独立于普通 Run 制品和续推回执的目录。
func projectVerificationPairArtifactRoot(scope TaskScope, hash string) string {
	return filepath.Join(filepath.Dir(scope.databasePath(hash)), "project-verification-pair-artifacts")
}

// projectVerificationPairPrivateFile 拒绝非本用户普通单链接文件及不安全权限。
func projectVerificationPairPrivateFile(path string) (os.FileInfo, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	canonical, err := filepath.EvalSymlinks(path)
	if err != nil || canonical != path || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		return nil, ErrStateCorrupt
	}
	owner, ok := info.Sys().(*syscall.Stat_t)
	if !ok || owner.Uid != uint32(os.Geteuid()) || owner.Nlink != 1 {
		return nil, ErrStateCorrupt
	}
	return info, nil
}

// openProjectVerificationPairStore 复用现有同步持久 InsertOnce，不允许只读创建历史。
func openProjectVerificationPairStore(ctx context.Context, scope TaskScope, hash string, readOnly bool) (*workflowsqlite.ScheduleContinuationStore, error) {
	dir := filepath.Dir(scope.databasePath(hash))
	if _, err := projectVerificationPairPrivateDir(dir); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "project-verification-pair.db")
	// 不自动恢复含未确认 SQLite 边车的历史；只允许现有完整持久库。
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if _, err := os.Lstat(path + suffix); !errors.Is(err, os.ErrNotExist) {
			return nil, ErrStateCorrupt
		}
	}
	if !readOnly {
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0600)
		if err == nil {
			if closeErr := f.Close(); closeErr != nil {
				return nil, closeErr
			}
		} else if !errors.Is(err, os.ErrExist) {
			return nil, err
		}
	}
	before, err := projectVerificationPairPrivateFile(path)
	if err != nil {
		return nil, err
	}
	store, err := workflowsqlite.OpenScheduleContinuationStore(ctx, path, readOnly)
	if err != nil {
		return nil, err
	}
	after, err := projectVerificationPairPrivateFile(path)
	if err != nil || !os.SameFile(before, after) {
		_ = store.Close()
		return nil, ErrStateCorrupt
	}
	return store, nil
}

// projectVerificationPairLaunchAvailable 仅已核的不存在可继续，不为旧领取或孤立终态再写制品。
func projectVerificationPairLaunchAvailable(ctx context.Context, store *workflowsqlite.ScheduleContinuationStore, scope TaskScope, hash, stateHash, launchID string) error {
	return projectVerificationPairReservationsAvailable(ctx, store, scope, hash, stateHash, launchID)
}

// projectVerificationPairCheckNewLaunch 冷查现有专属库，缺失才允许准备新领取；不创建库。
func projectVerificationPairCheckNewLaunch(ctx context.Context, scope TaskScope, hash, stateHash, launchID string) (err error) {
	if !workflow.DefinitionID(launchID).Valid() {
		return ErrTaskConflict
	}
	store, err := openProjectVerificationPairStore(ctx, scope, hash, true)
	if errors.Is(err, os.ErrNotExist) {
		// 缺失的索引不能替残留制品证明从未领取；包括空目录或链接在内一律停止。
		for _, path := range []string{filepath.Join(filepath.Dir(scope.databasePath(hash)), "project-verification-pair.db"), projectVerificationPairArtifactRoot(scope, hash)} {
			if _, statErr := os.Lstat(path); !errors.Is(statErr, os.ErrNotExist) {
				return ErrTaskUnverified
			}
		}
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, store.Close()) }()
	return projectVerificationPairLaunchAvailable(ctx, store, scope, hash, stateHash, launchID)
}

// projectVerificationPairArtifactPath 只使用已经校验的内容摘要，不接受任意制品路径。
func projectVerificationPairArtifactPath(scope TaskScope, hash, digest string) string {
	sum := strings.TrimPrefix(digest, "sha256:")
	return filepath.Join(projectVerificationPairArtifactRoot(scope, hash), "sha256", sum[:2], sum)
}

// readProjectVerificationPairArtifact 只读有界实体，比较原始引用、文件和内容摘要。
func readProjectVerificationPairArtifact(scope TaskScope, hash string, ref contract.Ref, maximum int64) ([]byte, error) {
	if !validIssueDigest(ref.SHA256) || ref.Bytes < 0 || ref.Bytes > maximum || maximum <= 0 || maximum > projectVerificationPairArtifactLimit ||
		(ref.MediaType != "application/json" && ref.MediaType != "application/octet-stream") || ref.TruncatedPreview != "" {
		return nil, ErrStateCorrupt
	}
	path := projectVerificationPairArtifactPath(scope, hash, ref.SHA256)
	for _, dir := range []string{projectVerificationPairArtifactRoot(scope, hash), filepath.Join(projectVerificationPairArtifactRoot(scope, hash), "sha256"), filepath.Dir(path)} {
		if _, err := projectVerificationPairPrivateDir(dir); err != nil {
			return nil, err
		}
	}
	before, err := projectVerificationPairPrivateFile(path)
	if err != nil || before.Size() != ref.Bytes {
		return nil, ErrStateCorrupt
	}
	store := artifact.Store{Root: projectVerificationPairArtifactRoot(scope, hash)}
	body, err := store.OpenBounded(ref, maximum)
	after, statErr := projectVerificationPairPrivateFile(path)
	if err != nil || statErr != nil || !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) || int64(len(body)) != ref.Bytes {
		return nil, ErrStateCorrupt
	}
	return body, nil
}

// putProjectVerificationPairArtifact 仅保存脱敏后仍精确相同的字节，不保留泄露内容或猜测输出。
func putProjectVerificationPairArtifact(scope TaskScope, hash string, body []byte, media string) (contract.Ref, error) {
	if len(body) > projectVerificationPairArtifactLimit || (media != "application/json" && media != "application/octet-stream") {
		return contract.Ref{}, ErrStateCorrupt
	}
	redacted := contract.Redact(body)
	if media == "application/json" {
		redacted = contract.RedactJSON(body)
	}
	if !bytes.Equal(body, redacted) {
		return contract.Ref{}, ErrTaskConflict
	}
	digest := projectVerificationPairSHA(body)
	if _, err := projectVerificationPairPrivateDir(filepath.Dir(scope.databasePath(hash))); err != nil {
		return contract.Ref{}, err
	}
	path := projectVerificationPairArtifactPath(scope, hash, digest)
	for _, dir := range []string{projectVerificationPairArtifactRoot(scope, hash), filepath.Join(projectVerificationPairArtifactRoot(scope, hash), "sha256"), filepath.Dir(path)} {
		if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return contract.Ref{}, err
		}
		if _, err := projectVerificationPairPrivateDir(dir); err != nil {
			return contract.Ref{}, err
		}
	}
	if _, err := projectVerificationPairPrivateFile(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return contract.Ref{}, err
	}
	store := artifact.Store{Root: projectVerificationPairArtifactRoot(scope, hash), PreviewSize: 1, MaxBytes: projectVerificationPairArtifactLimit}
	ref, err := store.Put(body, media)
	if err != nil {
		return contract.Ref{}, err
	}
	ref.TruncatedPreview = ""
	if ref.SHA256 != digest || ref.MediaType != media || ref.Bytes != int64(len(body)) {
		return contract.Ref{}, ErrStateCorrupt
	}
	actual, err := readProjectVerificationPairArtifact(scope, hash, ref, projectVerificationPairArtifactLimit)
	if err != nil || !bytes.Equal(actual, body) {
		return contract.Ref{}, ErrStateCorrupt
	}
	return ref, nil
}

// projectVerificationPairInsertOnce 冷读确证唯一完整记录后才允许调用方继续。
func projectVerificationPairInsertOnce(ctx context.Context, store *workflowsqlite.ScheduleContinuationStore, key, domain string, bodyValue any, at time.Time) (string, error) {
	body, err := canonicaljson.Marshal(bodyValue)
	if err != nil {
		return "", err
	}
	digest, err := canonicaljson.Fingerprint(domain, bodyValue)
	if err != nil {
		return "", err
	}
	record := workflowsqlite.ScheduleContinuationRecord{Body: body, Digest: digest, ConfirmedAt: at}
	if err := store.InsertOnce(ctx, key, record); err != nil {
		return "", err
	}
	actual, err := store.Read(ctx, key)
	if err != nil || actual.RevokedAt != nil || !actual.ConfirmedAt.Equal(at) || actual.Digest != digest || !bytes.Equal(actual.Body, body) {
		return "", ErrStateCorrupt
	}
	return digest, nil
}

// projectVerificationPairObserved 保存单个实际 Runtime 回执和短暂输出，不在日志记录正文。
type projectVerificationPairObserved struct {
	receipt tools.ProjectedProgramPairCommandReceiptV1
	output  []byte
}

// projectVerificationPairReceiptKnown 仅承认实际已启动、独立终态、层隔离及移除均被确认的完整结果。
func projectVerificationPairReceiptKnown(plan workflow.ProjectVerificationPairPlanV1, index int, observed projectVerificationPairObserved) bool {
	if index < 0 || index >= len(plan.Commands) {
		return false
	}
	r := observed.receipt
	cmd := plan.Commands[index]
	args, err := workflow.ProjectVerificationPairCommandArgumentsV1(cmd)
	return err == nil && r.ID == cmd.ID && r.CommandIndex == index && r.ArgumentsSHA256 == projectVerificationPairSHA(cmd.Arguments) &&
		r.ImageID == plan.Program.ImageID && r.DaemonID == plan.Program.DockerDaemonID && validIssueDigest("sha256:"+r.ContainerID) &&
		r.Started && r.Terminal && r.ContainerRemoved && r.RuntimeVerified && r.MountVerified && !r.OutputCapped &&
		r.BeforeObservation == plan.Baseline.Observation && r.AfterObservation == plan.Baseline.Observation &&
		r.OutputBytes == int64(len(observed.output)) && len(observed.output) <= args.MaxOutputBytes && r.OutputSHA256 == projectVerificationPairSHA(observed.output) &&
		((r.Outcome == "completed" && r.ExitCode == 0) || (r.Outcome == "failed" && r.ExitCode > 0))
}

// RunWorkflowProjectVerificationPair 在原工作区租约内领取整个双检查，等待两次独立受限执行和清理。
// 不推进 Task、Workflow Gate 或提交，不自动重新领取；任何未确认状态保留原领取。
func (service Service) RunWorkflowProjectVerificationPair(ctx context.Context, input TaskScope, req ProjectVerificationPairRequest, approval ProjectVerificationPairApproval) (run ProjectVerificationPairRun, err error) {
	scope, hash, stateHash, err := projectVerificationPairScope(input)
	if err != nil {
		return run, err
	}
	lease, err := lock.AcquireExisting(workspaceLockPath(scope.StateDir, hash))
	if err != nil {
		return run, err
	}
	defer func() {
		if e := lease.Release(); e != nil {
			err = errors.Join(err, e)
		}
	}()
	if err := projectVerificationPairCheckNewLaunch(ctx, scope, hash, stateHash, req.LaunchID); err != nil {
		return run, err
	}
	reviewed, _, err := service.projectVerificationPairPrepare(ctx, scope, hash, stateHash, req, 0)
	if err != nil {
		return run, err
	}
	if !projectVerificationPairApprovalMatches(reviewed, approval) {
		return run, ErrTaskConflict
	}
	preview, views, err := service.projectVerificationPairPrepare(ctx, scope, hash, stateHash, req, 2)
	if err != nil {
		return run, err
	}
	keep := [2]bool{}
	defer func() {
		for i := range views {
			if !keep[i] {
				if e := views[i].close(); e != nil {
					err = errors.Join(err, e)
				}
			}
		}
	}()
	if !reflect.DeepEqual(reviewed, preview) || !projectVerificationPairApprovalMatches(preview, approval) {
		return run, ErrTaskConflict
	}
	if err := ctx.Err(); err != nil {
		return run, err
	}
	plan := preview.Plan
	body, err := workflow.EncodeProjectVerificationPairPlanV1(plan)
	if err != nil {
		return run, err
	}
	profile, err := projectVerificationPairProfile(plan)
	if err != nil {
		return run, err
	}
	if plan.Mode == workflow.ProjectVerificationPairLocalModeV1 {
		// 本地新模式先核实际运行档位，已知二进制、端点或镜像错误不产生领取。
		// 物化视图保存规范父目录；macOS /tmp 别名仍须与原私有目录身份相同。
		if len(views) != 2 || views[0].view == nil || views[0].parentInfo == nil {
			return run, ErrStateCorrupt
		}
		parent := filepath.Dir(views[0].view.Path())
		info, err := projectVerificationPairPrivateDir(parent)
		if err != nil || !os.SameFile(views[0].parentInfo, info) {
			return run, ErrStateCorrupt
		}
		if err := tools.CheckProjectedProgramRuntimeV1(ctx, parent, profile, profile, plan.Commands); err != nil {
			return run, err
		}
	}
	store, err := openProjectVerificationPairStore(ctx, scope, hash, false)
	if err != nil {
		return run, err
	}
	defer func() {
		if e := store.Close(); e != nil {
			err = errors.Join(err, e)
		}
	}()
	if err := projectVerificationPairLaunchAvailable(ctx, store, scope, hash, stateHash, req.LaunchID); err != nil {
		return run, err
	}
	planRef, err := putProjectVerificationPairArtifact(scope, hash, body, "application/json")
	if err != nil {
		return run, err
	}
	claim := ProjectVerificationPairClaim{Version: 1, LaunchID: plan.LaunchID, WorkspaceHash: hash, StateScopeHash: stateHash, PlanDigest: preview.PlanDigest,
		TaskID: plan.TaskID, TaskRevision: plan.TaskRevision, AcceptanceDigest: plan.AcceptanceDigest, PlanRef: planRef, Anchor: preview.Anchor, Definition: preview.Definition,
		Approvals: preview.Approvals, ReviewDigest: preview.ReviewDigest, StartedAt: time.Now().UTC()}
	claimBody, err := canonicaljson.Marshal(claim)
	if err != nil {
		return run, err
	}
	claimRef, err := putProjectVerificationPairArtifact(scope, hash, claimBody, "application/json")
	if err != nil {
		return run, err
	}
	// 两份完整投影与原审批复核必须先于全波唯一持久领取。
	_, nowHash, nowState, err := projectVerificationPairScope(scope)
	if err != nil || nowHash != hash || nowState != stateHash {
		return run, ErrTaskConflict
	}
	asks, err := projectVerificationPairAsks(scope, hash, plan)
	if err != nil || asks != preview.Approvals {
		return run, ErrTaskConflict
	}
	readyBefore, taskBefore, err := readProjectVerificationPairPlan(ctx, scope, req.TaskID, req.Anchor, req.LocalBase)
	if err != nil || readyBefore.Definition != preview.Definition || readyBefore.ProjectedBaseline == nil ||
		*readyBefore.ProjectedBaseline != plan.Baseline || taskBefore.State != task.Active ||
		taskBefore.Revision != plan.TaskRevision || taskBefore.Definition.AcceptanceDigest != plan.AcceptanceDigest {
		return run, ErrTaskConflict
	}
	acceptanceBefore, found, err := taskBefore.Definition.Contract()
	if err != nil || !found || projectVerificationPairCriterion(acceptanceBefore, plan.CriterionID, plan.Commands) != nil {
		return run, ErrTaskConflict
	}
	filesBefore, err := projectVerificationPairFiles(ctx, scope, plan.Baseline, projectVerificationPairPinPaths(plan.Files))
	if err != nil || !reflect.DeepEqual(filesBefore, plan.Files) {
		return run, ErrTaskConflict
	}
	if err := ctx.Err(); err != nil {
		return run, err
	}
	claimDigest, err := projectVerificationPairInsertOnce(ctx, store, "start:"+plan.LaunchID, projectVerificationPairClaimDomain, claim, claim.StartedAt)
	if err != nil {
		return run, fmt.Errorf("project verification pair claim not newly confirmed; never retry: %w", err)
	}
	run = ProjectVerificationPairRun{Claim: claim, ClaimDigest: claimDigest, ClaimRef: claimRef}
	tasks := make([]func(context.Context) (any, error), len(views))
	for i := range views {
		index := i
		tasks[i] = func(workerCtx context.Context) (any, error) {
			receipt, output, err := tools.RunProjectedProgramCommandV1(workerCtx, views[index].view, projectVerificationPairBaseline(plan.Baseline), profile, profile, plan.Commands, index)
			return projectVerificationPairObserved{receipt: receipt, output: output}, err
		}
	}
	// 真实两次受限执行都由 WorkerPool 等待；任何结果未知都不成为成功终态。
	rows := tools.NewWorkerPool(2).Run(ctx, tasks)
	var observations [2]projectVerificationPairObserved
	if len(rows) != 2 {
		keep = [2]bool{true, true}
		return run, ErrStateCorrupt
	}
	var unknown bool
	for i, row := range rows {
		observed, ok := row.Value.(projectVerificationPairObserved)
		if !ok || row.Index != i {
			unknown = true
			continue
		}
		observations[i] = observed
		if !observed.receipt.ContainerRemoved && (observed.receipt.Outcome != "not_started" || observed.receipt.ContainerID != "") {
			// 不清理仍可能被活容器挂载的副本。
			keep[i] = true
		}
		if row.Err != nil || !projectVerificationPairReceiptKnown(plan, i, observed) {
			unknown = true
		}
	}
	for i := range views {
		if keep[i] {
			unknown = true
			continue
		}
		if e := views[i].close(); e != nil {
			unknown = true
			err = errors.Join(err, e)
		}
	}
	if unknown || ctx.Err() != nil || len(rows) != 2 || observations[0].receipt.ContainerID == observations[1].receipt.ContainerID {
		return run, errors.Join(err, ctx.Err(), fmt.Errorf("%w: project verification pair results unconfirmed; never retry", ErrStateCorrupt))
	}
	// 原控制工作区和任务仍与冻结计划一致，结果仅为历史证据。
	ready, current, err := readProjectVerificationPairPlan(ctx, scope, req.TaskID, req.Anchor, req.LocalBase)
	if err != nil || ready.Definition != preview.Definition || ready.ProjectedBaseline == nil || *ready.ProjectedBaseline != plan.Baseline ||
		current.Revision != plan.TaskRevision || current.Definition.AcceptanceDigest != plan.AcceptanceDigest {
		return run, ErrTaskConflict
	}
	acceptanceAfter, found, err := current.Definition.Contract()
	if err != nil || !found || projectVerificationPairCriterion(acceptanceAfter, plan.CriterionID, plan.Commands) != nil {
		return run, ErrTaskConflict
	}
	filesAfter, err := projectVerificationPairFiles(ctx, scope, plan.Baseline, projectVerificationPairPinPaths(plan.Files))
	if err != nil || !reflect.DeepEqual(filesAfter, plan.Files) {
		return run, ErrTaskConflict
	}
	_, nowHash, nowState, err = projectVerificationPairScope(scope)
	if err != nil || nowHash != hash || nowState != stateHash {
		return run, ErrTaskConflict
	}
	terminal := ProjectVerificationPairTerminal{Version: 1, LaunchID: plan.LaunchID, WorkspaceHash: hash, StateScopeHash: stateHash, PlanDigest: preview.PlanDigest,
		ClaimDigest: claimDigest, ClaimRef: claimRef, StartedAt: claim.StartedAt, FinishedAt: time.Now().UTC(), CleanupConfirmed: true, State: projectVerificationPairRecorded}
	for i, observed := range observations {
		outputRef, err := putProjectVerificationPairArtifact(scope, hash, observed.output, "application/octet-stream")
		if err != nil {
			return run, err
		}
		if outputRef.SHA256 != observed.receipt.OutputSHA256 || outputRef.Bytes != observed.receipt.OutputBytes {
			return run, ErrStateCorrupt
		}
		r := ProjectVerificationPairCommandResult{Version: 1, LaunchID: plan.LaunchID, WorkspaceHash: hash, StateScopeHash: stateHash, PlanDigest: preview.PlanDigest, ClaimDigest: claimDigest,
			CommandIndex: i, CommandID: plan.Commands[i].ID, ApprovalFingerprint: preview.Approvals[i].Fingerprint, Receipt: observed.receipt, OutputRef: outputRef}
		b, err := canonicaljson.Marshal(r)
		if err != nil {
			return run, err
		}
		terminal.ResultRefs[i], err = putProjectVerificationPairArtifact(scope, hash, b, "application/json")
		if err != nil {
			return run, err
		}
	}
	if terminal.ResultRefs[0] == terminal.ResultRefs[1] {
		return run, ErrStateCorrupt
	}
	commit, cancel := context.WithTimeout(context.WithoutCancel(ctx), projectVerificationPairCommitTimeout)
	defer cancel()
	if _, err := projectVerificationPairInsertOnce(commit, store, "result:"+plan.LaunchID, projectVerificationPairResultDomain, terminal, terminal.StartedAt); err != nil {
		return run, err
	}
	run.Terminal = &terminal
	return run, ctx.Err()
}
