// [INPUT]: 操作者明确选择的工作区、状态根、任务当前修订及一次性准备绑定。
// [OUTPUT]: 原任务运行结果或只读预检的请求限额；显式记录时只传入启动摘要，不签发宿主执行令牌。
// [POS]: 单次同步调用，沿用原工作区、工作流与 Run 锁、请求配额、审批和人工验收。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 本文件收窄独立手动宿主可接受的首启范围。
// Author: fxbin
package app

import (
	"context"
	"crypto/sha256"
	"fmt"

	"github.com/fxbin/cairn/internal/capabilities/task"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/config"
)

// StartManualHostPreparedTask 只首启一个已准备的有限请求任务；不接回已有实例、自动派发或授权重试。
func (service Service) StartManualHostPreparedTask(ctx context.Context, scope TaskScope, id TaskID, options PreparedTaskFirstStartOptions) (TaskView, error) {
	if err := ctx.Err(); err != nil {
		return TaskView{}, err
	}
	if scope.Workspace == "" || scope.StateDir == "" || !workflow.DefinitionID(id).Valid() || !workflow.DefinitionID(options.WorkflowID).Valid() || options.Revision == 0 || options.DefinitionRevision == 0 {
		return TaskView{}, fmt.Errorf("%w: explicit workspace, state directory and exact prepared task identities and revisions required", ErrTaskConflict)
	}
	if scope.Config.Provider.Admission != config.ProviderAdmissionRequired {
		return TaskView{}, fmt.Errorf("%w: manual host requires provider admission", ErrTaskTransition)
	}
	// 先只读确认原任务存在，选错状态根时不因打开可写任务库而创建空库。锁内首启仍从头重验。
	if _, err := service.GetTask(ctx, scope, id); err != nil {
		return TaskView{}, err
	}
	options.manualHost = true
	return service.StartPreparedTaskWorkflow(ctx, scope, id, options)
}

// StartManualHostPreparedTaskWithLaunchRecord 只在手动前台宿主明确选择记录时附上本次控制标识摘要；复用原准入与首启。
func (service Service) StartManualHostPreparedTaskWithLaunchRecord(ctx context.Context, scope TaskScope, id TaskID, options PreparedTaskFirstStartOptions, hostID string) (TaskView, error) {
	if !ValidRuntimeHostControlID(hostID) {
		return TaskView{}, fmt.Errorf("%w: invalid host launch identifier", ErrTaskConflict)
	}
	options.hostLaunchDigest = fmt.Sprintf("sha256:%x", sha256.Sum256([]byte("cairn-host-launch-v1:"+hostID)))
	return service.StartManualHostPreparedTask(ctx, scope, id, options)
}

// PreviewManualHostPreparedTask 只读核对原任务、定义及两段模型准入；结果不是首启许可。
func (service Service) PreviewManualHostPreparedTask(ctx context.Context, scope TaskScope, entry RuntimeHostSupervisedAnchor) (uint64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if scope.Workspace == "" || scope.StateDir == "" || scope.Config.Provider.Admission != config.ProviderAdmissionRequired {
		return 0, ErrTaskTransition
	}
	view, err := service.GetTask(ctx, scope, entry.Task)
	if err != nil {
		return 0, err
	}
	if view.ID != entry.Task || view.State != task.Active {
		return 0, ErrTaskConflict
	}
	opts := PreparedTaskFirstStartOptions{Revision: entry.Revision, WorkflowID: workflow.ID(entry.Workflow), DefinitionRevision: entry.DefinitionRevision, manualHost: true}
	if err := checkPreparedTaskFirstStart(ctx, scope, view.WorkspaceHash, view, opts); err != nil {
		return 0, err
	}
	return view.WorkflowBinding.MaxModelRequests, nil
}

// checkManualHostPreparedBinding 在原挂接锁内复核一次性限额身份、有效配置和两段模型准入；不另发授权。
func checkManualHostPreparedBinding(scope TaskScope, hash string, view TaskView) error {
	b := view.WorkflowBinding
	if b == nil || b.MaxModelRequests == 0 || b.RecurringSeriesID != "" || b.WorkflowID != limitedReviewedWorkflowID(*b) {
		return fmt.Errorf("%w: manual host requires a prepared, request-limited single-task plan", ErrTaskTransition)
	}
	if b.ConfigFingerprint != scope.Config.Fingerprint() {
		return ErrConfigDrift
	}
	definition, err := readWorkflowDefinitionArtifact(scope.StateDir, hash, taskWorkflowDefinitionRef(*b))
	if err != nil {
		return err
	}
	for _, node := range definition.Nodes {
		if node.Kind != workflow.StepKindExecute && node.Kind != workflow.StepKindReview {
			continue
		}
		cfg, err := workflowConfiguredNode(scope.Config, &definition, node)
		if err != nil {
			return err
		}
		if err := enforceAdmissionGate(scope.StateDir, hash, cfg); err != nil {
			return err
		}
	}
	return nil
}
