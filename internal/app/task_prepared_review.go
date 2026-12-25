// [INPUT]: 明确工作区、状态根与操作者看到的任务、工作流和定义修订。
// [OUTPUT]: 只读核验冻结制品、原审阅锚点与实例观察；不返回执行令牌。
// [POS]: 不读取当前模板代替已冻结定义，不创建实例、不接管或重新派发；新批准备使用专属冷定位。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"errors"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

// PreparedTaskBindingAnchor 将查询锁定到界面看到的同一任务和工作流绑定。
type PreparedTaskBindingAnchor struct {
	TaskID             TaskID      `json:"task_id"`
	TaskRevision       uint64      `json:"task_revision"`
	WorkflowID         workflow.ID `json:"workflow_id"`
	DefinitionRevision uint64      `json:"definition_revision"`
}

// PreparedTaskBindingReview 区分可核验、缺失和已过期；可核验不代表可以执行。
type PreparedTaskBindingReview struct {
	Status string                    `json:"status"`
	Facts  *PreparedTaskBindingFacts `json:"facts,omitempty"`
}

// PreparedTaskBindingFacts 只返回来自绑定和冻结定义的核对信息，不返回提示词、参数和路径。
type PreparedTaskBindingFacts struct {
	PreparedTaskBindingAnchor
	ReviewedTaskRevision uint64              `json:"reviewed_task_revision"`
	DefinitionID         string              `json:"definition_id"`
	ReviewedPlanDigest   string              `json:"reviewed_plan_digest"`
	FrozenArtifactDigest string              `json:"frozen_artifact_digest"`
	MaxModelRequests     uint64              `json:"max_model_requests,omitempty"`
	InstanceObservation  string              `json:"instance_observation"`
	ConfigMatches        bool                `json:"config_matches"`
	Stages               []PreparedTaskStage `json:"stages"`
}

// PreparedTaskStage 说明冻结的责任步骤，不推断已执行或已批准。
type PreparedTaskStage struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
}

// ReadPreparedTaskBinding 冷读精确冻结定义、审阅摘要与实例链，不读当前草案或改变原流程。
func (Service) ReadPreparedTaskBinding(ctx context.Context, scope TaskScope, anchor PreparedTaskBindingAnchor) (PreparedTaskBindingReview, error) {
	if scope.Workspace == "" || scope.StateDir == "" || !workflow.DefinitionID(anchor.TaskID).Valid() ||
		!workflow.DefinitionID(anchor.WorkflowID).Valid() || anchor.TaskRevision == 0 || anchor.DefinitionRevision == 0 {
		return PreparedTaskBindingReview{}, ErrTaskConflict
	}
	current, _, scope, hash, err := readTaskContextRecord(ctx, scope, anchor.TaskID)
	if errors.Is(err, ErrTaskNotFound) {
		return PreparedTaskBindingReview{Status: "missing"}, nil
	}
	if err != nil {
		return PreparedTaskBindingReview{}, err
	}
	if current.Revision != anchor.TaskRevision {
		return PreparedTaskBindingReview{Status: "stale"}, nil
	}
	b := current.WorkflowBinding
	if b == nil || b.ReviewedPlanDigest == "" {
		return PreparedTaskBindingReview{Status: "missing"}, nil
	}
	if b.WorkflowID != string(anchor.WorkflowID) || b.DefinitionRevision != anchor.DefinitionRevision {
		return PreparedTaskBindingReview{Status: "stale"}, nil
	}
	if b.HasWorkerDecisionDeliveryV1() || isDecisionThroughReviewGenericExcludedBindingV2(b) || b.HasGoalParallelBatchV1() || workflow.IsTaskParallelBatchWorkflowIDV1(workflow.ID(b.WorkflowID)) {
		return PreparedTaskBindingReview{}, ErrTaskTransition
	}
	if err := validateTaskWorkflowBinding(current); err != nil {
		return PreparedTaskBindingReview{}, err
	}
	if err := verifyLimitedRecurringBinding(ctx, scope.StateDir, current, nil); err != nil {
		return PreparedTaskBindingReview{}, err
	}
	definition, err := readWorkflowDefinitionArtifact(scope.StateDir, hash, taskWorkflowDefinitionRef(*b))
	if err != nil {
		return PreparedTaskBindingReview{}, err
	}
	if err := validateDeliveryPlan(current, &definition); err != nil {
		return PreparedTaskBindingReview{}, err
	}
	instance := "attached"
	if !b.Attached {
		instance = "created_unattached"
	}
	if _, err := readTaskWorkflowSnapshot(ctx, scope.StateDir, hash, current); err != nil {
		if !errors.Is(err, ErrWorkflowNotFound) || b.Attached {
			return PreparedTaskBindingReview{}, err
		}
		instance = "not_observed"
	}
	// 再核对任务修订，丢弃读取制品或实例期间已变更的结果；不是跨库事务。
	latest, _, _, _, err := readTaskContextRecord(ctx, scope, anchor.TaskID)
	if errors.Is(err, ErrTaskNotFound) {
		return PreparedTaskBindingReview{Status: "missing"}, nil
	}
	if err != nil {
		return PreparedTaskBindingReview{}, err
	}
	if latest.Revision != anchor.TaskRevision {
		return PreparedTaskBindingReview{Status: "stale"}, nil
	}
	facts := PreparedTaskBindingFacts{
		PreparedTaskBindingAnchor: anchor, ReviewedTaskRevision: b.AuthorizedRevision,
		DefinitionID: b.DefinitionID, ReviewedPlanDigest: b.ReviewedPlanDigest, FrozenArtifactDigest: b.DefinitionArtifact.SHA256,
		MaxModelRequests: b.MaxModelRequests, InstanceObservation: instance, ConfigMatches: b.ConfigFingerprint == scope.Config.Fingerprint(),
		Stages: make([]PreparedTaskStage, 0, len(definition.Nodes)),
	}
	for _, node := range definition.Nodes {
		facts.Stages = append(facts.Stages, PreparedTaskStage{ID: node.ID, Kind: node.Kind})
	}
	return PreparedTaskBindingReview{Status: "verified", Facts: &facts}, nil
}
