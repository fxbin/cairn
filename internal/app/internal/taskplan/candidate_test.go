// [INPUT]: 操作者提供的离线规划 JSON。
// [OUTPUT]: 核对字段闭合、顺序、重复建议与输入上限。
// [POS]: 仅解码，不访问外部服务。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package taskplan

import (
	"strings"
	"testing"
)

func TestDecodeOnlyReviewableSuggestions(t *testing.T) {
	step := `{"phase":"work","goal":" goal ","checkpoint":"done"}`
	raw := `{"suggestions":[` + step + `]}`
	out, err := Decode([]byte(raw))
	if err != nil || len(out) != 1 || out[0].Goal != "goal" {
		t.Fatalf("decode=%v err=%v", out, err)
	}
	for _, bad := range []string{
		strings.Replace(raw, "suggestions", "Suggestions", 1),
		strings.Replace(raw, step, step+","+step, 1),
		strings.Replace(raw, step, step+","+strings.Replace(step, "work", "analysis", 1), 1),
		strings.Replace(raw, `"phase"`, `"exec":"x","phase"`, 1),
		raw + "{}", strings.Repeat(" ", MaxBytes) + raw,
	} {
		if _, err := Decode([]byte(bad)); err == nil {
			t.Fatal("unexpected acceptance")
		}
	}
}
