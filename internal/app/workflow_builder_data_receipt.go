// [INPUT]: 显式要求保留的串行或有界并行本地文本 DAG 执行，或工作区内的回执摘要。
// [OUTPUT]: 可冷读并按阻塞链及其影响范围定位的有界节点证据；不存输入、输出正文或草案目标。
// [POS]: 独立的内容寻址数据，不是 Agent Run、人工验收或调度许可。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/runtime/artifact"
)

const (
	// builderDataReceiptVersion 冻结可冷读证据的规范布局。
	builderDataReceiptVersion = 1
	// builderDataReceiptLimit 限制最多八个节点的状态及全部摘要。
	builderDataReceiptLimit = 8 * 1024
)

// BuilderDataReceiptNode 保留观测到的节点状态，不包含输入或产出正文。
type BuilderDataReceiptNode struct {
	NodeID       string   `json:"node_id"`
	State        string   `json:"state"`
	OutputDigest string   `json:"output_digest,omitempty"`
	BlockedBy    []string `json:"blocked_by,omitempty"`
	Reason       string   `json:"reason,omitempty"`
}

// BuilderDataReceipt 固定本次同步数据运算的来源及时间，不能用作运行授权。
type BuilderDataReceipt struct {
	Version       int                      `json:"version"`
	WorkspaceHash string                   `json:"workspace_hash"`
	DraftID       string                   `json:"draft_id"`
	Revision      uint64                   `json:"draft_revision"`
	DraftDigest   string                   `json:"draft_digest"`
	ReviewDigest  string                   `json:"review_digest"`
	StartedAt     time.Time                `json:"started_at"`
	FinishedAt    time.Time                `json:"finished_at"`
	Nodes         []BuilderDataReceiptNode `json:"nodes"`
}

// BlockingTrace 从已校验且按拓扑排序的回执中，提取指定节点及阻塞它的全部未完成前驱；不推断其他因果。
func (receipt BuilderDataReceipt) BlockingTrace(id string) []BuilderDataReceiptNode {
	needed := map[string]bool{id: true}
	var trace []BuilderDataReceiptNode
	for i := len(receipt.Nodes) - 1; i >= 0; i-- {
		node := receipt.Nodes[i]
		if !needed[node.NodeID] {
			continue
		}
		trace = append(trace, node)
		for _, blocker := range node.BlockedBy {
			needed[blocker] = true
		}
	}
	slices.Reverse(trace)
	return trace
}

// BlockedDescendants 沿已校验的回执拓扑顺序，列出因指定节点直接或间接受阻的后继；不推测未记录的依赖。
func (receipt BuilderDataReceipt) BlockedDescendants(id string) ([]BuilderDataReceiptNode, bool) {
	affected := make(map[string]bool, len(receipt.Nodes))
	nodes := make([]BuilderDataReceiptNode, 0)
	for _, node := range receipt.Nodes {
		if node.NodeID == id {
			affected[id] = true
			continue
		}
		for _, predecessor := range node.BlockedBy {
			if affected[predecessor] {
				affected[node.NodeID] = true
				nodes = append(nodes, node)
				break
			}
		}
	}
	return nodes, affected[id]
}

// RecordBuilderDataExecution 执行已经单独确认的同步数据计划，并明确要求保存本次最小状态证据。
func (service Service) RecordBuilderDataExecution(ctx context.Context, input WorkflowScope, options BuilderDataOptions, expected string) (BuilderDataExecution, error) {
	return service.recordBuilderData(ctx, input, options, expected, service.ExecuteBuilderData)
}

// RecordBuilderDataWaves 仅记录已经按所选并发上限确认的固定文本运算；回执不证明进程级并发度。
func (service Service) RecordBuilderDataWaves(ctx context.Context, input WorkflowScope, options BuilderDataOptions, limit int, expected string) (BuilderDataExecution, error) {
	return service.recordBuilderData(ctx, input, options, expected, func(ctx context.Context, scope WorkflowScope, options BuilderDataOptions, expected string) (BuilderDataExecution, error) {
		return service.ExecuteBuilderDataWaves(ctx, scope, options, limit, expected)
	})
}

// recordBuilderData 只保存所选执行入口实际返回并通过已有校验的结果，不重算、不记录正文。
func (service Service) recordBuilderData(ctx context.Context, input WorkflowScope, options BuilderDataOptions, expected string, execute func(context.Context, WorkflowScope, BuilderDataOptions, string) (BuilderDataExecution, error)) (BuilderDataExecution, error) {
	scope, hash, err := input.resolve()
	if err != nil {
		return BuilderDataExecution{}, err
	}
	started := time.Now().UTC()
	view, err := execute(ctx, scope, options, expected)
	if err != nil {
		return BuilderDataExecution{}, err
	}
	receipt := BuilderDataReceipt{Version: builderDataReceiptVersion, WorkspaceHash: hash, DraftID: view.Review.DraftID, Revision: view.Review.Revision,
		DraftDigest: view.Review.DraftDigest, ReviewDigest: view.Review.Digest, StartedAt: started, FinishedAt: time.Now().UTC(),
		Nodes: make([]BuilderDataReceiptNode, 0, len(view.Results))}
	for _, r := range view.Results {
		receipt.Nodes = append(receipt.Nodes, BuilderDataReceiptNode{NodeID: r.NodeID, State: r.State, OutputDigest: r.Digest, BlockedBy: r.BlockedBy, Reason: r.Reason})
	}
	if err := verifyBuilderDataReceipt(ctx, service, scope, hash, receipt); err != nil {
		return BuilderDataExecution{}, err
	}
	if err := ctx.Err(); err != nil {
		return BuilderDataExecution{}, err
	}
	body, err := encodeBuilderDataReceipt(receipt)
	if err != nil {
		return BuilderDataExecution{}, err
	}
	if len(body) > builderDataReceiptLimit {
		return BuilderDataExecution{}, ErrStateCorrupt
	}
	store, err := artifact.New(builderDataReceiptRoot(scope.StateDir, hash), 0)
	if err != nil {
		return BuilderDataExecution{}, err
	}
	ref, err := store.Put(body, "application/json")
	if err != nil {
		return BuilderDataExecution{}, err
	}
	view.ReceiptDigest = ref.SHA256
	return view, nil
}

// ReadBuilderDataReceipt 按摘要冷读工作区内原始事实，重新核对完整性与冻结依赖，不创建任何文件。
func (service Service) ReadBuilderDataReceipt(ctx context.Context, input WorkflowScope, digest string) (BuilderDataReceipt, error) {
	if !validBuilderReceiptDigest(digest) {
		return BuilderDataReceipt{}, workflow.ErrConflict
	}
	scope, hash, err := input.resolve()
	if err != nil {
		return BuilderDataReceipt{}, err
	}
	store := artifact.Store{Root: builderDataReceiptRoot(scope.StateDir, hash)}
	body, err := store.OpenBounded(contract.Ref{SHA256: digest}, builderDataReceiptLimit)
	if errors.Is(err, os.ErrNotExist) {
		return BuilderDataReceipt{}, ErrWorkflowNotFound
	}
	if err != nil {
		return BuilderDataReceipt{}, errors.Join(ErrStateCorrupt, err)
	}
	var receipt BuilderDataReceipt
	if json.Unmarshal(body, &receipt) != nil {
		return BuilderDataReceipt{}, ErrStateCorrupt
	}
	canon, err := encodeBuilderDataReceipt(receipt)
	if err != nil || !bytes.Equal(canon, body) {
		return BuilderDataReceipt{}, ErrStateCorrupt
	}
	if err := verifyBuilderDataReceipt(ctx, service, scope, hash, receipt); err != nil {
		return BuilderDataReceipt{}, err
	}
	return receipt, nil
}

// encodeBuilderDataReceipt 使用制品库的规范脱敏编码；若脱敏会改变证据，则拒绝持久化。
func encodeBuilderDataReceipt(receipt BuilderDataReceipt) ([]byte, error) {
	body, err := json.Marshal(receipt)
	if err != nil {
		return nil, err
	}
	clean := contract.RedactJSON(body)
	var checked BuilderDataReceipt
	if err := json.Unmarshal(clean, &checked); err != nil {
		return nil, ErrStateCorrupt
	}
	canon, err := json.Marshal(checked)
	if err != nil || !bytes.Equal(canon, body) {
		return nil, ErrStateCorrupt
	}
	return clean, nil
}

// verifyBuilderDataReceipt 复核同工作区草案、合法时间与完整因果序列，不重执行、不补猜缺失事件。
func verifyBuilderDataReceipt(ctx context.Context, service Service, scope WorkflowScope, hash string, receipt BuilderDataReceipt) error {
	if receipt.Version != builderDataReceiptVersion || receipt.WorkspaceHash != hash || receipt.Revision == 0 ||
		receipt.StartedAt.IsZero() || receipt.FinishedAt.Before(receipt.StartedAt) ||
		!validBuilderReceiptDigest(receipt.DraftDigest) || !validBuilderReceiptDigest(receipt.ReviewDigest) {
		return ErrStateCorrupt
	}
	version, err := service.ReadWorkflowBuilderVersion(ctx, scope, receipt.DraftID, receipt.Revision)
	if err != nil {
		return err
	}
	nodes := version.Review.Draft.Nodes
	if version.Review.Digest != receipt.DraftDigest || len(nodes) != len(receipt.Nodes) {
		return ErrStateCorrupt
	}
	states := make(map[string]string, len(nodes))
	for i, node := range nodes {
		result := receipt.Nodes[i]
		if result.NodeID != node.ID {
			return ErrStateCorrupt
		}
		var blockers []string
		for _, prior := range node.DependsOn {
			if states[prior] != "completed" {
				blockers = append(blockers, prior)
			}
		}
		if !slices.Equal(result.BlockedBy, blockers) || !validBuilderReceiptState(node.Kind, result, len(blockers) > 0) {
			return ErrStateCorrupt
		}
		states[node.ID] = result.State
	}
	return nil
}

// validBuilderReceiptState 区分完成、失败、确实遭阻断和待人工验收；人审节点永远不会被此路径通过。
func validBuilderReceiptState(kind string, node BuilderDataReceiptNode, blocked bool) bool {
	switch {
	case blocked:
		return node.State == "blocked_by_dependency" && node.OutputDigest == "" && node.Reason == ""
	case kind == "human":
		return node.State == "waiting_human" && node.OutputDigest == "" && node.Reason == ""
	case node.State == "failed":
		return node.OutputDigest == "" && ((kind == "verify" && node.Reason == "empty_input") ||
			((kind == "verify" || kind == "summarize") && node.Reason == "output_limit_exceeded"))
	default:
		return node.State == "completed" && validBuilderReceiptDigest(node.OutputDigest) && node.Reason == ""
	}
}

// validBuilderReceiptDigest 只接受规范的 SHA-256 引用。
func validBuilderReceiptDigest(value string) bool {
	digest, ok := strings.CutPrefix(value, "sha256:")
	decoded, err := hex.DecodeString(digest)
	return ok && err == nil && len(decoded) == 32 && strings.ToLower(digest) == digest
}

// builderDataReceiptRoot 将隐私最小化的执行回执与 Agent 制品、确认和追踪库分开。
func builderDataReceiptRoot(stateDir, hash string) string {
	return filepath.Join(filepath.Dir(builderVersionDBPath(stateDir, hash)), "builder-data-receipts")
}
