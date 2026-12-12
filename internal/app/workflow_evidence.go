// Package app projects bounded evidence through already verified workflow readers.
package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/fxbin/cairn/internal/canonicaljson"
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
	NodeID         string                     `json:"node_id"`
	State          string                     `json:"state"`
	Detail         string                     `json:"detail,omitempty"`
	Attempt        int                        `json:"attempt,omitempty"`
	RunID          domain.RunID               `json:"run_id,omitempty"`
	OutputDigest   string                     `json:"output_digest,omitempty"`
	OutputRef      *WorkflowArtifactReference `json:"output_ref,omitempty"`
	verifiedOutput bool
	BlockedBy      []string `json:"blocked_by,omitempty"`
}

// WorkflowArtifactReference 是既有产物证据的稳定定位，不赋予读取正文或运行的权限。
// Storage 表明是已核验的实例制品，还是仅存在产出摘要的收据。
type WorkflowArtifactReference struct {
	Version          int          `json:"version"`
	ID               string       `json:"id,omitempty"`
	Storage          string       `json:"storage"`
	Source           string       `json:"source"`
	SourceID         string       `json:"source_id"`
	WorkspaceHash    string       `json:"workspace_hash"`
	DefinitionID     string       `json:"definition_id"`
	Revision         uint64       `json:"revision"`
	DefinitionDigest string       `json:"definition_digest"`
	NodeID           string       `json:"node_id"`
	Attempt          int          `json:"attempt,omitempty"`
	RunID            domain.RunID `json:"run_id,omitempty"`
	OutputDigest     string       `json:"output_digest"`
}

// ReadWorkflowArtifactReference 仅在原工作区中重新核对节点与摘要；不会解引用正文。
func (service Service) ReadWorkflowArtifactReference(ctx context.Context, scope WorkflowScope, source, id, nodeID, expected string) (WorkflowArtifactReference, error) {
	if expected != "" && !validBuilderReceiptDigest(expected) {
		return WorkflowArtifactReference{}, fmt.Errorf("%w: invalid expected artifact reference", workflow.ErrConflict)
	}
	evidence, err := service.ReadWorkflowNodeEvidence(ctx, scope, source, id)
	if err != nil {
		return WorkflowArtifactReference{}, err
	}
	for _, node := range evidence.Nodes {
		if node.NodeID != nodeID || node.OutputRef == nil {
			continue
		}
		if expected != "" && node.OutputRef.ID != expected {
			return WorkflowArtifactReference{}, fmt.Errorf("%w: artifact reference no longer matches the node evidence", workflow.ErrConflict)
		}
		return *node.OutputRef, nil
	}
	return WorkflowArtifactReference{}, fmt.Errorf("%w: no verified artifact reference for this node", workflow.ErrConflict)
}

// attachWorkflowArtifactReferences 投影稳定证据 ID；链头序号和时间不参与引用身份。
func attachWorkflowArtifactReferences(view *WorkflowNodeEvidence) error {
	for i := range view.Nodes {
		row := &view.Nodes[i]
		if row.State != string(workflow.StepSucceeded) || !validBuilderReceiptDigest(row.OutputDigest) {
			continue
		}
		storage := "digest_only"
		if view.Source == WorkflowEvidenceInstance {
			// 状态投影用已核验 Run 和其绑定制品给出定位；仅有摘要不能升级为持久制品。
			if row.RunID == "" || row.Attempt < 1 || !row.verifiedOutput {
				continue
			}
			storage = "verified_artifact"
		}
		ref := WorkflowArtifactReference{Version: 1, Storage: storage, Source: view.Source, SourceID: view.SourceID, WorkspaceHash: view.WorkspaceHash, DefinitionID: view.DefinitionID, Revision: view.Revision, DefinitionDigest: view.DefinitionDigest, NodeID: row.NodeID, Attempt: row.Attempt, RunID: row.RunID, OutputDigest: row.OutputDigest}
		id, err := canonicaljson.Fingerprint("cairn-workflow-artifact-reference-v1", ref)
		if err != nil {
			return err
		}
		ref.ID = id
		row.OutputRef = &ref
	}
	return nil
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
	if err := attachWorkflowArtifactReferences(&result); err != nil {
		return WorkflowNodeEvidence{}, err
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
			if last.Output.Ref == last.Output.SHA && row.RunID != "" {
				row.verifiedOutput = true
			}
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
