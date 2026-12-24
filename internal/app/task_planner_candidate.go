// [INPUT]: 当前选中任务和成员名精确且无重复的未受信任离线规划候选。
// [OUTPUT]: 固定作用域和版本的只读对照，不保存或下发执行。
// [POS]: 独立于 TaskPlan 审阅保存及运行入口，不调用 Provider 或工具。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/contract"
)

const (
	// TaskPlannerCandidateMaxBytes 限制生成或外部提供的计划候选体积。
	TaskPlannerCandidateMaxBytes = 8192
	// taskPlannerCandidateMaxSteps 控制建议的最高复杂度，不改变实际执行步骤。
	taskPlannerCandidateMaxSteps = 8
	// taskPlannerCandidateTextLimit 限制单条建议文字的字节数。
	taskPlannerCandidateTextLimit = 512
)

// TaskPlannerSuggestion 是规划文本，而非可执行节点、参数或授权。
type TaskPlannerSuggestion struct {
	Phase      string `json:"phase"`
	Goal       string `json:"goal"`
	Checkpoint string `json:"checkpoint"`
}

// TaskPlannerCandidate 是需人工复核的离线候选，摘要不被执行或保存接口接收。
type TaskPlannerCandidate struct {
	TaskID          TaskID                  `json:"task_id"`
	TaskRevision    uint64                  `json:"task_revision"`
	BaselineDigest  string                  `json:"baseline_digest"`
	Suggestions     []TaskPlannerSuggestion `json:"suggestions"`
	CandidateDigest string                  `json:"candidate_digest"`
	ReviewOnly      bool                    `json:"review_only"`
}

// PreviewTaskPlannerCandidate 只投影当前可规划任务；不视输入文档为动作或已确认决策。
func (service Service) PreviewTaskPlannerCandidate(ctx context.Context, scope TaskScope, id TaskID, expected uint64, raw []byte) (TaskPlannerCandidate, error) {
	if expected == 0 {
		return TaskPlannerCandidate{}, ErrTaskConflict
	}
	suggestions, err := decodeTaskPlannerCandidate(raw)
	if err != nil {
		return TaskPlannerCandidate{}, err
	}
	baseline, err := service.PreviewTaskPlanReview(ctx, scope, id, expected)
	if err != nil {
		return TaskPlannerCandidate{}, err
	}
	candidate := TaskPlannerCandidate{TaskID: id, TaskRevision: expected, BaselineDigest: baseline.Digest, Suggestions: suggestions, ReviewOnly: true}
	body, err := json.Marshal(candidate)
	if err != nil {
		return TaskPlannerCandidate{}, err
	}
	sum := sha256.Sum256(append([]byte("cairn-task-planner-draft-v1\x00"), body...))
	candidate.CandidateDigest = fmt.Sprintf("sha256:%x", sum)
	return candidate, nil
}

// decodeTaskPlannerCandidate 拒绝非结构化、超量及执行字段，只接受纯文本建议。
func decodeTaskPlannerCandidate(raw []byte) ([]TaskPlannerSuggestion, error) {
	invalid := fmt.Errorf("%w: invalid planner candidate; only bounded stage suggestions are supported", ErrTaskConflict)
	if len(raw) == 0 || len(raw) > TaskPlannerCandidateMaxBytes || !utf8.Valid(raw) {
		return nil, invalid
	}
	normalized, err := canonicaljson.NormalizeObjectMembers(raw)
	if err != nil || !taskPlannerCandidateMembersExact(normalized) {
		return nil, invalid
	}
	var input struct {
		Suggestions []TaskPlannerSuggestion `json:"suggestions"`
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
		if !taskPlannerTextAllowed(step.Goal) || !taskPlannerTextAllowed(step.Checkpoint) {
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

// taskPlannerTextAllowed 不将可识别的凭据、控制字符、超长正文放入只读候选。
func taskPlannerTextAllowed(value string) bool {
	return len(value) > 0 && len(value) <= taskPlannerCandidateTextLimit && !strings.ContainsFunc(value, unicode.IsControl) &&
		string(contract.Redact([]byte(value))) == value
}
