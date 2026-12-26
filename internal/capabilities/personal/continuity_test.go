// [INPUT]: 跨午夜的固定时钟、明确来源与七天委托。
// [OUTPUT]: 验证冲突、覆盖缺口、逾期、去重、时钟回退与限额。
// [POS]: 仅使用领域数据，不读写用户资料。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package personal

import (
	"strings"
	"testing"
	"time"

	"github.com/fxbin/cairn/internal/contract"
)

func TestBriefOvernightConflictAndGaps(t *testing.T) {
	now := time.Date(2027, 2, 2, 0, 10, 0, 0, time.FixedZone("UTC+8", 8*3600))
	prev, mid, end, after := now.Add(-time.Hour), now.Add(time.Minute), now.Add(time.Hour), now.Add(2*time.Hour)
	rows := []Record{
		{ID: "overdue", Category: "todo", Entry: Entry{At: &prev}},
		{ID: "a", Category: "calendar", Entry: Entry{At: &prev, Until: &end}},
		{ID: "b", Category: "calendar", Entry: Entry{At: &mid, Until: &end}},
		{ID: "c", Category: "calendar", Entry: Entry{At: &end, Until: &after}},
		{ID: "closed", Category: "reminder", Entry: Entry{At: &prev}, Closed: &now},
	}
	coverage := []Coverage{{"calendar", Checked}, {"todo", Checked}, {"reminder", Missing}}
	b, err := BuildBrief(now, coverage, rows, nil)
	if err != nil || b.Status != Unknown || len(b.Items) != 4 {
		t.Fatalf("brief %+v %v", b, err)
	}
	if b.Items[0].Status != "overdue" || b.Items[1].Status != "in_progress" || len(b.Items[1].Conflicts) != 1 || b.Items[1].Conflicts[0] != "b" || len(b.Items[3].Conflicts) > 0 {
		t.Fatal("overlap or status incorrect")
	}
	coverage[2].Status = Excluded
	active, _ := BuildBrief(now, coverage, rows, nil)
	empty, _ := BuildBrief(now, coverage, nil, nil)
	if active.Status != Attention || empty.Status != Clear || active.Digest == b.Digest {
		t.Fatal("unknown and empty collapsed")
	}
}

func TestMandateSevenDaysAndTerminalGuards(t *testing.T) {
	now := time.Date(2027, 1, 1, 8, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	spec := MandateSpec{Title: "访谈", Sources: []contract.AgentCapability{"todo"}, Every: day, Until: now.Add(8 * day), Checks: 7}
	m, err := NewMandate(spec, "sha256:"+strings.Repeat("b", 64), now)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 7 {
		at := now.Add(time.Duration(i) * day)
		b, err := BuildBrief(at, []Coverage{{"todo", Checked}}, nil, nil)
		if err != nil || m.Observe(b) != nil || m.History[i].Changed != (i == 0) {
			t.Fatalf("slot %d failed", i)
		}
		if m.Observe(b) == nil {
			t.Fatal("duplicate claim")
		}
	}
	if m.Phase(now.Add(7*day)) != "exhausted" || m.Phase(now.Add(8*day)) != "expired" || m.Phase(now) != "clock_regressed" {
		t.Fatal("terminal guard failed")
	}
	if m.Change("resume", m.Revision, now.Add(7*day)) == nil {
		t.Fatal("renewed exhausted budget")
	}
	spec.Sources = []contract.AgentCapability{"memory"}
	if _, err = NewMandate(spec, m.AgentDigest, now); err == nil {
		t.Fatal("memory granted to watcher")
	}
}

func TestBriefPriority(t *testing.T) {
	now := time.Date(2027, 1, 1, 8, 0, 0, 0, time.UTC)
	goal := &GoalObservation{ID: "task", State: "active", Reconcile: 1, Approval: true}
	b, err := BuildBrief(now, []Coverage{{"goal", Checked}}, nil, goal)
	if err != nil || b.FocusID != "task" || !strings.Contains(b.NextAction, "未确认") {
		t.Fatal(b, err)
	}
	goal.Reconcile = 0
	after, err := BuildBrief(now, []Coverage{{"goal", Checked}}, nil, goal)
	if err != nil || after.FocusID != "task" || !strings.Contains(after.NextAction, "审批") || after.Digest == b.Digest {
		t.Fatal(after, err)
	}
}
