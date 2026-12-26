// [INPUT]: 当前选中任务和成员名精确且无重复的未受信任离线规划候选。
// [OUTPUT]: 固定作用域和版本的只读对照，不保存或下发执行。
// [POS]: 独立于 TaskPlan 审阅保存及运行入口，不调用 Provider 或工具。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"

	"github.com/fxbin/cairn/internal/app/internal/taskplan"
)

const TaskPlannerCandidateMaxBytes = taskplan.MaxBytes

// TaskPlannerSuggestion 保留用户审阅的固定文字字段。
type TaskPlannerSuggestion = taskplan.Suggestion

// TaskPlannerCandidate 绑定已核对的版本和候选摘要。
type TaskPlannerCandidate = taskplan.Candidate

// PreviewTaskPlannerCandidate 只投影当前可规划任务；不视输入文档为动作或已确认决策。
func (service Service) PreviewTaskPlannerCandidate(ctx context.Context, scope TaskScope, id TaskID, expected uint64, raw []byte) (TaskPlannerCandidate, error) {
	if expected == 0 {
		return TaskPlannerCandidate{}, ErrTaskConflict
	}
	suggestions, err := taskplan.Decode(raw)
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

// taskPlannerTextAllowed 所有规划入口共用长度、控制字符及脱敏约束。
func taskPlannerTextAllowed(value string) bool { return taskplan.TextAllowed(value) }
