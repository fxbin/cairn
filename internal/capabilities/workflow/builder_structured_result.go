// [INPUT]: 双方约定的合成摘要 JSON，不接收动作、命令或动态 schema。
// [OUTPUT]: 有界规范报告，仅作为下游数据，拒绝多义或无效响应。
// [POS]: 单纯验证，不发请求、不接受工具、不把字段内容解释为指令。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package workflow

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"unicode/utf8"
)

// BuilderStructuredSummaryV1 标识一种固定、有限的报告格式。
const BuilderStructuredSummaryV1 = "summary_v1"

// BuilderStructuredSummary 为后续验证和制品提供明确的数据字段，不声明事实为真。
type BuilderStructuredSummary struct {
	Summary       string   `json:"summary"`
	KeyPoints     []string `json:"key_points"`
	OpenQuestions []string `json:"open_questions"`
}

// CanonicalBuilderStructuredSummary 严格核对一个 JSON 对象及恰好三种已知字段。
func CanonicalBuilderStructuredSummary(raw []byte) ([]byte, error) {
	if len(raw) == 0 || len(raw) > BuilderProposalLimit || !utf8.Valid(raw) {
		return nil, ErrConflict
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	open, err := decoder.Token()
	if err != nil || open != json.Delim('{') {
		return nil, ErrConflict
	}
	out := BuilderStructuredSummary{}
	seen := make(map[string]bool, 3)
	for decoder.More() {
		token, err := decoder.Token()
		key, ok := token.(string)
		if err != nil || !ok || seen[key] {
			return nil, ErrConflict
		}
		seen[key] = true
		switch key {
		case "summary":
			if decoder.Decode(&out.Summary) != nil || !validBuilderSummaryText(out.Summary, 1600) {
				return nil, ErrConflict
			}
		case "key_points":
			if decoder.Decode(&out.KeyPoints) != nil || !validBuilderSummaryList(out.KeyPoints) {
				return nil, ErrConflict
			}
		case "open_questions":
			if decoder.Decode(&out.OpenQuestions) != nil || !validBuilderSummaryList(out.OpenQuestions) {
				return nil, ErrConflict
			}
		default:
			return nil, ErrConflict
		}
	}
	close, err := decoder.Token()
	if err != nil || close != json.Delim('}') || len(seen) != 3 {
		return nil, ErrConflict
	}
	var extra json.RawMessage
	if decoder.Decode(&extra) != io.EOF {
		return nil, ErrConflict
	}
	canonical, err := json.Marshal(out)
	if err != nil || len(canonical) > BuilderProposalLimit {
		return nil, ErrConflict
	}
	return canonical, nil
}

// validBuilderSummaryList 区分刻意为空的数组和缺失或 null，限制成员数及体积。
func validBuilderSummaryList(entries []string) bool {
	if entries == nil || len(entries) > 8 {
		return false
	}
	for _, text := range entries {
		if !validBuilderSummaryText(text, 600) {
			return false
		}
	}
	return true
}

// validBuilderSummaryText 只接收有意义且大小有界的叶级文本。
func validBuilderSummaryText(text string, maximumBytes int) bool {
	return len(text) <= maximumBytes && strings.TrimSpace(text) != "" && !strings.ContainsRune(text, '\x00')
}
