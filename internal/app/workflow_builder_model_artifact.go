// [INPUT]: 用户明确选择的模型节点产出和已完成的本地尝试。
// [OUTPUT]: 含来源锚点的独立本地制品，以及冷读的完整证据。
// [POS]: 仅显式保存有界产出，不保存输入，不请求或恢复模型。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/runtime/artifact"
)

const (
	builderModelArtifactVersion = 1
	builderModelArtifactLimit   = 64 * 1024
)

// BuilderModelArtifact 是有类型和来源的用户明确保存结果，不表示执行权。
type BuilderModelArtifact struct {
	Version      int    `json:"version"`
	AttemptID    string `json:"attempt_id"`
	DraftID      string `json:"draft_id"`
	DraftVersion uint64 `json:"draft_revision"`
	DraftDigest  string `json:"draft_digest"`
	NodeID       string `json:"node_id"`
	OutputFormat string `json:"output_format,omitempty"`
	OutputDigest string `json:"output_digest"`
	Text         string `json:"text"`
}

// BuilderModelArtifactRef 不回传制品正文或预览。
type BuilderModelArtifactRef struct {
	Digest       string `json:"digest"`
	AttemptID    string `json:"attempt_id"`
	OutputDigest string `json:"output_digest"`
}

// builderModelArtifactRoot 不与最小摘要或普通 Agent 制品共用命名空间。
func builderModelArtifactRoot(scope WorkflowScope, hash string) string {
	return filepath.Join(filepath.Dir(builderVersionDBPath(scope.StateDir, hash)), "builder-model-result-artifacts")
}

// materializeBuilderModelArtifact 要求原模型节点成功且当前选择与其摘要逐字一致。
func (service Service) materializeBuilderModelArtifact(ctx context.Context, scope WorkflowScope, id, text string) (BuilderModelArtifact, error) {
	if len(text) > workflow.BuilderProposalLimit || strings.TrimSpace(text) == "" || !utf8.ValidString(text) {
		return BuilderModelArtifact{}, workflow.ErrConflict
	}
	view, err := service.ReadBuilderModelAttempt(ctx, scope, id)
	if err != nil {
		return BuilderModelArtifact{}, err
	}
	if view.State != "results_recorded" {
		return BuilderModelArtifact{}, workflow.ErrConflict
	}
	sum := sha256.Sum256([]byte(text))
	digest := fmt.Sprintf("sha256:%x", sum)
	for _, node := range view.Nodes {
		if node.NodeID == view.ModelNodeID && node.State == "completed" && node.OutputDigest == digest {
			if view.OutputFormat == workflow.BuilderStructuredSummaryV1 {
				canonical, err := workflow.CanonicalBuilderStructuredSummary([]byte(text))
				if err != nil || !bytes.Equal(canonical, []byte(text)) {
					return BuilderModelArtifact{}, workflow.ErrConflict
				}
			}
			return BuilderModelArtifact{
				Version: builderModelArtifactVersion, AttemptID: id, DraftID: view.DraftID,
				DraftVersion: view.Revision, DraftDigest: view.DraftDigest, NodeID: node.NodeID,
				OutputDigest: digest, OutputFormat: view.OutputFormat, Text: text,
			}, nil
		}
	}
	return BuilderModelArtifact{}, workflow.ErrConflict
}

// encodeBuilderModelArtifact 保留规范 JSON，同时拒绝脱敏后已不再精确的产出。
func encodeBuilderModelArtifact(view BuilderModelArtifact) ([]byte, error) {
	body, err := json.Marshal(view)
	if err != nil || len(body) > builderModelArtifactLimit {
		return nil, ErrStateCorrupt
	}
	redacted := contract.RedactJSON(body)
	var check BuilderModelArtifact
	if json.Unmarshal(redacted, &check) != nil || check != view {
		return nil, fmt.Errorf("%w: result cannot be persisted verbatim after credential redaction", workflow.ErrConflict)
	}
	return redacted, nil
}

// SaveBuilderModelArtifact 按明确提供的对应产出保存，不复算或恢复模型。
func (service Service) SaveBuilderModelArtifact(ctx context.Context, scope WorkflowScope, id, text string) (BuilderModelArtifactRef, error) {
	scope, hash, err := scope.resolve()
	if err != nil {
		return BuilderModelArtifactRef{}, err
	}
	view, err := service.materializeBuilderModelArtifact(ctx, scope, id, text)
	if err != nil {
		return BuilderModelArtifactRef{}, err
	}
	body, err := encodeBuilderModelArtifact(view)
	if err != nil {
		return BuilderModelArtifactRef{}, err
	}
	if err := ctx.Err(); err != nil {
		return BuilderModelArtifactRef{}, err
	}
	store, err := artifact.New(builderModelArtifactRoot(scope, hash), 0)
	if err != nil {
		return BuilderModelArtifactRef{}, err
	}
	ref, err := store.Put(body, "application/json")
	if err != nil {
		return BuilderModelArtifactRef{}, err
	}
	return BuilderModelArtifactRef{Digest: ref.SHA256, AttemptID: id, OutputDigest: view.OutputDigest}, nil
}

// ReadBuilderModelArtifact 按内容摘要冷读，并重核关联的实际尝试和节点摘要。
func (service Service) ReadBuilderModelArtifact(ctx context.Context, scope WorkflowScope, digest string) (BuilderModelArtifact, error) {
	if !validBuilderReceiptDigest(digest) {
		return BuilderModelArtifact{}, workflow.ErrConflict
	}
	scope, hash, err := scope.resolve()
	if err != nil {
		return BuilderModelArtifact{}, err
	}
	store := artifact.Store{Root: builderModelArtifactRoot(scope, hash)}
	body, err := store.OpenBounded(contract.Ref{SHA256: digest}, builderModelArtifactLimit)
	if errors.Is(err, os.ErrNotExist) {
		return BuilderModelArtifact{}, ErrWorkflowNotFound
	}
	if err != nil {
		return BuilderModelArtifact{}, errors.Join(ErrStateCorrupt, err)
	}
	var recorded BuilderModelArtifact
	if json.Unmarshal(body, &recorded) != nil {
		return BuilderModelArtifact{}, ErrStateCorrupt
	}
	checked, err := service.materializeBuilderModelArtifact(ctx, scope, recorded.AttemptID, recorded.Text)
	if err != nil || checked != recorded {
		return BuilderModelArtifact{}, ErrStateCorrupt
	}
	canonical, err := encodeBuilderModelArtifact(checked)
	if err != nil || !bytes.Equal(body, canonical) {
		return BuilderModelArtifact{}, ErrStateCorrupt
	}
	return checked, nil
}
