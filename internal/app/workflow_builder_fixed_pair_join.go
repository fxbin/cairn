// [INPUT]: 已完成的本机双根回执标识，以及操作者再次明确提供的原固定响应文件。
// [OUTPUT]: 由冷读证据与冻结依赖复核的有界文本汇合摘要，按需仅在当前调用回显正文。
// [POS]: 只有读取与纯文本拼接，不运行节点、不写回执、不改变人工门。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"fmt"
	"slices"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

// BuilderFixedPairJoinPreview 是一次只读汇合预览，不是工作流结果或人审凭据。
type BuilderFixedPairJoinPreview struct {
	LaunchID     string                           `json:"launch_id"`
	JoinNode     string                           `json:"join_node"`
	DependsOn    [builderAgentRootPairSize]string `json:"depends_on"`
	OutputDigest string                           `json:"output_digest"`
	Output       *string                          `json:"output,omitempty"`
}

// PreviewBuilderFixedPairJoin 只在精确双根都完成且原审阅、响应摘要匹配时计算冻结汇合预览。
func (service Service) PreviewBuilderFixedPairJoin(ctx context.Context, scope WorkflowScope, id string, fixtures []byte, showOutput bool) (BuilderFixedPairJoinPreview, error) {
	joined, err := service.readBuilderFixedPairJoined(ctx, scope, id, fixtures)
	if err != nil {
		return BuilderFixedPairJoinPreview{}, err
	}
	view := joined.view
	if showOutput {
		view.Output = &joined.text
	}
	return view, nil
}

// builderFixedPairJoined 将验证过的原回执和仅本次重新拼接的文本留在 App 内。
type builderFixedPairJoined struct {
	view    BuilderFixedPairJoinPreview
	receipt BuilderFixedPairReceipt
	text    string
}

// readBuilderFixedPairJoined 共享同一次冷读、固定响应核验和有界汇合。
func (service Service) readBuilderFixedPairJoined(ctx context.Context, scope WorkflowScope, id string, fixtures []byte) (builderFixedPairJoined, error) {
	if !validBuilderFixedPairFixtures(fixtures) {
		return builderFixedPairJoined{}, workflow.ErrConflict
	}
	observed, err := service.readBuilderFixedPair(ctx, scope, id)
	if err != nil {
		return builderFixedPairJoined{}, err
	}
	r, graph := observed.receipt, observed.version.Review.Draft.Nodes
	if r.State != builderFixedPairRecorded || len(r.Nodes) != builderAgentRootPairSize ||
		r.Nodes[0].State != "completed" || r.Nodes[1].State != "completed" {
		return builderFixedPairJoined{}, fmt.Errorf("%w: join preview requires two recorded, completed fixed responses", workflow.ErrConflict)
	}

	// 仅支持两个独立分析根完整汇入一个确定性汇合节点，再接唯一人审门。
	if len(graph) != builderAgentRootPairSize+2 || graph[0].Kind != "analyse" || graph[1].Kind != "analyse" ||
		graph[2].Kind != "summarize" || !slices.Equal(graph[2].DependsOn, r.Roots[:]) ||
		graph[3].Kind != "human" || len(graph[3].DependsOn) != 1 || graph[3].DependsOn[0] != graph[2].ID {
		return builderFixedPairJoined{}, fmt.Errorf("%w: join preview requires two analysis roots, one join and one terminal human gate", workflow.ErrConflict)
	}
	review, err := buildFixedPairReview(id, fixtures, observed.version, r.WorkspaceHash, r.StateHash)
	if err != nil || review.Digest != r.ReviewDigest {
		return builderFixedPairJoined{}, fmt.Errorf("%w: fixtures do not match the original fixed-response review", workflow.ErrConflict)
	}
	var texts [builderAgentRootPairSize]string
	for i, root := range review.Roots {
		text := *root.Response
		if root.NodeID != r.Roots[i] || !validBuilderAgentRootText(text, builderAgentRootTextLimit) ||
			builderFixedRootOutputDigest([]byte(text)) != r.Nodes[i].OutputDigest {
			return builderFixedPairJoined{}, ErrStateCorrupt
		}
		texts[i] = text
	}
	output, ok := workflow.JoinBuilderDataText(texts[:])
	if !ok {
		return builderFixedPairJoined{}, workflow.ErrConflict
	}
	if err := ctx.Err(); err != nil {
		return builderFixedPairJoined{}, err
	}
	view := BuilderFixedPairJoinPreview{LaunchID: id, JoinNode: graph[2].ID, DependsOn: r.Roots, OutputDigest: builderFixedRootOutputDigest([]byte(output))}
	return builderFixedPairJoined{view: view, receipt: r, text: output}, nil
}
