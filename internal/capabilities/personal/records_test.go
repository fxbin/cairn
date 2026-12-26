// [INPUT]: 固定时钟、用户记录和受限工具。
// [OUTPUT]: 验证过期、到期、跨日、撤回与授权范围。
// [POS]: 不加载用户文件或模型。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package personal

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/fxbin/cairn/internal/contract"
)

func TestPersonalTimeAndRevocation(t *testing.T) {
	now := time.Date(2027, 1, 3, 23, 30, 0, 0, time.FixedZone("local", 8*3600))
	midnight := now.Add(30 * time.Minute)
	earlier := now.Add(-time.Hour)
	later := now.Add(time.Hour)
	for _, tt := range []struct {
		c       contract.AgentCapability
		e       Entry
		visible bool
	}{
		{"calendar", Entry{At: &earlier, Until: &later}, true},
		{"calendar", Entry{At: &midnight, Until: &later}, false},
		{"calendar", Entry{At: &earlier, Until: &now}, false},
		{"reminder", Entry{At: &now}, true},
		{"reminder", Entry{At: &midnight}, false},
		{"todo", Entry{At: &earlier}, true},
		{"todo", Entry{At: &midnight}, false},
		{"todo", Entry{}, true},
	} {
		tt.e.Text = "local"
		rows, r, err := Add(nil, tt.c, tt.e, 0, now)
		if err != nil || (len(Visible(rows, now, true)) == 1) != tt.visible {
			t.Fatalf("unexpected visibility for %+v: %v", tt, err)
		}
		closed, _, err := Close(rows, r.ID, false, now)
		if err != nil || len(Visible(closed, now, false)) != 0 {
			t.Fatalf("close: %v", err)
		}
		if _, _, err = Close(closed, r.ID, false, now); err == nil {
			t.Fatal("duplicate completion")
		}
	}
	rows, r, err := Add(nil, "memory", Entry{Text: "想认识新客户", Kind: "intent"}, time.Hour, now)
	if err != nil || len(Visible(rows, later, false)) != 0 || len(Visible(rows, now, false)) != 1 {
		t.Fatalf("TTL: %v", err)
	}
	if deleted, receipt, err := Close(rows, r.ID, true, now); err != nil || len(deleted) != 0 || receipt.Text != "" {
		t.Fatal("failed to forget")
	}
	for _, entry := range []Entry{{Kind: "case", Text: "案例缺少出处"}, {Kind: "signal", Text: "信号缺少出处"}, {Kind: "intent", Text: "Bearer synthetic-secret-value"}} {
		if _, _, err = Add(nil, "memory", entry, time.Hour, now); err == nil {
			t.Fatal("accepted unsafe record")
		}
	}
}

func TestPersonalToolAuthorization(t *testing.T) {
	tool := ReadTool{Category: "todo", Items: make([]Record, maxToolItems+1)}
	gate := ReadGate{Names: []string{tool.Spec().Name}}
	for _, tc := range []struct {
		name, args string
		ok         bool
	}{
		{"personal_todo", "{}", true}, {"personal_calendar", "{}", false}, {"apply_patch", "{}", false}, {"personal_todo", "null", false}, {"personal_todo", `{"path":"secret"}`, false},
	} {
		raw := json.RawMessage(tc.args)
		decision, err := gate.Decide(tc.name, raw)
		if err != nil || (decision.Effect == contract.AuthorizationAllow) != tc.ok {
			t.Fatal(tc, err)
		}
		if tc.name == tool.Spec().Name {
			result := tool.Execute(t.Context(), raw)
			if result.OK != tc.ok || tc.ok && !result.Truncated {
				t.Fatal(tc)
			}
		}
	}
}
