// [INPUT]: 已复核保存定义、所属任务和冻结验收合同。
// [OUTPUT]: 确认初始执行入口可接收的四阶段计划形状。
// [POS]: 只验证，不生成绑定、不启动 Provider、不扩大步骤权限。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 显式任务计划的执行准入形状。
// Author: fxbin
package app

import (
	"fmt"

	"github.com/fxbin/cairn/internal/capabilities/task"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

// validateReviewedTaskExecutionDefinition 拒绝缺少结构化验收、人工终审或包含隐式重试的模板。
// 不接受通用定义或其它任务的快照；调用者还须核对明确审阅锚点。
func validateReviewedTaskExecutionDefinition(current task.Task, definition WorkflowDefinition) error {
	if definition.ID != taskPlanDefinitionID(current.ID) || definition.WorkspaceHash != current.WorkspaceHash {
		return fmt.Errorf("%w: reviewed workflow must belong to the selected task and workspace", ErrTaskConflict)
	}
	if err := definition.Validate(); err != nil {
		return err
	}
	acceptance, structured, err := current.Definition.Contract()
	if err != nil {
		return err
	}
	if !structured || definition.Verification == nil || definition.Verification.Digest != acceptance.Digest {
		return fmt.Errorf("%w: reviewed execution requires the task's unchanged structured acceptance", ErrTaskTransition)
	}
	ids := [...]string{taskWorkerStepID, taskProgramStepID, taskReviewStepID, "accept"}
	kinds := [...]string{workflow.StepKindExecute, workflow.StepKindVerify, workflow.StepKindReview, workflow.StepKindAccept}
	if len(definition.Nodes) != len(ids) {
		return fmt.Errorf("%w: reviewed execution requires worker, program validation, independent review and human acceptance", ErrTaskTransition)
	}
	for index, node := range definition.Nodes {
		if node.ID != ids[index] || node.Kind != kinds[index] || node.MaxAttempts != 1 || node.RetryFrom != "" {
			return fmt.Errorf("%w: reviewed execution may not replace the agreed stages or add automatic retries", ErrTaskTransition)
		}
	}
	return nil
}
