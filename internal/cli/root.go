// [INPUT]: 依赖应用门面、命令参数与标准流。
// [OUTPUT]: 提供 CLI 根分发、帮助（含显式 Issue 来源、公开 Issue 观察、离线检出观测、本地交付与快照摘要核对、隔离候选核验、审阅计划、目标清单单项验收及缺项续批、下一项任务预览、准入及准备、投影状态与周期独立限额、本机手动目标首启与只读运行观察、显式锚点完整性校验、冻结角色卡）与统一退出码。
// [POS]: 装配命令边界，拦截输出失败。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// CLI 入口、分发与核心子命令。
// Author: fxbin
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
	"github.com/fxbin/cairn/internal/tui"
	"github.com/mattn/go-isatty"
)

const (
	ExitOK        = 0
	ExitUsage     = 2
	ExitDenied    = 3
	ExitFailed    = 4
	ExitCancelled = 5
	ExitApproval  = 6
	ExitReconcile = 7
	ExitCorrupt   = 8
)

// Command 保存 CLI 依赖及标准输出、错误输出目标。
type Command struct {
	Service app.Service
	Stdout  io.Writer
	Stderr  io.Writer
}

// outputTracker 保存标准流的首个输出错误及其诊断状态，供顶级 Run 统一
// 映射为失败退出码，并避免重复报告已由子命令处理的错误。
type outputTracker struct {
	writer   io.Writer
	err      error
	reported bool
}

// Write 将内容写入底层标准流，并保存首次写入失败。
func (tracker *outputTracker) Write(content []byte) (int, error) {
	written, err := tracker.writer.Write(content)
	if err != nil {
		tracker.record(err)
	}
	return written, err
}

// record 保存首个输出错误，避免后续失败覆盖根因。
func (tracker *outputTracker) record(err error) {
	if tracker.err == nil {
		tracker.err = err
	}
}

// markOutputErrorReported 标记调用方已经针对当前标准输出首错写出诊断。
func markOutputErrorReported(writer io.Writer) {
	if tracker, ok := writer.(*outputTracker); ok && tracker.err != nil {
		tracker.reported = true
	}
}

// Run 使用默认 Command 执行一组 CLI 参数并返回进程退出码。
func Run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	return Command{Stdout: stdout, Stderr: stderr}.Run(ctx, args)
}

// Run 分派顶级命令，并为缺失输出目标填充标准流。
func (command Command) Run(ctx context.Context, args []string) int {
	if command.Stdout == nil {
		command.Stdout = os.Stdout
	}
	if command.Stderr == nil {
		command.Stderr = os.Stderr
	}
	stderr := command.Stderr
	stdoutTracker := &outputTracker{writer: command.Stdout}
	stderrTracker := &outputTracker{writer: command.Stderr}
	command.Stdout = stdoutTracker
	command.Stderr = stderrTracker
	exitCode := command.dispatch(ctx, args)
	if stdoutTracker.err != nil {
		if !stdoutTracker.reported {
			fmt.Fprintln(stderr, "stdout output failed:", stdoutTracker.err)
		}
		return ExitFailed
	}
	if stderrTracker.err != nil {
		fmt.Fprintln(stderr, "stderr output failed:", stderrTracker.err)
		return ExitFailed
	}
	return exitCode
}

// dispatch 分派顶级命令；输出错误由 Run 在统一出口处理。
func (command Command) dispatch(ctx context.Context, args []string) int {
	if len(args) == 0 {
		return command.bareCommand(ctx)
	}
	switch args[0] {
	case "run":
		return command.run(ctx, args[1:])
	case "inspect":
		return command.inspect(ctx, args[1:])
	case "evidence":
		return command.evidence(ctx, args[1:])
	case "doctor":
		return command.doctor(ctx, args[1:])
	case "memory":
		return command.memory(ctx, args[1:])
	case "resume":
		return command.resume(ctx, args[1:])
	case "benchmark":
		return command.benchmark(ctx, args[1:])
	case "check-provider":
		return command.checkProvider(ctx, args[1:])
	case "provider":
		return command.providerCommand(ctx, args[1:])
	case "mcp":
		return command.mcpCommand(ctx, args[1:])
	case "skills", "skill":
		return command.skillsCommand(ctx, args[1:])
	case "template", "templates":
		return command.templateCommand(ctx, args[1:])
	case "package", "packages":
		return command.packageCommand(ctx, args[1:])
	case "session":
		return command.sessionCommand(ctx, args[1:])
	case "task":
		return command.taskCommand(ctx, args[1:])
	case "workflow":
		return command.workflowCommand(ctx, args[1:])
	case "runtime-host":
		return command.runtimeHostCommand(ctx, args[1:])
	case "init":
		return command.initCommand(ctx, args[1:])
	case "tui":
		return command.tuiCommand(ctx, args[1:])
	case "help", "--help", "-h":
		command.usage()
		return ExitOK
	default:
		fmt.Fprintf(command.Stderr, "unknown command %q\n", args[0])
		command.usage()
		return ExitUsage
	}
}

// initCommand 解析首跑向导的旗标并执行：三要素可全部以旗标提供（脚本
// 化），缺省项进入交互问答。
func (command Command) initCommand(ctx context.Context, arguments []string) int {
	flags := flag.NewFlagSet("init", flag.ContinueOnError)
	flags.SetOutput(command.Stderr)
	baseURL := flags.String("base-url", "", "provider base URL")
	model := flags.String("model", "", "model name")
	apiKeyEnv := flags.String("api-key-env", "", "environment variable name holding the API key")
	catalogURL := flags.String("catalog-url", "", "model metadata catalog URL override")
	catalogCache := flags.String("catalog-cache", "", "model metadata cache file path override")
	workspace := flags.String("workspace", "", "workspace path (default: current directory)")
	if err := flags.Parse(arguments); err != nil {
		return ExitUsage
	}
	if flags.NArg() != 0 {
		fmt.Fprintln(command.Stderr, "init does not accept positional arguments")
		return ExitUsage
	}
	if *workspace != "" {
		if err := os.Chdir(*workspace); err != nil {
			fmt.Fprintln(command.Stderr, "workspace error:", err)
			return ExitFailed
		}
	}
	outcome, err := command.runInit(ctx, initFlags{BaseURL: *baseURL, Model: *model, APIKeyEnv: *apiKeyEnv, CatalogURL: *catalogURL, CatalogCache: *catalogCache})
	if err != nil {
		fmt.Fprintln(command.Stderr, "init failed:", err)
		return ExitFailed
	}
	fmt.Fprintf(command.Stdout, "\n配置已生成: %s\n", outcome.ConfigPath)
	for _, note := range outcome.ProbeNotes {
		fmt.Fprintf(command.Stdout, "  %s\n", note)
	}
	fmt.Fprintf(command.Stdout, "\n下一步:\n  cairn run \"你的任务\"\n  密钥两种方式任选: export %s=<密钥>，或重跑 cairn tui 在向导内配置\n", outcome.APIKeyEnv)
	return ExitOK
}

// benchmark 分派本地评测域的固定子命令：run 执行基准套件；freeze-eval-set
// 把本地冻结资产装配为受控评测集与凭据策略文件。它不接受任意 shell 命令。
func (command Command) inspect(ctx context.Context, arguments []string) int {
	flags := flag.NewFlagSet("inspect", flag.ContinueOnError)
	flags.SetOutput(command.Stderr)
	workspace := flags.String("workspace", "", "workspace path (default: current directory)")
	stateDir := flags.String("state-dir", "", "state directory")
	configPath := flags.String("config", "", "configuration path")
	trialActivation := flags.Bool("trial-activation", false, "resolve the sandbox-activated compaction variant before inspection")
	hostObservation := flags.Bool("host-observation", false, "show only local runtime observation; never start a host")
	operationID := flags.String("operation-id", "", "pin pending operation ID with --started-event-hash (host observation only)")
	startHash := flags.String("started-event-hash", "", "pin pending start event hash with --operation-id (host observation only)")
	includeEvents := flags.Bool("events", false, "include full event history")
	jsonOutput := flags.Bool("json", false, "write JSON to stdout")
	if err := flags.Parse(arguments); err != nil {
		return ExitUsage
	}
	if flags.NArg() != 1 {
		fmt.Fprintln(command.Stderr, "inspect requires a run ID")
		return ExitUsage
	}
	anchorSupplied := false
	flags.Visit(func(f *flag.Flag) {
		if f.Name == "operation-id" || f.Name == "started-event-hash" {
			anchorSupplied = true
		}
	})
	if (anchorSupplied && (!*hostObservation || *operationID == "" || *startHash == "")) ||
		(*hostObservation && (*includeEvents || *trialActivation)) {
		fmt.Fprintln(command.Stderr, "host observation excludes --events and --trial-activation; use --operation-id and --started-event-hash together")
		return ExitUsage
	}
	configuration, err := command.loadConfig(*workspace, *configPath, config.Overrides{})
	if err != nil {
		fmt.Fprintln(command.Stderr, "configuration error:", err)
		return ExitUsage
	}
	if *hostObservation {
		return command.inspectRuntimeHost(ctx, app.WorkflowScope{Workspace: *workspace, StateDir: *stateDir, Config: configuration},
			flags.Arg(0), *operationID, *startHash, *jsonOutput)
	}
	configuration, err = command.resolveTrialActivation(ctx, *trialActivation, *workspace, *stateDir, configuration)
	if err != nil {
		fmt.Fprintln(command.Stderr, "trial activation error:", err)
		return ExitFailed
	}
	result, err := command.Service.Inspect(ctx, *workspace, *stateDir, configuration, domain.RunID(flags.Arg(0)), *includeEvents)
	if err != nil {
		fmt.Fprintln(command.Stderr, "inspect failed:", err)
		return exitFor(err)
	}
	if *jsonOutput {
		return command.writeJSONOutput("inspect", result)
	} else {
		phase := result.Projection.Phase()
		fmt.Fprintf(command.Stdout, "run: %s\nstate: %s (%s)\nlast sequence: %d\n", result.Projection.ID, contract.RunPhaseLabel(phase), phase, result.Projection.LastSeq)
		summary := result.Summary
		if summary.OperationLiveness != "" {
			fmt.Fprintf(command.Stdout, "process observation: %s\n", summary.OperationLiveness)
		}
		if summary.ConfigFingerprint != "" {
			fmt.Fprintf(command.Stdout, "config fingerprint: %s\n", summary.ConfigFingerprint)
		} else {
			fmt.Fprintln(command.Stdout, "config fingerprint: unavailable")
		}
		if summary.Build != nil {
			writeBuildIdentity(command.Stdout, "build", *summary.Build)
		} else {
			fmt.Fprintln(command.Stdout, "build: unavailable")
		}
		if result.Manifest != nil {
			writeRunManifest(command.Stdout, *result.Manifest)
		}
		fmt.Fprintf(command.Stdout, "workspace: %s\n", summary.WorkspaceHash)
		if summary.WorkspaceObservation != "" {
			fmt.Fprintf(command.Stdout, "workspace observation: %s\n", summary.WorkspaceObservation)
		}
		if result.Projection.LastAssistantMessage != "" {
			fmt.Fprintf(command.Stdout, "response: %s\n", result.Projection.LastAssistantMessage)
		}
		if summary.StopReason != "" {
			fmt.Fprintf(command.Stdout, "stopped: %s\n", summary.StopReason)
		}
		fmt.Fprintf(command.Stdout, "budget: turns %d, tool calls %d, tokens %d in / %d out\n", summary.TurnsUsed, summary.ToolCallsStarted, summary.InputTokens, summary.OutputTokens)
		fmt.Fprintf(command.Stdout, "changes: last mutation seq %d\n", summary.LastMutationSeq)
		if summary.LastVerification != nil {
			fmt.Fprintf(command.Stdout, "last verification: seq %d ok=%t (last mutation seq %d)\n", summary.LastVerification.Seq, summary.LastVerification.OK, summary.LastMutationSeq)
		}
		trust := contract.ClassifyCompletionTrust(summary.CompletionTrusted, lastVerificationSeq(summary.LastVerification))
		fmt.Fprintf(command.Stdout, "completion: %s (%s)\n", contract.CompletionTrustLabel(trust), completionTrustNote(trust))
		if summary.NextAction != "" {
			fmt.Fprintf(command.Stdout, "next: %s\n", summary.NextAction)
		}
	}
	return ExitOK
}

// evidence 输出一次运行的统一证据视图：任务/运行/Provider 卡身份、终局、
// 失败分类、完成证据与资源指标，全部来自事件与冻结配置制品的回放投影。
func (command Command) evidence(ctx context.Context, arguments []string) int {
	flags := flag.NewFlagSet("evidence", flag.ContinueOnError)
	flags.SetOutput(command.Stderr)
	workspace := flags.String("workspace", "", "workspace path (default: current directory)")
	stateDir := flags.String("state-dir", "", "state directory")
	configPath := flags.String("config", "", "configuration path")
	jsonOutput := flags.Bool("json", false, "write the evidence result as NDJSON to stdout")
	if err := flags.Parse(arguments); err != nil {
		return ExitUsage
	}
	if flags.NArg() != 1 {
		fmt.Fprintln(command.Stderr, "evidence requires a run ID")
		return ExitUsage
	}
	configuration, err := command.loadConfig(*workspace, *configPath, config.Overrides{})
	if err != nil {
		fmt.Fprintln(command.Stderr, "configuration error:", err)
		return ExitUsage
	}
	result, err := command.Service.Evidence(ctx, *workspace, *stateDir, configuration, domain.RunID(flags.Arg(0)))
	if err != nil {
		fmt.Fprintln(command.Stderr, "evidence failed:", err)
		return exitFor(err)
	}
	if *jsonOutput {
		return command.writeJSONOutput("evidence", result)
	}
	fmt.Fprintf(command.Stdout, "run: %s\n", result.Manifest.RunID)
	if result.Manifest.Provider.Card != nil {
		card := result.Manifest.Provider.Card
		fmt.Fprintf(command.Stdout, "provider card: %s protocol=%s tool_calls=%t streaming_usage=%t context=%d output=%d stops=%s source=%s\n", card.Model, card.Protocol, card.ToolCalls, card.StreamingUsage, card.ContextWindowTokens, card.MaxOutputTokens, strings.Join(card.StopReasons, "/"), card.Source)
	}
	writeRunManifest(command.Stdout, result.Manifest)
	fmt.Fprintf(command.Stdout, "outcome: %s (state %s, %s)\n", result.Outcome, result.State, contract.RunPhaseLabel(result.Outcome))
	if result.FailureClass != "" {
		fmt.Fprintf(command.Stdout, "failure class: %s\n", result.FailureClass)
	}
	if result.StopReason != "" {
		fmt.Fprintf(command.Stdout, "stop reason: %s\n", result.StopReason)
	}
	fmt.Fprintf(command.Stdout, "metrics: turns %d, tool calls %d, tokens %d in / %d out (estimated=%t), compactions %d\n", result.Metrics.Turns, result.Metrics.ToolCalls, result.Metrics.InputTokens, result.Metrics.OutputTokens, result.Metrics.UsageEstimated, result.Metrics.ContextCompactions)
	fmt.Fprintf(command.Stdout, "completion evidence: verification seq %d ok=%t, last mutation seq %d, trusted=%t (%s)\n", result.Evidence.VerificationSeq, result.Evidence.VerificationOK, result.Evidence.LastMutationSeq, result.Evidence.Trusted, contract.CompletionTrustLabel(contract.CompletionTrustOf(result.Evidence)))
	return ExitOK
}

// doctor 执行不改变状态的 Journal 与制品库完整性诊断。
func (command Command) doctor(ctx context.Context, arguments []string) int {
	flags := flag.NewFlagSet("doctor", flag.ContinueOnError)
	flags.SetOutput(command.Stderr)
	workspace := flags.String("workspace", "", "workspace path (default: current directory)")
	stateDir := flags.String("state-dir", "", "state directory")
	configPath := flags.String("config", "", "configuration path")
	trialActivation := flags.Bool("trial-activation", false, "resolve the sandbox-activated compaction variant before diagnostics")
	jsonOutput := flags.Bool("json", false, "write the doctor report as NDJSON to stdout")
	if err := flags.Parse(arguments); err != nil {
		return ExitUsage
	}
	if flags.NArg() != 0 {
		fmt.Fprintln(command.Stderr, "doctor does not accept positional arguments")
		return ExitUsage
	}
	configuration, err := command.loadConfig(*workspace, *configPath, config.Overrides{})
	if err != nil {
		fmt.Fprintln(command.Stderr, "configuration error:", err)
		return ExitUsage
	}
	configuration, err = command.resolveTrialActivation(ctx, *trialActivation, *workspace, *stateDir, configuration)
	if err != nil {
		fmt.Fprintln(command.Stderr, "trial activation error:", err)
		return ExitFailed
	}
	report, err := command.Service.Doctor(ctx, *workspace, *stateDir, configuration)
	if err != nil {
		fmt.Fprintln(command.Stderr, "doctor failed:", err)
		return ExitCorrupt
	}
	if *jsonOutput {
		return command.writeJSONOutput("doctor", report)
	}
	fmt.Fprintf(command.Stdout, "ready: %t\n", report.Ready)
	fmt.Fprintf(command.Stdout, "config: %t (preset %s profile %s)\n", report.ConfigValid, report.Preset, report.Profile)
	fmt.Fprintf(command.Stdout, "config fingerprint: %s\n", report.ConfigFingerprint)
	writeBuildIdentity(command.Stdout, "build", report.Build)
	fmt.Fprintf(command.Stdout, "build valid: %t", report.BuildValid)
	if report.BuildError != "" {
		fmt.Fprintf(command.Stdout, " (%s)", report.BuildError)
	}
	fmt.Fprintln(command.Stdout)
	fmt.Fprintf(command.Stdout, "workspace: %s\n", report.WorkspaceHash)
	fmt.Fprintf(command.Stdout, "policy: write=%s exec=%s\n", report.Policy.Write, report.Policy.Exec)
	fmt.Fprintf(command.Stdout, "provider: %s model %s key env %s present=%t\n", report.Provider.BaseURL, report.Provider.Model, report.Provider.APIKeyEnv, report.Provider.APIKeyPresent)
	if report.ProviderCard != nil {
		card := report.ProviderCard
		fmt.Fprintf(command.Stdout, "provider card: %s protocol=%s tool_calls=%t streaming_usage=%t context=%d output=%d stops=%s source=%s\n", card.Model, card.Protocol, card.ToolCalls, card.StreamingUsage, card.ContextWindowTokens, card.MaxOutputTokens, strings.Join(card.StopReasons, "/"), card.Source)
	} else {
		fmt.Fprintf(command.Stdout, "provider card: unresolved (%s)\n", report.ProviderCardError)
	}
	fmt.Fprintf(command.Stdout, "admission: mode=%s admitted=%t", report.Admission.Mode, report.Admission.Admitted)
	if report.Admission.Error != "" {
		fmt.Fprintf(command.Stdout, " (%s)", report.Admission.Error)
	}
	fmt.Fprintln(command.Stdout)
	if report.Sandbox.Backend == "docker" {
		fmt.Fprintf(command.Stdout, "sandbox: docker image %s available=%s\n", report.Sandbox.DockerImage, report.Sandbox.ImageAvailable)
	} else {
		fmt.Fprintf(command.Stdout, "sandbox: %s\n", report.Sandbox.Backend)
	}
	// 规则无法生成时命令会在启动前被拒绝：在运行前给出原因码与处置提示。
	if report.Sandbox.ConfinementReason != "" {
		fmt.Fprintf(command.Stdout, "sandbox confinement: %s (%s)\n", report.Sandbox.ConfinementReason, report.Sandbox.ConfinementAdvice())
	}
	fmt.Fprintf(command.Stdout, "tools: %s\n", strings.Join(report.Tools, ", "))
	if report.ConfigValid {
		extensions := report.Capabilities.Extensions
		fmt.Fprintf(command.Stdout, "extensions (configuration only): model=%t, skills=%t, MCP=%d declared/%d disabled, hook rules=%d\n", extensions.ModelConfigured, extensions.SkillsEnabled, extensions.MCPDeclared, extensions.MCPDisabled, extensions.HookRules)
	} else {
		fmt.Fprintln(command.Stdout, "extensions: not evaluated (invalid configuration)")
	}
	fmt.Fprintf(command.Stdout, "budget: turns %d, tool calls %d, input %d, output %d, wall %s\n", report.Capabilities.Budget.MaxTurns, report.Capabilities.Budget.MaxToolCalls, report.Capabilities.Budget.MaxInputTokens, report.Capabilities.Budget.MaxOutputTokens, report.Capabilities.Budget.MaxWallTime)
	fmt.Fprintf(command.Stdout, "verification: %d command(s) %s\n", report.Capabilities.Verification.Commands, report.Capabilities.Verification.Fingerprint)
	// 三个观测面分面呈现：记忆侧只读聚合、语义面（Journal 事件投影）与
	// SDK 面（otelc 构建形态）互不替代，读者不会把其中一面当成采集成功。
	fmt.Fprintf(command.Stdout, "telemetry memory: %s\n", report.Telemetry.Status)
	fmt.Fprintf(command.Stdout, "telemetry semantic: %s", report.Telemetry.Semantic)
	if report.Telemetry.SemanticSignals != "" {
		fmt.Fprintf(command.Stdout, " signals=%s", report.Telemetry.SemanticSignals)
	}
	if report.Telemetry.SemanticReason != "" {
		fmt.Fprintf(command.Stdout, " reason=%s", report.Telemetry.SemanticReason)
	}
	fmt.Fprintln(command.Stdout)
	fmt.Fprintf(command.Stdout, "telemetry otlp: %s\n", report.Telemetry.OTLP)
	if exports := report.Telemetry.SemanticExports; exports != nil {
		fmt.Fprintf(command.Stdout, "telemetry exports: exported=%d failed=%d dropped=%d at=%s\n", exports.Exported, exports.Failed, exports.Dropped, exports.UpdatedAt.UTC().Format(time.RFC3339))
	}
	fmt.Fprintf(command.Stdout, "verification commands: %d\n", report.VerificationCount)
	for _, entry := range report.Resolution {
		fmt.Fprintf(command.Stdout, "resolved %s = %s (%s)\n", entry.Field, entry.Value, entry.Source)
	}
	fmt.Fprintf(command.Stdout, "journal: %s ok=%t artifacts=%t\n", report.JournalState, report.JournalOK, report.ArtifactsOK)
	fmt.Fprintf(command.Stdout, "memory: %s ok=%t\n", report.MemoryState, report.MemoryOK)
	return ExitOK
}

// writeBuildIdentity 输出实际二进制的非敏感身份；空 revision 代表构建信息未提供，
// 不把它误报成某个可验证的提交。
func (command Command) resolveTrialActivation(ctx context.Context, requested bool, workspace, stateDir string, configuration config.Config) (config.Config, error) {
	if !requested {
		return configuration, nil
	}
	resolved, activated, err := command.Service.ResolveTrialActivation(ctx, workspace, stateDir, configuration)
	if err != nil {
		return config.Config{}, err
	}
	if !activated {
		fmt.Fprintln(command.Stderr, "trial activation: no sandbox promotion is active; refusing to silently run the baseline")
		return config.Config{}, errors.New("no active sandbox promotion to resolve")
	}
	return resolved, nil
}

// loadConfig 解析默认工作区与配置路径（缺省时按工作区→用户级回退，ADR-
// 0016），再加载合并后的运行配置。
func (command Command) loadConfig(workspace, configuredPath string, overrides config.Overrides) (config.Config, error) {
	if workspace == "" {
		current, err := os.Getwd()
		if err != nil {
			return config.Config{}, err
		}
		workspace = current
	}
	if configuredPath == "" {
		configuredPath = config.ResolveDefaultPath(workspace)
	}
	return config.Load(configuredPath, overrides)
}

// bareCommand 处理裸命令：交互终端下未配置（工作区与用户级皆缺，ADR-0016
// 回退链两处无配置）直接进入配置向导，已配置则装载配置并进入单任务运行
// 主界面——对齐同类工具"裸命令进入交互界面"的默认。非交互终端输出使用
// 说明，脚本永不因裸命令挂起；配置装载失败如实报错并指引 doctor，
// help/-h 永远纯文本。
func (command Command) bareCommand(ctx context.Context) int {
	if !isatty.IsTerminal(os.Stdin.Fd()) || !isatty.IsTerminal(os.Stdout.Fd()) {
		command.usage()
		return ExitUsage
	}
	workspace, err := os.Getwd()
	if err != nil {
		command.usage()
		return ExitUsage
	}
	if _, statErr := os.Stat(config.ResolveDefaultPath(workspace)); statErr != nil {
		return command.tuiCommand(ctx, []string{})
	}
	configuration, err := command.loadConfig(workspace, "", config.Overrides{})
	if err != nil {
		fmt.Fprintln(command.Stderr, "配置装载失败（可运行 cairn doctor 诊断）:", err)
		return ExitUsage
	}
	consoleInput := tui.RunConsoleInput{Workspace: workspace, StateDir: app.DefaultStateDir(), Config: configuration, Service: command.Service}
	consoleInput.ReloadConfig = func() (config.Config, error) {
		return command.loadConfig(workspace, "", config.Overrides{})
	}
	if err := tui.RunConsoleLoop(ctx, consoleInput); err != nil {
		fmt.Fprintln(command.Stderr, "console failed:", err)
		return ExitFailed
	}
	return ExitOK
}

// usage 向错误输出写入 CLI 使用说明与退出码语义。
func (command Command) usage() {
	fmt.Fprint(command.Stderr, `Cairn — an event-sourced coding agent

快速开始:
  cairn              交互界面（未配置时进入配置向导；已配置时进入单任务运行）
  cairn run <task>   非交互运行一个任务

AGENTS.md 规约:
  新运行自动读取 Cairn 用户配置目录及工作区内可见的 AGENTS.md；项目规则优先于用户全局规则。
  子目录规则仅适用于所在目录及后代。
  文件修改从下一次新运行生效；恢复运行沿用开始时的规约。

Usage:
  cairn run <task> [--workspace <path>] [--state-dir <path>] [--config <path>] [--base-url <url>] [--model <name>] [--api-key-env <name>] [--max-turns <n>] [--max-tool-calls <n>] [--max-input-tokens <n>] [--max-output-tokens <n>] [--max-wall-time <duration>] [--max-cost-usd <n>] [--trial-activation] [--new-session] [--json]
  cairn resume <run-id> [--approve <fingerprint> | --deny <fingerprint> | --resolve <op-id>=<verdict> --note <text> --evidence <ref> | --abort-run --reason <text>] [--trial-activation] [--json]
  cairn inspect [--workspace <path>] [--state-dir <path>] [--config <path>] [--trial-activation] [--events] [--json] <run-id>
  cairn runtime-host service run <task-id> --revision <n> --workflow-id <id> --definition-revision <n> --workspace <path> --state-dir <path> [--config <path>]
  cairn runtime-host service run-goal <task-id> --revision <n> --workflow-id <id> --definition-revision <n> --workspace <path> --state-dir <path> --goal-handoff <file> --sequence-digest <digest> [--config <path>]
  cairn runtime-host service supervise --workspace <path> --state-dir <path> --task <id:revision:workflow:definition-revision> [--task ...] [--config <path>] [--timeout <duration>] [--check-only]
  cairn runtime-host service stop <control-id> --workspace <path> --state-dir <path> [--expect-slot <n>]
  cairn runtime-host recovery status <run-id> --operation <id> (--started-hash <sha256> | --locate-start) --workspace <path> --state-dir <path> [--json]
  cairn runtime-host recovery inspect <host-id> --workspace <path> --state-dir <path> --run <id> --operation <id> (--started-hash <sha256> | --locate-start) [--json]
  cairn runtime-host service wait <host-id> --workspace <path> --state-dir <path> --timeout <duration> [--json]
  cairn runtime-host service status <host-id> --workspace <path> --state-dir <path> [--expect-slot <n> | --readback-slot <n> [--config <original-path>]] [--json]
  cairn runtime-host attend --workspace <path> --state-dir <path> [--config <path>]
  cairn runtime-host run <task-id> --revision <n> --workflow-id <id> --definition-revision <n> --workspace <path> --state-dir <path> [--config <path>] [--json]
  cairn inspect --host-observation [--operation-id <id> --started-event-hash <hash>] [scope flags] [--json] <run-id>
  cairn evidence [--workspace <path>] [--state-dir <path>] [--config <path>] [--json] <run-id>
  cairn doctor [--workspace <path>] [--state-dir <path>] [--trial-activation]
  cairn memory capture --run <run-id> [--ttl <duration>] [--supersedes <candidate-id>] [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  cairn memory review-task <task-id> --task-revision <n> --criterion-id <id> --workspace <path> --state-dir <path> [--check-digest <sha256:...> | --show-digest <sha256:...>] [--json]
  cairn memory recall [--limit <n>] [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  cairn memory explain [--task-digest <sha256>] [--outcome <value>] [--failure-class <value>] [--trusted-verification any|required|not_required] [--created-from <UTC-RFC3339>] [--created-until <UTC-RFC3339>] [--limit <n>] [--precision compact|trace] [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  cairn memory inspect [--workspace <path>] [--state-dir <path>] [--config <path>] [--json] <candidate-id>
  cairn memory revoke --reason evidence_invalid|human_request [--workspace <path>] [--state-dir <path>] [--config <path>] [--json] <candidate-id>
  cairn memory consolidate [--min-support <n>] [--ttl <duration>] [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  cairn memory reject --reason insufficient_evidence|human_request [--workspace <path>] [--state-dir <path>] [--config <path>] <derived-id>
  cairn memory candidate create --source-derived <id> --source-consolidation <id> --baseline-fingerprint <sha256> --max-prompt-tokens <n> --max-summary-bytes <n> --inventory-percent <n> --reserve-percent <n> [--eval-set-fingerprint <sha256>] [--ttl <duration>] [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  cairn benchmark run --local-config <yaml> [--task <id> ...] [directory overrides] [--prepare-only] [--json]
  cairn benchmark experience-source <task-id> --criterion-id <id> --task-revision <n> --workspace <path> --state-dir <path> [--config <path>] [--json]
  cairn benchmark recall-experience <query> --source <source.json> [--source <source2.json> ...] --workspace <path> --state-dir <path> [--config <path>] [--show-statement] [--json]
  cairn benchmark prepare-experience <task-id> --criterion-id <id> --task-revision <n> --cases <manifest.json> --evaluator <local-file> --advice <local-file> --workspace <path> --state-dir <path> [--config <path>] [--json]
  cairn benchmark experience-review-sheet --plan <plan.json> --expect-plan-sha256 <sha256:...> [--arm baseline|variant] [--progress <sheet-or-arm.json>] [--json]
  cairn benchmark experience-review-sheet --plan <plan.json> --expect-plan-sha256 <sha256:...> --mask-key <private.json> --expect-mask-key-sha256 <sha256:...> --progress <masked.json>
  cairn benchmark prepare-experience-observations --plan <plan.json> --expect-plan-sha256 <sha256:...> (--review-sheet <filled.json> | --baseline <baseline.json> --variant <variant.json>) [--json]
  cairn benchmark compare-experience --plan <json> --expect-plan-sha256 <sha256:hex> (--observations <json> | --review-sheet <filled.json> | --baseline <json> --variant <json>) --workspace <path> --state-dir <path> [--config <path>] [--case-results] [--decision-errors] [--json]
  cairn benchmark freeze-eval-set --local-config <yaml> --policy-profile-id <id> --suite-max-wall <duration> --comparator-version <label> --out-dir <dir> --max-prompt-tokens <n> --max-summary-bytes <n> --inventory-percent <n> --reserve-percent <n> [--task <id> ...] [--attempts-per-task <n>] [--cairn-root <path>] [--json]
  cairn memory candidate reject --reason insufficient_evidence|evaluation_failed|safety_violation|human_request [--cooldown <duration>] [--workspace <path>] [--state-dir <path>] [--config <path>] <candidate-id>
  cairn memory candidate invalidate [--workspace <path>] [--state-dir <path>] [--config <path>] <candidate-id>
  cairn memory candidate expire [--workspace <path>] [--state-dir <path>] [--config <path>] <candidate-id>
  cairn memory candidate inspect [--workspace <path>] [--state-dir <path>] [--config <path>] [--json] <candidate-id>
  cairn memory candidate evaluate --candidate <id> --local-config <yaml> --eval-set <json> --lease <json> --policy <json> --max-prompt-tokens <n> --max-summary-bytes <n> --inventory-percent <n> --reserve-percent <n> [--dry-run] [--cairn-root <path>] [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  cairn memory candidate evidence --candidate <id> --eval-set <json> --suite-state-dir <dir> [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  cairn memory candidate promote --candidate <id> --approver <label> --approval-nonce <sha256> --approval-fingerprint <sha256> --suite-state-dir <dir> --max-prompt-tokens <n> --max-summary-bytes <n> --inventory-percent <n> --reserve-percent <n> [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  cairn memory promotion activate --version <id> [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  cairn memory promotion rollback --reason insufficient_evidence|evaluation_failed|safety_violation|human_request [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  cairn memory promotion list [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  cairn memory telemetry [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  cairn benchmark run --local-config <path> [--task <id>] [--attempts <n>] [--manifest <path>] [--config <path>] [--prepare-timeout <duration>] [--prepare-proxy <url>] [--results-dir <path>] [--workspaces-dir <path>] [--state-dir <path>] [--private-dir <path>]
  cairn check-provider [--workspace <path>] [--config <path>] [--state-dir <path>] [--probe-tools] [--json]
  cairn provider list [--json]
  cairn provider presets [--workspace <path>] [--config <path>] [--json]
  cairn provider presets save <name> --base-url <url> --model <name> --api-key-env <name> [--admission optional|required] [--overwrite] [--workspace <path>] [--json]
  cairn provider presets remove <name> [--workspace <path>] [--config <path>] [--json]
  cairn provider presets show <name> [--workspace <path>] [--config <path>] [--json]
  cairn provider use <name> [--workspace <path>] [--config <path>] [--json]
  cairn mcp list [--workspace <path>] [--config <path>] [--json]
  cairn mcp login <server> [--workspace <path>] [--config <path>] [--timeout <duration>] [--json]
  cairn mcp logout <server> [--workspace <path>] [--config <path>] [--json]
  cairn skills list [--workspace <path>] [--shared] [--json]
  cairn skills show <name> [--workspace <path>] [--shared] [--json]
  cairn skills inspect-source <local-directory> [--compare-content-package | --require-text-resource <path> ...] [--json]
  cairn skills install <local-directory> [--workspace <path>] [--scope workspace|user] [--json]
  cairn skills remove|enable|disable <name> [--workspace <path>] [--scope workspace|user] [--json]
  cairn template list [--root <path>] [--json]
  cairn template show <name> [--root <path>] [--json]
  cairn template render <name> [--root <path>] [--param name=value]...
  cairn package inspect <dir> [--json]
  cairn package install <dir> [--root <path>] [--json]
  cairn package list [--root <path>] [--json]
  cairn package enable|disable <name> [--root <path>]
  cairn session list|tree [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  cairn session show <run-id> [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  cairn session context <run-id> [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  cairn session context-turns <run-id> [--before-seq <seq>] [--limit <n>] [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  cairn session context-inspect <run-id> [scope flags] [--json]
  cairn session recall <run-id> <query> [--source task|assistant] [--before-seq <seq>] [--limit <n>] [scope flags] [--json]
  cairn session recall <run-id> <query> --chain [--source task|assistant] [--cursor-run <run-id> --before-seq <seq>] [--limit <n>] [scope flags] [--json]
  cairn session compact <run-id> [--preview] [scope flags] [--json]
  cairn session compact <run-id> --preview [--before-seq <seq> | --keep-last <n>] [scope flags] [--json]
  cairn session compact <run-id> --preview --range <first-close-seq:last-close-seq> [scope flags] [--json]
  cairn session compact <run-id> --range <first-close-seq:last-close-seq> --first-hash <hash> --last-hash <hash> [scope flags] [--json]
  cairn session compact <run-id> --through-seq <seq> --event-hash <hash> [scope flags] [--json]
  cairn session pin <run-id> <text> [scope flags] [--json]
  cairn session pins <run-id> [scope flags] [--json]
  cairn session unpin <run-id> <pin-id> [scope flags] [--json]
  cairn session snapshot <run-id> [--at <sequence> --event-hash <hash>] [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  cairn session fork --from <run-id> <task> [run flags] [--json]
  cairn session continue [--from <run-id>] <task> [run flags] [--json]
    用 cairn run <task> --new-session 明确启动可续跑的会话。
  cairn session side start <source-run> <question> [--at <sequence> --event-hash <hash>] [scope flags] [--json]
  cairn session side ask <side-id> <prior-run> <question> [scope flags] [--json]
  cairn session side resume|show <side-id> <run> [scope flags] [--json]
  cairn session side abort <side-id> <run> <reason> [scope flags] [--json]
  cairn session side history <side-id> [scope flags] [--json]
  cairn session side list [scope flags] [--json]
  cairn session side merge-preview <side-id> <side-run> <target-run> [scope flags] [--json]
  cairn session side merge <side-id> <side-run> <target-run> --source-event-hash <hash> --excerpt <text> [--excerpt <text>] [scope flags] [--json]
  cairn session side merge-status <target-run> <receipt-id> [scope flags] [--json]
  cairn task create <goal> --accept <condition> [--check <id>] [--autonomous --rework-attempts <n>] [scope flags] [--json]
    Instead of --autonomous, optionally supply all five source flags exactly once:
    --issue-repository fxbin/cairn --issue-repository-id 1339594836 --issue <number> --issue-id <id> --issue-revision <sha256:...>
    Operator-provided metadata only; no fetch, execution, verification or authorization.
  cairn task list [--limit <n>] [--cursor <cursor>] [scope flags] [--json]
  cairn task get <task-id> [--memory-status] [scope flags] [--json]
  cairn task context <task-id> [scope flags] [--json]
  cairn task plan <task-id> [--expected-revision <n>] [--max-model-requests <n>] [--projected-base <sha>] [scope flags] [--json]
  cairn task planner-review <task-id> <proposal.json> --task-revision <n> [scope flags] [--json]
    Proposal: {"suggestions":[{"phase":"analysis","goal":"...","checkpoint":"..."}]}
  cairn task build-goal-sequence <goal-task-id> --task-revision <n> [--handoff] (--item <criterion:task:task-revision:definition-revision> ... | --match-plan <task:task-revision:definition-revision> ...) --workspace <path> --state-dir <path> [--config <path>]
  cairn task export-goal-handoff <goal-task-id> <ordered.json> --task-revision <n> --workspace <path> --state-dir <path> [--config <path>]
  cairn task resume-goal-handoff <handoff.json> [--locate-prepared | --start-arguments | --progress | --criteria [--require-covered] | --check-remaining | --refresh-checkpoint] --workspace <path> --state-dir <path> [--config <path>] [--json]
  cairn task review-goal-next <handoff.json> --workspace <path> --state-dir <path> [--evaluate-predecessor-memory [--expect-memory-review <sha256:...>] | --show-memory-guidance --expect-memory-review <sha256:...>] [--memory-criterion <id>] [--predecessor-handoff <previous.json>] [--config <path>] [--json]
  cairn task draft-goal-next-batch <accepted-handoff.json> --max-model-requests <n> [--limit <1..8>] --workspace <path> --state-dir <path> [--config <path>] [--json]
  cairn task review-goal-continuation <accepted-handoff.json> --match-plan <task:task-revision:definition-revision> --max-model-requests <n> --workspace <path> --state-dir <path> [--config <path>]
  cairn task start-reviewed-goal-continuation <review.json> --confirm-digest <sha256:...> --reason <explicit decision> [--accepted-at <UTC RFC3339Nano>] --workspace <path> --state-dir <path> [--config <path>] [--json]
  cairn task goal-continuation-status <review.json> --workspace <path> --state-dir <path> [--config <path>]
  cairn task prepare-goal-next <handoff.json> --task-id <id> --sequence-digest <sha256:...> --plan-digest <sha256:...> --config-fingerprint <sha256:...> --workspace <path> --state-dir <path> [--expect-memory-review <sha256:...>] [--config <path>] [--json]
  cairn task goal-fanout-preview <manifest.json> [--json]
  cairn task start-goal-next <task-id> --goal-handoff <file> --sequence-digest <sha256:...> --revision <n> --workflow-id <id> --definition-revision <n> --workspace <path> --state-dir <path> [--config <path>] [--json]
  cairn task review-prepared-goal-worker-memory <handoff.json> --predecessor-handoff <file> --memory-criterion <id> --workspace <path> --state-dir <path> [--config <path>] [--json]
  cairn task start-goal-next-with-memory <task-id> --goal-handoff <file> --sequence-digest <sha256:...> --revision <n> --workflow-id <id> --definition-revision <n> --predecessor-handoff <file> --memory-criterion <id> --expect-memory-reference <sha256:...> --workspace <path> --state-dir <path> [--config <path>] [--json]
  cairn task replan-goal-sequence <handoff.json> [--extend-accepted] (--item <criterion:task:task-revision:definition-revision> ... | --match-plan <task:task-revision:definition-revision> ...) --workspace <path> --state-dir <path> [--config <path>]
  cairn task goal-criteria <goal-task-id> <ordered.json> --task-revision <n> [--require-covered] --workspace <path> --state-dir <path> [--config <path>] [--json]
  cairn task goal-progress <goal-task-id> <ordered.json> --task-revision <n> --workspace <path> --state-dir <path> [--config <path>] [--resume-from <previous.json>] [--json]
  cairn task next-preview <goal-task-id> <ordered.json> --task-revision <n> --workspace <path> --state-dir <path> [--resume-from <previous.json>] [--json]
    Ordered file: {"candidates":[{"task_id":"...","criterion_id":"...","plan":{"task_revision":1,"definition_revision":1,"digest":"sha256:..."}}]}
    Read-only. Uses your ordering; does not run any task or declare the goal complete.
  cairn task save-plan <task-id> --task-revision <n> --plan-digest <sha256:...> [--expected-revision <n>] [--max-model-requests <n>] [--projected-base <sha>] [scope flags] [--json]
  cairn task plan-ready <task-id> --task-revision <n> --definition-revision <n> --plan-digest <sha256:...> [--projected-status] [scope flags] [--json]
    --projected-status: require a saved projected plan. Success means a local match only;
    no remote identity verification, run view creation or execution. Projected plans are review-only.
  cairn task plan-admission <task-id> --task-revision <n> --definition-revision <n> --plan-digest <sha256:...> [scope flags] [--json]
  cairn task prepare-reviewed-plan <task-id> --task-revision <n> --definition-revision <n> --plan-digest <sha256:...> --config-fingerprint <sha256:...> [scope flags] [--json]
  cairn task run-reviewed-plan <task-id> --task-revision <n> --definition-revision <n> --plan-digest <sha256:...> --config-fingerprint <sha256:...> [scope flags] [--json]
  cairn task delivery-check <task-id> --head <full-sha1> --expect-seq <workflow-sequence> [--projected-base <full-sha1>] [scope flags] [--json]
    Read-only: compare a reviewed task at human acceptance with a clean, local single-parent candidate.
    Requires /usr/bin/git with --no-lazy-fetch, a standard SHA-1 clone and a v2 index.
    Up to 2048 workspace entries, 4 MiB per file, 16 MiB total (24 MiB with --projected-base).
    No untracked/ignored inputs, links or filters. Projected mode checks that excluded files
    are currently absent and their committed entries unchanged from the specified parent.
    Reports current materialization only; does not prove historical HEAD or grant acceptance.
    Optional offline Issue binding: --issue-repository fxbin/cairn --issue <n> --issue-revision <sha256:...>
    --task-revision <n> --plan-digest <sha256:...> [--expect-binding <sha256:...>], without --projected-base.
    Add both --issue-repository-id 1339594836 and --issue-id <database-id> and require --expect-binding
    to recheck current public Issue metadata anonymously. No proof of prior content or a PR link.
  cairn task issue-plan-check <task-id> --workspace <path> --state-dir <path> --task-revision <n>
    --definition-revision <n> --plan-digest <sha256:...> --issue-repository fxbin/cairn
    --issue-repository-id 1339594836 --issue <n> --issue-id <id> --issue-revision <sha256:...> [--config <path>] [--json]
    Anonymously recheck current public Issue metadata against an unassigned task and its saved plan.
    Exit 0 for source_metadata_matches_plan, 4 for stale or blocked. No execution or approval.
  cairn task issue-observe --issue <n> [--json]
    Anonymously reads public fxbin/cairn Issue metadata only. No content proof, task creation or approval.
  cairn task pr-ci-observe --pr <n> --run <n> --expect-head <full-sha1> [--json]
  cairn task pr-ci-observe --pr <n> --run <n> --expect-head <full-sha1> --check-runs --expect-base <full-sha1> --expect-attempt <n> [--premerge] [--checkout-catalog [--checkout-evidence]] [--json]
    Read anonymous public check-run links only; does not verify checkout identity or authorize approval/merge.
    --checkout-catalog also compares the complete four-entry artifact catalog against attempt 1 job steps.
    With --checkout-catalog --json, --checkout-evidence includes the five v2 job steps for later offline use.
    Separately obtain the exact ZIPs and freeze independent anchors; this output does not prove execution.
    Requires --expect-attempt 1; missing, extra, expired or mismatched entries fail. No downloads.
    JSON contains check_runs and artifacts; does not replace the offline checkout bundle.
    Reads public Cairn CI metadata only; never proves the checkout or authorizes a merge.
  cairn task pr-checkout-inspect --pr <n> --run <n> --attempt <n> --expect-base <sha1> --expect-head <sha1> --expect-integration <sha1> [--json]
    Offline fxbin/cairn main only. Supply independent full lowercase SHA-1 anchors.
    Stdin: one JSON object (256 KiB max), schema="cairn-pr-checkout-bundle-v2", jobs[4], artifacts[4].
    Job: id, run_id, run_attempt, head_sha, name, status, conclusion, check_run_id, steps.
    Step: number, name, status, conclusion. Artifact: id, name, digest, zip_base64 (16 KiB decoded).
    Untrusted consistency only. Never authenticates checkout, approves or authorizes a merge.
    Combined mode adds --expect-workflow <id> and --reviewed-workflow-sha256 <sha256:...> (both required).
    Supply the approved SHA-256 independently, not from the evidence. Stdin then uses one JSON object
    (2 MiB max), schema="cairn-pr-checkout-source-v1", with checkout (the v2 object above),
    check_runs (the JSON object from pr-ci-observe --check-runs --json, 16 KiB max),
    and workflow_proof (commit_base64, root_tree_base64, github_tree_base64, workflows_tree_base64,
    workflow_blob_base64; raw Git object bodies, padding required, 64 KiB for commit and 256 KiB each for others).
    --require-catalog: combined mode with attempt 1 only; schema="cairn-pr-checkout-source-catalog-v1".
    Replace top-level check_runs with catalog (saved check_runs and artifacts, 32 KiB max); keep checkout
    and workflow_proof. The four ZIPs must match catalog IDs, names, lengths and digests.
    Direct alternative schema="cairn-pr-checkout-source-capture-v1": capture (unmodified
    --checkout-evidence JSON, 32 KiB max), archives (four id and zip_base64 pairs, 128 KiB
    total JSON and 16 KiB per decoded ZIP), workflow_proof (same as above). No paths, URLs or copied names/digests.
    All inputs are offline; does not authenticate their origin or prove what GitHub selected or executed.
  cairn task pr-snapshot-check <task-id> --head <full-sha1> --expect-seq <n> [scope flags] [--json]
    Stdin: one offline Anchor/Pull/Run JSON object (64 KiB max). No remote action or approval.
    Strict mode adds all flags below with independently obtained values, not copied from the snapshot:
      --issue-repository fxbin/cairn --issue-repository-id 1339594836 --issue <n> --issue-id <id>
      --issue-revision <sha256:hex> --expect-pull <n> --expect-workflow <id> --expect-run <id>
      --expect-attempt <n> --expect-integration <full-sha1>
    Optional in strict mode: --expect-task-digest <sha256:hex> pins task_digest retained independently
    from Issue-bound delivery-check --json. Not binding_digest or proof of the GitHub link.
  cairn task progress <task-id> --revision <n> [--summary <text>] [--remaining <item> ...] [scope flags] [--json]
  cairn task run <task-id> --revision <n> --assignment <id> --session <id> [--previous-run <run-id>] [scope flags] [--json]
  cairn task automate <task-id> --revision <n> [--rework-attempts <n>] [scope flags] [--json]
  cairn task continue <task-id> [--goal-handoff <file> --sequence-digest <digest> --workspace <path> --state-dir <path>] [scope flags] [--json]
    With a goal handoff, continue only the already-started current task; never start it for the first time.
  cairn task pause|resume|cancel <task-id> --revision <n> [scope flags] [--json]
  cairn task complete <task-id> --revision <n> --run <run-id> [--goal-handoff <file> --sequence-digest <digest> --workspace <path> --state-dir <path>] [scope flags] [--json]
  cairn workflow project-verify <local-create|local-plan|local-save-plan|preview|run|review|status> --stdin  # explicit version 1 typed JSON; no configuration or credential loading
    Requires a preprovisioned canonical private state directory layout; see the subcommand usage.
  cairn workflow isolated-rehearse --retain --candidate [--json]
  cairn workflow isolated-candidate-status <launch-id>
  cairn workflow builder-preview <proposal.json> --intent <text> [scope flags] [--json]
  cairn workflow builder-agent-series-preview <series-id> <draft-id> --revision <n> --preset <name> --first-at <RFC3339> --interval <duration> --window <duration> --count <n>
  cairn workflow builder-agent-series-run <series-id> <draft-id> --revision <n> --preset <name> --first-at <RFC3339> --interval <duration> --window <duration> --count <n> --confirm-digest <sha256:...>
  cairn workflow memory-preview <workflow-id> --step <id> [--ttl <duration>] [--workspace <path>] [--state-dir <path>] [--json]
  cairn workflow memory-capture <workflow-id> --step <id> [--ttl <duration>] --confirm-digest <sha256:...> [--workspace <path>] [--state-dir <path>] [--json]
  cairn workflow builder-agent-series-status <series-id> [--workspace <path>] [--state-dir <path>] [--json]
  cairn workflow builder-agent-template dual-review --intent <text> [scope flags] --json
  cairn workflow builder-agent-template case-assignment --roles <file> --intent <text> --workspace <path> --state-dir <path> [--config <path>] --json
    Offline template: two independent reviews, then synthesis and a human gate. Does not save, schedule or run.
  cairn workflow builder-agent-role-inspect <draft-id> --revision <n> --draft-digest <sha256:...> --role <role-a|role-b> --workspace <path> --state-dir <path> [--json]
    Read one frozen case role and static limits; no configuration or runtime access (does not take --config).
  cairn workflow builder-agent-draft-preview --preset <name> --intent <text> [scope flags] [--json]
  cairn workflow builder-agent-draft-generate --preset <name> --intent <text> --confirm-digest <sha256:...> [scope flags] --json
  cairn workflow builder-agent-preview <draft-id> --revision <n> --preset <name> --launch-id <id> [scope flags] [--json]
  cairn workflow builder-agent-root-pair <draft-id> --fixtures <file> --revision <n> --draft-digest <sha256:...> --launch-id <id> [--confirm-digest <sha256:...>] [--workspace <path>] [--state-dir <path>] [--json]
  cairn workflow builder-agent-root-pair <launch-id> --status [--workspace <path>] [--state-dir <path>] [--json]
  cairn workflow builder-agent-root-pair <launch-id> --join-preview --fixtures <file> [--show-output] [--workspace <path>] [--state-dir <path>] [--json]
  cairn workflow builder-agent-join-target-preview <target-draft-id> <bindings.json> --launch-id <id> --fixtures <file> --revision <n> --draft-digest <sha256:...> --target-node <id> --workspace <path> --state-dir <path> [--json]
    Inspect provenance for one empty normalize_text root. No import, execution or confirmation digest.
  cairn workflow builder-agent-status <launch-id> [--ready-wave] [--workspace <path>] [--state-dir <path>] [--json]
  cairn workflow builder-data-bindings <draft-id> <root-inputs.json> --revision <n> --draft-digest <sha256:...> --workspace <path> --state-dir <path> [--config <path>] --json
    root-inputs uses {"inputs":[{"node_id":"root","text":"..."}]}; outputs bindings only, not a review or run (8 KiB file limit).
  cairn workflow builder-data-preview <draft-id> <bindings.json> --revision <n> --draft-digest <sha256:...> [--max-parallel <1–6>] [scope flags] [--json]
  cairn workflow builder-data-run <draft-id> <bindings.json> --revision <n> --draft-digest <sha256:...> --confirm-digest <sha256:...> [--max-parallel <1–6>] [--record-receipt] [--require-review-ready] [scope flags] [--json]
  cairn workflow builder-data-receipt <sha256:...> [--explain-node <id> | --blocked-by <id> | --review-blockers] [--require-review-ready] [scope flags] [--json]
  cairn workflow builder-agent-cancel-pending <launch-id> --seq <n> --reason <text> [--workspace <path>] [--state-dir <path>] [--json]
  cairn workflow builder-agent-start <draft-id> --revision <n> --preset <name> --launch-id <id> --confirm-digest <sha256:...> [scope flags] [--json]
  cairn workflow builder-save <draft-id> <proposal.json> --intent <text> --expected-revision <n> --confirm-digest <sha256:...> [--from-agent-candidate] [scope flags] [--json]
    --from-agent-candidate reads the unchanged template or model candidate JSON line; confirm its review.digest separately.
  cairn workflow builder-get <draft-id> [--revision <n>] [scope flags] [--json]
  cairn workflow builder-schedule-preview <draft-id> --revision <n> --draft-digest <sha256:...> --first-at <RFC3339> --interval <duration> --window <duration> --count <n> [scope flags] [--json]
  cairn workflow builder-schedule-simulate <draft-id> [same preview flags] --preview-digest <sha256:...> --observe-at <RFC3339> [scope flags] [--json]
  cairn workflow builder-schedule-dry-run <draft-id> [same simulation flags] --fixture <mock-results.json> [scope flags] [--json]
  cairn workflow status <workflow-id> [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  cairn workflow run <task> [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  cairn workflow resume <workflow-id> [--seq <n>] [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  cairn workflow accept <workflow-id> [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  cairn workflow definitions|history [scope flags] [--json]
  cairn workflow evidence <instance|data-receipt|model-attempt> <id> [--expected-seq <n>] [scope flags] [--json]
  cairn workflow builder-artifact-save <attempt-id> <exact-output-file> [scope flags] [--json]
  cairn workflow builder-artifact-input-preview <draft-id> <bindings.json> --revision <n> --draft-digest <sha256> --target-node <id> (--artifact-digest <sha256> [--source-field <field>] | --from-workflow <id> --from-node <id> --from-attempt <n> --from-ref <sha256>) [scope flags] [--json]
  cairn workflow builder-artifact-input-run <draft-id> <bindings.json> --revision <n> --draft-digest <sha256> --target-node <id> (--artifact-digest <sha256> [--source-field <field>] | --from-workflow <id> --from-node <id> --from-attempt <n> --from-ref <sha256>) --confirm-digest <sha256> [scope flags] [--json]
  cairn workflow artifact-ref <instance|data-receipt|model-attempt> <id> <node-id> [--attempt <n>] [--expected-ref <sha256>] [scope flags] [--json]
  cairn workflow save-definition <draft.json> [--expected-revision <n>] [scope flags] [--json]
  cairn workflow schedule-register <schedule-id> <task-id> --task-revision <n> --definition-revision <n> --plan-digest <sha256:...> --config-fingerprint <sha256:...> --first-at <RFC3339> --interval <duration> [--miss skip|run_once|fail] [scope flags] [--json]
  cairn workflow schedule-registration <schedule-id> [scope flags] [--json]
  cairn workflow schedule-check <schedule-id> [scope flags] [--json]
  cairn workflow schedule-tail-opt-in-preview <schedule-id> --expires-at <RFC3339> [scope flags] [--json]
  cairn workflow schedule-tail-opt-in-confirm <schedule-id> --expires-at <RFC3339> --confirm-digest <sha256:...> [scope flags] [--json]
  cairn workflow schedule-tail-opt-in-status <schedule-id> [scope flags] [--json]
  cairn workflow schedule-tail-opt-in-revoke <schedule-id> --confirm-digest <sha256:...> [scope flags] [--json]
  cairn workflow schedule-authorization-preview <schedule-id> --expires-at <RFC3339> [scope flags] [--json]
  cairn workflow schedule-authorize <schedule-id> --expires-at <RFC3339> --confirm-digest <sha256:...> [scope flags] [--json]
  cairn workflow schedule-authorization <schedule-id> [scope flags] [--json]
  cairn workflow schedule-continuation-preview <schedule-id> --expires-at <RFC3339> [scope flags] [--json]
  cairn workflow schedule-continuation-confirm <schedule-id> --expires-at <RFC3339> --confirm-digest <sha256:...> [scope flags] [--json]
  cairn workflow schedule-continuation-status <schedule-id> [scope flags] [--json]
  cairn workflow schedule-continuation-revoke <schedule-id> --confirm-digest <sha256:...> [scope flags] [--json]
  cairn workflow schedule-continuation-run <schedule-id> --confirm-digest <sha256:...> [scope flags] [--json]
  cairn workflow schedule-await <schedule-id> --confirm-digest <sha256:...> [scope flags] [--json]
  cairn workflow schedule-await-with-tail <schedule-id> --confirm-digest <sha256:...> --tail-digest <sha256:...> [scope flags] [--json]
  cairn workflow schedule-host-preview <manifest.json> [scope flags] [--json]
  cairn workflow schedule-host-run <manifest.json> --plan-digest <sha256:...> [scope flags] [--json]
    Host manifest: {"entries":[{"schedule_id":"id","start_digest":"sha256:...","tail_digest":"sha256:..."}]}
  cairn workflow recurring-preview <series-id> <recipe-task> --task-revision <n> --definition-revision <n> --plan-digest <sha256:...> --first-at <RFC3339> --interval <duration> --window <duration> --count <n> [--sequential] [--max-model-requests-per-slot <n>] [scope flags] [--json]
  cairn workflow recurring-confirm <series-id> <recipe-task> [same preview flags] --confirm-digest <sha256:...> [scope flags] [--json]
  cairn workflow recurring-cycle-export <series-id> --slot <n> [--slot <n> ...] --workspace <path> --state-dir <path> [--config <path>] [--expect-digest <sha256:...>]
  cairn workflow recurring-next <series-id> --workspace <path> --state-dir <path> [--config <path>] [--for-continue] [--json]
  cairn workflow recurring-status <series-id> [--results] [scope flags] [--json]
  cairn workflow recurring-revoke <series-id> --confirm-digest <sha256:...> [scope flags] [--json]
  cairn workflow recurring-slot-prepare <series-id> --index <n> --confirm-digest <sha256:...> [scope flags] [--json]
  cairn workflow recurring-slot-status <series-id> --index <n> [scope flags] [--json]
  cairn workflow recurring-run <series-id> --confirm-digest <sha256:...> [--first-only] [scope flags] [--json]
    --first-only runs slot 1 of a sequential series and returns; later slots require explicit continuation.
  cairn workflow recurring-continue <series-id> --confirm-digest <sha256:...> --slot <n> [scope flags] [--json]
    Run one future sequential slot after explicit acceptance of every preceding slot.
  cairn workflow schedule-wake-status <schedule-id> [scope flags] [--json]
  cairn workflow schedule-watch <schedule-id> --workspace <path> --state-dir <path> --timeout <duration> [--config <path>] [--json]
  cairn workflow schedule-dispatch-status <schedule-id> [scope flags] [--json]
  cairn workflow schedule-revoke <schedule-id> --confirm-digest <sha256:...> [scope flags] [--json]
  cairn workflow schedule-preview --at <RFC3339> --due <RFC3339> --interval <duration> [--miss skip|run_once|fail] [--paused] [--assume-runtime] [--assume-owner] [--json]
  cairn workflow start <definition-id> --revision <n> [scope flags] [--json]
  cairn workflow pause|continue|cancel <workflow-id> --seq <n> --reason <text> [scope flags] [--json]
  cairn workflow approve|reject <workflow-id> <step-id> --seq <n> --reason <text> [--run <id> --operation <id> --fingerprint <digest>] [scope flags] [--json]
  cairn workflow retry <workflow-id> <step-id> --seq <n> --reason <text> [scope flags] [--json]
  cairn workflow reconcile <workflow-id> <step-id> --seq <n> --reason <text> --run <id> --operation <id> --verdict <value> [--evidence <ref>] [scope flags] [--json]

  cairn provider models [--query <name>] [--provider <id>] [--tool-call] [--reasoning] [--refresh] [--catalog-url <url>] [--catalog-cache <path>] [--limit <n>] [--json]
  cairn provider probe [--workspace <path>] [--config <path>] [--state-dir <path>] [--probe-tools] [--json]
  cairn provider configure --base-url <url> --model <name> --api-key-env <name> [--admission optional|required] [--save-preset <name>] [--overwrite-preset] [--user] [--overwrite] [--catalog-url <url>] [--catalog-cache <path>] [--workspace <path>] [--json]
  cairn provider admit --evidence <sha256> --decision admitted|rejected --reason <text> [--supersedes <sha256>] [--workspace <path>] [--config <path>] [--state-dir <path>]
  cairn provider status [--workspace <path>] [--config <path>] [--state-dir <path>] [--json]
  cairn init [--base-url <url>] [--model <name>] [--api-key-env <name>] [--catalog-url <url>] [--workspace <path>]
  cairn tui [--workspace <path>] [--local] [--admission optional|required] [--catalog-url <url>] [--catalog-cache <path>]

Scope flags:
  --workspace <path> --state-dir <path> --config <path>

Exit status:
  0 completed   2 usage/config   3 policy denied   4 failed
  5 cancelled   6 approval required   7 reconciliation required   8 state corrupt
`)
}

// stringList 支持 repeatable --task 参数，同时保留传入任务 ID 的顺序。
type stringList []string

// String 返回 flag 包显示的任务 ID 列表。
func (values *stringList) String() string { return strings.Join(*values, ",") }

// Set 追加一个非空任务 ID；空值会在参数解析阶段失败。
func (values *stringList) Set(value string) error {
	if strings.TrimSpace(value) == "" {
		return errors.New("task ID must not be empty")
	}
	*values = append(*values, value)
	return nil
}

// writeJSONChecked 将值完整编码为一行 JSON，并把编码或写入失败返回调用方。
