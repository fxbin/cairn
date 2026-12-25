// [INPUT]: 真实独立批次第一项投影、原冻结制品及 Run Journal。
// [OUTPUT]: 只读精确反向归属、冻结目标及类型分离的私有 ledger 桥；旧世代保留原编码。
// [POS]: 不创建运行、审批或授权；实际请求必须由专属协调器及原租约约束。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
	"github.com/fxbin/cairn/internal/runtime/tools"
)

const (
	// 不与旧脚本/Agent 媒体混读，也不承认其他批次模式。
	taskParallelBatchRunMediaTypeV1     = "application/vnd.cairn.task-parallel-batch-run-v1+json"
	taskParallelBatchProgramMediaTypeV1 = "application/vnd.cairn.task-parallel-batch-program-v1+json"
)

// taskParallelExecutionStateV1 桥接三个明确的原重放类型；第二项目前只用于私有 ledger，不能进入旧执行/证据路径。
type taskParallelExecutionStateV1 struct {
	WorkflowID      workflow.ID
	WorkspaceHash   string
	Created         workflow.TaskParallelCreatedPayloadV2
	HeadSeq         uint64
	HeadHash        string
	Nodes           []workflow.TaskParallelNodeV2
	ReadyNodes      []string
	HumanReview     bool
	RootObservation string
	Finished        bool
	FinishState     string
	FinishReason    string
	v2              *workflow.TaskParallelSnapshotV2
	batch           *workflow.TaskParallelBatchSnapshotV1
	second          *workflow.TaskParallelBatchSecondSnapshotV2
}

// taskParallelExecutionStateFromV2 保留普通单任务的原类型及世代，不接收保留子域。
func taskParallelExecutionStateFromV2(s *workflow.TaskParallelSnapshotV2) *taskParallelExecutionStateV1 {
	if s == nil || s.Created.PlanMode != workflow.TaskParallelPlanMode || workflow.IsTaskParallelBatchWorkflowIDV1(s.WorkflowID) || workflow.IsTaskParallelBatchSecondWorkflowIDV2(s.WorkflowID) {
		return nil
	}
	return &taskParallelExecutionStateV1{WorkflowID: s.WorkflowID, WorkspaceHash: s.WorkspaceHash, Created: s.Created, HeadSeq: s.HeadSeq, HeadHash: s.HeadHash, Nodes: s.Nodes, ReadyNodes: s.ReadyNodes, HumanReview: s.HumanReview, RootObservation: s.RootObservation, Finished: s.Finished, FinishState: s.FinishState, FinishReason: s.FinishReason, v2: s}
}

// taskParallelExecutionStateFromBatchV1 使用真实新世代投影；公共创建事实保留实际批次模式。
func taskParallelExecutionStateFromBatchV1(s *workflow.TaskParallelBatchSnapshotV1) *taskParallelExecutionStateV1 {
	if s == nil || s.Created.PlanMode != workflow.TaskParallelBatchModeV1 || !workflow.IsTaskParallelBatchWorkflowIDV1(s.WorkflowID) || s.Created.Batch.Ordinal != 1 || s.Created.Batch.PredecessorSourceRef != nil {
		return nil
	}
	return &taskParallelExecutionStateV1{WorkflowID: s.WorkflowID, WorkspaceHash: s.WorkspaceHash, Created: s.Created.TaskParallelCreatedPayloadV2, HeadSeq: s.HeadSeq, HeadHash: s.HeadHash, Nodes: s.Nodes, ReadyNodes: s.ReadyNodes, HumanReview: s.HumanReview, RootObservation: s.RootObservation, Finished: s.Finished, FinishState: s.FinishState, FinishReason: s.FinishReason, batch: s}
}

// valid 仍仅允许已经接线的两种旧执行模式。schema4 声明不能借此进入旧证据或运行路径。
func (s *taskParallelExecutionStateV1) valid() bool {
	return s != nil && s.second == nil && !workflow.IsTaskParallelBatchSecondWorkflowIDV2(s.WorkflowID) && ((s.v2 != nil && s.batch == nil && s.Created.PlanMode == workflow.TaskParallelPlanMode && !workflow.IsTaskParallelBatchWorkflowIDV1(s.WorkflowID)) || (s.batch != nil && s.v2 == nil && s.Created.PlanMode == workflow.TaskParallelBatchModeV1 && workflow.IsTaskParallelBatchWorkflowIDV1(s.WorkflowID)))
}

// Dependencies 按实际模式直接使用对应的原领域重放，不重建依赖授权。
func (s *taskParallelExecutionStateV1) Dependencies(step string) ([]workflow.TaskParallelDependencyV2, error) {
	if s.validSecondV2() {
		return s.second.Dependencies(step)
	}
	if !s.valid() {
		return nil, ErrStateCorrupt
	}
	if s.batch != nil {
		return s.batch.Dependencies(step)
	}
	return s.v2.Dependencies(step)
}

// taskParallelExecutionNodeV1 在已重放的唯一事实中取节点。
func taskParallelExecutionNodeV1(s *taskParallelExecutionStateV1, id string) (workflow.TaskParallelNodeV2, error) {
	if s.valid() {
		for _, n := range s.Nodes {
			if n.ID == id {
				return n, nil
			}
		}
	}
	return workflow.TaskParallelNodeV2{}, ErrStateCorrupt
}

// taskParallelBatchRunLinkV1 绑定实际第一项，原冻结批计划、目标/额度、空前驱和领取不可替换。
type taskParallelBatchRunLinkV1 struct {
	Version int `json:"version"`
	taskParallelV2RunLink
	Batch           workflow.TaskParallelBatchExecutionBindingV1 `json:"batch"`
	ExecutionDigest string                                       `json:"execution_digest"`
}

// taskParallelBatchProgramPlanV1 独立媒体中的真实 Program 精确链接及原冻结脚本。
type taskParallelBatchProgramPlanV1 struct {
	Link   taskParallelBatchRunLinkV1 `json:"link"`
	Script workflowScriptPlan         `json:"script"`
}

// taskParallelRunReferenceV1 是实际创建时的独一规范制品；不接受外部媒体选择。
type taskParallelRunReferenceV1 struct {
	body    any
	media   string
	maximum int64
	script  *workflowScriptPlan
}

// expectedTaskParallelExecutionReferenceV1 从原真实领取选择准确世代和媒体，Program 保持原冻结脚本。
func expectedTaskParallelExecutionReferenceV1(stateDir string, s *taskParallelExecutionStateV1, n workflow.TaskParallelNodeV2) (taskParallelRunReferenceV1, error) {
	link, err := expectedTaskParallelExecutionLinkV1(stateDir, s, n)
	if err != nil {
		return taskParallelRunReferenceV1{}, err
	}
	r := taskParallelRunReferenceV1{body: link, media: workflowRunLinkMediaType, maximum: 16 * 1024}
	if s.batch != nil {
		b := taskParallelBatchRunLinkV1{Version: 1, taskParallelV2RunLink: link, Batch: s.batch.Created.Batch, ExecutionDigest: s.batch.Created.ExecutionDigest}
		r.body, r.media = b, taskParallelBatchRunMediaTypeV1
	}
	if n.ID == "program" {
		plan, err := expectedTaskParallelExecutionProgramV1(stateDir, s, n)
		if err != nil {
			return taskParallelRunReferenceV1{}, err
		}
		r.script = &plan.Script
		r.maximum = workflowScriptPlanMaxBytes
		if s.batch == nil {
			r.body, r.media = plan, taskParallelProgramPlanMediaTypeV2
		} else {
			r.body, r.media = taskParallelBatchProgramPlanV1{Link: r.body.(taskParallelBatchRunLinkV1), Script: plan.Script}, taskParallelBatchProgramMediaTypeV1
		}
	}
	return r, nil
}

// TaskParallelBatchResearchProvenanceV1 将实际根/Join 来源绑定到原批计划，前序为空且无授权。
type TaskParallelBatchResearchProvenanceV1 struct {
	Version int `json:"version"`
	TaskParallelResearchProvenanceV2
	Batch           workflow.TaskParallelBatchExecutionBindingV1 `json:"batch"`
	ExecutionDigest string                                       `json:"execution_digest"`
}

// taskParallelBatchResearchDigestV1 必须是新世代独立报告的完整来源域，旧域不得替代。
func taskParallelBatchResearchDigestV1(report *WorkflowVerificationReport) (string, error) {
	if report == nil || report.ResearchProvenance != nil || report.BatchSecondResearchProvenance != nil || report.BatchResearchProvenance == nil || report.BatchResearchProvenance.PlanMode != workflow.TaskParallelBatchModeV1 || report.BatchResearchProvenance.Version != 1 {
		return "", ErrStateCorrupt
	}
	return canonicaljson.Fingerprint("cairn-task-parallel-batch-research-provenance-v1", report.BatchResearchProvenance)
}

// taskParallelExecutionResearchDigestV1 只选择当前真实世代对应的报告摘要。
func taskParallelExecutionResearchDigestV1(s *taskParallelExecutionStateV1, report *WorkflowVerificationReport) (string, error) {
	if !s.valid() {
		return "", ErrStateCorrupt
	}
	if s.batch != nil {
		return taskParallelBatchResearchDigestV1(report)
	}
	return taskParallelResearchDigestV2(report)
}

// taskParallelBatchVerifiedReportV1 冷核当前实际独立审查报告与原两个根、Writer/Program 和原制品。
func taskParallelBatchVerifiedReportV1(ctx context.Context, stateDir string, s *workflow.TaskParallelBatchSnapshotV1) (*WorkflowVerificationReport, error) {
	return taskParallelExecutionVerifiedReportV1(ctx, stateDir, taskParallelExecutionStateFromBatchV1(s))
}

// taskParallelBatchAcceptedReportV1 只接同一真实第一项已通过人门且已有终态的报告。
func taskParallelBatchAcceptedReportV1(ctx context.Context, stateDir string, s *workflow.TaskParallelBatchSnapshotV1) (*WorkflowVerificationReport, error) {
	return taskParallelExecutionAcceptedReportV1(ctx, stateDir, taskParallelExecutionStateFromBatchV1(s))
}

// taskParallelBatchFirstTargetV1 只接受已冻结 A 的私有固定目标，不解释 B 或任意路径。
func taskParallelBatchFirstTargetV1(t workflow.TaskParallelBatchTargetPinV1) bool {
	return t.Path == "answer.txt" && t.ExpectedBeforeSHA256 == "absent" && t.ExpectedAfterSHA256 == taskParallelEvidenceDigestV2([]byte("fixture-result\n")) &&
		t.ExpectedAfterBytes == uint64(len("fixture-result\n")) && t.CheckID == "check" && validIssueDigest(t.VerificationArgumentsSHA256)
}

// taskParallelBatchPatchV1 在原固定 Writer 操作边界上另外要求预审目标的确切内容字节。
func taskParallelBatchPatchV1(raw json.RawMessage, t workflow.TaskParallelBatchTargetPinV1) bool {
	if !taskParallelBatchFirstTargetV1(t) || !taskParallelFixturePatchV2(raw) {
		return false
	}
	var a tools.PatchArguments
	return contract.DecodeToolArguments(raw, &a) == nil && a.Content != nil && uint64(len(*a.Content)) == t.ExpectedAfterBytes && taskParallelEvidenceDigestV2([]byte(*a.Content)) == t.ExpectedAfterSHA256
}

// taskParallelBatchProgramV1 检查与预审原命令完全相同的脱敏 JSON 摘要，不重写 cwd 或替换参数。
func taskParallelBatchProgramV1(raw json.RawMessage, t workflow.TaskParallelBatchTargetPinV1) bool {
	return taskParallelBatchFirstTargetV1(t) && taskParallelFixtureProgramV2(raw) && taskParallelEvidenceDigestV2(contract.RedactJSON(raw)) == t.VerificationArgumentsSHA256
}

// verifyTaskParallelExecutionWriterV1 复用真实成功操作证据，并在批次中核精确目标内容声明。
func verifyTaskParallelExecutionWriterV1(stateDir, hash string, s *taskParallelExecutionStateV1, run domain.RunProjection, events []domain.Event) (taskParallelWriterEvidenceV2, error) {
	e, err := verifyTaskParallelWriterExecutionV2(stateDir, hash, run, events)
	if err != nil {
		return e, err
	}
	if !s.valid() {
		return e, ErrStateCorrupt
	}
	if s.batch != nil {
		t := s.batch.Created.Batch.Target
		if !taskParallelBatchFirstTargetV1(t) || e.Digest != t.ExpectedAfterSHA256 || e.Bytes != int64(t.ExpectedAfterBytes) {
			return e, ErrVerifierTarget
		}
	}
	return e, nil
}

// verifyTaskParallelExecutionProgramV1 复用完整原程序操作证据；批次仅一条预审参数摘要。
func verifyTaskParallelExecutionProgramV1(stateDir, hash string, s *taskParallelExecutionStateV1, run domain.RunProjection, events []domain.Event) error {
	if !s.valid() {
		return ErrStateCorrupt
	}
	if err := verifyTaskParallelProgramExecutionV2(stateDir, hash, run, events); err != nil {
		return err
	}
	if s.batch == nil {
		return nil
	}
	count := 0
	for _, e := range events {
		if e.Type != domain.EventVerificationCommandProposed {
			continue
		}
		var p struct {
			Arguments json.RawMessage `json:"arguments"`
		}
		if json.Unmarshal(e.Payload, &p) != nil || !taskParallelBatchProgramV1(p.Arguments, s.batch.Created.Batch.Target) {
			return ErrVerifierTarget
		}
		count++
	}
	if count != 1 {
		return ErrVerifierTarget
	}
	return nil
}

// requireTaskParallelBatchMarkerV1 仅核真实预审 A 叶文件实际内容；拒非普通文件及身份漂移。
// 调用方另在原租约内核验整个工作区观察、B 仍缺失、Task/Goal/Host。
func requireTaskParallelBatchMarkerV1(scope TaskScope, t workflow.TaskParallelBatchTargetPinV1) error {
	if !taskParallelBatchFirstTargetV1(t) {
		return ErrVerifierTarget
	}
	ws, _, err := workspaceFor(scope.Workspace, scope.Config)
	if err != nil || ws.Root != scope.Workspace {
		return errors.Join(ErrVerifierTarget, err)
	}
	path := filepath.Join(ws.Root, t.Path)
	before, err := os.Lstat(path)
	if err != nil || !before.Mode().IsRegular() {
		return errors.Join(ErrVerifierTarget, err)
	}
	if err := requireTaskParallelWriterMarkerV2(ws, taskParallelWriterEvidenceV2{Digest: t.ExpectedAfterSHA256, Bytes: int64(t.ExpectedAfterBytes)}); err != nil {
		return err
	}
	after, err := os.Lstat(path)
	if err != nil || !after.Mode().IsRegular() || !os.SameFile(before, after) {
		return errors.Join(ErrVerifierTarget, err)
	}
	return nil
}

// exactTaskParallelRunBodyV1 比较真实制品的规范脱敏原字节，而非仅信任媒体类型。
func exactTaskParallelRunBodyV1(raw []byte, want any) bool {
	return bytes.Equal(raw, contract.RedactJSON(contract.MustEncodeRedactedJSON(want)))
}
