// [INPUT]: 显式 V2 草案、工作区、任务专属定义标识及四个模型节点请求上限。
// [OUTPUT]: 独立 schema2 计划定义；严格固定双只读研究、唯一写入节点、程序验证、独立审查和人工门。
// [POS]: 仅规范化并验证计划，不分配运行、执行并行节点、发放权限或复用 V1 执行入口。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package workflow

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
)

const (
	TaskParallelDefinitionSchemaVersion = 2
	TaskParallelPlanMode                = "task-parallel-v2"
	TaskParallelPlanDefinitionPrefix    = "wfl_task_parallel_v2_plan_"
)

// TaskParallelBudgetsV2 为四个模型节点分配不可互借的显式逻辑请求上限。
type TaskParallelBudgetsV2 struct {
	ResearchA uint64 `json:"research_a"`
	ResearchB uint64 `json:"research_b"`
	Worker    uint64 `json:"worker"`
	Review    uint64 `json:"review"`
}

// TotalModelRequests 拒绝零值（不允许无限额）和总量溢出。
func (budgets TaskParallelBudgetsV2) TotalModelRequests() (uint64, error) {
	var total uint64
	for _, n := range [...]uint64{budgets.ResearchA, budgets.ResearchB, budgets.Worker, budgets.Review} {
		if n == 0 || n > math.MaxUint64-total {
			return 0, errors.New("task parallel V2 requires positive non-overflowing node request limits")
		}
		total += n
	}
	return total, nil
}

// IsTaskParallelPlanDefinition 保留专属命名空间，普通工作流不能用它保存或启动。
func IsTaskParallelPlanDefinition(id DefinitionID) bool {
	return strings.HasPrefix(string(id), TaskParallelPlanDefinitionPrefix)
}

// NewTaskParallelDefinitionV2 仅由显式 V2 计划入口调用；不改变 NewDefinition 的 V1 默认行为。
func NewTaskParallelDefinitionV2(workspaceHash string, draft DefinitionDraft, revision uint64, budgets TaskParallelBudgetsV2) (Definition, error) {
	if !IsTaskParallelPlanDefinition(draft.ID) {
		return Definition{}, errors.New("task parallel V2 requires its task-specific definition identity")
	}
	// V2 不把缺省尝试次数或空白模型覆盖静默规范化为已冻结角色。
	for _, node := range draft.Nodes {
		if node.MaxAttempts != 1 || node.Model != "" {
			return Definition{}, errors.New("task parallel V2 requires one explicit attempt and no model override")
		}
	}
	total, err := budgets.TotalModelRequests()
	if err != nil {
		return Definition{}, err
	}
	return newDefinition(workspaceHash, draft, revision, TaskParallelDefinitionSchemaVersion, TaskParallelPlanMode, &budgets, total)
}

// ValidateTaskParallelV2 供专用计划读取者明确拒绝任何 V1 或其它模式。
func (definition Definition) ValidateTaskParallelV2() error {
	if definition.SchemaVersion != TaskParallelDefinitionSchemaVersion || definition.PlanMode != TaskParallelPlanMode {
		return errors.New("expected task parallel V2 definition")
	}
	return definition.Validate()
}

// validateTaskParallelV2 在通用定义归属、版本及有界字段校验内核对精确 V2 结构。
// V2 只有一个可写 Agent；Program 与独立 Reviewer 仍由宿主绑定，不能成为额外写入者。
func (definition Definition) validateTaskParallelV2() error {
	suffix := strings.TrimPrefix(string(definition.ID), TaskParallelPlanDefinitionPrefix)
	if !strings.HasPrefix(suffix, "task_") || len(suffix) == len("task_") || definition.IssueSourceDigest != "" || definition.ProjectedBaseline != nil ||
		definition.ParallelBudgets == nil || definition.Verification == nil {
		return errors.New("task parallel V2 requires an isolated local structured task plan")
	}
	total, err := definition.ParallelBudgets.TotalModelRequests()
	if err != nil || total != definition.MaxModelRequests {
		return errors.New("task parallel V2 node limits do not match the frozen total")
	}
	if err := definition.Verification.Validate(); err != nil {
		return fmt.Errorf("workflow acceptance contract: %w", err)
	}
	type stage struct {
		id, kind string
		readOnly bool
		inputs   []string
	}
	stages := [...]stage{
		{id: "research-a", kind: StepKindExecute, readOnly: true},
		{id: "research-b", kind: StepKindExecute, readOnly: true},
		{id: "worker", kind: StepKindExecute, inputs: []string{"research-a", "research-b"}},
		{id: "program", kind: StepKindVerify, inputs: []string{"worker"}},
		{id: "review", kind: StepKindReview},
		{id: "accept", kind: StepKindAccept},
	}
	if len(definition.Nodes) != len(stages) {
		return errors.New("task parallel V2 requires its exact six stages")
	}
	for i, s := range stages {
		n := definition.Nodes[i]
		if n.ID != s.id || n.Kind != s.kind || n.ReadOnly != s.readOnly || !slices.Equal(n.Inputs, s.inputs) ||
			n.MaxAttempts != 1 || n.RetryFrom != "" || n.Model != "" || len(n.Argv) != 0 || (n.Kind != StepKindExecute && n.Prompt != "") {
			return fmt.Errorf("task parallel V2 stage %q does not match the frozen role and dependencies", s.id)
		}
	}
	return nil
}
