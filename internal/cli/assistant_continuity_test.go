// [INPUT]: 公开 CLI 命令、隔离资料和无模型环境。
// [OUTPUT]: 验证缺口报告、限定范围、修订拒绝和撤销后的零检查。
// [POS]: 只通过根命令核对 NDJSON 与公开退出码。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package cli

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/fxbin/cairn/internal/app"
)

func TestAssistantContinuityCommands(t *testing.T) {
	home, state := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	run := func(code int, args ...string) string {
		t.Helper()
		var out, diag bytes.Buffer
		actual := Run(t.Context(), append(append([]string{"assistant"}, args...), "--state-dir", state, "--json"), &out, &diag)
		if actual != code || code != 0 && out.Len() != 0 || code == 0 && (!json.Valid(out.Bytes()) || strings.Count(out.String(), "\n") != 1) {
			t.Fatalf("exit %d stdout=%s stderr=%s", actual, out.String(), diag.String())
		}
		return out.String()
	}
	preview := run(ExitOK, "discover", "preview")
	if !strings.Contains(preview, `"missing":["intent","constraint","case","signal","counterexample"]`) {
		t.Fatal(preview)
	}
	run(ExitUsage, "discover", "run", "--confirm", "missing")
	run(ExitUsage, "mandate", "revoke", "--id", "id")
	brief := run(ExitOK, "brief", "--allow", "todo")
	if !strings.Contains(brief, `"status":"unknown"`) || strings.Count(brief, "not_requested") != 2 {
		t.Fatal(brief)
	}
	run(ExitOK, "todo", "add", "--text", "访谈")
	var m app.MandateView
	if err := json.Unmarshal([]byte(run(ExitOK, "mandate", "create", "--title", "工作", "--allow", "todo", "--every", "24h", "--checks", "7", "--for", "168h")), &m); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(run(ExitOK, "mandate", "tick", "--id", m.ID), "访谈") {
		t.Fatal("missing change")
	}
	run(ExitFailed, "mandate", "pause", "--id", m.ID, "--revision", strconv.FormatUint(m.Revision, 10))
	run(ExitOK, "mandate", "revoke", "--id", m.ID, "--revision", "2")
	if got := run(ExitOK, "mandate", "tick", "--id", m.ID); !strings.Contains(got, `"phase":"revoked"`) || strings.Contains(got, "访谈") {
		t.Fatal(got)
	}
}
