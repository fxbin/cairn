// [INPUT]: 任务交付、模型探测和审阅回执中的非零证据摘要。
// [OUTPUT]: 检查小写十六进制及固定前缀，不验证内容或授权。
// [POS]: 各用例共享纯格式约束。覆盖清单保留独立的大小写规则。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package contract

import (
	"regexp"
	"strings"
)

var evidenceDigestPattern = regexp.MustCompile("^sha256:[a-f0-9]{64}$")

// ValidEvidenceDigest 拒绝不规范或全零的摘要，不解析任意文本。
func ValidEvidenceDigest(value string) bool {
	return evidenceDigestPattern.MatchString(value) && strings.Trim(strings.TrimPrefix(value, "sha256:"), "0") != ""
}
