// [INPUT]: Coding 产品的空白角色。
// [OUTPUT]: 约束确定性补丁、读取偏移与验证指引。
// [POS]: 保留原执行内核的编码默认提示断言。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package coding

import (
	"strings"
	"testing"
)

func TestDefaultPromptExplainsDeterministicPatchBinding(t *testing.T) {
	prompt := SystemPrompt("")
	for _, required := range []string{"read_file", "expected_sha256", "shell hash", "byte offset", "unchanged failed command", "unrequested tests"} {
		if !strings.Contains(prompt, required) {
			t.Fatalf("default prompt omitted %q: %s", required, prompt)
		}
	}
}
