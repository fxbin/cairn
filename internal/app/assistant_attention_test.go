// [INPUT]: 临时个人资料、模拟审查和独占宿主回执。
// [OUTPUT]: 检查值守正常停止、授权收回、材料变化、只读清单与不重复导入。
// [POS]: 不联网，不调用真实模型。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package app

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/runtime/lock"
)

func TestDiscoverySourceConfirmation(t *testing.T) {
	ctx := t.Context()
	svc := Service{}
	state := t.TempDir()
	read := func(text, kind, confirm string) (SourceExcerpt, error) {
		return svc.ReadDiscoverySource(ctx, state, DiscoverySource{Kind: kind, Label: "访谈导出", Export: strings.NewReader(text)}, confirm)
	}
	if _, err := read("sample", "intent", ""); err == nil {
		t.Fatal("external intent")
	}
	item, err := read("实际\n案例", "case", "")
	if err != nil || item.Entry.Text != "实际 案例" || item.RecordID != "" {
		t.Fatal(item, err)
	}
	if _, err = read("变化", "case", item.Digest); err == nil {
		t.Fatal("drift")
	}
	if _, err = read("实际 案例", "signal", item.Digest); err == nil {
		t.Fatal("kind drift")
	}
	if entries, e := os.ReadDir(state); e != nil || len(entries) != 0 {
		t.Fatal("preview wrote data")
	}
	for range 2 {
		saved, e := read("实际 案例", "case", item.Digest)
		if e != nil || saved.RecordID == "" {
			t.Fatal(saved, e)
		}
	}
	d, _ := SelectAssistant("explorer", "")
	scope := PersonalScope{StateDir: state, Agent: d, Category: "memory"}
	rows, e := scope.All()
	if e != nil || len(rows) != 1 || rows[0].Source != "导出 · 访谈导出" {
		t.Fatal(rows, e)
	}
	if _, e = scope.Close(rows[0].ID, true); e != nil {
		t.Fatal(e)
	}
	p, e := svc.PreviewDiscovery(state, "first")
	if e != nil || len(p.Input.Evidence) != 0 {
		t.Fatal(p, e)
	}
}

func TestAssistantAttentionReadOnly(t *testing.T) {
	state := t.TempDir()
	svc := Service{}
	v, err := svc.Attention(t.Context(), state)
	if err != nil || len(v.Gaps) != 4 || len(v.Issues) != 0 {
		t.Fatal(v, err)
	}
	if entries, e := os.ReadDir(state); e != nil || len(entries) != 0 {
		t.Fatal("attention wrote data")
	}
	svc, req, mock, scope, signal := setupDiscovery(t)
	report, err := svc.RunDiscovery(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	v, err = svc.Attention(t.Context(), req.StateDir)
	if err != nil || len(v.Opportunities) != 2 || v.Opportunities[0].ID != report.ID || v.Opportunities[1].Status != "hold" {
		t.Fatal(v, err)
	}
	if _, err = scope.Close(signal, true); err != nil {
		t.Fatal(err)
	}
	v, err = svc.Attention(t.Context(), req.StateDir)
	if err != nil || len(v.Opportunities) != 0 || len(v.Issues) != 1 || v.Issues[0].Status != "stale" || len(mock.requests) != 2 {
		t.Fatal(v, err)
	}
}

func TestMandateHostExclusiveAndRevocation(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		return
	}
	ctx := t.Context()
	state := t.TempDir()
	svc := Service{}
	m, err := svc.CreateMandate(ctx, state, "", AssistantMandateSpec{Title: "核对进度", Sources: []contract.AgentCapability{"todo"}, Checks: 2, Every: time.Second, Until: time.Now().Add(time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	cmd := MandateCommand{StateDir: state, ID: m.ID, Revision: m.Revision}
	err = svc.ServeMandate(ctx, cmd, func(h MandateHost) error {
		if status, e := svc.HostStatus(ctx, state, m.ID); e != nil || status != h {
			t.Fatal(status, e)
		}
		if e := svc.ServeMandate(ctx, cmd, func(MandateHost) error { t.Fatal("second start"); return nil }); !errors.Is(e, lock.ErrHeld) {
			t.Fatal(e)
		}
		for _, action := range []string{"pause", "resume"} {
			cmd.Action = action
			v, e := svc.RunMandate(ctx, cmd)
			if e != nil {
				t.Fatal(e)
			}
			cmd.Revision = v.Revision
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	status, e := svc.HostStatus(ctx, state, m.ID)
	if e != nil || status.State != "control_changed" {
		t.Fatal(status, e)
	}
	cmd.Action = "status"
	v, e := svc.RunMandate(ctx, cmd)
	if e != nil || len(v.History) != 0 {
		t.Fatal(v, e)
	}
	if e = os.WriteFile(filepath.Join(state, "assistant-v1", "host-"+m.ID+".json"), []byte("broken"), 0600); e != nil {
		t.Fatal(e)
	}
	a, e := svc.Attention(ctx, state)
	if e != nil || len(a.Issues) != 1 || a.Issues[0].ID != m.ID {
		t.Fatal(a, e)
	}
}

func TestMandateWatchStopsCleanlyOnPause(t *testing.T) {
	ctx := t.Context()
	state := t.TempDir()
	svc := Service{}
	m, err := svc.CreateMandate(ctx, state, "", AssistantMandateSpec{Title: "前台值守", Sources: []contract.AgentCapability{"todo"}, Checks: 2, Every: time.Second, Until: time.Now().Add(time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	cmd := MandateCommand{StateDir: state, ID: m.ID}
	err = svc.WatchMandate(ctx, cmd, 5*time.Second, func(v MandateView) error {
		_, e := svc.RunMandate(ctx, MandateCommand{StateDir: state, ID: m.ID, Revision: v.Revision, Action: "pause"})
		return e
	})
	if err != nil {
		t.Fatal(err)
	}
	cmd.Action = "status"
	v, err := svc.RunMandate(ctx, cmd)
	if err != nil || v.Phase != "paused" || len(v.History) != 1 {
		t.Fatal(v, err)
	}
}
