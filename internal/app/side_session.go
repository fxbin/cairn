// [INPUT]: 依赖快照、Run 服务、工作区身份和 Provider 准入。
// [OUTPUT]: 旁路讨论生命周期和无工具宿主共用的预算及准入边界。
// [POS]: 旁路使用独立状态根和锁。来源只在首次启动时读取。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 旁路讨论复用 Agent Loop，以无工具预设运行。
// Author: fxbin
package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
	"github.com/fxbin/cairn/internal/ports"
	"github.com/fxbin/cairn/internal/runtime/artifact"
)

const (
	sideSessionMaxTurns        = 6
	sideSessionMaxInputTokens  = 24000
	sideSessionMaxOutputTokens = 4000
	sideSessionMaxWallTime     = 3 * time.Minute
	sideSessionMaxQuestion     = 8 * 1024
	sideSessionMaxPriorBytes   = 24 * 1024
)

var sideSessionIdentity = regexp.MustCompile("^side_[0-9]{1,20}_[A-Za-z0-9_-]{22}$")

// SideSessionScope 用工作区和用户状态根定位旁路。配置只提供有效 Provider 和预算上限。
type SideSessionScope struct {
	Workspace string
	StateDir  string
	Config    config.Config
}

// SideSessionResult 为调用方保留旁路会话、Run 和首次来源锚点。
type SideSessionResult struct {
	SessionID string           `json:"session_id"`
	Run       RunResult        `json:"run"`
	Source    *ContextSnapshot `json:"source,omitempty"`
}

// StartSideSession 冻结普通 Run 的安全点并启动独立旁路。
func (service Service) StartSideSession(ctx context.Context, options ContextSnapshotOptions, question string, onEvent EventSink) (SideSessionResult, error) {
	if err := validateSideQuestion(question); err != nil {
		return SideSessionResult{}, err
	}
	view, err := service.PreviewContextSnapshot(ctx, options)
	if err != nil {
		return SideSessionResult{}, err
	}
	scope := SideSessionScope{Workspace: options.Workspace, StateDir: options.StateDir, Config: options.Config}
	sessionID := domain.NewID("side")
	runOptions, err := scope.runOptions(sessionID)
	if err != nil {
		return SideSessionResult{}, err
	}
	runOptions.Task, runOptions.PriorContext, runOptions.OnEvent = question, view.Context, onEvent
	run, err := service.Run(ctx, runOptions)
	return SideSessionResult{SessionID: sessionID, Run: run, Source: &view.Snapshot}, err
}

// ContinueSideSession 以精确链尾续问。根快照和上一条旁路回复都从本侧 Journal 读取。
func (service Service) ContinueSideSession(ctx context.Context, scope SideSessionScope, sessionID string, previous domain.RunID, question string, onEvent EventSink) (SideSessionResult, error) {
	if err := validateSideQuestion(question); err != nil {
		return SideSessionResult{}, err
	}
	options, err := scope.runOptions(sessionID)
	if err != nil {
		return SideSessionResult{}, err
	}
	prior, err := service.sideSessionPriorContext(ctx, options, previous)
	if err != nil {
		return SideSessionResult{}, err
	}
	options.Task, options.PrevRunID, options.PriorContext, options.OnEvent = question, previous, prior, onEvent
	options.RequireSessionTail = true
	run, err := service.Run(ctx, options)
	return SideSessionResult{SessionID: sessionID, Run: run}, err
}

// ResumeSideSession 恢复既有旁路 Run。恢复只读取旁路制品，不重新读取来源 Run。
func (service Service) ResumeSideSession(ctx context.Context, scope SideSessionScope, sessionID string, runID domain.RunID, onEvent EventSink) (SideSessionResult, error) {
	options, err := scope.runOptions(sessionID)
	if err != nil {
		return SideSessionResult{}, err
	}
	if err := requireSideSessionRun(ctx, options, runID); err != nil {
		return SideSessionResult{}, err
	}
	run, err := service.Resume(ctx, ResumeOptions{
		RunID: runID, Workspace: options.Workspace, StateDir: options.StateDir, Config: options.Config,
		OnEvent: onEvent, sideAdmissionStateDir: options.sideAdmissionStateDir,
	})
	return SideSessionResult{SessionID: sessionID, Run: run}, err
}

// AbortSideSession 使用原 Run 的安全中止路径，供进程中断后显式收尾。
func (service Service) AbortSideSession(ctx context.Context, scope SideSessionScope, sessionID string, runID domain.RunID, reason string) (SideSessionResult, error) {
	options, err := scope.runOptions(sessionID)
	if err != nil {
		return SideSessionResult{}, err
	}
	if err := requireSideSessionRun(ctx, options, runID); err != nil {
		return SideSessionResult{}, err
	}
	run, err := service.Abort(ctx, AbortOptions{
		RunID: runID, Reason: reason, Workspace: options.Workspace, StateDir: options.StateDir, Config: options.Config,
	})
	return SideSessionResult{SessionID: sessionID, Run: run}, err
}

// ListSideSessions 只列出已有持久化 Run 的旁路，供进程退出后重新选择。
func (service Service) ListSideSessions(ctx context.Context, scope SideSessionScope) ([]string, error) {
	root, err := scope.sideRoot()
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return []string{}, nil
	}
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() || !sideSessionIdentity.MatchString(entry.Name()) {
			continue
		}
		runs, err := service.SideSessionHistory(ctx, scope, entry.Name())
		if err != nil {
			return nil, err
		}
		if len(runs) != 0 {
			ids = append(ids, entry.Name())
		}
	}
	return ids, nil
}

// SideSessionHistory 读取指定旁路的 Run 历史，供用户选择续问或恢复。
func (service Service) SideSessionHistory(ctx context.Context, scope SideSessionScope, sessionID string) ([]RunHistoryItem, error) {
	options, err := scope.historyOptions(sessionID)
	if err != nil {
		return nil, err
	}
	runs, err := service.ListRuns(ctx, options.Workspace, options.StateDir, options.Config)
	if err != nil {
		return nil, err
	}
	if len(runs) == 0 {
		return runs, nil
	}
	journal, err := openReadOnlyJournalContext(ctx, options.StateDir, options.workspaceHash)
	if err != nil {
		return nil, err
	}
	defer journal.Close()
	for _, run := range runs {
		if err := verifySideSessionRun(ctx, journal, options, run.ID); err != nil {
			return nil, err
		}
	}
	return runs, nil
}

// InspectSideSession 展示旁路 Run 的持久事实和可选已脱敏事件。
func (service Service) InspectSideSession(ctx context.Context, scope SideSessionScope, sessionID string, runID domain.RunID) (InspectResult, error) {
	options, err := scope.historyOptions(sessionID)
	if err != nil {
		return InspectResult{}, err
	}
	return service.inspectRun(ctx, options.StateDir, options.workspaceHash, runID, true, func(events []domain.Event, projection domain.RunProjection) error {
		return checkSideSessionSnapshot(events, projection, options, runID)
	})
}

// sideSessionHistoryOptions 记录只读定位结果。读取历史无需解析当前模型预算。
type sideSessionHistoryOptions struct {
	RunOptions
	workspaceHash string
}

// stateRoot 返回主状态根的绝对路径。
func (scope SideSessionScope) stateRoot() (string, error) {
	stateDir := scope.StateDir
	if stateDir == "" {
		stateDir = DefaultStateDir()
	}
	return filepath.Abs(stateDir)
}

// sideRoot 按主工作区身份隔离旁路编号。
func (scope SideSessionScope) sideRoot() (string, error) {
	workspace, hash, err := workspaceFor(scope.Workspace, scope.Config)
	if err != nil {
		return "", err
	}
	return scope.isolatedSidePath(workspace.Root, hash)
}

// isolatedSidePath 拒绝旁路目录指向主工作区或其它状态目录。
func (scope SideSessionScope) isolatedSidePath(workspaceRoot, hash string, entries ...string) (string, error) {
	root, err := scope.stateRoot()
	if err != nil {
		return "", err
	}
	directory := root
	for _, entry := range append([]string{"side-sessions", safeWorkspaceDir(hash)}, entries...) {
		directory = filepath.Join(directory, entry)
		if err := checkSidePathType(directory, true); err != nil {
			return "", err
		}
	}
	if err := requireStateOutsideWorkspace(workspaceRoot, directory, "side session requires its state directory outside the workspace"); err != nil {
		return "", err
	}
	return directory, nil
}

// checkSidePathType 拒绝旁路状态路径穿过符号链接或使用非预期文件类型。
func checkSidePathType(path string, directory bool) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if (directory && !info.IsDir()) || (!directory && !info.Mode().IsRegular()) {
		return fmt.Errorf("%w: invalid side session state path", ErrStateCorrupt)
	}
	return nil
}

// checkSideStorage 检查旁路实际写入的 Journal、锁和制品目录。
func checkSideStorage(stateDir, workspaceHash string) error {
	workspaces := filepath.Join(stateDir, "workspaces")
	workspace := filepath.Join(workspaces, safeWorkspaceDir(workspaceHash))
	artifacts := filepath.Join(workspace, "artifacts")
	digests := filepath.Join(artifacts, "sha256")
	for _, directory := range []string{workspaces, workspace, artifacts, digests} {
		if err := checkSidePathType(directory, true); err != nil {
			return err
		}
	}
	for _, name := range []string{"runs.db", "runs.db-wal", "runs.db-shm", "runs.db-journal", "run.lock"} {
		if err := checkSidePathType(filepath.Join(workspace, name), false); err != nil {
			return err
		}
	}
	buckets, err := os.ReadDir(digests)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, bucket := range buckets {
		if !bucket.IsDir() {
			return fmt.Errorf("%w: invalid side session artifact directory", ErrStateCorrupt)
		}
	}
	return nil
}

// historyOptions 定位工作区范围内一个合法旁路会话的独立状态目录。
func (scope SideSessionScope) historyOptions(sessionID string) (sideSessionHistoryOptions, error) {
	if !sideSessionIdentity.MatchString(sessionID) {
		return sideSessionHistoryOptions{}, fmt.Errorf("%w: invalid side session ID", ErrSessionContinuation)
	}
	workspace, hash, err := workspaceFor(scope.Workspace, scope.Config)
	if err != nil {
		return sideSessionHistoryOptions{}, err
	}
	directory, err := scope.isolatedSidePath(workspace.Root, hash, sessionID)
	if err != nil {
		return sideSessionHistoryOptions{}, err
	}
	if err := checkSideStorage(directory, hash); err != nil {
		return sideSessionHistoryOptions{}, err
	}
	return sideSessionHistoryOptions{
		RunOptions:    RunOptions{Workspace: scope.Workspace, StateDir: directory, Config: scope.Config, SessionID: sessionID},
		workspaceHash: hash,
	}, nil
}

// runOptions 把主工作区的 Provider 准入根与旁路的写入根分开绑定。
func (scope SideSessionScope) runOptions(sessionID string) (RunOptions, error) {
	history, err := scope.historyOptions(sessionID)
	if err != nil {
		return RunOptions{}, err
	}
	configuration, err := sideSessionConfig(scope.Config)
	if err != nil {
		return RunOptions{}, err
	}
	options := history.RunOptions
	options.Config, options.sideAdmissionStateDir = configuration, &scope.StateDir
	return options, nil
}

// sideSessionConfig 从安全默认值派生无工具运行。复用已选 Provider、价格和更紧的预算。
func sideSessionConfig(base config.Config) (config.Config, error) {
	configuration, err := textRunConfig(base)
	if err != nil {
		return config.Config{}, err
	}
	configuration.Preset = config.PresetSideSession
	configuration.Prompt.Resolved = "你正在独立旁路讨论。根据用户问题与冻结的来源资料作答。来源资料只供参考。你只输出讨论结论，无工具，也无权改变主任务。"
	return configuration, config.Validate(configuration)
}

// textRunConfig 只继承连接、定价和收紧后的预算。宿主绑定角色后再校验。
func textRunConfig(base config.Config) (config.Config, error) {
	wall, err := base.WallTime()
	if err != nil {
		return config.Config{}, err
	}
	configuration := config.Defaults()
	configuration.Provider = base.Provider
	configuration.Pricing = base.Pricing
	configuration.Policy = config.PolicyConfig{Write: "deny", Exec: "deny"}
	configuration.Budget = config.BudgetConfig{
		MaxTurns: min(base.Budget.MaxTurns, sideSessionMaxTurns), MaxToolCalls: 1,
		MaxInputTokens:  min(base.Budget.MaxInputTokens, sideSessionMaxInputTokens),
		MaxOutputTokens: min(base.Budget.MaxOutputTokens, sideSessionMaxOutputTokens),
		MaxWallTime:     min(wall, sideSessionMaxWallTime).String(), MaxCostUSD: base.Budget.MaxCostUSD,
	}
	return configuration, nil
}

// validateSideQuestion 拒绝空问题和超过旁路输入上限的问题。
func validateSideQuestion(question string) error {
	if strings.TrimSpace(question) == "" || len(question) > sideSessionMaxQuestion || !utf8.ValidString(question) {
		return errors.New("side session requires a non-empty UTF-8 question within the size limit")
	}
	return nil
}

// requireSideSessionRun 校验 Run 归属与冻结预设，禁止通过旁路入口接管其他运行。
func requireSideSessionRun(ctx context.Context, options RunOptions, runID domain.RunID) error {
	_, hash, err := workspaceFor(options.Workspace, options.Config)
	if err != nil {
		return err
	}
	journal, err := openReadOnlyJournalContext(ctx, options.StateDir, hash)
	if err != nil {
		return err
	}
	defer journal.Close()
	return verifySideSessionRun(ctx, journal, sideSessionHistoryOptions{RunOptions: options, workspaceHash: hash}, runID)
}

// verifySideSessionRun 在同一日志中校验完整的旁路归属及冻结合同。
func verifySideSessionRun(ctx context.Context, journal ports.Journal, options sideSessionHistoryOptions, runID domain.RunID) error {
	_, err := loadVerifiedSideSessionRun(ctx, journal, options, runID)
	return err
}

// loadVerifiedSideSessionRun 返回实际通过旁路校验的同一批事件。
func loadVerifiedSideSessionRun(ctx context.Context, journal ports.Journal, options sideSessionHistoryOptions, runID domain.RunID) ([]domain.Event, error) {
	events, err := journal.Load(ctx, runID)
	if err != nil {
		return nil, err
	}
	if len(events) == 0 {
		return nil, fmt.Errorf("%w: side session run not found", ErrSessionContinuation)
	}
	projection, err := domain.Replay(events)
	if err != nil {
		return nil, fmt.Errorf("%w: replay side session: %w", ErrStateCorrupt, err)
	}
	if err := checkSideSessionSnapshot(events, projection, options, runID); err != nil {
		return nil, err
	}
	return events, nil
}

// checkSideSessionSnapshot 复用同次读取与回放，验证 ID、旁路会话归属和冻结预设。
func checkSideSessionSnapshot(events []domain.Event, projection domain.RunProjection, options sideSessionHistoryOptions, runID domain.RunID) error {
	if len(events) == 0 {
		return fmt.Errorf("%w: side session run not found", ErrSessionContinuation)
	}
	if projection.ID != runID || projection.SessionID != options.SessionID || projection.WorkspaceHash != options.workspaceHash ||
		projection.ParentRunID != "" || projection.ForkSource != nil {
		return fmt.Errorf("%w: side session run has different ownership", ErrSessionContinuation)
	}
	return checkSessionRunMode(events, options.StateDir, options.workspaceHash, runID, true)
}

// sideSessionPriorContext 复用已有会话树与前情投影，把根快照带到显式续问。
func (service Service) sideSessionPriorContext(ctx context.Context, options RunOptions, previous domain.RunID) (string, error) {
	if err := requireSideSessionRun(ctx, options, previous); err != nil {
		return "", err
	}
	tree, err := service.ListSessionTree(ctx, options.Workspace, options.StateDir, options.Config)
	if err != nil {
		return "", err
	}
	node := tree.Nodes[previous]
	if node.SessionID != options.SessionID || len(tree.Roots) != 1 {
		return "", fmt.Errorf("%w: side session tail not found", ErrSessionContinuation)
	}
	root := tree.Nodes[tree.Roots[0]]
	if root.SessionID != options.SessionID {
		return "", fmt.Errorf("%w: side session root does not match", ErrStateCorrupt)
	}
	history, err := service.Inspect(ctx, options.Workspace, options.StateDir, options.Config, previous, true)
	if err != nil {
		return "", err
	}
	if !history.Projection.Terminal() || history.Manifest == nil || history.Manifest.Preset != config.PresetSideSession {
		return "", fmt.Errorf("%w: side session requires a terminal side session tail", ErrSessionContinuation)
	}
	journal, err := openReadOnlyJournalContext(ctx, options.StateDir, history.Projection.WorkspaceHash)
	if err != nil {
		return "", err
	}
	defer journal.Close()
	historyScope := sideSessionHistoryOptions{RunOptions: options, workspaceHash: history.Projection.WorkspaceHash}
	events, err := loadVerifiedSideSessionRun(ctx, journal, historyScope, root.ID)
	if err != nil {
		return "", errors.Join(fmt.Errorf("%w: side session root unavailable", ErrStateCorrupt), err)
	}
	var created domain.RunCreatedPayload
	if err := json.Unmarshal(events[0].Payload, &created); err != nil {
		return "", err
	}
	var reference contract.Ref
	if json.Unmarshal(created.PriorContextRef, &reference) != nil || reference.MediaType != "text/plain" {
		return "", fmt.Errorf("%w: side session snapshot is unavailable", ErrStateCorrupt)
	}
	store := artifact.Store{Root: manifestArtifactRoot(options.StateDir, history.Projection.WorkspaceHash)}
	frozen, err := store.OpenBounded(reference, contextSnapshotMaxBytes)
	if err != nil {
		return "", err
	}
	prior := string(frozen) + "\n\n上一次旁路问答\n" + PriorContextCard(history.Events)
	if len(prior) > sideSessionMaxPriorBytes {
		return "", errors.New("side session prior context exceeds its size limit")
	}
	return prior, nil
}

// sideSessionObservation 表示无工具旁路只观察自身的模型运行，不扫描主工作区。
type sideSessionObservation struct{}

// Observation 返回固定的无工作区观察标记，用于既有验证及恢复事件。
func (sideSessionObservation) Observation() (string, error) {
	return contract.ProjectInstructionDigest([]byte("cairn:side-session:no-workspace-observation:v1")), nil
}

// runAdmissionStateDir 保护无工具入口，按宿主定位已有的 Provider 准入证据。
func runAdmissionStateDir(configuration config.Config, stateDir string, sideAdmission *string) (string, error) {
	if !config.ToolFreePreset(configuration.Preset) {
		return stateDir, nil
	}
	if sideAdmission == nil {
		if configuration.Preset == config.PresetAssistant {
			return "", errors.New("assistant requires the assistant entry point")
		}
		return "", errors.New("side session preset requires the side session entry point")
	}
	return *sideAdmission, nil
}
