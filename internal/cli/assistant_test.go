// [INPUT]: CLI 分发、隔离用户配置和模拟模型。
// [OUTPUT]: 验证脚本输出、交互续聊、只读历史和定义拒绝路径。
// [POS]: 不访问真实凭据，不调用外部服务。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/ports"
)

func TestAssistantCLI(t *testing.T) {
	home, state, project := t.TempDir(), t.TempDir(), t.TempDir()
	t.Chdir(project)
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if err := os.Mkdir(filepath.Join(project, ".agent"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config.DefaultPath(project), []byte("invalid: ["), 0600); err != nil {
		t.Fatal(err)
	}
	file, err := config.UserConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		t.Fatal(err)
	}
	content := "version: 2\nprovider:\n  id: custom\n  admission: optional\n  base_url: https://provider.test/v1\n  model: fixture\n  capability:\n    tool_calls: true\n    streaming_usage: true\nprompt:\n  system_prompt_file: missing.txt\n"
	if err = os.WriteFile(file, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	calls := 0
	cmd := Command{Stdout: &stdout, Stderr: &stderr, Service: app.Service{NewProvider: func(config.Config) (ports.Provider, error) { calls++; return fakeProvider{}, nil }}}
	run := func(want int, args ...string) string {
		t.Helper()
		stdout.Reset()
		stderr.Reset()
		code := cmd.Run(t.Context(), append([]string{"assistant"}, args...))
		if code != want || (code != 0 && stdout.Len() != 0) {
			t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout.String(), stderr.String())
		}
		return stdout.String()
	}
	if out := run(ExitOK, "list", "--state-dir", state, "--json"); out != "[]\n" {
		t.Fatal(out)
	}
	run(ExitUsage, "ask", "--workspace", project, "bad")
	run(ExitUsage, "ask", "x", "--session=")
	run(ExitUsage, "history")
	path := filepath.Join(home, "role.yaml")
	for _, bad := range []string{"extra: invalid\n", "---\nid: hidden\n", "capabilities: [workspace]\n", "capabilities: [conversation_history, conversation_history]\n"} {
		if err = os.WriteFile(path, []byte("version: 1\nid: test\ninstructions: hello\n"+bad), 0600); err != nil {
			t.Fatal(err)
		}
		run(ExitUsage, "describe", "--definition", path)
		run(ExitUsage, "ask", "hi", "--definition", path, "--state-dir", state)
	}
	if err = os.WriteFile(path, []byte("version: 1\nid: planner\ninstructions: 简要整理日程\ncapabilities: [local_date]\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if out := run(ExitOK, "describe", "--definition", path, "--json"); out != `{"version":1,"id":"planner","instructions":"简要整理日程","capabilities":["local_date"]}`+"\n" {
		t.Fatal(out)
	}
	if err = os.WriteFile(path, []byte("version: 1\nid: planner\ninstructions: 'Bearer fixture-secret-value'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	run(ExitUsage, "describe", "--definition", path)
	if strings.Contains(stderr.String(), "fixture-secret-value") {
		t.Fatal("credential leaked")
	}
	run(ExitUsage, "abort", "--session", "missing-run")
	if calls != 0 {
		t.Fatal("unexpected provider")
	}
	var answer struct {
		Session  string `json:"session_id"`
		Response string `json:"response"`
	}
	out := run(ExitOK, "ask", "一", "--state-dir", state, "--json")
	if json.Unmarshal([]byte(out), &answer) != nil || !strings.HasPrefix(answer.Session, "chat_") || answer.Response != "answer" || stderr.Len() != 0 {
		t.Fatal(out, stderr.String())
	}
	if out = run(ExitOK, "ask", "--session", answer.Session, "二", "--state-dir", state); out != "answer\n" || stderr.String() != "会话 "+answer.Session+"\n" {
		t.Fatal(out, stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	if code := cmd.assistant(t.Context(), []string{"--state-dir", state, "--session", answer.Session}, strings.NewReader("三\n/new\n四\n/exit\n")); code != 0 || strings.Count(stdout.String(), "助手 › answer") != 2 {
		t.Fatalf("%d %s %s", code, stdout.String(), stderr.String())
	}
	if err = os.Remove(file); err != nil {
		t.Fatal(err)
	}
	out = run(ExitOK, "history", "--session", answer.Session, "--state-dir", state)
	if out != "你： 一\n助手： answer\n你： 二\n助手： answer\n你： 三\n助手： answer\n" || calls != 4 {
		t.Fatalf("cold read %q calls=%d", out, calls)
	}
}
