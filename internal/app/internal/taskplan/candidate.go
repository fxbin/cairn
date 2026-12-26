// [INPUT]: 有界规划文本和外部选定的计划修订。
// [OUTPUT]: 审阅锚点、严格候选解码与文本限制。
// [POS]: 不访问工作区，不创建任务或下发执行。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package taskplan

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/capabilities/task"
	"github.com/fxbin/cairn/internal/contract"
)

// ReviewAnchor 绑定调用方持有的确切审阅版本，不以最新版本静默替换。
type ReviewAnchor struct {
	TaskRevision       uint64 `json:"task_revision"`
	DefinitionRevision uint64 `json:"definition_revision"`
	Digest             string `json:"digest"`
}

const (
	// MaxBytes 限制生成或外部提供的计划候选体积。
	MaxBytes = 8192
	// taskPlannerCandidateMaxSteps 控制建议的最高复杂度，不改变实际执行步骤。
	taskPlannerCandidateMaxSteps = 8
	// taskPlannerCandidateTextLimit 限制单条建议文字的字节数。
	taskPlannerCandidateTextLimit = 512
)

// Suggestion 是规划文本，而非可执行节点、参数或授权。
type Suggestion struct {
	Phase      string `json:"phase"`
	Goal       string `json:"goal"`
	Checkpoint string `json:"checkpoint"`
}

// Candidate 是需人工复核的离线候选，摘要不被执行或保存接口接收。
type Candidate struct {
	TaskID          task.ID      `json:"task_id"`
	TaskRevision    uint64       `json:"task_revision"`
	BaselineDigest  string       `json:"baseline_digest"`
	Suggestions     []Suggestion `json:"suggestions"`
	CandidateDigest string       `json:"candidate_digest"`
	ReviewOnly      bool         `json:"review_only"`
}

// Decode 拒绝非结构化、超量及执行字段，只接受纯文本建议。
func Decode(raw []byte) ([]Suggestion, error) {
	invalid := fmt.Errorf("%w: invalid planner candidate; only bounded stage suggestions are supported", task.ErrConflict)
	if len(raw) == 0 || len(raw) > MaxBytes || !utf8.Valid(raw) {
		return nil, invalid
	}
	normalized, err := canonicaljson.NormalizeObjectMembers(raw)
	if err != nil || !taskPlannerCandidateMembersExact(normalized) {
		return nil, invalid
	}
	var input struct {
		Suggestions []Suggestion `json:"suggestions"`
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		return nil, invalid
	}
	var extra json.RawMessage
	if err := decoder.Decode(&extra); err != io.EOF {
		return nil, invalid
	}
	if len(input.Suggestions) == 0 || len(input.Suggestions) > taskPlannerCandidateMaxSteps {
		return nil, invalid
	}
	phases := map[string]int{"analysis": 1, "work": 2, "verification": 3, "review": 4}
	seen := make(map[string]struct{}, len(input.Suggestions))
	previous := 0
	for i := range input.Suggestions {
		step := &input.Suggestions[i]
		ordinal := phases[step.Phase]
		if ordinal == 0 || ordinal < previous {
			return nil, invalid
		}
		previous = ordinal
		step.Goal = strings.TrimSpace(step.Goal)
		step.Checkpoint = strings.TrimSpace(step.Checkpoint)
		if !TextAllowed(step.Goal) || !TextAllowed(step.Checkpoint) {
			return nil, invalid
		}
		key := step.Phase + "\x00" + step.Goal + "\x00" + step.Checkpoint
		if _, exists := seen[key]; exists {
			return nil, invalid
		}
		seen[key] = struct{}{}
	}
	return input.Suggestions, nil
}

// taskPlannerCandidateMembersExact 只检查解码后的精确成员名称；有效值、缺省与空值仍由原候选校验处理。
func taskPlannerCandidateMembersExact(normalized []byte) bool {
	var envelope map[string]json.RawMessage
	if json.Unmarshal(normalized, &envelope) != nil {
		return false
	}
	for key := range envelope {
		if key != "suggestions" {
			return false
		}
	}
	var entries []map[string]json.RawMessage
	if raw, exists := envelope["suggestions"]; exists && json.Unmarshal(raw, &entries) != nil {
		return false
	}
	for _, entry := range entries {
		for key := range entry {
			switch key {
			case "phase", "goal", "checkpoint":
			default:
				return false
			}
		}
	}
	return true
}

// TextAllowed 不将可识别的凭据、控制字符、超长正文放入只读候选。
func TextAllowed(value string) bool {
	return len(value) > 0 && len(value) <= taskPlannerCandidateTextLimit && !strings.ContainsFunc(value, unicode.IsControl) &&
		string(contract.Redact([]byte(value))) == value
}
