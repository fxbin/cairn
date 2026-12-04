// [INPUT]: 独立确认的模型范围、操作者明确提供的尝试 ID。
// [OUTPUT]: 只保存请求前记号与实际结果的摘要，冷读未确认或有结果。
// [POS]: 不写入原文、不补发、不恢复、不把出站尝试当成功。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/cairn/internal/capabilities/workflow/storage/sqlite"
)

// BuilderModelAttemptReview 明确这次选择会保存摘要，并巩固唯一尝试 ID。
type BuilderModelAttemptReview struct {
	Model     BuilderModelDataReview `json:"model"`
	AttemptID string                 `json:"attempt_id"`
	Digest    string                 `json:"digest"`
}

// BuilderModelAttemptView 是冷读证据，永远不含实际发送内容或模型输出正文。
type BuilderModelAttemptView struct {
	AttemptID    string                   `json:"attempt_id"`
	Workspace    string                   `json:"workspace_hash"`
	DraftID      string                   `json:"draft_id"`
	Revision     uint64                   `json:"draft_revision"`
	DraftDigest  string                   `json:"draft_digest"`
	ModelNodeID  string                   `json:"model_node_id"`
	OutputFormat string                   `json:"output_format,omitempty"`
	Review       string                   `json:"review_digest"`
	StartedAt    time.Time                `json:"started_at"`
	State        string                   `json:"state"`
	FinishedAt   *time.Time               `json:"finished_at,omitempty"`
	Nodes        []BuilderDataReceiptNode `json:"nodes,omitempty"`
}

// PreviewBuilderModelAttempt 单独绑定唯一尝试，不保存、不出站。
func (service Service) PreviewBuilderModelAttempt(ctx context.Context, scope WorkflowScope, options BuilderDataOptions, preset, id string) (BuilderModelAttemptReview, error) {
	return service.PreviewBuilderModelAttemptFormat(ctx, scope, options, preset, id, "")
}

// PreviewBuilderModelAttemptFormat 独立明确报告格式、模型范围及唯一尝试标识。
func (service Service) PreviewBuilderModelAttemptFormat(ctx context.Context, scope WorkflowScope, options BuilderDataOptions, preset, id, format string) (BuilderModelAttemptReview, error) {
	if !workflow.DefinitionID(id).Valid() {
		return BuilderModelAttemptReview{}, workflow.ErrConflict
	}
	view, _, _, err := service.buildBuilderModelDataReviewFormat(ctx, scope, options, preset, format)
	if err != nil {
		return BuilderModelAttemptReview{}, err
	}
	digest, _, err := builderModelAttemptBytes("review", []string{id, view.Digest})
	return BuilderModelAttemptReview{Model: view, AttemptID: id, Digest: digest}, err
}

// RecordBuilderModelAttempt 只在明确确认下保存一次尝试；重复 ID 绝不再出站。
func (service Service) RecordBuilderModelAttempt(ctx context.Context, scope WorkflowScope, options BuilderDataOptions, preset, id, expected string) (BuilderModelDataExecution, error) {
	return service.RecordBuilderModelAttemptFormat(ctx, scope, options, preset, id, expected, "")
}

// RecordBuilderModelAttemptFormat 复用一次性出站证据，将固定报告格式纳入持久来源。
func (service Service) RecordBuilderModelAttemptFormat(ctx context.Context, scope WorkflowScope, options BuilderDataOptions, preset, id, expected, format string) (BuilderModelDataExecution, error) {
	scope, hash, err := scope.resolve()
	if err != nil {
		return BuilderModelDataExecution{}, err
	}
	review, err := service.PreviewBuilderModelAttemptFormat(ctx, scope, options, preset, id, format)
	if err != nil {
		return BuilderModelDataExecution{}, err
	}
	if review.Digest != expected {
		return BuilderModelDataExecution{}, workflow.ErrConflict
	}
	var attempt BuilderModelAttemptView
	var registered bool
	out, err := service.executeBuilderModelDataFormat(ctx, scope, options, preset, review.Model.Digest, format, func(sendCtx context.Context, live BuilderModelDataReview) error {
		attempt = BuilderModelAttemptView{
			AttemptID: id, Workspace: hash, DraftID: live.Data.DraftID, Revision: live.Data.Revision, DraftDigest: live.Data.DraftDigest,
			Review: review.Digest, OutputFormat: live.OutputFormat, StartedAt: time.Now().UTC(), State: "outbound_unconfirmed",
		}
		for _, step := range live.Data.Steps {
			if step.Operation == "summarize_with_model" {
				attempt.ModelNodeID = step.NodeID
			}
		}
		err := writeBuilderModelAttempt(sendCtx, scope, hash, "start", attempt)
		registered = err == nil
		return err
	})
	if err != nil {
		return BuilderModelDataExecution{}, err
	}
	if !registered {
		return BuilderModelDataExecution{}, fmt.Errorf("%w: no new outgoing attempt was recorded", workflow.ErrConflict)
	}
	at := time.Now().UTC()
	attempt.State, attempt.FinishedAt = "results_recorded", &at
	for _, node := range out.Results {
		attempt.Nodes = append(attempt.Nodes, BuilderDataReceiptNode{NodeID: node.NodeID, State: node.State, OutputDigest: node.Digest, BlockedBy: node.BlockedBy, Reason: node.Reason})
	}
	version, err := service.ReadWorkflowBuilderVersion(ctx, scope, attempt.DraftID, attempt.Revision)
	if err != nil || version.Review.Digest != attempt.DraftDigest || !validBuilderModelAttemptResults(version.Review.Draft.Nodes, attempt) {
		return BuilderModelDataExecution{}, ErrStateCorrupt
	}
	if err := writeBuilderModelAttempt(ctx, scope, hash, "result", attempt); err != nil {
		return BuilderModelDataExecution{}, err
	}
	out.ReviewDigest = review.Digest
	return out, nil
}

// builderModelAttemptBytes 隔离审阅、开始与结果的摘要域。
func builderModelAttemptBytes(kind string, record any) (string, []byte, error) {
	body, err := json.Marshal(record)
	if err != nil {
		return "", nil, err
	}
	sum := sha256.Sum256(append([]byte("cairn-builder-model-attempt-v1:"+kind+"\x00"), body...))
	return fmt.Sprintf("sha256:%x", sum), body, nil
}

// openBuilderModelAttemptStore 与已有周期、授权和数据回执使用独立存储。
func openBuilderModelAttemptStore(ctx context.Context, scope WorkflowScope, hash string, readOnly bool) (*workflowsqlite.ScheduleContinuationStore, error) {
	path := filepath.Join(filepath.Dir(builderVersionDBPath(scope.StateDir, hash)), "builder-model-attempts.db")
	return workflowsqlite.OpenScheduleContinuationStore(ctx, path, readOnly)
}

// writeBuilderModelAttempt 仅追加自己的开始或结果记录，不能更新既有尝试。
func writeBuilderModelAttempt(ctx context.Context, scope WorkflowScope, hash, kind string, view BuilderModelAttemptView) error {
	digest, body, err := builderModelAttemptBytes(kind, view)
	if err != nil {
		return err
	}
	store, err := openBuilderModelAttemptStore(ctx, scope, hash, false)
	if err != nil {
		return err
	}
	defer store.Close()
	return store.InsertOnce(ctx, kind+":"+view.AttemptID, workflowsqlite.ScheduleContinuationRecord{Body: body, Digest: digest, ConfirmedAt: view.StartedAt})
}

// ReadBuilderModelAttempt 冷读唯一 ID 并核对规范摘要、冻结草案和结果因果顺序。
func (service Service) ReadBuilderModelAttempt(ctx context.Context, scope WorkflowScope, id string) (BuilderModelAttemptView, error) {
	if !workflow.DefinitionID(id).Valid() {
		return BuilderModelAttemptView{}, workflow.ErrConflict
	}
	scope, hash, err := scope.resolve()
	if err != nil {
		return BuilderModelAttemptView{}, err
	}
	store, err := openBuilderModelAttemptStore(ctx, scope, hash, true)
	if errors.Is(err, os.ErrNotExist) {
		return BuilderModelAttemptView{}, ErrWorkflowNotFound
	}
	if err != nil {
		return BuilderModelAttemptView{}, err
	}
	defer store.Close()
	result, resultErr := readBuilderModelAttemptRecord(ctx, store, "result", id, hash)
	start, err := readBuilderModelAttemptRecord(ctx, store, "start", id, hash)
	if errors.Is(err, sql.ErrNoRows) && errors.Is(resultErr, sql.ErrNoRows) {
		return BuilderModelAttemptView{}, ErrWorkflowNotFound
	}
	if err != nil {
		return BuilderModelAttemptView{}, errors.Join(ErrStateCorrupt, err)
	}
	draft, err := service.ReadWorkflowBuilderVersion(ctx, scope, start.DraftID, start.Revision)
	if err != nil || draft.Review.Digest != start.DraftDigest {
		return BuilderModelAttemptView{}, ErrStateCorrupt
	}
	nodes := draft.Review.Draft.Nodes
	model := slices.ContainsFunc(nodes, func(node workflow.BuilderNode) bool {
		return node.ID == start.ModelNodeID && node.Kind == "summarize" && len(node.DependsOn) > 0
	})
	if !model {
		return BuilderModelAttemptView{}, ErrStateCorrupt
	}
	if errors.Is(resultErr, sql.ErrNoRows) {
		return start, nil
	}
	lineage := result
	lineage.State, lineage.FinishedAt, lineage.Nodes = "outbound_unconfirmed", nil, nil
	a, _ := json.Marshal(lineage)
	b, _ := json.Marshal(start)
	if resultErr != nil || !bytes.Equal(a, b) || !validBuilderModelAttemptResults(nodes, result) {
		return BuilderModelAttemptView{}, ErrStateCorrupt
	}
	return result, nil
}

// readBuilderModelAttemptRecord 校验记录的规范编码和独立摘要。
func readBuilderModelAttemptRecord(ctx context.Context, store *workflowsqlite.ScheduleContinuationStore, kind, id, hash string) (BuilderModelAttemptView, error) {
	record, err := store.Read(ctx, kind+":"+id)
	if err != nil {
		return BuilderModelAttemptView{}, err
	}
	var v BuilderModelAttemptView
	if json.Unmarshal(record.Body, &v) != nil || v.AttemptID != id || v.Workspace != hash || v.Revision == 0 ||
		!v.StartedAt.Equal(record.ConfirmedAt) || record.RevokedAt != nil ||
		(v.OutputFormat != "" && v.OutputFormat != workflow.BuilderStructuredSummaryV1) ||
		!validBuilderReceiptDigest(v.Review) || !validBuilderReceiptDigest(v.DraftDigest) {
		return BuilderModelAttemptView{}, ErrStateCorrupt
	}
	digest, body, err := builderModelAttemptBytes(kind, v)
	if err != nil || record.Digest != digest || !bytes.Equal(record.Body, body) {
		return BuilderModelAttemptView{}, ErrStateCorrupt
	}
	if (kind == "start" && (v.State != "outbound_unconfirmed" || v.FinishedAt != nil || len(v.Nodes) != 0)) ||
		(kind == "result" && (v.State != "results_recorded" || v.FinishedAt == nil || v.FinishedAt.Before(v.StartedAt))) {
		return BuilderModelAttemptView{}, ErrStateCorrupt
	}
	return v, nil
}

// validBuilderModelAttemptResults 仅认可原拓扑允许的最小证据，不重新运行。
func validBuilderModelAttemptResults(nodes []workflow.BuilderNode, view BuilderModelAttemptView) bool {
	if len(nodes) != len(view.Nodes) {
		return false
	}
	known := make(map[string]string, len(nodes))
	for i, node := range nodes {
		result := view.Nodes[i]
		var missing []string
		for _, dependency := range node.DependsOn {
			if known[dependency] != "completed" {
				missing = append(missing, dependency)
			}
		}
		if result.NodeID != node.ID || !slices.Equal(missing, result.BlockedBy) ||
			(node.ID == view.ModelNodeID && len(missing) != 0) {
			return false
		}
		if node.ID == view.ModelNodeID && result.State == "failed" && len(missing) == 0 {
			if result.OutputDigest != "" || (result.Reason != "model_step_failed" && result.Reason != "model_output_invalid") {
				return false
			}
		} else if !validBuilderReceiptState(node.Kind, result, len(missing) != 0) {
			return false
		}
		known[node.ID] = result.State
	}
	return true
}
