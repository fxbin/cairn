// [INPUT]: 已结束且通过人工门的受限 Agent 工作流、明确节点和保留时长。
// [OUTPUT]: 可审核的来源锚点及现有 run_outcome 记忆候选。
// [POS]: 只捕获单个已核验 Run，绝不自动注入、晋升、保存正文或调用模型。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/memory"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/domain"
)

type WorkflowMemoryCaptureReview struct {
	WorkflowID          workflow.ID   `json:"workflow_id"`
	WorkflowSequence    uint64        `json:"workflow_sequence"`
	StepID              string        `json:"step_id"`
	RunID               domain.RunID  `json:"run_id"`
	TerminalEventHash   string        `json:"terminal_event_hash"`
	TrustedVerification bool          `json:"trusted_verification"`
	TTL                 time.Duration `json:"ttl_ns"`
	Digest              string        `json:"digest"`
}

// PreviewWorkflowMemoryCapture 展示明确选中的已核验证据，不创建记忆库。
func (service Service) PreviewWorkflowMemoryCapture(ctx context.Context, input WorkflowScope, id workflow.ID, stepID string, ttl time.Duration) (WorkflowMemoryCaptureReview, error) {
	if id == "" || !workflow.DefinitionID(stepID).Valid() {
		return WorkflowMemoryCaptureReview{}, workflow.ErrConflict
	}
	ttl, err := memory.NormalizeTTL(ttl)
	if err != nil {
		return WorkflowMemoryCaptureReview{}, err
	}
	scope, hash, err := input.resolve()
	if err != nil {
		return WorkflowMemoryCaptureReview{}, err
	}
	if err := requireStateOutsideWorkspace(scope.Workspace, scope.StateDir, "workflow memory state must be outside the workspace"); err != nil {
		return WorkflowMemoryCaptureReview{}, err
	}
	v, err := service.WorkflowStatus(ctx, scope.Workspace, scope.StateDir, scope.Config, id)
	if err != nil {
		return WorkflowMemoryCaptureReview{}, err
	}
	if !isBuilderAgentAuthorization(v.Authorization) || !v.Finished || v.FinishState != workflow.RunStateCompleted || v.Sequence == 0 || len(v.Steps) < 2 {
		return WorkflowMemoryCaptureReview{}, fmt.Errorf("%w: human-accepted Agent workflow required", workflow.ErrConflict)
	}
	gate := v.Steps[len(v.Steps)-1]
	if gate.Kind != workflow.StepKindAccept || gate.State != string(workflow.StepSucceeded) {
		return WorkflowMemoryCaptureReview{}, ErrStateCorrupt
	}
	var selected domain.RunID
	for _, step := range v.Steps[:len(v.Steps)-1] {
		if step.ID == stepID && step.Kind == workflow.StepKindExecute && step.State == string(workflow.StepSucceeded) && step.RunPhase == string(domain.RunCompleted) {
			selected = step.RunID
			break
		}
	}
	if selected == "" {
		return WorkflowMemoryCaptureReview{}, fmt.Errorf("%w: select a completed Agent step", workflow.ErrConflict)
	}
	journal, err := openReadOnlyJournalContext(ctx, scope.StateDir, hash)
	if err != nil {
		return WorkflowMemoryCaptureReview{}, err
	}
	defer journal.Close()
	events, err := journal.Load(ctx, selected)
	if err != nil {
		return WorkflowMemoryCaptureReview{}, err
	}
	if len(events) == 0 {
		return WorkflowMemoryCaptureReview{}, ErrStateCorrupt
	}
	run, err := domain.Replay(events)
	if err != nil || run.WorkspaceHash != hash || run.Phase() != string(domain.RunCompleted) {
		return WorkflowMemoryCaptureReview{}, ErrStateCorrupt
	}
	if err = checkRunArtifactReferences(events, scope.StateDir, hash); err != nil {
		return WorkflowMemoryCaptureReview{}, fmt.Errorf("%w: invalid Run evidence", ErrStateCorrupt)
	}
	trusted, err := trustedRunEvidence(events, run, scope.StateDir, hash)
	if err != nil {
		return WorkflowMemoryCaptureReview{}, err
	}
	view := WorkflowMemoryCaptureReview{WorkflowID: id, WorkflowSequence: v.Sequence, StepID: stepID, RunID: selected,
		TerminalEventHash: "sha256:" + events[len(events)-1].EventHash, TrustedVerification: trusted, TTL: ttl}
	body, err := json.Marshal(struct {
		Domain, WorkspaceHash, StateDir, PlanSHA string
		View                                     WorkflowMemoryCaptureReview
	}{"cairn-workflow-memory-capture-v1", hash, scope.StateDir, v.PlanSHA256, view})
	if err != nil {
		return WorkflowMemoryCaptureReview{}, err
	}
	view.Digest = fmt.Sprintf("sha256:%x", sha256.Sum256(body))
	return view, nil
}

// CaptureWorkflowMemory 重验终态工作流与选中 Run；沿用既有锁、候选和过期机制。
func (service Service) CaptureWorkflowMemory(ctx context.Context, input WorkflowScope, id workflow.ID, stepID string, ttl time.Duration, expected string) (memory.Candidate, error) {
	if expected == "" {
		return memory.Candidate{}, workflow.ErrConflict
	}
	scope, _, err := input.resolve()
	if err != nil {
		return memory.Candidate{}, err
	}
	review, err := service.PreviewWorkflowMemoryCapture(ctx, scope, id, stepID, ttl)
	if err != nil {
		return memory.Candidate{}, err
	}
	if review.Digest != expected {
		return memory.Candidate{}, workflow.ErrConflict
	}
	return service.CaptureMemory(ctx, MemoryCaptureOptions{
		RunID: review.RunID, Workspace: scope.Workspace, StateDir: scope.StateDir, Config: scope.Config, TTL: review.TTL,
	})
}
