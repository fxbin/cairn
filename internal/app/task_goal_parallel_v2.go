// [INPUT]: 明确 V2 本地目标、全 V2 已保存子计划、顺序前缀和操作者确认的精确审阅锚点。
// [OUTPUT]: 独立 V2 清单/交接/进度/准入、固定下一项准备绑定及冷定位；不创建实例或 Run。
// [POS]: 复用原 Goal 顺序核验和 Task 工作区锁/CAS。V1 不接受 V2，V2 不迁移或借用旧计划。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"unicode/utf8"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/capabilities/task"
	tasksqlite "github.com/fxbin/cairn/internal/capabilities/task/sqlite"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/config"
)

const goalParallelVersionV2 = 2

// GoalParallelSequenceManifestV2 让新模式和原 V1 输入在解析阶段严格区分。
type GoalParallelSequenceManifestV2 struct {
	Version    int                 `json:"version"`
	Mode       string              `json:"mode"`
	Candidates []goalNextCandidate `json:"candidates"`
}

// GoalParallelHandoffV2 保留同一清单和已重核的进度下限。
type GoalParallelHandoffV2 struct {
	Version    int                            `json:"version"`
	Sequence   GoalParallelSequenceManifestV2 `json:"sequence"`
	Checkpoint GoalNextTaskPreview            `json:"checkpoint"`
}

// BuildGoalSequenceParallelV2 只使用操作者指定的全 V2 精确子计划，不建立绑定。
func (service Service) BuildGoalSequenceParallelV2(ctx context.Context, scope TaskScope, goalID TaskID, revision uint64, items []GoalSequenceItem) (GoalParallelSequenceManifestV2, error) {
	scope, _, err := taskParallelPlanScope(scope)
	if err != nil {
		return GoalParallelSequenceManifestV2{}, err
	}
	result, err := service.buildGoalSequenceMode(ctx, scope, goalID, revision, items, true)
	if err != nil {
		return GoalParallelSequenceManifestV2{}, err
	}
	return GoalParallelSequenceManifestV2{Version: goalParallelVersionV2, Mode: workflow.TaskParallelPlanMode, Candidates: result.Candidates}, nil
}

func decodeGoalParallelSequenceV2(raw []byte, goalID TaskID, criteria map[string]bool) ([]goalNextCandidate, error) {
	if len(raw) == 0 || len(raw) > TaskPlannerCandidateMaxBytes || !utf8.Valid(raw) {
		return nil, ErrTaskConflict
	}
	canonical, err := canonicaljson.Marshal(json.RawMessage(raw))
	if err != nil {
		return nil, ErrTaskConflict
	}
	var input GoalParallelSequenceManifestV2
	if err := json.Unmarshal(canonical, &input); err != nil || input.Version != goalParallelVersionV2 || input.Mode != workflow.TaskParallelPlanMode {
		return nil, ErrTaskConflict
	}
	typed, err := canonicaljson.Marshal(input)
	if err != nil || !bytes.Equal(typed, canonical) {
		return nil, ErrTaskConflict
	}
	// 复用原严格清单项形状、顺序、重复、自引用及标准映射校验。
	rows, err := canonicaljson.Marshal(GoalSequenceManifest{Candidates: input.Candidates})
	if err != nil {
		return nil, err
	}
	return decodeGoalNextCandidates(rows, goalID, criteria)
}

// ExportGoalHandoffParallelV2 只输出实际本次前缀，不采信输入的验收计数。
func (service Service) ExportGoalHandoffParallelV2(ctx context.Context, scope TaskScope, goalID TaskID, revision uint64, raw []byte) (GoalParallelHandoffV2, error) {
	scope, _, err := taskParallelPlanScope(scope)
	if err != nil {
		return GoalParallelHandoffV2{}, err
	}
	scan, err := service.scanGoalSequenceMode(ctx, scope, goalID, revision, raw, nil, true)
	if err != nil {
		return GoalParallelHandoffV2{}, err
	}
	return packGoalParallelHandoffV2(scan)
}

// RefreshGoalHandoffParallelV2 只重新核对原 V2 清单和之前已验收前缀。
func (service Service) RefreshGoalHandoffParallelV2(ctx context.Context, scope TaskScope, raw []byte) (GoalParallelHandoffV2, error) {
	scan, err := service.scanGoalParallelHandoffV2(ctx, scope, raw)
	if err != nil {
		return GoalParallelHandoffV2{}, err
	}
	return packGoalParallelHandoffV2(scan)
}

func packGoalParallelHandoffV2(scan goalSequenceScan) (GoalParallelHandoffV2, error) {
	handoff := GoalParallelHandoffV2{Version: goalParallelVersionV2, Sequence: GoalParallelSequenceManifestV2{Version: goalParallelVersionV2, Mode: workflow.TaskParallelPlanMode, Candidates: scan.candidates}, Checkpoint: scan.preview}
	seq, err := canonicaljson.Marshal(handoff.Sequence)
	if err != nil {
		return GoalParallelHandoffV2{}, err
	}
	encoded, err := json.Marshal(handoff)
	if err != nil {
		return GoalParallelHandoffV2{}, err
	}
	if len(seq) > TaskPlannerCandidateMaxBytes || len(encoded)+1 > GoalHandoffMaxBytes {
		return GoalParallelHandoffV2{}, ErrTaskConflict
	}
	return handoff, nil
}

// scanGoalParallelHandoffV2 严格核对独立版本和之前的前缀下限，不让 V1 交接进入此路径。
func (service Service) scanGoalParallelHandoffV2(ctx context.Context, scope TaskScope, raw []byte) (goalSequenceScan, error) {
	scope, _, err := taskParallelPlanScope(scope)
	if err != nil {
		return goalSequenceScan{}, err
	}
	if len(raw) == 0 || len(raw) > GoalHandoffMaxBytes || !utf8.Valid(raw) {
		return goalSequenceScan{}, ErrTaskConflict
	}
	canonical, err := canonicaljson.Marshal(json.RawMessage(raw))
	if err != nil {
		return goalSequenceScan{}, ErrTaskConflict
	}
	var envelope struct {
		Version    int             `json:"version"`
		Sequence   json.RawMessage `json:"sequence"`
		Checkpoint json.RawMessage `json:"checkpoint"`
	}
	if err := json.Unmarshal(canonical, &envelope); err != nil || envelope.Version != goalParallelVersionV2 {
		return goalSequenceScan{}, ErrTaskConflict
	}
	typed, err := canonicaljson.Marshal(envelope)
	if err != nil || !bytes.Equal(canonical, typed) {
		return goalSequenceScan{}, ErrTaskConflict
	}
	var checkpoint GoalNextTaskPreview
	if err := decodeGoalPreviewCheckpointVersion(envelope.Checkpoint, &checkpoint, goalParallelVersionV2); err != nil {
		return goalSequenceScan{}, err
	}
	return service.scanGoalSequenceMode(ctx, scope, checkpoint.GoalTaskID, checkpoint.GoalRevision, envelope.Sequence, &checkpoint, true)
}

// ReadGoalHandoffProgressParallelV2 是只读已核验前缀和阻塞位置，不能授予推进权限。
func (service Service) ReadGoalHandoffProgressParallelV2(ctx context.Context, scope TaskScope, raw []byte) (GoalProgressView, error) {
	scan, err := service.scanGoalParallelHandoffV2(ctx, scope, raw)
	if err != nil {
		return GoalProgressView{}, err
	}
	return projectGoalProgress(scan), nil
}

// ReadGoalHandoffInspectionParallelV2 在同次进度基础核对原目标标准覆盖，不验收父目标。
func (service Service) ReadGoalHandoffInspectionParallelV2(ctx context.Context, scope TaskScope, raw []byte) (GoalHandoffInspection, error) {
	progress, err := service.ReadGoalHandoffProgressParallelV2(ctx, scope, raw)
	if err != nil {
		return GoalHandoffInspection{}, err
	}
	coverage, err := service.goalCriteriaFromProgress(ctx, scope, progress)
	if err != nil {
		return GoalHandoffInspection{}, err
	}
	return GoalHandoffInspection{Progress: progress, Coverage: coverage}, nil
}

// ReviewGoalNextAdmissionParallelV2 返回相同只读审阅锚点；宿主准入与执行另行确认。
func (service Service) ReviewGoalNextAdmissionParallelV2(ctx context.Context, scope TaskScope, raw []byte) (GoalNextAdmission, error) {
	scan, err := service.scanGoalParallelHandoffV2(ctx, scope, raw)
	if err != nil {
		return GoalNextAdmission{}, err
	}
	return goalNextAdmission(scan)
}

// checkTaskParallelGoalAdmissionV2 核对现行保存计划、显式配置和冻结检查；不调用 Provider 或创建 Runner。
func (service Service) checkTaskParallelGoalAdmissionV2(ctx context.Context, scope TaskScope, id TaskID, anchor TaskPlanReviewAnchor) (ReviewedTaskExecutionAdmission, error) {
	scope, hash, err := taskParallelPlanScope(scope)
	if err != nil {
		return ReviewedTaskExecutionAdmission{}, err
	}
	ready, err := service.CheckTaskParallelPlanReadinessV2(ctx, scope, id, anchor)
	if err != nil {
		return ReviewedTaskExecutionAdmission{}, err
	}
	definition, err := readWorkflowDefinitionArtifact(scope.StateDir, hash, ready.Definition)
	if err != nil {
		return ReviewedTaskExecutionAdmission{}, err
	}
	if err := definition.ValidateTaskParallelV2(); err != nil {
		return ReviewedTaskExecutionAdmission{}, err
	}
	if err := config.Validate(scope.Config); err != nil {
		return ReviewedTaskExecutionAdmission{}, err
	}
	if err := validateHookConfiguration(scope.Config); err != nil {
		return ReviewedTaskExecutionAdmission{}, err
	}
	commands, err := verificationCommands(scope.Config.Verification)
	if err != nil {
		return ReviewedTaskExecutionAdmission{}, err
	}
	known := make(map[string]bool, len(commands))
	for _, command := range commands {
		known[command.ID] = true
	}
	for _, id := range definition.Verification.RequiredCheckIDs() {
		if !known[id] {
			return ReviewedTaskExecutionAdmission{}, fmt.Errorf("%w: required task parallel V2 check %q has no frozen command", ErrTaskTransition, id)
		}
	}
	return ReviewedTaskExecutionAdmission{TaskPlanReadiness: ready, ConfigFingerprint: scope.Config.Fingerprint()}, nil
}

// goalBindingModeMatches 禁止任何 V1 清单借用 V2 绑定，反之亦然。
func goalBindingModeMatches(binding *task.WorkflowBinding, parallelV2 bool) bool {
	if binding == nil {
		return false
	}
	if parallelV2 {
		return binding.PlanMode == workflow.TaskParallelPlanMode
	}
	return binding.PlanMode == "" && binding.PreparedGoalSequenceDigest == ""
}

// PrepareGoalNextTaskParallelV2 锁内重核目标、全 V2 清单和当前项，只有原 Task CAS 保存准备绑定。
// 不接受旧记忆审阅摘要或隐式首启；绑定目标摘要只在实际挂接阶段才进入 GoalSequenceDigest。
func (service Service) PrepareGoalNextTaskParallelV2(ctx context.Context, scope TaskScope, raw []byte, choice GoalNextPreparation) (TaskView, error) {
	if !taskPlannerTextAllowed(string(choice.TaskID)) || !validIssueDigest(choice.SequenceDigest) || !validIssueDigest(choice.PlanDigest) || choice.MemoryReviewDigest != "" {
		return TaskView{}, ErrTaskConflict
	}
	scope, hash, err := taskParallelPlanScope(scope)
	if err != nil {
		return TaskView{}, err
	}
	if choice.ConfigFingerprint == "" || choice.ConfigFingerprint != scope.Config.Fingerprint() {
		return TaskView{}, ErrConfigDrift
	}
	lease, err := acquireWorkspaceLock(scope.StateDir, hash)
	if err != nil {
		return TaskView{}, err
	}
	defer lease.Release()
	scan, err := service.scanGoalParallelHandoffV2(ctx, scope, raw)
	if err != nil {
		return TaskView{}, err
	}
	next := scan.preview
	if next.Status != goalNextReview || next.TaskID != choice.TaskID || next.SequenceDigest != choice.SequenceDigest || scan.admission == nil {
		return TaskView{}, ErrTaskConflict
	}
	anchor := scan.candidates[next.AcceptedPrefix].Plan
	if anchor.Digest != choice.PlanDigest || scan.admission.Anchor != anchor || scan.admission.ConfigFingerprint != choice.ConfigFingerprint {
		return TaskView{}, ErrTaskConflict
	}
	store, err := tasksqlite.Open(ctx, scope.databasePath(hash), false)
	if err != nil {
		return TaskView{}, err
	}
	defer store.Close()
	current, err := readTaskView(ctx, store, scope.StateDir, hash, next.TaskID)
	if err != nil {
		return TaskView{}, err
	}
	if current.Revision != anchor.TaskRevision || current.State != task.Active || current.Definition.IssueSource != nil || current.WorkflowBinding != nil || len(current.Assignments) != 0 {
		return TaskView{}, ErrTaskConflict
	}
	ref := scan.admission.Definition
	id, err := workflow.TaskParallelWorkflowIDV2(anchor.Digest, ref.Artifact.SHA256, choice.ConfigFingerprint, scan.admission.MaxModelRequests)
	if err != nil {
		return TaskView{}, err
	}
	binding := task.WorkflowBinding{WorkflowID: string(id), PlanMode: workflow.TaskParallelPlanMode, PreparedGoalSequenceDigest: next.SequenceDigest, DefinitionID: string(ref.ID), DefinitionRevision: ref.Revision, DefinitionArtifact: ref.Artifact, ConfigFingerprint: choice.ConfigFingerprint, AuthorizedRevision: anchor.TaskRevision, ReviewedPlanDigest: anchor.Digest, MaxModelRequests: scan.admission.MaxModelRequests}
	if err := current.PrepareWorkflow(binding); err != nil {
		return TaskView{}, err
	}
	if err := commitTaskWorkflowBinding(ctx, store, &current.Task); err != nil {
		return TaskView{}, err
	}
	return readTaskView(ctx, store, scope.StateDir, hash, current.ID)
}

// checkUnattachedGoalParallelBindingV2 重核原准备目标指纹与冻结定义。仅定位；宿主仍须在实际挂接锁内检查实例链。
func checkUnattachedGoalParallelBindingV2(scope TaskScope, hash string, current TaskView, anchor TaskPlanReviewAnchor, sequenceDigest string) error {
	b := current.WorkflowBinding
	if current.Definition.IssueSource != nil || current.State != task.Active || len(current.Assignments) != 0 || current.Workflow != nil || !goalBindingModeMatches(b, true) || b.Attached ||
		b.PreparedGoalSequenceDigest != sequenceDigest || b.GoalSequenceDigest != "" || b.DefinitionID != string(taskParallelPlanDefinitionID(current.ID)) || b.AuthorizedRevision != anchor.TaskRevision || current.Revision != b.AuthorizedRevision+1 || b.DefinitionRevision != anchor.DefinitionRevision || b.ReviewedPlanDigest != anchor.Digest {
		return ErrTaskConflict
	}
	if b.ConfigFingerprint != scope.Config.Fingerprint() {
		return ErrConfigDrift
	}
	if err := validateTaskWorkflowBinding(current.Task); err != nil {
		return err
	}
	definition, err := readWorkflowDefinitionArtifact(scope.StateDir, hash, taskWorkflowDefinitionRef(*b))
	if err != nil {
		return err
	}
	return validateDeliveryPlan(current.Task, &definition)
}

// LocatePreparedGoalNextParallelV2 冷读同一已准备且尚未挂接的 V2 目标项。
// 它不补建实例或恢复，未来的 V2 Host 启动须额外核验原链。
func (service Service) LocatePreparedGoalNextParallelV2(ctx context.Context, scope TaskScope, raw []byte) (PreparedGoalTaskLocation, error) {
	scope, hash, err := taskParallelPlanScope(scope)
	if err != nil {
		return PreparedGoalTaskLocation{}, err
	}
	scan, err := service.scanGoalParallelHandoffV2(ctx, scope, raw)
	if err != nil {
		return PreparedGoalTaskLocation{}, err
	}
	next := scan.preview
	if next.Status != goalNextBlocked {
		return PreparedGoalTaskLocation{}, ErrTaskConflict
	}
	current, err := service.GetTask(ctx, scope, next.TaskID)
	if err != nil {
		return PreparedGoalTaskLocation{}, err
	}
	if err := checkUnattachedGoalParallelBindingV2(scope, hash, current, scan.candidates[next.AcceptedPrefix].Plan, next.SequenceDigest); err != nil {
		return PreparedGoalTaskLocation{}, err
	}
	result := goalFirstStartLocation(current, scan, current.Revision)
	result.PlanMode = workflow.TaskParallelPlanMode
	return result, nil
}
