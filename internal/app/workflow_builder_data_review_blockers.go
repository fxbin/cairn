// [INPUT]: 已核对冻结依赖且按拓扑顺序排列的本地数据运算回执。
// [OUTPUT]: 唯一人工门的实际失败、直接前序阻塞和去重后的传递归因。
// [POS]: 只读历史投影；不推断后续可运行性、不重跑或验收。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import "slices"

// BuilderDataFailureCause 只包含实际失败节点及已验证的原因码。
type BuilderDataFailureCause struct {
	NodeID string `json:"node_id"`
	Reason string `json:"reason"`
}

// BuilderDataBlockedCause 区分直接前序与经该前序传递的实际失败节点。
type BuilderDataBlockedCause struct {
	NodeID          string   `json:"node_id"`
	DirectBlockers  []string `json:"direct_blockers"`
	FailedAncestors []string `json:"failed_ancestors"`
}

// BuilderDataReviewBlockers 汇总同一历史回执中的人工停点与收束路径，不推断修复后的状态。
type BuilderDataReviewBlockers struct {
	TerminalNode  string                    `json:"terminal_node"`
	TerminalState string                    `json:"terminal_state"`
	Failures      []BuilderDataFailureCause `json:"failures"`
	Blocked       []BuilderDataBlockedCause `json:"blocked"`
}

// ReviewBlockers 用同一已校验的终端溯源记录聚合共享或传递的失败，保持冻结图顺序。
func (receipt BuilderDataReceipt) ReviewBlockers() BuilderDataReviewBlockers {
	view := BuilderDataReviewBlockers{Failures: []BuilderDataFailureCause{}, Blocked: []BuilderDataBlockedCause{}}
	if len(receipt.Nodes) == 0 {
		return view
	}
	gate := receipt.Nodes[len(receipt.Nodes)-1]
	view.TerminalNode, view.TerminalState = gate.NodeID, gate.State
	trace := receipt.BlockingTrace(gate.NodeID)
	causes := make(map[string][]string, len(trace))
	for _, node := range trace {
		switch node.State {
		case "failed":
			view.Failures = append(view.Failures, BuilderDataFailureCause{NodeID: node.NodeID, Reason: node.Reason})
			causes[node.NodeID] = []string{node.NodeID}
		case "blocked_by_dependency":
			needed := make(map[string]bool)
			for _, prior := range node.BlockedBy {
				for _, id := range causes[prior] {
					needed[id] = true
				}
			}
			row := BuilderDataBlockedCause{NodeID: node.NodeID, DirectBlockers: slices.Clone(node.BlockedBy), FailedAncestors: []string{}}
			for _, failure := range view.Failures {
				if needed[failure.NodeID] {
					row.FailedAncestors = append(row.FailedAncestors, failure.NodeID)
				}
			}
			causes[node.NodeID] = row.FailedAncestors
			view.Blocked = append(view.Blocked, row)
		}
	}
	return view
}
