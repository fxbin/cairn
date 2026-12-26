// [INPUT]: 独立配置、会话选择、本次只读授权和用户消息。
// [OUTPUT]: 个人助手的准入、单轮问答和中断收尾。
// [POS]: 只绑定私有状态根。与其他宿主共用 Boot、准入和事件写入。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/domain"
)

const AssistantQuestionLimit = 8 << 10

var assistantSessionID = regexp.MustCompile("^chat_[0-9]{1,20}_[A-Za-z0-9_-]{22}$")

// AssistantScope 只接受已装配的配置。模型准入和会话使用同一个私有目录身份。
type AssistantScope struct {
	StateDir string
	Config   config.Config
}

// AssistantMessage 空会话开启新对话。交互入口可指定刚展示的链尾防止并发串话。
type AssistantMessage struct {
	SessionID string
	Previous  domain.RunID
	Text      string
}

// assistantRoot 默认状态根解析失败时禁止回退当前目录。
func assistantRoot(stateDir string) (string, error) {
	if stateDir == "" {
		stateDir = DefaultStateDir()
		if !filepath.IsAbs(stateDir) {
			return "", errors.New("assistant requires an absolute user state directory")
		}
	}
	root, err := filepath.Abs(filepath.Join(stateDir, "assistant-v1"))
	if err != nil {
		return "", err
	}
	if err = checkSidePathType(root, true); err != nil {
		return "", err
	}
	return root, nil
}

// prepare 先校验配置，再建立准入身份。该目录不作为工具或规约来源。
func (s AssistantScope) prepare() (string, error) {
	if s.Config.Preset != config.PresetAssistant {
		return "", errors.New("assistant configuration required")
	}
	if err := config.Validate(s.Config); err != nil {
		return "", err
	}
	if _, err := resolveProviderCard(s.Config); err != nil {
		return "", err
	}
	root, err := assistantRoot(s.StateDir)
	if err != nil {
		return "", err
	}
	if err = os.MkdirAll(root, 0700); err != nil {
		return "", err
	}
	return root, nil
}

// ProbeAssistant 只在用户主动探测时发送合成两程请求，不传递对话。
func (service Service) ProbeAssistant(ctx context.Context, s AssistantScope) (ProviderProbeResult, error) {
	root, err := s.prepare()
	if err != nil {
		return ProviderProbeResult{}, err
	}
	return service.CheckProvider(ctx, CheckProviderOptions{Config: s.Config, Workspace: root, StateDir: root, ProbeTools: true})
}

// AdmitAssistant 在助手的证据分区内确认用户选中的探测。不会调用模型。
func (service Service) AdmitAssistant(ctx context.Context, s AssistantScope, evidence, supersedes string) (string, error) {
	root, err := s.prepare()
	if err != nil {
		return "", err
	}
	_, request, err := admissionProfile(s.Config)
	if err != nil {
		return "", err
	}
	return service.ConfirmProviderAdmission(ctx, ConfirmProviderAdmissionOptions{
		Workspace: root, StateDir: root, Config: s.Config, ConfigFingerprint: s.Config.Fingerprint(), RequestProfileFingerprint: request,
		EvidenceFingerprint: evidence, Supersedes: supersedes, Reason: "用户显式确认个人助手模型准入",
	})
}

// assistantStorage 拒绝目录替换和跨会话寻址。每个会话独占锁、日志和制品。
func assistantStorage(root, id string) (string, string, error) {
	if !assistantSessionID.MatchString(id) {
		return "", "", fmt.Errorf("%w: invalid assistant session id", ErrSessionContinuation)
	}
	dir := filepath.Join(root, id)
	if err := checkSidePathType(dir, true); err != nil {
		return "", "", err
	}
	hash, err := WorkspaceHash(root, config.Defaults())
	if err != nil {
		return "", "", err
	}
	if err = checkSideStorage(dir, hash); err != nil {
		return "", "", err
	}
	return dir, hash, nil
}

// AskAssistant 在请求前校验旧对话，随后由 Run 在锁内复核唯一链尾。
func (service Service) AskAssistant(ctx context.Context, s AssistantScope, message AssistantMessage) (RunResult, error) {
	if err := ctx.Err(); err != nil {
		return RunResult{}, err
	}
	if strings.TrimSpace(message.Text) == "" || len(message.Text) > AssistantQuestionLimit || !utf8.ValidString(message.Text) {
		return RunResult{}, errors.New("assistant requires a non-empty UTF-8 question of at most 8192 bytes")
	}
	id := message.SessionID
	if id == "" {
		if message.Previous != "" {
			return RunResult{}, ErrSessionContinuation
		}
		id = domain.NewID("chat")
	} else if !assistantSessionID.MatchString(id) {
		return RunResult{}, ErrSessionContinuation
	}
	root, err := s.prepare()
	if err != nil {
		return RunResult{}, err
	}
	dir, hash, err := assistantStorage(root, id)
	if err != nil {
		return RunResult{}, err
	}
	cfg := s.Config
	if err = enforceAdmissionGate(root, hash, cfg); err != nil {
		return RunResult{}, fmt.Errorf("%w (cairn assistant probe / cairn assistant admit)", err)
	}
	options := RunOptions{Task: message.Text, Config: cfg, Workspace: root, StateDir: dir, SessionID: id,
		sideAdmissionStateDir: &root, DisableUserInstructions: true}
	var history []AssistantTurn
	if message.SessionID != "" {
		history, err = readAssistantHistory(ctx, dir, hash, id)
		if err != nil {
			return RunResult{}, err
		}
		last := history[len(history)-1]
		if last.ConfigFingerprint != cfg.Fingerprint() || last.AgentDigest != cfg.Agent.Fingerprint() {
			return RunResult{}, ErrConfigDrift
		}
		if last.State == domain.RunRunning || last.State == domain.RunCreated || last.State == domain.RunCancelling {
			return RunResult{}, fmt.Errorf("%w: 上次会话尚未结束。确认上次进程已退出后，可执行 cairn assistant abort --session %s --run %s", ErrActiveRun, id, last.RunID)
		}
		if message.Previous != "" && last.RunID != message.Previous {
			return RunResult{}, ErrSessionContinuation
		}
		options.PrevRunID = last.RunID
		options.RequireSessionTail = true
	}
	now := time.Now()
	options.PriorContext, err = s.assistantContext(history, now)
	if err != nil {
		return RunResult{}, err
	}
	if len(cfg.AssistantAccess) > 0 {
		service.personalRegistry, err = s.personalRegistry(now)
		if err != nil {
			return RunResult{}, err
		}
	}
	return service.Run(ctx, options)
}

// AbortAssistant 只收尾指定会话的精确链尾。通用 Abort 复核配置、锁和终态，不重派模型。
func (service Service) AbortAssistant(ctx context.Context, s AssistantScope, id string, run domain.RunID) error {
	if run == "" || !assistantSessionID.MatchString(id) {
		return ErrSessionContinuation
	}
	root, err := s.prepare()
	if err != nil {
		return err
	}
	dir, hash, err := assistantStorage(root, id)
	if err != nil {
		return err
	}
	history, err := readAssistantHistory(ctx, dir, hash, id)
	if err != nil {
		return err
	}
	if history[len(history)-1].RunID != run {
		return ErrSessionContinuation
	}
	_, err = service.Abort(ctx, AbortOptions{Workspace: root, StateDir: dir, Config: s.Config, RunID: run, Reason: "用户显式结束中断的助手会话轮次"})
	return err
}
