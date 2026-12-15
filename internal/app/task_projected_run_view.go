// [INPUT]: 未分配任务的冻结审阅锚点、独立代次、物化时的无路径元数据及副本观察。
// [OUTPUT]: 仅在任务、配置、脱敏入库的计划制品、完整投影基线和代次一致时返回绑定摘要。
// [POS]: 只核对初始视图；不物化、不执行、不授予权限，不替代目录身份或隔离检查。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"

	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/runtime/tools"
)

// ProjectedRunViewMetadata 由持有视图的调用方在成功物化时记录。Baseline 是当次
// 传入物化器的完整基线，Observation 必须来自副本的独立观察，不得从计划回填。
type ProjectedRunViewMetadata struct {
	TaskID            TaskID                     `json:"task_id"`
	PlanDigest        string                     `json:"plan_digest"`
	WorkspaceHash     string                     `json:"workspace_hash"`
	ConfigFingerprint string                     `json:"config_fingerprint"`
	Generation        uint64                     `json:"generation"`
	Baseline          tools.ProjectedGitBaseline `json:"baseline"`
	Observation       string                     `json:"view_observation"`
}

// BindingDigest 复用计划生成器，核对独立取得的任务、已保存计划和当前视图代次。
// 调用方负责分配不重复的代次并保留原始锚点；摘要只说明输入一致，不证明视图存活。
func (view ProjectedRunViewMetadata) BindingDigest(current TaskView, ready TaskPlanReadiness, generation uint64) (string, error) {
	anchor, baseline, ref := ready.Anchor, ready.ProjectedBaseline, ready.Definition
	if generation == 0 || generation != view.Generation || baseline == nil {
		return "", ErrTaskConflict
	}
	if current.ValidateSchema() != nil ||
		current.ID == "" || current.ID != ready.TaskID || view.TaskID != current.ID || current.Definition.IssueSource == nil ||
		current.Revision == 0 || current.Revision != anchor.TaskRevision || current.Workflow != nil || current.Completion != nil {
		return "", ErrTaskConflict
	}
	if ref.Validate() != nil || ref.ID != taskPlanDefinitionID(current.ID) || ref.Revision != anchor.DefinitionRevision ||
		view.PlanDigest != anchor.Digest {
		return "", ErrTaskConflict
	}
	if view.WorkspaceHash != current.WorkspaceHash || !validIssueDigest(view.WorkspaceHash) ||
		view.ConfigFingerprint != baseline.ConfigFingerprint || !validIssueDigest(view.ConfigFingerprint) ||
		view.Observation != baseline.Observation || !validIssueDigest(view.Observation) || !validIssueDigest(baseline.ProtectedDigest) {
		return "", ErrTaskConflict
	}
	expected := tools.ProjectedGitBaseline{
		Base: baseline.Base, Tree: baseline.Tree, Observation: baseline.Observation,
		Files: baseline.Files, Bytes: baseline.Bytes, Projection: baseline.Projection,
		Omitted: baseline.Omitted, ProtectedDigest: baseline.ProtectedDigest,
	}
	if view.Baseline != expected {
		return "", ErrTaskConflict
	}
	plan, err := proposeTaskPlanWithLimit(current, ref.Revision-1, ready.MaxModelRequests)
	if err != nil || plan.Definition.IssueSourceDigest != ready.IssueSourceDigest {
		return "", ErrTaskConflict
	}
	definition := plan.Definition
	definition.ProjectedBaseline = baseline
	if definition.Validate() != nil {
		return "", ErrTaskConflict
	}
	// 与制品库 Put 的 JSON 结构脱敏和键序一致，不接受未入库的原始序列化摘要。
	content, err := contract.EncodeRedactedJSON(definition)
	if err != nil || int64(len(content)) != ref.Artifact.Bytes || fmt.Sprintf("sha256:%x", sha256.Sum256(content)) != ref.Artifact.SHA256 {
		return "", ErrTaskConflict
	}
	reviewed, err := reviewedTaskPlan(current.Task, current.Revision, definition)
	if err != nil || reviewed.Digest != anchor.Digest {
		return "", ErrTaskConflict
	}
	body, err := json.Marshal(view)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("sha256:%x", sha256.Sum256(append([]byte("cairn/projected-run-view/v1\x00"), body...))), nil
}
