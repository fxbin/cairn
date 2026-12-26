// [INPUT]: 固定日期和多轮已核验回复。
// [OUTPUT]: 校验能力开关、截断边界和会话顺序。
// [POS]: 只验证纯函数，不访问环境。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package assistant

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
)

func TestAssistantContextBounds(t *testing.T) {
	d := Definition()
	d.Capabilities = []contract.AgentCapability{contract.CapabilityHistory}
	turns := []Turn{{State: domain.RunCompleted, Question: "早期", Response: strings.Repeat("文", historyBytes)}, {State: domain.RunFailed, Question: "失败记录"}}
	got := Context(d, turns, time.Time{})
	if !utf8.ValidString(got) || !strings.Contains(got, "早期") || strings.Contains(got, "失败记录") || strings.Contains(got, "本地日期") || len(got) > historyBytes {
		t.Fatal("history bounds or capability isolation failed")
	}
}

func TestAssistantContextCapabilities(t *testing.T) {
	now := time.Date(2026, 12, 26, 3, 0, 0, 0, time.FixedZone("CST", 8*3600))
	d := Definition()
	d.Capabilities = []contract.AgentCapability{contract.CapabilityLocalDate}
	history := []Turn{{Question: "omit", State: domain.RunCompleted}}
	if got := Context(d, history, now); got != "本地日期 2026-12-26 Saturday +08:00\n" {
		t.Fatal(got)
	}
	for i := range historyTurns {
		history = append(history, Turn{Question: string(rune('a' + i)), State: domain.RunCompleted})
	}
	got := Context(Definition(), history, now)
	if strings.Contains(got, "omit") || strings.Count(got, "用户：") != historyTurns || strings.Index(got, "用户：a") >= strings.Index(got, "用户：h") {
		t.Fatal(got)
	}
}
