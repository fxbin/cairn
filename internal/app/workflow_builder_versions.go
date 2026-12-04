// [INPUT]: 精确确认的只读工作流候选、显式草案 ID 和预期历史版本。
// [OUTPUT]: 单独冻结的草案版本，只有人工审阅用途。
// [POS]: 不保存为可运行 Definition，不派发，不读取需求原文历史。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/cairn/internal/capabilities/workflow/storage/sqlite"
)

// WorkflowBuilderVersion 是草案历史记录，不表示调度或启动批准。
type WorkflowBuilderVersion struct {
	ID       string                        `json:"id"`
	Revision uint64                        `json:"revision"`
	Review   workflow.ReviewedBuilderDraft `json:"review"`
}

// builderVersionBody 仅持久化恢复审核所需的数据，不保存需求原文。
type builderVersionBody struct {
	ID            string                `json:"id"`
	Revision      uint64                `json:"revision"`
	WorkspaceHash string                `json:"workspace_hash"`
	IntentDigest  string                `json:"intent_digest"`
	Draft         workflow.BuilderDraft `json:"draft"`
}

// SaveWorkflowBuilderVersion 显式比较修订与候选摘要，只写一个独立历史版本。
func (service Service) SaveWorkflowBuilderVersion(ctx context.Context, scope WorkflowScope, id string, expected uint64, intent string, raw []byte, confirmed string) (WorkflowBuilderVersion, error) {
	if !workflow.DefinitionID(id).Valid() || expected >= math.MaxInt64 || confirmed == "" {
		return WorkflowBuilderVersion{}, workflow.ErrConflict
	}
	scope, hash, err := scope.resolve()
	if err != nil {
		return WorkflowBuilderVersion{}, err
	}
	review, err := workflow.ReviewBuilderDraft(hash, intent, raw)
	if err != nil {
		return WorkflowBuilderVersion{}, err
	}
	if review.Digest != confirmed {
		return WorkflowBuilderVersion{}, fmt.Errorf("%w: exact builder proposal digest required", workflow.ErrConflict)
	}
	body, err := json.Marshal(builderVersionBody{ID: id, Revision: expected + 1, WorkspaceHash: hash, IntentDigest: review.IntentDigest, Draft: review.Draft})
	if err != nil {
		return WorkflowBuilderVersion{}, err
	}
	if len(body) > workflow.BuilderProposalLimit {
		return WorkflowBuilderVersion{}, workflow.ErrConflict
	}
	guard, err := acquireWorkspaceLock(scope.StateDir, hash)
	if err != nil {
		return WorkflowBuilderVersion{}, err
	}
	defer guard.Release()
	path := builderVersionDBPath(scope.StateDir, hash)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return WorkflowBuilderVersion{}, err
	}
	store, err := workflowsqlite.OpenBuilderDraftStore(ctx, path, false)
	if err != nil {
		return WorkflowBuilderVersion{}, err
	}
	defer store.Close()
	if expected != 0 {
		latest, err := store.Read(ctx, id, 0)
		if err != nil {
			return WorkflowBuilderVersion{}, err
		}
		if latest.Revision != expected {
			return WorkflowBuilderVersion{}, workflow.ErrConflict
		}
		if _, err := restoreWorkflowBuilderVersion(id, hash, latest); err != nil {
			return WorkflowBuilderVersion{}, err
		}
	}
	revision, err := store.Save(ctx, id, expected, review.Digest, body)
	if err != nil {
		return WorkflowBuilderVersion{}, err
	}
	return WorkflowBuilderVersion{ID: id, Revision: revision, Review: review}, nil
}

// ReadWorkflowBuilderVersion 冷读并验证精确或最新版本，不创建文件或给出执行定义。
func (service Service) ReadWorkflowBuilderVersion(ctx context.Context, scope WorkflowScope, id string, revision uint64) (WorkflowBuilderVersion, error) {
	scope, hash, err := scope.resolve()
	if err != nil {
		return WorkflowBuilderVersion{}, err
	}
	store, err := workflowsqlite.OpenBuilderDraftStore(ctx, builderVersionDBPath(scope.StateDir, hash), true)
	if os.IsNotExist(err) {
		return WorkflowBuilderVersion{}, ErrWorkflowNotFound
	}
	if err != nil {
		return WorkflowBuilderVersion{}, err
	}
	defer store.Close()
	row, err := store.Read(ctx, id, revision)
	if errors.Is(err, sql.ErrNoRows) {
		return WorkflowBuilderVersion{}, ErrWorkflowNotFound
	}
	if err != nil {
		return WorkflowBuilderVersion{}, err
	}
	return restoreWorkflowBuilderVersion(id, hash, row)
}

// restoreWorkflowBuilderVersion 重新检查工作区、规范内容与需求摘要，拒绝错配或损坏。
func restoreWorkflowBuilderVersion(id, hash string, record workflowsqlite.BuilderDraftRecord) (WorkflowBuilderVersion, error) {
	var body builderVersionBody
	if err := json.Unmarshal(record.Body, &body); err != nil || body.ID != id || body.Revision != record.Revision || body.WorkspaceHash != hash {
		return WorkflowBuilderVersion{}, ErrStateCorrupt
	}
	raw, err := json.Marshal(body.Draft)
	if err != nil {
		return WorkflowBuilderVersion{}, err
	}
	review, err := workflow.RestoreBuilderDraft(hash, body.IntentDigest, raw)
	if err != nil || review.Digest != record.Digest {
		return WorkflowBuilderVersion{}, ErrStateCorrupt
	}
	body.Draft = review.Draft
	expected, err := json.Marshal(body)
	if err != nil || !bytes.Equal(expected, record.Body) {
		return WorkflowBuilderVersion{}, ErrStateCorrupt
	}
	return WorkflowBuilderVersion{ID: id, Revision: record.Revision, Review: review}, nil
}

// builderVersionDBPath 使用不与执行器互认的工作区草案库。
func builderVersionDBPath(stateDir, hash string) string {
	return filepath.Join(filepath.Dir(scheduleRegistrationDBPath(stateDir, hash)), "workflow-builder-drafts.db")
}
