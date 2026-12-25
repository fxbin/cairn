//go:build darwin || linux

// [INPUT]: 单次显式阶段、规范 stdin 请求、已保存任务及原配置身份。
// [OUTPUT]: 双检查计划审阅、一次领取及结果回执，或独立冷读检查摘要。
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

// projectVerificationPhase 只识别三个独立阶段，未知阶段不读取 stdin。
func projectVerificationPhase(phase string) bool {
	return phase == "preview" || phase == "run" || phase == "review"
}

// projectVerificationRequestShape 在任何 App 调用前核对任务和选择形状，App 再独立核对完整计划。
func projectVerificationRequestShape(e projectVerificationEnvelope) bool {
	if e.Phase == "review" {
		return e.Request == nil && e.Approval == nil && e.Review != nil &&
			projectVerificationText(e.Review.LaunchID) && validCheckoutWorkflowDigest(e.Review.ExpectedPlanDigest) &&
			contract.ValidAcceptanceIdentifier(e.Review.CriterionID) && projectVerificationText(e.Review.CriterionID)
	}
	r := e.Request
	if r == nil || e.Review != nil || app.ValidateProjectVerificationPairFilePaths(r.FilePaths) != nil || !projectVerificationText(string(r.TaskID)) ||
		!strings.HasPrefix(string(r.TaskID), "task_") || !projectVerificationText(r.LaunchID) ||
		!contract.ValidAcceptanceIdentifier(r.CriterionID) || !projectVerificationText(r.CriterionID) ||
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
		fmt.Fprintln(command.Stderr, "usage: cairn workflow project-verify <preview|run|review> --stdin")
		fmt.Fprintln(command.Stderr, "Supply version 1 compact typed JSON with explicit workspace, state_dir, configuration, config_fingerprint and matching phase. Preview and run require request with one exact criterion_id and 1..64 explicit sorted relative file_paths as evidence pins (not a read ACL; full visible projection); run also requires exact approval; review requires review only. NDJSON output; no config files, defaults, credentials, task acceptance or automatic retry.")
		return ExitUsage
	}
	e, err := readProjectVerificationEnvelope(args[0], os.Stdin)
	if err != nil {
		fmt.Fprintln(command.Stderr, projectVerificationLabel+": invalid explicit request")
		return ExitUsage
	}
	scope := app.TaskScope{Workspace: e.Workspace, StateDir: e.StateDir, Config: e.Config}
	switch e.Phase {
	case "preview":
		value, err := command.Service.PreviewWorkflowProjectVerificationPair(ctx, scope, *e.Request)
		if err != nil {
			return command.projectVerificationFailure(err)
		}
		if value.Version != projectVerificationWireVersion || !value.ReviewOnly || value.Plan.Baseline.ConfigFingerprint != e.ConfigFingerprint {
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
