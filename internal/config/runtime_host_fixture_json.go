// [INPUT]: 已受证的固定 V2 本机夹具 JSON 原字节。
// [OUTPUT]: 由原安全默认值构造的严格、无环境覆盖的有限配置，不读取任何其它文件。
// [POS]: 仅供显式隔离 Host V2；普通 Config.Load 保持原解析、默认路径与环境语义。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/contract"
)

const RuntimeHostFixtureConfigMaxBytes = 64 * 1024

var ErrRuntimeHostFixtureConfig = errors.New("explicit bounded V2 fixture JSON configuration required")

// runtimeHostFixtureJSON 只接受本次固定夹具用到的字段，排除文件提示、模式、预设、
// 外部工具、配置包含/别名及任意验证路径；不从不明字段推导权限。
type runtimeHostFixtureJSON struct {
	Version  int    `json:"version"`
	Preset   string `json:"preset"`
	Provider struct {
		ID             string `json:"id"`
		Admission      string `json:"admission"`
		Protocol       string `json:"protocol"`
		BaseURL        string `json:"base_url"`
		Model          string `json:"model"`
		APIKeyEnv      string `json:"api_key_env"`
		RequestTimeout string `json:"request_timeout"`
		Capability     struct {
			ToolCalls      bool `json:"tool_calls"`
			StreamingUsage bool `json:"streaming_usage"`
		} `json:"capability"`
	} `json:"provider"`
	Policy struct {
		Write string `json:"write"`
		Exec  string `json:"exec"`
	} `json:"policy"`
	Verification struct {
		Commands []struct {
			ID   string   `json:"id"`
			Argv []string `json:"argv"`
			CWD  *string  `json:"cwd,omitempty"`
		} `json:"commands"`
		VolatilePaths []string `json:"volatile_paths"`
	} `json:"verification"`
}

// LoadRuntimeHostFixtureJSON 从同一已验证的有界字节构造固定 V2 配置。
// 不调用普通 Load、凭据解析或文件提示展开；环境覆盖不参与该夹具。
func LoadRuntimeHostFixtureJSON(raw []byte) (Config, error) {
	return loadRuntimeHostFixtureJSONExact(raw, []string{"/usr/bin/grep", "-x", "fixture-result", "answer.txt"})
}

// loadRuntimeHostFixtureJSONExact 只由闭合固定命令的专用入口调用，其他解析边界保持不变。
func loadRuntimeHostFixtureJSONExact(raw []byte, fixedArgv []string) (Config, error) {
	if len(raw) == 0 || len(raw) > RuntimeHostFixtureConfigMaxBytes {
		return Config{}, ErrRuntimeHostFixtureConfig
	}
	for _, name := range []string{"AGENT_BASE_URL", "AGENT_MODEL", "AGENT_API_KEY_ENV", "AGENT_MAX_TURNS", "AGENT_MAX_TOOL_CALLS", "AGENT_MAX_INPUT_TOKENS", "AGENT_MAX_OUTPUT_TOKENS", "AGENT_MAX_WALL_TIME", "AGENT_MAX_COST_USD", "CAIRN_TASK_PARALLEL_V2_NO_KEY"} {
		if _, set := os.LookupEnv(name); set {
			return Config{}, ErrRuntimeHostFixtureConfig
		}
	}
	normalized, err := canonicaljson.NormalizeObjectMembers(raw)
	if err != nil {
		return Config{}, ErrRuntimeHostFixtureConfig
	}
	var doc runtimeHostFixtureJSON
	if err := json.Unmarshal(normalized, &doc); err != nil {
		return Config{}, ErrRuntimeHostFixtureConfig
	}
	exact, err := canonicaljson.Marshal(doc)
	if err != nil || !bytes.Equal(normalized, exact) {
		return Config{}, ErrRuntimeHostFixtureConfig
	}
	p := doc.Provider
	dest, err := url.Parse(p.BaseURL)
	timeout, timeoutErr := time.ParseDuration(p.RequestTimeout)
	if err != nil || dest == nil || dest.Scheme != "http" || dest.Hostname() != "127.0.0.1" || dest.Port() == "" ||
		dest.User != nil || dest.RawQuery != "" || dest.Fragment != "" || dest.Path != "/v1" ||
		timeoutErr != nil || timeout <= 0 || timeout > 2*time.Minute || p.ID != contract.ProviderIDCustom ||
		p.Admission != ProviderAdmissionRequired || p.Protocol != ProtocolOpenAIChatCompletions ||
		p.APIKeyEnv != "CAIRN_TASK_PARALLEL_V2_NO_KEY" || p.Model == "" || len(p.Model) > 160 || strings.TrimSpace(p.Model) != p.Model ||
		!p.Capability.ToolCalls || !p.Capability.StreamingUsage || doc.Version != CurrentVersion ||
		doc.Preset != PresetCoding || doc.Policy.Write != "ask" || doc.Policy.Exec != "ask" ||
		doc.Verification.VolatilePaths == nil || len(doc.Verification.VolatilePaths) != 0 || len(doc.Verification.Commands) != 1 {
		return Config{}, ErrRuntimeHostFixtureConfig
	}
	port, nerr := strconv.Atoi(dest.Port())
	if nerr != nil || port < 1 || port > 65535 {
		return Config{}, ErrRuntimeHostFixtureConfig
	}
	cmd := doc.Verification.Commands[0]
	if cmd.ID != "check" || !slices.Equal(cmd.Argv, fixedArgv) ||
		cmd.CWD != nil && *cmd.CWD != "" && *cmd.CWD != "." {
		return Config{}, ErrRuntimeHostFixtureConfig
	}
	cfg := Defaults()
	cfg.Provider = ProviderConfig{BaseURL: p.BaseURL, Model: p.Model, APIKeyEnv: p.APIKeyEnv, RequestTimeout: p.RequestTimeout, ID: p.ID, Admission: p.Admission, Protocol: p.Protocol,
		Capability: &ProviderCapabilityConfig{ToolCalls: true, StreamingUsage: true}}
	cfg.Policy.Write, cfg.Policy.Exec = doc.Policy.Write, doc.Policy.Exec
	command := VerificationCommand{ID: cmd.ID, Argv: cmd.Argv}
	if cmd.CWD != nil {
		command.CWD = *cmd.CWD
	}
	cfg.Verification = VerificationConfig{VolatilePaths: doc.Verification.VolatilePaths, Commands: []VerificationCommand{command}}
	if err := ApplyPreset(&cfg, PresetCoding); err != nil {
		return Config{}, ErrRuntimeHostFixtureConfig
	}
	return cfg, nil
}
