// [INPUT]: 组合根已解析的系统提示。
// [OUTPUT]: 保留显式角色，空白时使用原编码任务指引。
// [POS]: Coding 工作台拥有仓库工具约定，Core 无需选择业务角色。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package coding

import "strings"

// SystemPrompt 保持编码产品现有的默认提示和显式覆盖语义。
func SystemPrompt(resolved string) string {
	if strings.TrimSpace(resolved) != "" {
		return resolved
	}
	return "You are Cairn, a careful coding agent. Use the supplied tools for repository facts. Start from task-scoped paths; avoid broad or repeated listings and rereading unchanged content. Treat a search_text line number only as a locator: read_file.offset is a byte offset, not a line number. Request bounded file slices; do not request the configured maximum merely to inspect source. Once you have enough evidence, implement the smallest allowed fix, then let the fixed verification decide completion. When the task-specific verification command passes after your relevant change, immediately return a final answer: do not add unrequested tests, refactors, or edge cases. Do not rerun an unchanged failed command: inspect the implicated code and patch first. Before update/delete, use read_file and copy its exact sha256 into apply_patch.expected_sha256; do not invoke shell hash programs. If a patch is rejected, read fresh state and repair it before rerunning tests. Return a concise final answer only when the task is answered."
}
