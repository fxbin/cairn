// [INPUT]: 用户明确选择的资料和隔离的持久任务。
// [OUTPUT]: 通过真实文件锁、任务库和可注入时钟回归委托控制与接续。
// [POS]: 无模型。跨实例复用同一状态目录。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/contract"
)

func TestMandateColdReadAndRevocation(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	state, workspace := t.TempDir(), t.TempDir()
	ctx := t.Context()
	service := Service{}
	scope := TaskScope{StateDir: state, Workspace: workspace, Config: config.Defaults()}
	task, err := service.CreateTask(ctx, scope, TaskDefinition{Goal: "访谈", Acceptance: []string{"留存记录"}})
	if err != nil {
		t.Fatal(err)
	}
	spec := AssistantMandateSpec{Title: "访谈接续", Sources: []contract.AgentCapability{"todo"}, GoalID: string(task.ID), Every: time.Hour, Checks: 7, Until: time.Now().Add(8 * 24 * time.Hour)}
	initial, err := service.CreateMandate(ctx, state, workspace, spec)
	if err != nil {
		t.Fatal(err)
	}
	cmd := MandateCommand{StateDir: state, ID: initial.ID, Workspace: workspace, Action: "tick"}
	current := initial.Created
	apply := func(action string, revision uint64) (MandateView, error) {
		cmd.Action, cmd.Revision = action, revision
		return (Service{}).runMandate(ctx, cmd, func() time.Time { return current })
	}
	cmd.Workspace = t.TempDir()
	if _, err = apply("tick", 0); !errors.Is(err, ErrConfigDrift) {
		t.Fatal(err)
	}
	cmd.Workspace = workspace
	first, err := apply("tick", 0)
	if err != nil || first.Change == nil || first.Change.Goal.ID != string(task.ID) || first.Assessment != "unknown" || first.Revision != 2 {
		t.Fatalf("first: %+v %v", first, err)
	}
	if _, err = apply("pause", 1); err == nil {
		t.Fatal("accepted stale revision")
	}
	paused, err := apply("pause", 2)
	current = current.Add(72 * time.Hour)
	if err != nil || paused.Phase != "paused" {
		t.Fatal(err)
	}
	if v, err := apply("tick", 0); err != nil || v.Checked || len(v.History) != 1 {
		t.Fatal(v, err)
	}
	if _, err = apply("resume", paused.Revision); err != nil {
		t.Fatal(err)
	}
	d, err := organizer()
	if err != nil {
		t.Fatal(err)
	}
	ps := PersonalScope{StateDir: state, Agent: d, Category: "todo"}
	if _, err = ps.Add(PersonalEntry{Text: "确认访谈时间"}, 0); err != nil {
		t.Fatal(err)
	}
	second, err := apply("tick", 0)
	if err != nil || len(second.History) != 2 || second.Change == nil || second.Change.Status != "attention" {
		t.Fatal(second, err)
	}
	current = current.Add(time.Hour)
	unchanged, err := apply("tick", 0)
	if err != nil || unchanged.Change != nil || !unchanged.Checked {
		t.Fatal(unchanged, err)
	}
	if _, err = service.PauseTask(ctx, scope, task.ID, task.Revision); err != nil {
		t.Fatal(err)
	}
	current = current.Add(time.Hour)
	changed, err := apply("tick", 0)
	if err != nil || changed.Change == nil || changed.Change.Goal.State != "paused" {
		t.Fatal(err, changed)
	}
	dir, f, _ := ps.locate()
	if err = os.WriteFile(filepath.Join(dir, f.name()), []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	current = current.Add(time.Hour)
	broken, err := apply("tick", 0)
	if err != nil || broken.Assessment != "unknown" || broken.Change == nil {
		t.Fatal(err, broken)
	}
	revoked, err := apply("revoke", broken.Revision)
	if err != nil || revoked.Phase != "revoked" {
		t.Fatal(err)
	}
	if _, err = apply("resume", revoked.Revision); err == nil {
		t.Fatal("revived revoked mandate")
	}
	if v, err := apply("tick", 0); err != nil || v.Checked {
		t.Fatal("unexpected dispatch", err)
	}
	if err = os.WriteFile(filepath.Join(dir, initial.ID+".json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = apply("tick", 0); !errors.Is(err, ErrStateCorrupt) {
		t.Fatal("damaged checkpoint", err)
	}
}

func TestMandateSingleWriterAndCancellation(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	state := t.TempDir()
	svc := Service{}
	m, err := svc.CreateMandate(t.Context(), state, "", AssistantMandateSpec{Title: "only once", Sources: []contract.AgentCapability{"todo"}, Every: time.Hour, Until: time.Now().Add(time.Hour), Checks: 2})
	if err != nil {
		t.Fatal(err)
	}
	cmd := MandateCommand{ID: m.ID, StateDir: state, Action: "tick"}
	var wg sync.WaitGroup
	for range 5 {
		wg.Go(func() { _, _ = svc.RunMandate(t.Context(), cmd) })
	}
	wg.Wait()
	cmd.Action = "status"
	v, err := svc.RunMandate(t.Context(), cmd)
	if err != nil || len(v.History) != 1 {
		t.Fatal("duplicate or lost observation", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err = svc.WatchMandate(ctx, cmd, time.Hour, func(MandateView) error { t.Fatal("emitted after cancellation"); return nil }); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
