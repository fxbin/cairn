// Package app projects bounded evidence through already verified workflow readers.
package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/domain"
)

const (
	WorkflowEvidenceInstance     = "instance"
	WorkflowEvidenceDataReceipt  = "data-receipt"
	WorkflowEvidenceModelAttempt = "model-attempt"
)

// WorkflowNodeEvidence 是只读查询合同：无执行权限、输入正文或产物正文。
type WorkflowNodeEvidence struct {
	Version          int                       `json:"version"`
	Source           string                    `json:"source"`
	SourceID         string                    `json:"source_id"`
	WorkspaceHash    string                    `json:"workspace_hash"`
	DefinitionID     string                    `json:"definition_id"`
	Revision         uint64                    `json:"revision"`
	DefinitionDigest string                    `json:"definition_digest"`
	Sequence         uint64                    `json:"sequence,omitempty"`
	Nodes            []WorkflowNodeEvidenceRow `json:"nodes"`
}

// WorkflowNodeEvidenceRow 只有实例来源可列 Run；只见到绑定时不称 Run 已核验。
type WorkflowNodeEvidenceRow struct {
	NodeID       string       `json:"node_id"`
	State        string       `json:"state"`
	Detail       string       `json:"detail,omitempty"`
	Attempt      int          `json:"attempt,omitempty"`
	RunID        domain.RunID `json:"run_id,omitempty"`
	OutputDigest string       `json:"output_digest,omitempty"`
	BlockedBy    []string     `json:"blocked_by,omitempty"`
}

// ReadWorkflowNodeEvidence 复用原查询的工作区和完整性检查；不重新执行或补写。
func (service Service) ReadWorkflowNodeEvidence(ctx context.Context, scope WorkflowScope, source, id string) (WorkflowNodeEvidence, error) {
	result := WorkflowNodeEvidence{Version: 1, Source: source, SourceID: id, Nodes: []WorkflowNodeEvidenceRow{}}
	switch source {
	case WorkflowEvidenceInstance:
		view, err := service.WorkflowStatus(ctx, scope.Workspace, scope.StateDir, scope.Config, workflow.ID(id))
		if err != nil {
			return WorkflowNodeEvidence{}, err
		}
		if view.Definition == nil {
			return WorkflowNodeEvidence{}, errors.New("node evidence for an instance requires a versioned workflow definition")
		}
		result.WorkspaceHash, result.DefinitionID = view.WorkspaceHash, string(view.Definition.ID)
		result.Revision, result.DefinitionDigest, result.Sequence = view.Definition.Revision, view.Definition.Artifact.SHA256, view.Sequence
		for i, step := range view.Steps {
			result.Nodes = append(result.Nodes, instanceNodeEvidence(view, i, step))
		}
	case WorkflowEvidenceDataReceipt:
		v, err := service.ReadBuilderDataReceipt(ctx, scope, id)
		if err != nil {
			return WorkflowNodeEvidence{}, err
		}
		result.WorkspaceHash, result.DefinitionID, result.Revision, result.DefinitionDigest = v.WorkspaceHash, v.DraftID, v.Revision, v.DraftDigest
		result.Nodes = recordedNodeEvidence(v.Nodes)
	case WorkflowEvidenceModelAttempt:
		v, err := service.ReadBuilderModelAttempt(ctx, scope, id)
		if err != nil {
			return WorkflowNodeEvidence{}, err
		}
		result.WorkspaceHash, result.DefinitionID, result.Revision, result.DefinitionDigest = v.Workspace, v.DraftID, v.Revision, v.DraftDigest
		switch v.State {
		case "outbound_unconfirmed":
			result.Nodes = append(result.Nodes, WorkflowNodeEvidenceRow{NodeID: v.ModelNodeID, State: "unknown", Detail: v.State})
		case "results_recorded":
			result.Nodes = recordedNodeEvidence(v.Nodes)
		default:
			return WorkflowNodeEvidence{}, fmt.Errorf("%w: unknown model attempt evidence state", ErrStateCorrupt)
		}
	default:
		return WorkflowNodeEvidence{}, errors.New("evidence source must be instance, data-receipt, or model-attempt")
	}
	return result, nil
}

// instanceNodeEvidence 只投影最新的节点尝试；旧输出不会冒充新尝试结果。
func instanceNodeEvidence(view WorkflowStatusView, index int, step WorkflowStepView) WorkflowNodeEvidenceRow {
	row := WorkflowNodeEvidenceRow{NodeID: step.ID, State: step.State}
	if n := len(step.Attempts); n != 0 {
		last := step.Attempts[n-1]
		row.Attempt = last.Number
		if last.RunID != "" && last.RunID == step.RunID && step.RunPhase != "" && step.RunPhase != "binding_unconfirmed" {
			row.RunID = step.RunID
		}
		if last.State == workflow.StepSucceeded && step.State == string(workflow.StepSucceeded) && validBuilderReceiptDigest(last.Output.SHA) {
			row.OutputDigest = last.Output.SHA
		}
	}
	switch {
	case step.RunPhase == "binding_unconfirmed":
		row.State, row.Detail = "unknown", "binding_unconfirmed"
	case index == view.ResumeIndex && view.Phase == "operation_unknown":
		row.State, row.Detail = "unknown", "operation_unknown"
	case index == view.ResumeIndex && view.PendingReconcile != nil:
		row.State = "waiting_reconcile"
	case step.State == string(workflow.StepUncertain):
		row.State, row.Detail = "unknown", "operation_uncertain"
	case index == view.ResumeIndex && view.PendingApproval != nil:
		row.State = "waiting_approval"
	case index == view.ResumeIndex && view.Phase == "waiting_human":
		row.State = "waiting_human"
	}
	return row
}

func recordedNodeEvidence(nodes []BuilderDataReceiptNode) []WorkflowNodeEvidenceRow {
	rows := make([]WorkflowNodeEvidenceRow, 0, len(nodes))
	for _, node := range nodes {
		state := node.State
		if state == "completed" {
			state = string(workflow.StepSucceeded)
		}
		rows = append(rows, WorkflowNodeEvidenceRow{NodeID: node.NodeID, State: state, Detail: node.Reason, OutputDigest: node.OutputDigest, BlockedBy: append([]string(nil), node.BlockedBy...)})
	}
	return rows
}
