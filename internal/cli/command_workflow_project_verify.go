//go:build darwin || linux

// [INPUT]: 单次显式阶段、规范 stdin 请求、已保存任务及原配置身份。
// [OUTPUT]: 双检查计划审阅、一次领取及结果回执，或独立冷读检查与未知状态摘要。
// [POS]: 不解析配置文件、凭据或环境，不授予任务完成、记忆写入或其它执行权。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/contract"
)

const (
	projectVerificationWireVersion      = 1
	projectVerificationInputLimit       = 128 << 10
	projectVerificationCommandMaxOutput = 256 << 10
	projectVerificationCommandMaxTime   = 10 * time.Minute
	projectVerificationLabel            = "workflow project-verify"
)

// projectVerificationEnvelope 只接收完整显式有效配置；不同阶段不能混用审批或冷查选择。
type projectVerificationEnvelope struct {
	Version           int                                       `json:"version"`
	Phase             string                                    `json:"phase"`
	Workspace         string                                    `json:"workspace"`
	StateDir          string                                    `json:"state_dir"`
	ConfigFingerprint string                                    `json:"config_fingerprint"`
	Config            config.Config                             `json:"configuration"`
	Request           *app.ProjectVerificationPairRequest       `json:"request,omitempty"`
	Approval          *app.ProjectVerificationPairApproval      `json:"approval,omitempty"`
	Review            *app.ProjectVerificationPairReviewRequest `json:"review,omitempty"`
	LocalCreate       *projectVerificationLocalCreate           `json:"local_create,omitempty"`
	LocalPlan         *projectVerificationLocalPlan             `json:"local_plan,omitempty"`
	LocalSavePlan     *projectVerificationLocalSave             `json:"local_save_plan,omitempty"`
	Status            *app.ProjectVerificationPairStatusRequest `json:"status,omitempty"`
}

// projectVerificationLocalCreate 只声明独立本地任务，不含 Issue、Run、计划或审批。
type projectVerificationLocalCreate struct {
	LocalBase string                       `json:"local_base"`
	Goal      string                       `json:"goal"`
	Criterion contract.AcceptanceCriterion `json:"criterion"`
}

// projectVerificationLocalPlan 只按显式当前任务版本预览普通计划，不创建任务、不保存。
type projectVerificationLocalPlan struct {
	LocalBase                  string     `json:"local_base"`
	TaskID                     app.TaskID `json:"task_id"`
	TaskRevision               uint64     `json:"task_revision"`
	ExpectedDefinitionRevision uint64     `json:"expected_definition_revision"`
}

// projectVerificationLocalSave 仅保存上次明确审阅的同一普通计划，基线另行用于本地双检查。
type projectVerificationLocalSave struct {
	LocalBase                  string     `json:"local_base"`
	TaskID                     app.TaskID `json:"task_id"`
	TaskRevision               uint64     `json:"task_revision"`
	ExpectedDefinitionRevision uint64     `json:"expected_definition_revision"`
	PlanDigest                 string     `json:"plan_digest"`
}

// projectVerificationLocalTaskReceipt 留下独立准备事实，不授予真正的双检查或普通执行。
type projectVerificationLocalTaskReceipt struct {
	LocalBase          string   `json:"local_base"`
	ConfigFingerprint  string   `json:"config_fingerprint"`
	Task               app.Task `json:"task"`
	ExecutionAuthority bool     `json:"execution_authority"`
}

// projectVerificationLocalPlanReceipt 返回尚未保存的普通计划供用户审阅，不声称它已冻结 Git 基线。
type projectVerificationLocalPlanReceipt struct {
	LocalBase          string       `json:"local_base"`
	ConfigFingerprint  string       `json:"config_fingerprint"`
	Plan               app.TaskPlan `json:"plan"`
	ReviewOnly         bool         `json:"review_only"`
	ExecutionAuthority bool         `json:"execution_authority"`
}

// projectVerificationLocalSaveReceipt 返回已保存的普通定义，明确仍须另行审阅完整双检查。
type projectVerificationLocalSaveReceipt struct {
	LocalBase          string                   `json:"local_base"`
	ConfigFingerprint  string                   `json:"config_fingerprint"`
	TaskID             app.TaskID               `json:"task_id"`
	Anchor             app.TaskPlanReviewAnchor `json:"anchor"`
	Definition         app.WorkflowDefinition   `json:"definition"`
	ExecutionAuthority bool                     `json:"execution_authority"`
}

// projectVerificationText 拒绝控制字符及已知凭据形态，不回显原始值；不声称识别任意密钥。
func projectVerificationText(s string) bool {
	return s != "" && utf8.ValidString(s) && strings.TrimSpace(s) == s &&
		!strings.ContainsFunc(s, unicode.IsControl) && string(contract.Redact([]byte(s))) == s
}

// projectVerificationPath 只接收精确绝对目录拼写，实际目录身份仍由 App 检查。
func projectVerificationPath(s string) bool {
	return projectVerificationText(s) && filepath.IsAbs(s) && filepath.Clean(s) == s && s != string(filepath.Separator)
}

// projectVerificationDisjoint 不允许把显式状态根置于工作区内或反向包含，避免默认目录或相对解析。
func projectVerificationDisjoint(a, b string) bool {
	outside := func(root, target string) bool {
		rel, err := filepath.Rel(root, target)
		return err == nil && (rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)))
	}
	return outside(a, b) && outside(b, a)
}

// projectVerificationConfig 只校验调用者已提供的值，不执行 Load、Normalize、环境或文件展开。
func projectVerificationConfig(cfg config.Config, expected string) bool {
	if cfg.Profile != config.ProfileDefault && cfg.Profile != config.ProfileComplex ||
		cfg.Preset != config.PresetCoding && cfg.Preset != config.PresetBenchmark ||
		cfg.ActiveMode != "" || cfg.Modes != nil || cfg.Resolution != nil ||
		cfg.Prompt != (config.PromptConfig{}) || cfg.Provider.Use != "" || cfg.Provider.Presets != nil ||
		cfg.Provider.Capability != nil || cfg.Provider.Generation != nil ||
		cfg.Guard != nil || cfg.Context.TaskHandoff != nil || cfg.Context.DecisionCheckpoint != nil ||
		cfg.Context.AdaptiveProtectedPrefix || cfg.Tools != (config.ToolsConfig{}) ||
		cfg.MCP != nil || cfg.Skills != nil || cfg.Telemetry.Enabled || len(cfg.Hooks) != 0 ||
		cfg.Policy.Exec != "ask" || cfg.Policy.Write != "ask" && cfg.Policy.Write != "deny" ||
		cfg.Policy.Mode != "" && cfg.Policy.Mode != config.PermissionReview || len(cfg.Policy.EnvAllow) != 0 ||
		cfg.Sandbox.Backend != "docker" || !validCheckoutWorkflowDigest(cfg.Sandbox.DockerImage) ||
		cfg.Verification.AutoAfterPatch || len(cfg.Verification.VolatilePaths) != 0 || len(cfg.Verification.Commands) != 2 ||
		!projectVerificationText(cfg.Provider.BaseURL) || !projectVerificationText(cfg.Provider.Model) ||
		!projectVerificationText(cfg.Provider.APIKeyEnv) || !projectVerificationText(cfg.Provider.ID) {
		return false
	}
	// Validate 不解析协议默认值；Fingerprint 不能接收未知协议或未经选择的 Provider。
	switch cfg.Provider.Protocol {
	case config.ProtocolOpenAIChatCompletions, config.ProtocolAnthropicMessages, config.ProtocolOpenAIResponses, config.ProtocolGeminiGenerate:
	default:
		return false
	}
	if _, err := contract.BaseURLIdentityDigest(cfg.Provider.BaseURL); err != nil || config.Validate(cfg) != nil {
		return false
	}
	for _, list := range [][]string{cfg.Workspace.Ignore, cfg.Policy.ProtectedPaths} {
		for _, item := range list {
			if !projectVerificationText(item) {
				return false
			}
		}
	}
	for _, item := range cfg.Verification.Commands {
		timeout, err := time.ParseDuration(item.Timeout)
		if !contract.ValidAcceptanceIdentifier(item.ID) || item.CWD != "." || item.Env != nil ||
			len(item.Argv) == 0 || !projectVerificationPath(item.Argv[0]) ||
			err != nil || timeout <= 0 || timeout > projectVerificationCommandMaxTime ||
			item.MaxOutputBytes < 1 || item.MaxOutputBytes > projectVerificationCommandMaxOutput {
			return false
		}
		for _, arg := range item.Argv {
			if !projectVerificationText(arg) {
				return false
			}
			flag, _, _ := strings.Cut(arg, "=")
			if strings.HasPrefix(flag, "-") && contract.SensitiveKey(strings.TrimLeft(flag, "-")) {
				return false
			}
		}
	}
	return cfg.Verification.Commands[0].ID != cfg.Verification.Commands[1].ID &&
		validCheckoutWorkflowDigest(expected) && cfg.Fingerprint() == expected
}

// projectVerificationPhase 只识别七个独立阶段，未知阶段不读取 stdin。
func projectVerificationPhase(phase string) bool {
	return phase == "preview" || phase == "run" || phase == "review" || phase == "status" || phase == "local-create" || phase == "local-plan" || phase == "local-save-plan"
}

// projectVerificationLocalBase 只接受完整非零小写 Git SHA-1；不把 HEAD、空指针或缩写解释成基线。
func projectVerificationLocalBase(base string) bool {
	return validDeliveryOID(base) && strings.Trim(base, "0") != ""
}

// projectVerificationLocalTaskAnchor 只允许显式任务与修订；expected=0 必须在 JSON 中明确存在。
func projectVerificationLocalTaskAnchor(base string, id app.TaskID, revision, expected uint64) bool {
	return projectVerificationLocalBase(base) && projectVerificationText(string(id)) &&
		strings.HasPrefix(string(id), "task_") && len(id) > len("task_") && revision > 0 && expected < 1<<63-1
}

// projectVerificationLocalShape 对三条独立准备入口检查互斥输入与精准验收选择；App 在原锁内核对真实身份。
func projectVerificationLocalShape(e projectVerificationEnvelope) bool {
	if e.Request != nil || e.Approval != nil || e.Review != nil || e.Status != nil {
		return false
	}
	switch e.Phase {
	case "local-create":
		r := e.LocalCreate
		if r == nil || e.LocalPlan != nil || e.LocalSavePlan != nil || !projectVerificationLocalBase(r.LocalBase) ||
			!projectVerificationText(r.Goal) || len(r.Goal) > 8<<10 ||
			!contract.ValidAcceptanceIdentifier(r.Criterion.ID) || !projectVerificationText(r.Criterion.ID) ||
			!r.Criterion.Required || !projectVerificationText(r.Criterion.Statement) ||
			len(r.Criterion.Statement) > contract.MaxAcceptanceStatementBytes || len(r.Criterion.Checks) != 2 ||
			len(e.Config.Verification.Commands) != 2 {
			return false
		}
		a, b := e.Config.Verification.Commands[0].ID, e.Config.Verification.Commands[1].ID
		x, y := r.Criterion.Checks[0], r.Criterion.Checks[1]
		return a != b && ((x == a && y == b) || (x == b && y == a))
	case "local-plan":
		r := e.LocalPlan
		return e.LocalCreate == nil && e.LocalSavePlan == nil && r != nil &&
			projectVerificationLocalTaskAnchor(r.LocalBase, r.TaskID, r.TaskRevision, r.ExpectedDefinitionRevision)
	case "local-save-plan":
		r := e.LocalSavePlan
		return e.LocalCreate == nil && e.LocalPlan == nil && r != nil &&
			projectVerificationLocalTaskAnchor(r.LocalBase, r.TaskID, r.TaskRevision, r.ExpectedDefinitionRevision) &&
			validCheckoutWorkflowDigest(r.PlanDigest)
	}
	return false
}

// projectVerificationRequestShape 在任何 App 调用前核对任务和选择形状，App 再独立核对完整计划。
func projectVerificationRequestShape(e projectVerificationEnvelope) bool {
	if strings.HasPrefix(e.Phase, "local-") {
		return projectVerificationLocalShape(e)
	}
	if e.LocalCreate != nil || e.LocalPlan != nil || e.LocalSavePlan != nil {
		return false
	}
	if e.Phase == "status" {
		return e.Request == nil && e.Approval == nil && e.Review == nil && e.Status != nil &&
			projectVerificationText(e.Status.LaunchID) && validCheckoutWorkflowDigest(e.Status.ExpectedPlanDigest)
	}
	if e.Status != nil {
		return false
	}
	if e.Phase == "review" {
		return e.Request == nil && e.Approval == nil && e.Review != nil &&
			projectVerificationText(e.Review.LaunchID) && validCheckoutWorkflowDigest(e.Review.ExpectedPlanDigest) &&
			contract.ValidAcceptanceIdentifier(e.Review.CriterionID) && projectVerificationText(e.Review.CriterionID)
	}
	r := e.Request
	if r == nil || e.Review != nil || app.ValidateProjectVerificationPairFilePaths(r.FilePaths) != nil || !projectVerificationText(string(r.TaskID)) ||
		!strings.HasPrefix(string(r.TaskID), "task_") || !projectVerificationText(r.LaunchID) ||
		!contract.ValidAcceptanceIdentifier(r.CriterionID) || !projectVerificationText(r.CriterionID) ||
		(r.LocalBase != "" && !projectVerificationLocalBase(r.LocalBase)) ||
		r.Anchor.TaskRevision == 0 || r.Anchor.DefinitionRevision == 0 ||
		!validCheckoutWorkflowDigest(r.Anchor.Digest) || r.Program.ImageID != e.Config.Sandbox.DockerImage ||
		r.Program.MaxPIDs != e.Config.Sandbox.MaxPIDs || r.Program.UID == 0 || r.Program.GID == 0 ||
		!projectVerificationPath(r.Program.DockerBinaryPath) || !projectVerificationPath(r.Program.DockerSocketPath) ||
		r.Program.DockerBinaryPath == r.Program.DockerSocketPath ||
		!validCheckoutWorkflowDigest(r.Program.DockerBinarySHA256) || !projectVerificationText(r.Program.DockerDaemonID) ||
		r.Program.DockerSocketDevice == 0 || r.Program.DockerSocketInode == 0 {
		return false
	}
	if e.Phase == "preview" {
		return e.Approval == nil
	}
	a := e.Approval
	return e.Phase == "run" && a != nil && validCheckoutWorkflowDigest(a.PlanDigest) &&
		validCheckoutWorkflowDigest(a.ReviewDigest) && validCheckoutWorkflowDigest(a.Fingerprints[0]) &&
		validCheckoutWorkflowDigest(a.Fingerprints[1]) && a.Fingerprints[0] != a.Fingerprints[1]
}

// readProjectVerificationEnvelope 接受 Go typed JSON 的精确紧凑序列化（可有一个终止 LF），不接受别名、重复键、缺省字段或额外对象。
func readProjectVerificationEnvelope(phase string, reader io.Reader) (projectVerificationEnvelope, error) {
	var e projectVerificationEnvelope
	bad := errors.New("invalid explicit project verification request")
	if !projectVerificationPhase(phase) || reader == nil {
		return e, bad
	}
	raw, err := io.ReadAll(io.LimitReader(reader, projectVerificationInputLimit+1))
	if err != nil || len(raw) == 0 || len(raw) > projectVerificationInputLimit {
		return e, bad
	}
	raw = bytes.TrimSuffix(raw, []byte{'\n'})
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&e); err != nil {
		return projectVerificationEnvelope{}, bad
	}
	canonical, err := json.Marshal(e)
	if err != nil || !bytes.Equal(canonical, raw) ||
		e.Version != projectVerificationWireVersion || e.Phase != phase ||
		!projectVerificationPath(e.Workspace) || !projectVerificationPath(e.StateDir) ||
		!projectVerificationDisjoint(e.Workspace, e.StateDir) ||
		!projectVerificationConfig(e.Config, e.ConfigFingerprint) || !projectVerificationRequestShape(e) {
		return projectVerificationEnvelope{}, bad
	}
	return e, nil
}

// workflowProjectVerify 仅在操作者明确选择阶段及 --stdin 后接入新的 App 门面，不调用常规配置或执行入口。
func (command Command) workflowProjectVerify(ctx context.Context, args []string) int {
	if len(args) != 2 || !projectVerificationPhase(args[0]) || args[1] != "--stdin" {
		fmt.Fprintln(command.Stderr, "usage: cairn workflow project-verify <local-create|local-plan|local-save-plan|preview|run|review|status> --stdin")
		fmt.Fprintln(command.Stderr, "Supply version 1 compact typed JSON with explicit workspace, state_dir, configuration, config_fingerprint and matching phase. Local preparation uses distinct local_create/local_plan/local_save_plan with exact local_base and reviewed Task identity; ordinary plan is not yet a Git-bound verification approval. Preview and run require request with local_base for local Tasks (omit for legacy Issue mode), one exact criterion_id and 1..64 explicit sorted relative file_paths as evidence pins (not a read ACL; full visible projection); run also requires exact approval; review requires review only. Status requires status with exact launch_id and expected_plan_digest only; history is not current acceptance or owner liveness. Status exit success indicates observation, not check success; unavailable is nonzero. NDJSON output; no config files, defaults, credentials, task acceptance or automatic retry.")
		fmt.Fprintln(command.Stderr, "Preprovision private canonical directories before any phase: state_dir, state_dir/workspaces, and state_dir/workspaces/sha256:<lowercase hex SHA-256 of the exact canonical absolute workspace path bytes, without a trailing newline>. On the supported macOS/Linux platforms the prefix and colon are part of the directory name. All three directories must already exist, be owned by the caller and have mode 0700; state_dir and workspace must be disjoint. Use the symlink-resolved physical workspace path as the explicit input, not a Git commit or content hash. No default state or directory creation; a fresh empty state_dir alone is insufficient.")
		return ExitUsage
	}
	e, err := readProjectVerificationEnvelope(args[0], os.Stdin)
	if err != nil {
		fmt.Fprintln(command.Stderr, projectVerificationLabel+": invalid explicit request")
		return ExitUsage
	}
	scope := app.TaskScope{Workspace: e.Workspace, StateDir: e.StateDir, Config: e.Config}
	switch e.Phase {
	case "local-create":
		r := e.LocalCreate
		definition := app.TaskDefinition{Goal: r.Goal, Criteria: []contract.AcceptanceCriterion{r.Criterion}}
		value, err := command.Service.CreateLocalProjectVerificationPairTask(ctx, scope, definition, r.LocalBase)
		if err != nil {
			return command.projectVerificationLocalFailure(err)
		}
		if value.ID == "" || value.Revision != 1 || string(value.State) != "active" || value.Definition.IssueSource != nil ||
			value.WorkflowBinding != nil || value.Completion != nil {
			return command.projectVerificationLocalFailure(app.ErrStateCorrupt)
		}
		return command.writeLocalProjectVerificationResult(projectVerificationLocalTaskReceipt{LocalBase: r.LocalBase, ConfigFingerprint: e.ConfigFingerprint, Task: value})
	case "local-plan":
		r := e.LocalPlan
		value, err := command.Service.PreviewLocalProjectVerificationPairTaskPlan(ctx, scope, r.TaskID, r.ExpectedDefinitionRevision, r.LocalBase)
		if err != nil {
			return command.projectVerificationLocalFailure(err)
		}
		if value.TaskID != r.TaskID || value.TaskRevision != r.TaskRevision || value.ExpectedDefinitionRevision != r.ExpectedDefinitionRevision ||
			value.IssueSource != nil || value.Definition.ProjectedBaseline != nil || value.Definition.MaxModelRequests != 0 || !validCheckoutWorkflowDigest(value.Digest) {
			return command.projectVerificationLocalFailure(app.ErrTaskConflict)
		}
		return command.writeLocalProjectVerificationResult(projectVerificationLocalPlanReceipt{LocalBase: r.LocalBase, ConfigFingerprint: e.ConfigFingerprint, Plan: value, ReviewOnly: true})
	case "local-save-plan":
		r := e.LocalSavePlan
		value, err := command.Service.SaveLocalProjectVerificationPairTaskPlan(ctx, scope, r.TaskID, r.TaskRevision, r.ExpectedDefinitionRevision, r.PlanDigest, r.LocalBase)
		if err != nil {
			return command.projectVerificationLocalFailure(err)
		}
		if value.Revision != r.ExpectedDefinitionRevision+1 || value.ProjectedBaseline != nil || value.IssueSourceDigest != "" || value.MaxModelRequests != 0 {
			return command.projectVerificationLocalFailure(app.ErrStateCorrupt)
		}
		return command.writeLocalProjectVerificationResult(projectVerificationLocalSaveReceipt{
			LocalBase: r.LocalBase, ConfigFingerprint: e.ConfigFingerprint, TaskID: r.TaskID,
			Anchor: app.TaskPlanReviewAnchor{TaskRevision: r.TaskRevision, DefinitionRevision: value.Revision, Digest: r.PlanDigest}, Definition: value})

	case "preview":
		value, err := command.Service.PreviewWorkflowProjectVerificationPair(ctx, scope, *e.Request)
		if err != nil {
			return command.projectVerificationFailure(err)
		}
		if value.Version != projectVerificationWireVersion || !value.ReviewOnly || value.Plan.Baseline.ConfigFingerprint != e.ConfigFingerprint ||
			(e.Request.LocalBase != "" && (value.Plan.Mode != "offline-project-verification-local-pair-v1" || value.Plan.Baseline.Base != e.Request.LocalBase)) {
			return command.projectVerificationFailure(app.ErrStateCorrupt)
		}
		return command.writeProjectVerificationResult(value)
	case "run":
		value, err := command.Service.RunWorkflowProjectVerificationPair(ctx, scope, *e.Request, *e.Approval)
		if value.Claim.LaunchID != "" {
			if value.Claim.LaunchID != e.Request.LaunchID {
				return command.projectVerificationFailure(app.ErrStateCorrupt)
			}
			if code := command.writeProjectVerificationResult(value); code != ExitOK {
				return code
			}
		}
		if err != nil {
			return command.projectVerificationFailure(err)
		}
		if value.Claim.LaunchID == "" || value.Terminal == nil || !value.Terminal.CleanupConfirmed || value.Terminal.State != "results_recorded" {
			return command.projectVerificationFailure(app.ErrStateCorrupt)
		}
		// 结果已经记录不代表两项检查通过，另行明确执行 review。
		return ExitOK
	case "status":
		value, err := command.Service.InspectWorkflowProjectVerificationPairStatus(ctx, scope, *e.Status)
		if value.Version != projectVerificationWireVersion || value.LaunchID != e.Status.LaunchID ||
			value.ExpectedPlanDigest != e.Status.ExpectedPlanDigest || !value.ReadOnly || !value.HistoricalOnly ||
			value.CurrentTaskVerified || value.CurrentWorkspaceVerified || value.DispatchAuthorized || value.RecoveryAuthorized ||
			value.AcceptanceGranted || value.TaskCompletionAuthorized || value.MemoryWriteAuthorized ||
			value.HostLiveness != "not_observed" || value.ContainerLiveness != "not_observed" {
			return command.projectVerificationFailure(app.ErrStateCorrupt)
		}
		switch value.Status {
		case app.ProjectVerificationPairUnavailableV1:
			if err == nil || value.ObservationComplete || value.ClaimObserved || value.ResultObserved || len(value.HistoricalChecks) != 0 {
				return command.projectVerificationFailure(app.ErrStateCorrupt)
			}
			if code := command.writeProjectVerificationResult(value); code != ExitOK {
				return code
			}
			fmt.Fprintln(command.Stderr, projectVerificationLabel+": historical status unavailable; no recovery or retry authorized")
			return exitFor(err)
		case app.ProjectVerificationPairNotObservedV1, app.ProjectVerificationPairUnconfirmedV1, app.ProjectVerificationPairChecksPassedV1, app.ProjectVerificationPairChecksFailedV1:
			if err != nil || !value.ObservationComplete {
				return command.projectVerificationFailure(app.ErrStateCorrupt)
			}
			return command.writeProjectVerificationResult(value)
		default:
			return command.projectVerificationFailure(app.ErrStateCorrupt)
		}
	case "review":
		value, err := command.Service.ReviewWorkflowProjectVerificationPair(ctx, scope, *e.Review)
		if err != nil {
			return command.projectVerificationFailure(err)
		}
		if value.Version != projectVerificationWireVersion || !value.ReviewOnly || value.AcceptanceGranted ||
			value.ExecutionAuthority || value.TaskCompletionAuthorized || value.MemoryWriteAuthorized {
			return command.projectVerificationFailure(app.ErrStateCorrupt)
		}
		if code := command.writeProjectVerificationResult(value); code != ExitOK {
			return code
		}
		if !value.ChecksPassed {
			return ExitFailed
		}
		return ExitOK
	}
	return ExitUsage
}

// projectVerificationLocalFailure 保留原 Task/定义状态的不确定性，不回显输入，也不自动重试准备。
func (command Command) projectVerificationLocalFailure(err error) int {
	fmt.Fprintln(command.Stderr, projectVerificationLabel+": local preparation rejected or unconfirmed; inspect original Task and definition before retrying")
	return exitFor(err)
}

// projectVerificationFailure 显示稳定错误和退出语义，不传播请求内容或底层敏感错误；失败不得盲目重试。
func (command Command) projectVerificationFailure(err error) int {
	fmt.Fprintln(command.Stderr, projectVerificationLabel+": verification rejected or unconfirmed; do not retry without inspecting the original claim")
	return exitFor(err)
}

// writeProjectVerificationResult 只输出 App 确认的类型化结果，不回显原配置、请求或底层输出错误。
func (command Command) writeProjectVerificationResult(value any) int {
	if err := writeJSONChecked(command.Stdout, value); err != nil {
		markOutputErrorReported(command.Stdout)
		fmt.Fprintln(command.Stderr, projectVerificationLabel+": result output failed; inspect the original claim before retrying")
		return ExitFailed
	}
	return ExitOK
}

// writeLocalProjectVerificationResult 不回显底层输出错误；准备可能已持久化，必须先冷查原任务。
func (command Command) writeLocalProjectVerificationResult(value any) int {
	if err := writeJSONChecked(command.Stdout, value); err != nil {
		markOutputErrorReported(command.Stdout)
		fmt.Fprintln(command.Stderr, projectVerificationLabel+": local result output failed; inspect original Task and definition before retrying")
		return ExitFailed
	}
	return ExitOK
}
