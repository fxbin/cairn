// [INPUT]: 精确本机固定响应回执、原显式文件与精确目标草案的一个文本根槽。
// [OUTPUT]: 只读来源和目标绑定的已核摘要，不返回绑定正文或执行摘要。
// [POS]: 不建立制品来源类型；不导入、不执行也不写入状态。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"fmt"
	"strings"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

// BuilderFixedJoinTargetInspection 是仅供核对的来源与目标投影，没有执行确认字段。
type BuilderFixedJoinTargetInspection struct {
	ReadOnly bool                                  `json:"read_only"`
	Source   BuilderFixedJoinSourceInspection      `json:"source"`
	Target   BuilderFixedJoinDestinationInspection `json:"target"`
}

// BuilderFixedJoinSourceInspection 保留本机固定响应的身份与冻结顺序，不将它标为制品或真实模型。
type BuilderFixedJoinSourceInspection struct {
	Mode        string                                           `json:"mode"`
	LaunchID    string                                           `json:"launch_id"`
	DraftID     string                                           `json:"draft_id"`
	Revision    uint64                                           `json:"draft_revision"`
	DraftDigest string                                           `json:"draft_digest"`
	JoinNode    string                                           `json:"join_node"`
	Roots       [builderAgentRootPairSize]BuilderFixedRootOutput `json:"roots"`
	JoinDigest  string                                           `json:"join_digest"`
}

// BuilderFixedJoinDestinationInspection 只描述明确根槽和待导入原文的摘要，不允许运行。
type BuilderFixedJoinDestinationInspection struct {
	DraftID     string `json:"draft_id"`
	Revision    uint64 `json:"draft_revision"`
	DraftDigest string `json:"draft_digest"`
	NodeID      string `json:"node_id"`
	Operation   string `json:"operation"`
	InputDigest string `json:"input_digest"`
}

// PreviewBuilderFixedJoinTarget 复用本地输入校验和已有冻结编译，不开放持久来源或执行。
func (service Service) PreviewBuilderFixedJoinTarget(ctx context.Context, scope WorkflowScope, id string, fixtures []byte, target string, options BuilderDataOptions) (BuilderFixedJoinTargetInspection, error) {
	if strings.TrimSpace(scope.Workspace) == "" || strings.TrimSpace(scope.StateDir) == "" ||
		!workflow.DefinitionID(target).Valid() || options.Revision == 0 || !validBuilderReceiptDigest(options.DraftDigest) {
		return BuilderFixedJoinTargetInspection{}, workflow.ErrConflict
	}
	scope, workspaceHash, err := scope.resolve()
	if err != nil {
		return BuilderFixedJoinTargetInspection{}, err
	}
	stateDir, stateHash, err := builderFixedPairStateIdentity(scope.StateDir)
	if err != nil {
		return BuilderFixedJoinTargetInspection{}, err
	}
	// 两次读共用解析后的真实路径，不再跟随入口处提供的路径别名。
	scope.StateDir = stateDir
	source, err := service.readBuilderFixedPairJoined(ctx, scope, id, fixtures)
	if err != nil {
		return BuilderFixedJoinTargetInspection{}, err
	}
	options.Bindings, err = insertBuilderArtifactInput(options.Bindings, target, source.text)
	if err != nil {
		return BuilderFixedJoinTargetInspection{}, err
	}
	r := source.receipt
	scopeChanged := fmt.Errorf("%w: fixed-response and target must use the same unchanged state directory", workflow.ErrConflict)
	if r.WorkspaceHash != workspaceHash || r.StateHash != stateHash || !builderFixedPairStateMatches(stateDir, stateHash) {
		return BuilderFixedJoinTargetInspection{}, scopeChanged
	}
	review, _, err := service.compileBuilderData(ctx, scope, options)
	if err != nil {
		return BuilderFixedJoinTargetInspection{}, err
	}
	// 前后两次身份核对不是跨存储事务；观察到目录变化就拒绝预览，不重试。
	if !builderFixedPairStateMatches(stateDir, stateHash) {
		return BuilderFixedJoinTargetInspection{}, scopeChanged
	}
	for _, row := range review.Steps {
		if row.NodeID != target {
			continue
		}
		if row.InputDigest != source.view.OutputDigest {
			return BuilderFixedJoinTargetInspection{}, ErrStateCorrupt
		}
		if err := ctx.Err(); err != nil {
			return BuilderFixedJoinTargetInspection{}, err
		}
		view := BuilderFixedJoinTargetInspection{ReadOnly: true,
			Source: BuilderFixedJoinSourceInspection{Mode: r.Mode, LaunchID: r.LaunchID, DraftID: r.DraftID, Revision: r.Revision,
				DraftDigest: r.DraftDigest, JoinNode: source.view.JoinNode, JoinDigest: source.view.OutputDigest},
			Target: BuilderFixedJoinDestinationInspection{DraftID: review.DraftID, Revision: review.Revision,
				DraftDigest: review.DraftDigest, NodeID: target, Operation: row.Operation, InputDigest: row.InputDigest}}
		for i, node := range r.Nodes {
			view.Source.Roots[i] = BuilderFixedRootOutput{NodeID: node.NodeID, OutputDigest: node.OutputDigest}
		}
		return view, nil
	}
	return BuilderFixedJoinTargetInspection{}, ErrStateCorrupt
}
