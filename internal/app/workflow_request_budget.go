// [INPUT]: 依赖任务授权、可选周期绑定、冻结定义、工作流重放与各尝试的 Run Journal。
// [OUTPUT]: 在工作区排他锁内为前台 Worker 和独立审查装配统一请求准入限制。
// [POS]: App 核验跨 Run 历史，Core 在每次新请求前核验本 Run 已准入次数。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 本文件限制逻辑模型请求，不推算费用、Token 或底层 HTTP 重试。
// Author: fxbin
package app

import (
	"context"
	"fmt"
	"strings"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/domain"
)

// restoreWorkflowRequestLimit 恢复及对账都从 Run 创建制品回查归属，直接 resume 也不能重置额度。
func restoreWorkflowRequestLimit(ctx context.Context, stateDir string, boot *Boot, first domain.Event, link workflowRunLink) error {
	if err := rejectResidentMiniMaxControlV1(stateDir); err != nil {
		return err
	}
	store, err := openWorkflowStoreReadOnly(stateDir, boot.WorkspaceHash)
	if err != nil {
		return err
	}
	defer store.Close()
	execution := workflowExecution{store: store, stateDir: stateDir, workspaceHash: boot.WorkspaceHash}
	snapshot, err := execution.reload(ctx, workflow.ID(link.WorkflowID))
	if err != nil {
		return err
	}
	if snapshot.Paused || snapshot.Finished {
		return ErrWorkflowRunControlled
	}
	if snapshot.Definition == nil || snapshot.TaskID == "" {
		return fmt.Errorf("%w: inactive task workflow for request limit", ErrStateCorrupt)
	}
	definition, err := verificationBoundDefinition(stateDir, boot.WorkspaceHash, snapshot)
	if err != nil {
		return err
	}
	if definition.MaxModelRequests != link.MaxModelRequests {
		return fmt.Errorf("%w: workflow request limit changed", ErrStateCorrupt)
	}
	execution.definition = &definition
	if err := execution.requireActiveTaskWorkflow(ctx, snapshot); err != nil {
		return err
	}
	if strings.HasPrefix(link.WorkflowID, limitedRecurringPrefix) {
		owner, err := execution.taskWorkflowOwner(ctx, snapshot, &definition)
		if err != nil {
			return err
		}
		if err := verifyLimitedRecurringBinding(ctx, stateDir, owner, &TaskScope{StateDir: stateDir, Workspace: boot.Workspace.Root, Config: boot.Config}); err != nil {
			return err
		}
	}
	return bindWorkflowRequestLimit(ctx, boot, snapshot, link, &first)
}

// bindWorkflowRequestLimit 在绑定新尝试或恢复既有尝试时重算已结算 Run，不使用内存计数器跨进程传递。
// 当前 Run 的既有用量由 Core 读取；达到上限仍可处理已准入响应、审批与终态。
func bindWorkflowRequestLimit(ctx context.Context, boot *Boot, snapshot *workflow.Snapshot, link workflowRunLink, current *domain.Event) error {
	kind := snapshot.Kinds[link.StepID]
	if snapshot.TaskID == "" || workflow.IsScheduleDispatchWorkflowID(snapshot.WorkflowID) || boot.Loop.AsyncDelegateEnabled ||
		(kind != workflow.StepKindExecute && kind != workflow.StepKindReview) {
		return fmt.Errorf("%w: unsupported task workflow request scope", ErrStateCorrupt)
	}
	remaining := link.MaxModelRequests
	matched := current == nil
	for _, step := range snapshot.Steps {
		session := workflowAttemptSession(snapshot.SessionID, snapshot.Kinds[step.ID])
		for _, attempt := range snapshot.Attempts[step.ID] {
			_, events, err := readWorkflowAttempt(ctx, boot.Journal, boot.WorkspaceHash, session, attempt)
			if err != nil {
				return err
			}
			if current != nil && attempt.RunID == current.RunID {
				if step.ID != link.StepID || attempt.CreationEventID != current.EventID || attempt.Terminal != nil ||
					snapshot.StepRuns[step.ID] != string(current.RunID) {
					return fmt.Errorf("%w: workflow request attempt mismatch", ErrStateCorrupt)
				}
				matched = true
				continue
			}
			if attempt.Terminal == nil {
				return fmt.Errorf("%w: unconfirmed historical workflow request usage", ErrStateCorrupt)
			}
			for _, event := range events {
				if event.Type == domain.EventModelRequestStarted && remaining > 0 {
					remaining--
				}
			}
		}
	}
	if !matched {
		return fmt.Errorf("%w: missing workflow request attempt", ErrStateCorrupt)
	}
	// 委派会启动独立子 Run，当前限额只支持线性的 Worker、固定验证和独立审查。
	boot.Loop.Delegator = nil
	boot.Loop.WorkflowModelRequestAllowance = &remaining
	return nil
}
