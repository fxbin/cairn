// [INPUT]: 四协议回环服务和私有临时状态。
// [OUTPUT]: 请求上限、唯一领取、故障与无正文回执回归。
// [POS]: 应用装配验证，无外部网络和真实凭据。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package app

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/domain"
	"github.com/fxbin/cairn/internal/ports"
)

func TestModelSendOnceAcrossProtocols(t *testing.T) {
	for _, protocol := range []string{config.ProtocolOpenAIChatCompletions, config.ProtocolAnthropicMessages, config.ProtocolGeminiGenerate, config.ProtocolOpenAIResponses} {
		t.Run(protocol, func(t *testing.T) {
			state := t.TempDir()
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				entries, err := os.ReadDir(filepath.Join(state, modelSendsDir))
				if err != nil || len(entries) != 1 {
					t.Error("出网前缺少唯一记录")
				}
				var body struct {
					Max        int `json:"max_tokens"`
					Output     int `json:"max_output_tokens"`
					Generation struct {
						Max int `json:"maxOutputTokens"`
					} `json:"generationConfig"`
				}
				if json.NewDecoder(r.Body).Decode(&body) != nil || body.Max+body.Output+body.Generation.Max != 17 {
					t.Errorf("发送额度错误 %v", body)
				}
				w.WriteHeader(http.StatusServiceUnavailable)
			}))
			defer server.Close()
			cfg := config.Defaults()
			cfg.Provider.BaseURL = server.URL
			cfg.Provider.Protocol = protocol
			cfg.Provider.Model = "fake"
			cfg.Provider.APIKeyEnv = "CAIRN_MOCK_KEY"
			cfg.Provider.Capability = &config.ProviderCapabilityConfig{ToolCalls: true, StreamingUsage: true}
			maxOut := 42
			cfg.Provider.Generation = &config.ProviderGenerationConfig{MaxOutputTokens: &maxOut}
			t.Setenv("CAIRN_MOCK_KEY", "sensitive-never-persist")
			ctx := ports.WithModelAttempt(t.Context(), ports.ModelAttempt{ID: domain.NewAttemptID(), RunID: domain.NewRunID(), RemainingOutput: 17})
			for range 2 {
				client, err := (Service{}).withModelState(state).provider(cfg, t.TempDir())
				if err != nil {
					t.Fatal(err)
				}
				err = client.Stream(ctx, ports.ModelRequest{Model: "fake", Messages: []ports.Message{{Role: "user", Content: "private-prompt-marker"}}}, func(ports.ModelEvent) error { return nil })
				if err == nil {
					t.Fatal("意外成功")
				}
			}
			if calls.Load() != 1 {
				t.Fatalf("实际请求数 %d", calls.Load())
			}
			files, err := filepath.Glob(filepath.Join(state, modelSendsDir, "*.json"))
			if err != nil || len(files) != 2 {
				t.Fatal("缺少发送或响应头记录")
			}
			for _, f := range files {
				raw, e := os.ReadFile(f)
				if e != nil || !json.Valid(raw) || bytes.Contains(raw, []byte("sensitive-never-persist")) || bytes.Contains(raw, []byte("private-prompt-marker")) || bytes.Contains(raw, []byte(server.URL)) {
					t.Fatal("发送记录不符合脱敏要求")
				}
			}
		})
	}
}

func TestModelSendRejectsDirectoryAlias(t *testing.T) {
	state := t.TempDir()
	if err := os.Symlink(t.TempDir(), filepath.Join(state, modelSendsDir)); err != nil {
		t.Skip("平台不允许创建链接")
	}
	if root, err := openModelSends(state); err == nil {
		root.Close()
		t.Fatal("不应跟随回执目录链接")
	}
}

func TestModelSendRedirectAndReservationFailure(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		http.Redirect(w, r, "/other", http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	cfg := config.Defaults()
	cfg.Provider.ID = "custom"
	cfg.Provider.BaseURL = srv.URL
	cfg.Provider.Model = "fake"
	cfg.Provider.APIKeyEnv = "CAIRN_FAKE_TOKEN"
	cfg.Provider.Capability = &config.ProviderCapabilityConfig{ToolCalls: true, StreamingUsage: true}
	t.Setenv("CAIRN_FAKE_TOKEN", "never-log")
	state := t.TempDir()
	blocked := t.TempDir()
	if err := os.WriteFile(filepath.Join(blocked, modelSendsDir), []byte("occupied"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{blocked, state} {
		c, err := (Service{}).withModelState(dir).provider(cfg, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		if err = c.Stream(t.Context(), ports.ModelRequest{Model: "fake", Messages: []ports.Message{{Role: "user", Content: "test"}}}, func(ports.ModelEvent) error { return nil }); err == nil {
			t.Fatal("意外成功")
		}
		if dir == blocked && calls.Load() != 0 {
			t.Fatal("意图未落盘却发送了请求")
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("意外请求数 %d", calls.Load())
	}
}
