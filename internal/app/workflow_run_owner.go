// [INPUT]: 依赖工作流事实索引、实例重放、可选模型请求限额与当前工作区。
// [OUTPUT]: 拒绝使用普通界面入口改变版本化工作流尝试。
// [POS]: UI 通过工作流入口控制绑定 Run。CLI 原运行入口与旧工作流兼容。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 本文件区分独立 Run 和已绑定工作流的尝试。
// Author: fxbin
package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
	"github.com/fxbin/cairn/internal/ports"
	"github.com/fxbin/cairn/internal/runtime/artifact"
)

const workflowRunLinkMediaType = "application/vnd.cairn.workflow-run+json"

// workflowRunLink 锚定 Agent Run 的工作流身份。脚本类 Run 自带冻结计划引用。
type workflowRunLink struct {
	WorkflowID       string `json:"workflow_id"`
	StepID           string `json:"step_id"`
	MaxModelRequests uint64 `json:"max_model_requests,omitempty"`
}

// storeWorkflowRunLink 写入只读归属制品，保证 Journal 自身可识别新尝试。
func storeWorkflowRunLink(boot *Boot, link workflowRunLink) (contract.Ref, error) {
	if link.WorkflowID == "" || link.StepID == "" {
		return contract.Ref{}, errors.New("workflow run link requires instance and step identifiers")
	}
	ref, err := boot.Artifacts.Put(contract.MustEncodeRedactedJSON(link), "application/json")
	if err != nil {
		return contract.Ref{}, err
	}
	ref.MediaType, ref.TruncatedPreview = workflowRunLinkMediaType, ""
	return ref, nil
}

// ErrWorkflowRunControlled 表示应从对应工作流实例进行人工控制。
var ErrWorkflowRunControlled = errors.New("workflow run requires control through its workflow instance")

// RequireStandaloneRun 查找版本化实例的历史绑定，仅供表面入口分派控制。
func (Service) RequireStandaloneRun(ctx context.Context, scope WorkflowScope, runID domain.RunID) error {
	if scope.Config.Preset == config.PresetMinimal {
		return requireNotTaskParallelRunV2(ctx, scope.Workspace, scope.StateDir, scope.Config, runID)
	}
	scope, hash, err := scope.resolve()
	if err != nil {
		return err
	}
	if err := rejectTaskParallelReservationV2(ctx, scope.StateDir, hash, runID); err != nil {
		return err
	}
	owned, err := journalMarksWorkflowRun(ctx, scope.StateDir, hash, runID)
	if err != nil {
		return err
	}
	if owned {
		return ErrWorkflowRunControlled
	}
	return checkHistoricalWorkflowBinding(ctx, scope.StateDir, hash, runID)
}

// checkHistoricalWorkflowBinding 核对尚未带 Run 归属制品的旧版实例尝试。
func checkHistoricalWorkflowBinding(ctx context.Context, stateDir, hash string, runID domain.RunID) error {
	store, err := openWorkflowStoreReadOnly(stateDir, hash)
	if errors.Is(err, ErrWorkflowNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	defer store.Close()
	ids, err := store.InstancesWithRun(ctx, hash, runID)
	if err != nil {
		return err
	}
	execution := workflowExecution{store: store, workspaceHash: hash, stateDir: stateDir}
	for _, id := range ids {
		snapshot, err := execution.reload(ctx, id)
		if err != nil {
			return err
		}
		if snapshot.Definition == nil {
			continue
		}
		for _, attempts := range snapshot.Attempts {
			for _, attempt := range attempts {
				if attempt.RunID == runID {
					return fmt.Errorf("%w: %s", ErrWorkflowRunControlled, id)
				}
			}
		}
		return fmt.Errorf("%w: workflow run index mismatch", ErrStateCorrupt)
	}
	return nil
}

// journalMarksWorkflowRun 从不可变创建回执识别归属，缺失工作流库不会降级成普通批准。
func journalMarksWorkflowRun(ctx context.Context, stateDir, workspaceHash string, runID domain.RunID) (bool, error) {
	journal, err := openReadOnlyJournalContext(ctx, stateDir, workspaceHash)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer journal.Close()
	return journalMarksWorkflowRunFrom(ctx, journal, workspaceHash, runID)
}

// journalMarksWorkflowRunFrom 复用已打开的 Run Journal。最小配置不打开能力库。
func journalMarksWorkflowRunFrom(ctx context.Context, journal ports.Journal, workspaceHash string, runID domain.RunID) (bool, error) {
	events, err := journal.Load(ctx, runID)
	if err != nil || len(events) == 0 {
		return false, err
	}
	if events[0].Type != domain.EventRunCreated || events[0].WorkspaceHash != workspaceHash || events[0].RunID != runID {
		return false, fmt.Errorf("%w: invalid run creation while checking workflow ownership", ErrStateCorrupt)
	}
	if hasBoundedWorkflowApprovalEventV1(events) {
		return true, nil
	}
	return runCreationMarksWorkflow(events[0])
}

// runCreationMarksWorkflow 从已核验的创建事件识别工作流所有权。
func runCreationMarksWorkflow(event domain.Event) (bool, error) {
	var created struct {
		TaskRef *contract.Ref `json:"task_ref"`
	}
	if err := json.Unmarshal(event.Payload, &created); err != nil {
		return false, fmt.Errorf("%w: invalid run creation: %w", ErrStateCorrupt, err)
	}
	return created.TaskRef != nil && (created.TaskRef.MediaType == workflowRunLinkMediaType || created.TaskRef.MediaType == workflowScriptPlanMediaType || created.TaskRef.MediaType == taskParallelProgramPlanMediaTypeV2 || created.TaskRef.MediaType == taskParallelBatchRunMediaTypeV1 || created.TaskRef.MediaType == taskParallelBatchProgramMediaTypeV1 || isTaskParallelBatchSecondRunMediaV2(created.TaskRef.MediaType) || isDecisionDeliveryGenericExcludedMedia(created.TaskRef.MediaType)), nil
}

// requireStandaloneContinuation 在 Run 锁内校验普通续链的前驱归属。
func requireStandaloneContinuation(ctx context.Context, boot *Boot, options RunOptions) error {
	owned, err := journalMarksWorkflowRunFrom(ctx, boot.Journal, boot.WorkspaceHash, options.PrevRunID)
	if err != nil {
		return err
	}
	if owned {
		return ErrWorkflowRunControlled
	}
	if options.Config.Preset == config.PresetMinimal {
		return nil
	}
	stateDir := options.StateDir
	if stateDir == "" {
		stateDir = DefaultStateDir()
	}
	return checkHistoricalWorkflowBinding(ctx, stateDir, boot.WorkspaceHash, options.PrevRunID)
}

// requireNotTaskParallelRunV2 在任何普通控制装配前只读识别 V2 反向归属；不恢复或改变已有运行。
func requireNotTaskParallelRunV2(ctx context.Context, workspace, stateDir string, cfg config.Config, id domain.RunID) error {
	if err := rejectResidentMiniMaxControlV1(stateDir); err != nil {
		return err
	}
	if id == "" {
		return nil
	}
	_, hash, err := workspaceFor(workspace, cfg)
	if err != nil {
		return err
	}
	if err := rejectTaskParallelReservationV2(ctx, stateDir, hash, id); err != nil {
		return err
	}
	j, err := openReadOnlyJournalContext(ctx, stateDir, hash)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer j.Close()
	events, err := j.Load(ctx, id)
	if err != nil {
		return err
	}
	return rejectTaskParallelControlEventsV2(stateDir, hash, events)
}

// rejectTaskParallelControlEventsV2 在锁内再次确认媒体标记及 V2 模式；旧合法媒体正文不改变。
func rejectTaskParallelControlEventsV2(stateDir, hash string, events []domain.Event) error {
	if err := rejectResidentMiniMaxControlV1(stateDir); err != nil {
		return err
	}
	if len(events) == 0 {
		return nil
	}
	var created struct {
		TaskRef *contract.Ref `json:"task_ref"`
	}
	first := events[0]
	if first.Type != domain.EventRunCreated || first.WorkspaceHash != hash || json.Unmarshal(first.Payload, &created) != nil {
		return ErrStateCorrupt
	}
	if hasBoundedWorkflowApprovalEventV1(events) || created.TaskRef != nil && (created.TaskRef.MediaType == taskParallelProgramPlanMediaTypeV2 || created.TaskRef.MediaType == taskParallelBatchRunMediaTypeV1 || created.TaskRef.MediaType == taskParallelBatchProgramMediaTypeV1 || isTaskParallelBatchSecondRunMediaV2(created.TaskRef.MediaType) || isDecisionDeliveryGenericExcludedMedia(created.TaskRef.MediaType)) {
		return ErrWorkflowRunControlled
	}
	if created.TaskRef == nil || created.TaskRef.MediaType != workflowRunLinkMediaType {
		return nil
	}
	ref := *created.TaskRef
	raw, err := (&artifact.Store{Root: manifestArtifactRoot(stateDir, hash)}).OpenBounded(ref, 16*1024)
	if err != nil || int64(len(raw)) != ref.Bytes {
		return errors.Join(ErrStateCorrupt, err)
	}
	var marker struct {
		PlanMode   string      `json:"plan_mode"`
		WorkflowID workflow.ID `json:"workflow_id"`
	}
	if json.Unmarshal(raw, &marker) != nil {
		return ErrStateCorrupt
	}
	if marker.PlanMode == workflow.TaskParallelPlanMode || marker.PlanMode == workflow.TaskParallelBatchModeV1 || marker.PlanMode == workflow.TaskParallelBatchSecondModeV2 || marker.PlanMode == workflow.TaskParallelDecisionDeliveryModeV1 || marker.PlanMode == workflow.TaskParallelDecisionDeliveryModeV2 || marker.PlanMode == workflow.TaskParallelDecisionDeliveryModeV3 || workflow.IsTaskParallelWorkflowIDV2(marker.WorkflowID) {
		return ErrWorkflowRunControlled
	}
	return nil
}

// rejectTaskParallelReservationV2 拒绝普通入口占用已持久领取但可能尚无 Journal 的 V2 Run 身份。
func rejectTaskParallelReservationV2(ctx context.Context, stateDir, workspaceHash string, id domain.RunID) error {
	if id == "" {
		return nil
	}
	store, err := openWorkflowStoreReadOnly(stateDir, workspaceHash)
	if errors.Is(err, ErrWorkflowNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	defer store.Close()
	reserved, err := store.HasTaskParallelRunReservationV2(ctx, workspaceHash, id)
	if err != nil {
		return err
	}
	if reserved {
		return ErrWorkflowRunControlled
	}
	return nil
}

// isDecisionDeliveryGenericExcludedWorkflowV1 只识别专属保留实例前缀；即使身份不完整，也不能回退旧通用入口。
func isDecisionDeliveryGenericExcludedWorkflowV1(id workflow.ID) bool {
	return strings.HasPrefix(string(id), workflow.TaskParallelDecisionDeliveryWorkflowIDPrefixV1) || workflow.IsTaskParallelDecisionDeliveryWorkflowIDV2(id) || workflow.IsTaskParallelDecisionDeliveryWorkflowIDV3(id)
}

// isDecisionDeliveryGenericExcludedMedia 只识别专属创建标记，既不解引用也不授予权限。
func isDecisionDeliveryGenericExcludedMedia(media string) bool {
	return media == taskParallelDecisionDeliveryRunMediaTypeV1 || media == taskParallelDecisionThroughReviewRunMediaTypeV2 || media == taskParallelDecisionThroughReviewProgramMediaTypeV2 ||
		media == taskParallelDecisionThroughReviewBoundedRunMediaTypeV3 || media == taskParallelDecisionThroughReviewBoundedProgramMediaTypeV3
}

// hasBoundedWorkflowApprovalEventV1 即使创建媒体缺损或错误，已存在的新授权事件也不是普通运行依据。
// 仅作拒绝标记，不解码授权正文，不赋予控制、来源或记忆资格。
func hasBoundedWorkflowApprovalEventV1(events []domain.Event) bool {
	for _, event := range events {
		if event.Type == domain.EventApprovalGrantedBoundedV1 {
			return true
		}
	}
	return false
}

// rejectTaskParallelDecisionDeliveryMediaV1 是专属来源的负向检查。不解引用提示制品，不推断执行权。
func rejectTaskParallelDecisionDeliveryMediaV1(events []domain.Event) error {
	if len(events) == 0 {
		return nil // 各来源调用方仍须独立拒绝缺失 Journal。
	}
	var created struct {
		TaskRef *contract.Ref `json:"task_ref"`
	}
	if events[0].Type != domain.EventRunCreated || json.Unmarshal(events[0].Payload, &created) != nil {
		return ErrStateCorrupt
	}
	if hasBoundedWorkflowApprovalEventV1(events) || created.TaskRef != nil && isDecisionDeliveryGenericExcludedMedia(created.TaskRef.MediaType) {
		return ErrWorkflowRunControlled
	}
	return nil
}

// rejectTaskParallelDecisionDeliveryReservationV1 保留旧模式来源语义，只禁止专属领取（包括尚未有 Journal 或错误旧媒体的领取）。
func rejectTaskParallelDecisionDeliveryReservationV1(ctx context.Context, stateDir, workspaceHash string, id domain.RunID) error {
	if id == "" {
		return nil
	}
	store, err := openWorkflowStoreReadOnly(stateDir, workspaceHash)
	if errors.Is(err, ErrWorkflowNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	defer store.Close()
	reserved, err := store.HasTaskParallelDecisionDeliveryRunReservationV1(ctx, workspaceHash, id)
	if err != nil {
		return err
	}
	if reserved {
		return ErrWorkflowRunControlled
	}
	reserved, err = store.HasTaskParallelDecisionDeliveryRunReservationV2(ctx, workspaceHash, id)
	if err != nil {
		return err
	}
	if reserved {
		return ErrWorkflowRunControlled
	}
	reserved, err = store.HasTaskParallelDecisionDeliveryRunReservationV3(ctx, workspaceHash, id)
	if err != nil {
		return err
	}
	if reserved {
		return ErrWorkflowRunControlled
	}
	return nil
}

// rejectTaskParallelDecisionDeliverySourceV1 同时检查 Journal 媒体与专属领取，避免将历史来源误认成普通会话或记忆。
func rejectTaskParallelDecisionDeliverySourceV1(ctx context.Context, stateDir, workspaceHash string, id domain.RunID, events []domain.Event) error {
	if err := rejectTaskParallelDecisionDeliveryMediaV1(events); err != nil {
		return err
	}
	return rejectTaskParallelDecisionDeliveryReservationV1(ctx, stateDir, workspaceHash, id)
}
