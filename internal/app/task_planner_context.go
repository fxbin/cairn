// [INPUT]: 当前任务版本、已解析的工作区及宿主选择的决策账本和身份。
// [OUTPUT]: 有界的规划输入预览；仅引用现行已确认的项目决策。
// [POS]: 不连模型、不在全局注入、不访问其他工作区、不持久化或授权。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/decision"
	"github.com/fxbin/cairn/internal/contract"
)

const (
	// plannerDecisionLimit 限制传入投影的现行项目记录数量。
	plannerDecisionLimit = 16
	// plannerContextLimit 限制目标、验收和决策的总序列化字节数。
	plannerContextLimit = 8192
)

// TaskPlannerInput 是宿主可审阅的最小范围；不含会话正文、工具、权限或历史。
// 决策包含已确认陈述与证据定位，不表示该证据已经重新验证。
type TaskPlannerInput struct {
	TaskID          TaskID                     `json:"task_id"`
	TaskRevision    uint64                     `json:"task_revision"`
	Goal            string                     `json:"goal"`
	Acceptance      []string                   `json:"acceptance"`
	BaselineDigest  string                     `json:"baseline_digest"`
	DecisionContext decision.ContextProjection `json:"decision_context"`
	ContextDigest   string                     `json:"context_digest"`
}

// TaskPlannerDecisionProject 为宿主统一派生账本项目标识，不接受候选指定项目。
func (Service) TaskPlannerDecisionProject(scope TaskScope) (string, error) {
	_, hash, err := scope.resolve()
	if err != nil {
		return "", err
	}
	return "workspace-" + strings.TrimPrefix(hash, "sha256:"), nil
}

// plannerDecisionProject 用工作区事实而非候选内容归属决策。
func plannerDecisionProject(hash string) string {
	return "workspace-" + strings.TrimPrefix(hash, "sha256:")
}

// PreviewTaskPlannerInput 构造当前任务的只读上下文；账本及已认证身份只能由宿主显式提供。
func (service Service) PreviewTaskPlannerInput(ctx context.Context, scope TaskScope, id TaskID, revision uint64, ledger *decision.Ledger, principal string) (TaskPlannerInput, error) {
	if err := ctx.Err(); err != nil {
		return TaskPlannerInput{}, err
	}
	if revision == 0 || ledger == nil || principal == "" {
		return TaskPlannerInput{}, ErrTaskConflict
	}
	scope, hash, err := scope.resolve()
	if err != nil {
		return TaskPlannerInput{}, err
	}
	current, err := service.GetTask(ctx, scope, id)
	if err != nil {
		return TaskPlannerInput{}, err
	}
	if current.Revision != revision {
		return TaskPlannerInput{}, fmt.Errorf("%w: task changed before planner input preview", ErrTaskConflict)
	}
	baseline, err := service.PreviewTaskPlanReview(ctx, scope, id, revision)
	if err != nil {
		return TaskPlannerInput{}, err
	}
	project := "workspace-" + strings.TrimPrefix(hash, "sha256:")
	now := time.Now().UTC()
	records, err := ledger.Query(decision.Query{
		Project: project, Principal: principal, Kinds: []string{decision.KindAuthoritative},
		Statuses: []string{decision.StatusActive}, Limit: plannerDecisionLimit, Now: now,
	})
	if err != nil {
		return TaskPlannerInput{}, err
	}
	projection, err := decision.ProjectContext(project, principal, records, decision.DefaultContextTokenBudget, now)
	if err != nil {
		return TaskPlannerInput{}, err
	}
	result := TaskPlannerInput{TaskID: id, TaskRevision: revision, Goal: current.Definition.Goal,
		Acceptance: append([]string(nil), baseline.Acceptance...), BaselineDigest: baseline.Digest, DecisionContext: projection}
	body, err := json.Marshal(result)
	if err != nil {
		return TaskPlannerInput{}, err
	}
	if len(body) > plannerContextLimit || !bytes.Equal(contract.Redact(body), body) {
		return TaskPlannerInput{}, fmt.Errorf("%w: planner input exceeds bounds or requires redaction", ErrTaskConflict)
	}
	digest := sha256.Sum256(append([]byte("cairn-task-planner-context-v1\x00"+project+"\x00"+principal+"\x00"), body...))
	result.ContextDigest = fmt.Sprintf("sha256:%x", digest)
	return result, nil
}

// TaskPlannerDrafter 是宿主显式给出的单次建议端口；默认未接入，接口不提供工具调用入口。
type TaskPlannerDrafter interface {
	DraftTaskPlan(context.Context, TaskPlannerInput) ([]byte, error)
}

// TaskPlannerDraft 绑定只读候选与生成时复核过的上下文摘要，不给出执行权限。
type TaskPlannerDraft struct {
	Candidate     TaskPlannerCandidate `json:"candidate"`
	ContextDigest string               `json:"context_digest"`
}

// DraftTaskPlannerCandidate 只调用显式注入端口一次，输出后重验任务和决策快照。
func (service Service) DraftTaskPlannerCandidate(ctx context.Context, scope TaskScope, id TaskID, revision uint64, ledger *decision.Ledger, principal string, drafter TaskPlannerDrafter) (TaskPlannerDraft, error) {
	if drafter == nil {
		return TaskPlannerDraft{}, ErrTaskConflict
	}
	input, err := service.PreviewTaskPlannerInput(ctx, scope, id, revision, ledger, principal)
	if err != nil {
		return TaskPlannerDraft{}, err
	}
	raw, err := drafter.DraftTaskPlan(ctx, input)
	if err != nil {
		return TaskPlannerDraft{}, fmt.Errorf("planner draft source failed")
	}
	current, err := service.PreviewTaskPlannerInput(ctx, scope, id, revision, ledger, principal)
	if err != nil {
		return TaskPlannerDraft{}, err
	}
	if current.ContextDigest != input.ContextDigest {
		return TaskPlannerDraft{}, fmt.Errorf("%w: planner context changed during draft", ErrTaskConflict)
	}
	candidate, err := service.PreviewTaskPlannerCandidate(ctx, scope, id, revision, raw)
	if err != nil {
		return TaskPlannerDraft{}, err
	}
	if candidate.BaselineDigest != current.BaselineDigest {
		return TaskPlannerDraft{}, ErrTaskConflict
	}
	return TaskPlannerDraft{Candidate: candidate, ContextDigest: current.ContextDigest}, nil
}
