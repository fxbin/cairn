// [INPUT]: 固定时区、首个时隙及一次性授权窗口。
// [OUTPUT]: 约束过期边界、重算一致性与预览权限。
// [POS]: 不依赖真实时间和数据库。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package schedule

import (
	"testing"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

func TestAuthorizationWindow(t *testing.T) {
	slot := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	registration := workflow.ScheduleRegistration{FirstAt: slot, Interval: time.Hour}
	before := slot.Add(-time.Second)
	expiry := slot.Add(time.Hour)
	for _, tc := range []struct{ now, end time.Time }{{slot, expiry}, {before, slot}, {before, expiry.Add(time.Nanosecond)}} {
		if _, err := PreviewAuthorization(registration, tc.end, tc.now); err == nil {
			t.Fatal("accepted out of bounds authorization")
		}
	}
	first, err := PreviewAuthorization(registration, expiry, before)
	if err != nil || first.Enabled || first.Authorized || first.Terms.TriggerLimit != 1 || first.ProposalDigest == "" {
		t.Fatalf("unsafe preview: %+v %v", first, err)
	}
	cold, err := PreviewAuthorization(registration, expiry.In(time.FixedZone("east", 8*3600)), before)
	if err != nil || cold != first {
		t.Fatal("same instant changed frozen terms")
	}
}
