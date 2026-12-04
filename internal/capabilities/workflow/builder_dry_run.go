// [INPUT]: 审阅过的草案图与明确给出的非人工节点模拟结果。
// [OUTPUT]: 纯依赖传播及最后人工门观察；不会执行任何节点。
// [POS]: 无时间、进程、持久库或外部提供方依赖。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package workflow

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"unicode/utf8"
)

// BuilderDryRunNode 描述模拟状态，不是实际尝试、产物或审批。
type BuilderDryRunNode struct {
	ID        string   `json:"id"`
	State     string   `json:"state"`
	BlockedBy []string `json:"blocked_by,omitempty"`
}

// BuilderDryRun 只投影图传播后的结果；从不关闭人工节点。
type BuilderDryRun struct {
	Nodes      []BuilderDryRunNode `json:"nodes"`
	HumanState string              `json:"human_state"`
	Simulated  bool                `json:"simulated"`
}

// DryRunBuilderDraft 使用显式假结果模拟图状态；缺少任何节点夹具或试图给人工门定值均拒绝。
func DryRunBuilderDraft(draft BuilderDraft, raw []byte) (BuilderDryRun, error) {
	invalid := fmt.Errorf("%w: each non-human node needs exactly one passed/failed fixture", ErrConflict)
	if len(raw) == 0 || len(raw) > BuilderProposalLimit || !utf8.Valid(raw) || len(draft.Nodes) < 2 || len(draft.Nodes) > builderNodeLimit {
		return BuilderDryRun{}, invalid
	}
	nodes, _, err := normalizeBuilderGraph(draft.Nodes)
	if err != nil {
		return BuilderDryRun{}, err
	}
	var fixture struct {
		Results []struct {
			NodeID  string `json:"node_id"`
			Outcome string `json:"outcome"`
		} `json:"results"`
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&fixture); err != nil {
		return BuilderDryRun{}, invalid
	}
	var extra json.RawMessage
	if err := decoder.Decode(&extra); err != io.EOF || len(fixture.Results) != len(nodes)-1 {
		return BuilderDryRun{}, invalid
	}
	outcomes := make(map[string]string, len(fixture.Results))
	for _, result := range fixture.Results {
		if !validDefinitionID(result.NodeID) || outcomes[result.NodeID] != "" ||
			(result.Outcome != "passed" && result.Outcome != "failed") {
			return BuilderDryRun{}, invalid
		}
		outcomes[result.NodeID] = result.Outcome
	}
	view := BuilderDryRun{Nodes: make([]BuilderDryRunNode, 0, len(nodes)), Simulated: true}
	states := make(map[string]string, len(nodes))
	for _, node := range nodes {
		outcome := outcomes[node.ID]
		if (node.Kind == "human") != (outcome == "") {
			return BuilderDryRun{}, invalid
		}
		step := BuilderDryRunNode{ID: node.ID}
		for _, input := range node.DependsOn {
			if states[input] != "simulated_passed" {
				step.BlockedBy = append(step.BlockedBy, input)
			}
		}
		switch {
		case len(step.BlockedBy) > 0:
			step.State = "blocked_by_dependency"
		case node.Kind == "human":
			step.State = "waiting_human"
		case outcome == "failed":
			step.State = "simulated_failed"
		default:
			step.State = "simulated_passed"
		}
		if node.Kind == "human" {
			view.HumanState = step.State
		}
		states[node.ID] = step.State
		view.Nodes = append(view.Nodes, step)
	}
	return view, nil
}
