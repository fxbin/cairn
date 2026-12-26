// [INPUT]: 临时用户角色、状态根和公开命令。
// [OUTPUT]: 验证无模型使用、角色选择、跨角色隔离和事项收尾。
// [POS]: 通过 CLI 根分发核对输出与退出码。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPersonalLocalCLIAndAgentDiscovery(t *testing.T) {
	home, state := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	dir := filepath.Join(home, ".cairn", "agents")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	role := []byte("version: 1\nid: learner\ninstructions: 记录学习计划\ncapabilities: [todo]\n")
	if err := os.WriteFile(filepath.Join(dir, "learner.yaml"), role, 0600); err != nil {
		t.Fatal(err)
	}
	run := func(want int, args ...string) string {
		t.Helper()
		var out, diag bytes.Buffer
		code := Run(t.Context(), append([]string{"assistant"}, args...), &out, &diag)
		if code != want || want != 0 && out.Len() != 0 {
			t.Fatalf("%v %d %q %q", args, code, out.String(), diag.String())
		}
		return out.String()
	}
	if !strings.Contains(run(ExitOK, "agents", "--json"), `"id":"learner","source":"user"`) {
		t.Fatal("missing user role")
	}
	run(ExitUsage, "describe", "--agent", "learner", "--definition", "ignored.yaml")
	run(ExitUsage, "ask", "test", "--agent", "explorer", "--allow", "todo")
	run(ExitUsage, "calendar", "add", "--state-dir", state, "--text", "x", "--at", "08:30")
	run(ExitUsage, "memory", "add", "--state-dir", state, "--ttl", "0s", "--text", "test")
	out := run(ExitOK, "todo", "add", "--text", "复习", "--agent", "learner", "--state-dir", state, "--json")
	var result struct {
		ID string `json:"id"`
	}
	if json.Unmarshal([]byte(out), &result) != nil || !strings.HasPrefix(result.ID, "item_") {
		t.Fatal(out)
	}
	if got := run(ExitOK, "today", "--state-dir", state, "--json"); got != "[]\n" {
		t.Fatal(got)
	}
	if got := run(ExitOK, "today", "--agent", "learner", "--state-dir", state); got != result.ID+"  todo  复习\n" {
		t.Fatal(got)
	}
	run(ExitOK, "todo", "done", "--agent", "learner", "--state-dir", state, "--id", result.ID)
	if got := run(ExitOK, "today", "--agent", "learner", "--state-dir", state, "--json"); got != "[]\n" {
		t.Fatal(got)
	}
	if got := run(ExitOK, "todo", "list", "--all", "--agent", "learner", "--state-dir", state); !strings.Contains(got, "已关闭") {
		t.Fatal(got)
	}
	run(ExitOK, "todo", "remove", "--agent", "learner", "--state-dir", state, "--id", result.ID)
	if got := run(ExitOK, "todo", "list", "--all", "--agent", "learner", "--state-dir", state, "--json"); got != "[]\n" {
		t.Fatal(got)
	}
	if err := os.WriteFile(filepath.Join(dir, "organizer.yaml"), bytes.ReplaceAll(role, []byte("learner"), []byte("organizer")), 0600); err != nil {
		t.Fatal(err)
	}
	run(ExitFailed, "agents")
}
