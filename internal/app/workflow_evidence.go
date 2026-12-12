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

// RequireSequence 拒绝将变化后的实例证据当作调用方刚观察到的同一快照。
func (view WorkflowNodeEvidence) RequireSequence(expected uint64) error {
	if expected != 0 && (view.Source != WorkflowEvidenceInstance || view.Sequence != expected) {
		return fmt.Errorf("%w: observed workflow sequence does not match", workflow.ErrConflict)
	}
	return nil
}

// WorkflowNodeEvidenceRow 只有实例来源可列 Run；只见到绑定时不称 Run 已核验。
type WorkflowNodeEvidenceRow struct {
	NodeID         string                      `json:"node_id"`
	State          string                      `json:"state"`
	Detail         string                      `json:"detail,omitempty"`
	Attempt        int                         `json:"attempt,omitempty"`
	RunID          domain.RunID                `json:"run_id,omitempty"`
	OutputDigest   string                      `json:"output_digest,omitempty"`
	OutputRef      *WorkflowArtifactReference  `json:"output_ref,omitempty"`
	InputRefs      []WorkflowArtifactReference `json:"input_refs,omitempty"`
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
		ref, err := newWorkflowArtifactReference(*view, storage, row.NodeID, row.Attempt, row.RunID, row.OutputDigest)
		if err != nil {
			return err
		}
		row.OutputRef = &ref
	}
	return nil
}

// newWorkflowArtifactReference 保持原引用域，同一上游尝试在输出、下游依赖和历史查询中得到相同 ID。
func newWorkflowArtifactReference(view WorkflowNodeEvidence, storage, node string, attempt int, run domain.RunID, digest string) (WorkflowArtifactReference, error) {
	ref := WorkflowArtifactReference{Version: 1, Storage: storage, Source: view.Source, SourceID: view.SourceID, WorkspaceHash: view.WorkspaceHash, DefinitionID: view.DefinitionID, Revision: view.Revision, DefinitionDigest: view.DefinitionDigest, NodeID: node, Attempt: attempt, RunID: run, OutputDigest: digest}
	id, err := canonicaljson.Fingerprint("cairn-workflow-artifact-reference-v1", ref)
	if err != nil {
		return WorkflowArtifactReference{}, err
	}
	ref.ID = id
	return ref, nil
}

// workflowInstanceEvidenceHeader 绑定实例的已校验模板与工作区，不接受历史未版本化流程。
func workflowInstanceEvidenceHeader(view WorkflowStatusView) (WorkflowNodeEvidence, error) {
	if view.Definition == nil {
		return WorkflowNodeEvidence{}, errors.New("node evidence for an instance requires a versioned workflow definition")
	}
	return WorkflowNodeEvidence{Version: 1, Source: WorkflowEvidenceInstance, SourceID: view.WorkflowID, WorkspaceHash: view.WorkspaceHash, DefinitionID: string(view.Definition.ID), Revision: view.Definition.Revision, DefinitionDigest: view.Definition.Artifact.SHA256, Sequence: view.Sequence, Nodes: []WorkflowNodeEvidenceRow{}}, nil
}

// verifiedWorkflowAttemptArtifact 仅接收 WorkflowStatus 已重放并核对过的成功终态尝试。
func verifiedWorkflowAttemptArtifact(view WorkflowNodeEvidence, node string, attempt workflow.Attempt) (WorkflowArtifactReference, error) {
	if attempt.Number < 1 || attempt.State != workflow.StepSucceeded || attempt.RunID == "" || attempt.Terminal == nil ||
		!validBuilderReceiptDigest(attempt.Output.SHA) || attempt.Output.Ref != attempt.Output.SHA {
		return WorkflowArtifactReference{}, fmt.Errorf("%w: no verified artifact for this workflow attempt", workflow.ErrConflict)
	}
	return newWorkflowArtifactReference(view, "verified_artifact", node, attempt.Number, attempt.RunID, attempt.Output.SHA)
}

// ReadWorkflowAttemptArtifactReference 冷查一个明确的历史实例尝试，不把新尝试的产物冒充旧依赖。
func (service Service) ReadWorkflowAttemptArtifactReference(ctx context.Context, scope WorkflowScope, id, nodeID string, attemptNumber int, expected string) (WorkflowArtifactReference, error) {
	if attemptNumber < 1 || (expected != "" && !validBuilderReceiptDigest(expected)) {
		return WorkflowArtifactReference{}, fmt.Errorf("%w: invalid artifact attempt or expected reference", workflow.ErrConflict)
	}
	view, err := service.WorkflowStatus(ctx, scope.Workspace, scope.StateDir, scope.Config, workflow.ID(id))
	if err != nil {
		return WorkflowArtifactReference{}, err
	}
	header, err := workflowInstanceEvidenceHeader(view)
	if err != nil {
		return WorkflowArtifactReference{}, err
	}
	for _, step := range view.Steps {
		if step.ID != nodeID {
			continue
		}
		for _, attempt := range step.Attempts {
			if attempt.Number != attemptNumber {
				continue
			}
			ref, err := verifiedWorkflowAttemptArtifact(header, nodeID, attempt)
			if err != nil {
				return WorkflowArtifactReference{}, err
			}
			if expected != "" && ref.ID != expected {
				return WorkflowArtifactReference{}, fmt.Errorf("%w: artifact reference does not match the selected workflow attempt", workflow.ErrConflict)
			}
			return ref, nil
		}
	}
	return WorkflowArtifactReference{}, fmt.Errorf("%w: no verified artifact for this workflow attempt", workflow.ErrConflict)
}

// attachWorkflowInputReferences 只用已经冻结的依赖记录；没有尝试的节点不获得推断输入。
func attachWorkflowInputReferences(evidence *WorkflowNodeEvidence, view WorkflowStatusView) error {
	preceding := make(map[string][]workflow.Attempt, len(view.Steps))
	for i, step := range view.Steps {
		if n := len(step.Attempts); n > 0 {
			for _, dep := range step.Attempts[n-1].Dependencies {
				var found bool
				for _, prior := range preceding[dep.StepID] {
					if prior.Number != dep.Attempt {
						continue
					}
					if prior.Output.Ref != dep.Output.Ref || prior.Output.SHA != dep.Output.SHA {
						return fmt.Errorf("%w: workflow input digest does not match its frozen attempt", ErrStateCorrupt)
					}
					ref, err := verifiedWorkflowAttemptArtifact(*evidence, dep.StepID, prior)
					if err != nil {
						return fmt.Errorf("%w: workflow input has no verified artifact: %v", ErrStateCorrupt, err)
					}
					evidence.Nodes[i].InputRefs = append(evidence.Nodes[i].InputRefs, ref)
					found = true
					break
				}
				if !found {
					return fmt.Errorf("%w: workflow input has no bound upstream attempt", ErrStateCorrupt)
				}
			}
		}
		preceding[step.ID] = step.Attempts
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
		result, err = workflowInstanceEvidenceHeader(view)
		if err != nil {
			return WorkflowNodeEvidence{}, err
		}
		for i, step := range view.Steps {
			result.Nodes = append(result.Nodes, instanceNodeEvidence(view, i, step))
		}
		if err := attachWorkflowInputReferences(&result, view); err != nil {
			return WorkflowNodeEvidence{}, err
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
