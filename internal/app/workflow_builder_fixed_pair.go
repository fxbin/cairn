// [INPUT]: 明确选择的冻结草案、唯一启动标识、本机固定响应和精确确认摘要。
// [OUTPUT]: 单次前台双根排练；冷读可区分整波结果和此前逐根落盘的产出摘要。
// [POS]: 不使用真实 Provider、不启动工作流实例、不过闸、不自动重试。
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
	"time"
	"unicode/utf8"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/cairn/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/cairn/internal/ports"
)

// BuilderFixedPairInputLimit 约束两份本机固定响应配置的读取范围。
const BuilderFixedPairInputLimit = 64 * 1024

const (
	builderFixedPairCommitTimeout = 3 * time.Second
	builderFixedPairReserved      = "results_unconfirmed"
	builderFixedPairRecorded      = "results_recorded"
)

// BuilderFixedPairOptions 精确指定两份显式素材和冻结图。
type BuilderFixedPairOptions struct {
	DraftID     string
	Revision    uint64
	DraftDigest string
	LaunchID    string
	Fixtures    []byte
}

// BuilderFixedPairReview 列出本地端口实际消费的节点、目标及文本。
type BuilderFixedPairReview struct {
	StateHash     string                                            `json:"state_scope_hash"`
	LaunchID      string                                            `json:"launch_id"`
	DraftID       string                                            `json:"draft_id"`
	Revision      uint64                                            `json:"draft_revision"`
	DraftDigest   string                                            `json:"draft_digest"`
	Mode          string                                            `json:"mode"`
	ReservedCalls int                                               `json:"reserved_calls"`
	Roots         [builderAgentRootPairSize]BuilderFixedRootFixture `json:"roots"`
	Goals         [builderAgentRootPairSize]string                  `json:"goals"`
	Digest        string                                            `json:"digest"`
}

// BuilderFixedPairReceipt 仅保存本机排练来源及最小状态，不是 Agent Run 或人审凭据。
type BuilderFixedPairReceipt struct {
	StateHash            string                           `json:"state_scope_hash"`
	LaunchID             string                           `json:"launch_id"`
	WorkspaceHash        string                           `json:"workspace_hash"`
	DraftID              string                           `json:"draft_id"`
	Revision             uint64                           `json:"draft_revision"`
	DraftDigest          string                           `json:"draft_digest"`
	ReviewDigest         string                           `json:"review_digest"`
	Mode                 string                           `json:"mode"`
	ReservedCalls        int                              `json:"reserved_calls"`
	Roots                [builderAgentRootPairSize]string `json:"roots"`
	State                string                           `json:"state"`
	ReservedAt           time.Time                        `json:"reserved_at"`
	FinishedAt           *time.Time                       `json:"finished_at,omitempty"`
	LocalCalls           *int                             `json:"local_calls,omitempty"`
	PeakLocalConcurrency *int                             `json:"peak_local_concurrency,omitempty"`
	Nodes                []BuilderDataReceiptNode         `json:"nodes,omitempty"`
	ObservedRootOutputs  []BuilderFixedRootOutput         `json:"observed_root_outputs,omitempty"`
}

// PreviewBuilderFixedPair 只编译排练范围，不预留额度或打开出站端口。
func (service Service) PreviewBuilderFixedPair(ctx context.Context, scope WorkflowScope, options BuilderFixedPairOptions) (BuilderFixedPairReview, error) {
	view, _, _, err := service.prepareBuilderFixedPair(ctx, scope, options)
	return view, err
}

// prepareBuilderFixedPair 绑定真实工作区、草案与原样文本；不信任输入文件声明的目标。
func (service Service) prepareBuilderFixedPair(ctx context.Context, scope WorkflowScope, options BuilderFixedPairOptions) (BuilderFixedPairReview, builderAgentRootPair, string, error) {
	bad := workflow.ErrConflict
	if !workflow.DefinitionID(options.LaunchID).Valid() || options.Revision == 0 || !validBuilderReceiptDigest(options.DraftDigest) ||
		!validBuilderFixedPairFixtures(options.Fixtures) {
		return BuilderFixedPairReview{}, builderAgentRootPair{}, "", bad
	}
	scope, hash, err := scope.resolve()
	if err != nil {
		return BuilderFixedPairReview{}, builderAgentRootPair{}, "", err
	}
	stateDir, stateHash, err := builderFixedPairStateIdentity(scope.StateDir)
	if err != nil {
		return BuilderFixedPairReview{}, builderAgentRootPair{}, "", err
	}
	scope.StateDir = stateDir
	if err := requireStateOutsideWorkspace(scope.Workspace, scope.StateDir, "local dual Worker state must be outside the workspace"); err != nil {
		return BuilderFixedPairReview{}, builderAgentRootPair{}, "", err
	}
	version, err := service.ReadWorkflowBuilderVersion(ctx, scope, options.DraftID, options.Revision)
	if err != nil {
		return BuilderFixedPairReview{}, builderAgentRootPair{}, "", err
	}
	if version.Review.Digest != options.DraftDigest {
		return BuilderFixedPairReview{}, builderAgentRootPair{}, "", bad
	}
	nodes, err := builderAgentNodes(version.Review.Draft.Nodes)
	if err != nil {
		return BuilderFixedPairReview{}, builderAgentRootPair{}, "", err
	}
	def, err := checkedWorkflowDraft(hash, WorkflowDefinitionDraft{ID: builderAgentDefinitionID(hash, options.LaunchID), Name: "Local fixed dual Worker", Nodes: nodes})
	if err != nil {
		return BuilderFixedPairReview{}, builderAgentRootPair{}, "", err
	}
	view, err := buildFixedPairReview(options.LaunchID, options.Fixtures, version, hash, stateHash)
	if err != nil {
		return BuilderFixedPairReview{}, builderAgentRootPair{}, "", err
	}
	var bindings [builderAgentRootPairSize]builderAgentRootText
	for i, root := range view.Roots {
		bindings[i] = builderAgentRootText{NodeID: root.NodeID, Text: root.Text}
	}
	pair, err := compileBuilderAgentRootPair(def, builderFixedRootPairMode, bindings)
	if err != nil {
		return BuilderFixedPairReview{}, builderAgentRootPair{}, "", err
	}
	return view, pair, hash, nil
}

// validBuilderFixedPairFixtures 在读取任何持久状态之前拒绝不合规的显式输入。
func validBuilderFixedPairFixtures(fixtures []byte) bool {
	return len(fixtures) > 0 && len(fixtures) <= BuilderFixedPairInputLimit && utf8.Valid(fixtures)
}

// buildFixedPairReview 以同一规范编码重建原审阅；只消费已经核定的草案版本，不读取配置或打开端口。
func buildFixedPairReview(launchID string, fixtures []byte, version WorkflowBuilderVersion, hash, stateHash string) (BuilderFixedPairReview, error) {
	bad := workflow.ErrConflict
	if len(version.Review.Draft.Nodes) < builderAgentRootPairSize {
		return BuilderFixedPairReview{}, bad
	}
	var input struct {
		Roots []BuilderFixedRootFixture `json:"roots"`
	}
	normal, err := canonicaljson.NormalizeObjectMembers(fixtures)
	if err != nil {
		return BuilderFixedPairReview{}, bad
	}
	dec := json.NewDecoder(bytes.NewReader(normal))
	dec.DisallowUnknownFields()
	if dec.Decode(&input) != nil || len(input.Roots) != builderAgentRootPairSize {
		return BuilderFixedPairReview{}, bad
	}
	view := BuilderFixedPairReview{StateHash: stateHash, LaunchID: launchID, DraftID: version.ID, Revision: version.Revision,
		DraftDigest: version.Review.Digest, Mode: builderFixedRootPairMode, ReservedCalls: builderAgentRootPairSize}
	for i, root := range input.Roots {
		if root.Response == nil || len(*root.Response) > builderAgentRootTextLimit || root.HoldMS < 0 || root.HoldMS > builderFixedRootHoldLimitMS {
			return BuilderFixedPairReview{}, bad
		}
		view.Roots[i], view.Goals[i] = root, version.Review.Draft.Nodes[i].Goal
	}
	view.Digest, _, err = builderFixedPairDigest("review", struct {
		WorkspaceHash string
		Review        BuilderFixedPairReview
	}{hash, view})
	return view, err
}

// RunBuilderFixedPair 以单条原子记录预留全波，退出不重发或归还未知额度。
func (service Service) RunBuilderFixedPair(ctx context.Context, input WorkflowScope, options BuilderFixedPairOptions, expected string) (BuilderFixedPairReceipt, error) {
	scope, _, err := input.resolve()
	if err != nil {
		return BuilderFixedPairReceipt{}, err
	}
	review, pair, hash, err := service.prepareBuilderFixedPair(ctx, scope, options)
	if err != nil {
		return BuilderFixedPairReceipt{}, err
	}
	if expected == "" || expected != review.Digest {
		return BuilderFixedPairReceipt{}, workflow.ErrConflict
	}
	if err := ctx.Err(); err != nil {
		return BuilderFixedPairReceipt{}, err
	}
	stateDir, stateHash, err := builderFixedPairStateIdentity(scope.StateDir)
	if err != nil {
		return BuilderFixedPairReceipt{}, err
	}
	if review.StateHash != stateHash {
		return BuilderFixedPairReceipt{}, workflow.ErrConflict
	}
	scope.StateDir = stateDir
	store, err := openBuilderFixedPairStore(ctx, scope, hash, false)
	if err != nil {
		return BuilderFixedPairReceipt{}, err
	}
	defer store.Close()
	if !builderFixedPairStateMatches(stateDir, stateHash) {
		return BuilderFixedPairReceipt{}, workflow.ErrConflict
	}
	receipt := BuilderFixedPairReceipt{StateHash: stateHash, LaunchID: review.LaunchID, WorkspaceHash: hash, DraftID: review.DraftID, Revision: review.Revision,
		DraftDigest: review.DraftDigest, ReviewDigest: review.Digest, Mode: review.Mode, ReservedCalls: review.ReservedCalls,
		Roots: pair.nodes, State: builderFixedPairReserved, ReservedAt: time.Now().UTC()}
	if err := insertBuilderFixedPair(ctx, store, "start", receipt); err != nil {
		return BuilderFixedPairReceipt{}, err
	}
	if !builderFixedPairStateMatches(stateDir, stateHash) {
		return receipt, workflow.ErrConflict
	}
	b := &builderFixedRootBarrier{ready: make(chan struct{})}
	var providers [builderAgentRootPairSize]ports.Provider
	for i, fixture := range review.Roots {
		providers[i] = builderFixedRootProvider{barrier: b, response: *fixture.Response, hold: time.Duration(fixture.HoldMS) * time.Millisecond}
	}
	start := receipt
	startDigest, _, err := builderFixedPairDigest("start", start)
	if err != nil {
		return receipt, err
	}
	rows, err := runBuilderAgentRootPair(ctx, pair, receipt.ReservedCalls, providers, func(index int, row builderAgentRootResult) error {
		if !builderFixedPairStateMatches(stateDir, stateHash) {
			return workflow.ErrConflict
		}
		return writeBuilderFixedRootOutput(ctx, store, start, startDigest, index, row)
	})
	if err != nil {
		return receipt, err
	}
	end := time.Now().UTC()
	receipt.State, receipt.FinishedAt = builderFixedPairRecorded, &end
	calls, peak := int(b.calls.Load()), int(b.peak.Load())
	receipt.LocalCalls, receipt.PeakLocalConcurrency = &calls, &peak
	for _, row := range rows {
		node := BuilderDataReceiptNode{NodeID: row.NodeID, State: "completed"}
		if row.Reason != "" {
			node.State, node.Reason = "no_text", row.Reason
		} else {
			node.OutputDigest = builderFixedRootOutputDigest(row.Text)
		}
		receipt.Nodes = append(receipt.Nodes, node)
	}
	if !validBuilderFixedPairResult(receipt) {
		return BuilderFixedPairReceipt{}, ErrStateCorrupt
	}
	// 仅写已观察的本地结果，无新的调用或下游动作。
	commit, cancel := context.WithTimeout(context.WithoutCancel(ctx), builderFixedPairCommitTimeout)
	defer cancel()
	if !builderFixedPairStateMatches(stateDir, stateHash) {
		return BuilderFixedPairReceipt{}, workflow.ErrConflict
	}
	if err := insertBuilderFixedPair(commit, store, "result", receipt); err != nil {
		return BuilderFixedPairReceipt{}, err
	}
	return receipt, ctx.Err()
}

// ReadBuilderFixedPair 冷读准确的尝试 ID；不能构造 Worker 或解释失踪结果。
func (service Service) ReadBuilderFixedPair(ctx context.Context, input WorkflowScope, id string) (BuilderFixedPairReceipt, error) {
	observation, err := service.readBuilderFixedPair(ctx, input, id)
	return observation.receipt, err
}

// builderFixedPairObservation 将已核回执与这次读取使用的同一冻结草案一起交给只读投影。
type builderFixedPairObservation struct {
	receipt BuilderFixedPairReceipt
	version WorkflowBuilderVersion
}

// readBuilderFixedPair 只读取一次固定响应回执，并复核它与冻结图及范围的对应关系。
func (service Service) readBuilderFixedPair(ctx context.Context, input WorkflowScope, id string) (builderFixedPairObservation, error) {
	if !workflow.DefinitionID(id).Valid() {
		return builderFixedPairObservation{}, workflow.ErrConflict
	}
	scope, hash, err := input.resolve()
	if err != nil {
		return builderFixedPairObservation{}, err
	}
	stateDir, stateHash, err := builderFixedPairStateIdentity(scope.StateDir)
	if errors.Is(err, os.ErrNotExist) {
		return builderFixedPairObservation{}, ErrWorkflowNotFound
	}
	if err != nil {
		return builderFixedPairObservation{}, err
	}
	scope.StateDir = stateDir
	store, err := openBuilderFixedPairStore(ctx, scope, hash, true)
	if errors.Is(err, os.ErrNotExist) {
		return builderFixedPairObservation{}, ErrWorkflowNotFound
	}
	if err != nil {
		return builderFixedPairObservation{}, err
	}
	defer store.Close()
	startKey, resultKey := "start:"+id, "result:"+id
	root0, root1 := builderFixedRootRecordKind(0), builderFixedRootRecordKind(1)
	records, err := store.ReadBatch(ctx, startKey, resultKey, root0+":"+id, root1+":"+id)
	if errors.Is(err, workflowsqlite.ErrPersistedContent) {
		return builderFixedPairObservation{}, errors.Join(ErrStateCorrupt, err)
	}
	if err != nil {
		return builderFixedPairObservation{}, err
	}
	if len(records) == 0 {
		return builderFixedPairObservation{}, ErrWorkflowNotFound
	}
	startRecord := records[startKey]
	start, err := validateBuilderFixedPairRecord(startRecord, "start", id, hash, stateHash)
	if err != nil {
		return builderFixedPairObservation{}, err
	}
	version, err := service.ReadWorkflowBuilderVersion(ctx, scope, start.DraftID, start.Revision)
	if err != nil || version.Review.Digest != start.DraftDigest {
		return builderFixedPairObservation{}, ErrStateCorrupt
	}
	graph, err := builderAgentNodes(version.Review.Draft.Nodes)
	if err != nil || len(graph) < builderAgentRootPairSize+1 {
		return builderFixedPairObservation{}, ErrStateCorrupt
	}
	for i, id := range start.Roots {
		if graph[i].ID != id || len(graph[i].Inputs) != 0 {
			return builderFixedPairObservation{}, ErrStateCorrupt
		}
	}
	if !builderFixedPairStateMatches(stateDir, stateHash) {
		return builderFixedPairObservation{}, ErrStateCorrupt
	}
	// 单根产出不代表整波终态；只从已经持久层核对的记录投影。
	var observed [builderAgentRootPairSize]BuilderFixedRootOutput
	for i, kind := range [builderAgentRootPairSize]string{root0, root1} {
		if record, ok := records[kind+":"+id]; ok {
			observed[i], err = validateBuilderFixedRootOutput(record, start, startRecord.Digest, i)
			if err != nil {
				return builderFixedPairObservation{}, err
			}
		}
	}
	resultRecord, hasResult := records[resultKey]
	if !hasResult {
		for _, output := range observed {
			if output.NodeID != "" {
				start.ObservedRootOutputs = append(start.ObservedRootOutputs, output)
			}
		}
		return builderFixedPairObservation{receipt: start, version: version}, nil
	}
	result, err := validateBuilderFixedPairRecord(resultRecord, "result", id, hash, stateHash)
	if err != nil || !validBuilderFixedPairResult(result) {
		return builderFixedPairObservation{}, ErrStateCorrupt
	}
	lineage := result
	lineage.State, lineage.FinishedAt, lineage.Nodes = builderFixedPairReserved, nil, nil
	lineage.LocalCalls, lineage.PeakLocalConcurrency = nil, nil
	a, _ := json.Marshal(lineage)
	b, _ := json.Marshal(start)
	if !bytes.Equal(a, b) {
		return builderFixedPairObservation{}, ErrStateCorrupt
	}
	for i, output := range observed {
		if output.NodeID != "" && (result.Nodes[i].State != "completed" || result.Nodes[i].OutputDigest != output.OutputDigest) {
			return builderFixedPairObservation{}, ErrStateCorrupt
		}
	}
	return builderFixedPairObservation{receipt: result, version: version}, nil
}

// openBuilderFixedPairStore 为本机排练复用只插入一次的独立 SQLite 回执能力。
func openBuilderFixedPairStore(ctx context.Context, scope WorkflowScope, hash string, readOnly bool) (*workflowsqlite.ScheduleContinuationStore, error) {
	path := filepath.Join(filepath.Dir(builderVersionDBPath(scope.StateDir, hash)), "builder-fixed-pair.db")
	return workflowsqlite.OpenScheduleContinuationStore(ctx, path, readOnly)
}

// builderFixedPairDigest 分隔审阅、预约、结果摘要并保证冷读的规范编码。
func builderFixedPairDigest(kind string, value any) (string, []byte, error) {
	body, err := json.Marshal(value)
	if err != nil {
		return "", nil, err
	}
	return fmt.Sprintf("sha256:%x", sha256.Sum256(append([]byte("cairn-builder-fixed-pair-v1:"+kind+"\x00"), body...))), body, nil
}

// insertBuilderFixedPair 不覆盖已存在范围，只有赢得预约的调用可进入固定端口。
func insertBuilderFixedPair(ctx context.Context, store *workflowsqlite.ScheduleContinuationStore, kind string, r BuilderFixedPairReceipt) error {
	digest, body, err := builderFixedPairDigest(kind, r)
	if err != nil {
		return err
	}
	return store.InsertOnce(ctx, kind+":"+r.LaunchID, workflowsqlite.ScheduleContinuationRecord{Body: body, Digest: digest, ConfirmedAt: r.ReservedAt})
}

// validateBuilderFixedPairRecord 核对原样摘要、工作区、预算与最小记录形状。
func validateBuilderFixedPairRecord(record workflowsqlite.ScheduleContinuationRecord, kind, id, hash, stateHash string) (BuilderFixedPairReceipt, error) {
	var r BuilderFixedPairReceipt
	if json.Unmarshal(record.Body, &r) != nil || r.LaunchID != id || r.WorkspaceHash != hash || r.StateHash != stateHash || !workflow.DefinitionID(r.DraftID).Valid() ||
		r.Mode != builderFixedRootPairMode || r.Revision == 0 || r.ReservedCalls != builderAgentRootPairSize || r.ObservedRootOutputs != nil ||
		!r.ReservedAt.Equal(record.ConfirmedAt) || record.RevokedAt != nil || !validBuilderReceiptDigest(r.DraftDigest) ||
		!validBuilderReceiptDigest(r.ReviewDigest) || r.Roots[0] == r.Roots[1] ||
		!workflow.DefinitionID(r.Roots[0]).Valid() || !workflow.DefinitionID(r.Roots[1]).Valid() {
		return BuilderFixedPairReceipt{}, ErrStateCorrupt
	}
	digest, body, err := builderFixedPairDigest(kind, r)
	if err != nil || digest != record.Digest || !bytes.Equal(body, record.Body) {
		return BuilderFixedPairReceipt{}, ErrStateCorrupt
	}
	if kind == "start" && (r.State != builderFixedPairReserved || r.FinishedAt != nil || r.LocalCalls != nil || r.PeakLocalConcurrency != nil || len(r.Nodes) != 0) {
		return BuilderFixedPairReceipt{}, ErrStateCorrupt
	}
	return r, nil
}

// validBuilderFixedPairResult 只承认准确根顺序、留痕次数和允许的结果分类。
func validBuilderFixedPairResult(r BuilderFixedPairReceipt) bool {
	if r.State != builderFixedPairRecorded || r.FinishedAt == nil || r.FinishedAt.Before(r.ReservedAt) || len(r.Nodes) != builderAgentRootPairSize ||
		r.LocalCalls == nil || r.PeakLocalConcurrency == nil || *r.LocalCalls < 0 || *r.LocalCalls > r.ReservedCalls || *r.PeakLocalConcurrency < 0 || *r.PeakLocalConcurrency > *r.LocalCalls ||
		(*r.LocalCalls > 0) != (*r.PeakLocalConcurrency > 0) {
		return false
	}
	observed := 0
	for i, row := range r.Nodes {
		if row.NodeID != r.Roots[i] || len(row.BlockedBy) != 0 {
			return false
		}
		switch {
		case row.State == "completed" && row.Reason == "" && validBuilderReceiptDigest(row.OutputDigest):
			observed++
		case row.State == "no_text" && row.OutputDigest == "":
			switch row.Reason {
			case "text_unavailable", "response_unconfirmed":
				observed++
			case "cancelled_before_call":
			default:
				return false
			}
		default:
			return false
		}
	}
	return observed == *r.LocalCalls
}

// builderFixedPairStateMatches 比较与审阅和预约相同的实际目录身份。
func builderFixedPairStateMatches(stateDir, stateHash string) bool {
	dir, digest, err := builderFixedPairStateIdentity(stateDir)
	return err == nil && dir == stateDir && digest == stateHash
}
