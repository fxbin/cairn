// [INPUT]: 无凭据回环服务和两次工具握手响应。
// [OUTPUT]: 首程耗尽阻断第二程；未耗尽仅允许发送余额。
// [POS]: 通过公共 check-provider 命令验证预算收紧和独立回执。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package cli

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
)

func TestProviderProbeBoundedAttempts(t *testing.T) {
	for _, limit := range []int{2, 20} {
		t.Run(strconv.Itoa(limit), func(t *testing.T) {
			t.Setenv("CAIRN_PROBE_KEY", "test-credential")
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				n := calls.Add(1)
				var payload struct {
					Max int `json:"max_tokens"`
				}
				if json.NewDecoder(r.Body).Decode(&payload) != nil || payload.Max != limit-2*int(n-1) {
					t.Errorf("第 %d 程上限 %d", n, payload.Max)
				}
				if n == 1 {
					probeToolCallFrame(w)
					return
				}
				sseFrame(w, "stop")
			}))
			defer server.Close()
			path := writeProbeConfig(t, server.URL)
			f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
			if err != nil {
				t.Fatal(err)
			}
			_, err = f.WriteString("\nbudget:\n  max_output_tokens: " + strconv.Itoa(limit) + "\n")
			if end := f.Close(); err != nil || end != nil {
				t.Fatal("冻结配置写入失败")
			}
			state := t.TempDir()
			var stdout, stderr bytes.Buffer
			cmd := Command{Stdout: &stdout, Stderr: &stderr}
			code := cmd.Run(t.Context(), []string{"check-provider", "--workspace", t.TempDir(), "--state-dir", state, "--config", path, "--probe-tools", "--json"})
			want, n := ExitOK, int32(2)
			if limit == 2 {
				want, n = ExitFailed, 1
			}
			files, err := filepath.Glob(filepath.Join(state, "model-sends-v1", "*.intent.json"))
			if err != nil || code != want || calls.Load() != n || len(files) != int(n) {
				t.Fatalf("退出 %d 请求 %d 记录 %d %s", code, calls.Load(), len(files), stderr.String())
			}
		})
	}
}
