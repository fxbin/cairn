// [INPUT]: 已冻结的 Builder Agent 定义与同一实例逐节点的已核状态。
// [OUTPUT]: 当前依赖均成功的 Worker、待人工决定的门及阻塞各步的已持久化前序状态。
// [POS]: 只读的有界图投影；波次不授权派发，也不改动线性执行顺序。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package workflow

import "fmt"

// BuilderAgentWave 只说明依赖可用性，人工门永不出现在 Worker 波次里。
type BuilderAgentWave struct {
	ReadyWorkers []string                  `json:"ready_workers"`
	HumanReview  string                    `json:"human_review,omitempty"`
	WaitingOn    map[string][]string       `json:"waiting_on,omitempty"`
	BlockedNodes []BuilderAgentBlockedNode `json:"blocked_nodes,omitempty"`
}

// BuilderAgentBlockedNode 按冻结图顺序列出阻止待执行节点就绪的直接前序。
type BuilderAgentBlockedNode struct {
	ID       string                 `json:"id"`
	Upstream []BuilderAgentUpstream `json:"upstream"`
}

// BuilderAgentUpstream 保留同一快照中的前序状态；running 不代表实时进程还在。
type BuilderAgentUpstream struct {
	ID    string    `json:"id"`
	State StepState `json:"state"`
}

// BuilderAgentReadyWave 复用冻结定义对未知边、重复边和环的校验。未观测的节点状态不等于待执行。
func BuilderAgentReadyWave(def Definition, states map[string]StepState) (BuilderAgentWave, error) {
	invalid := fmt.Errorf("%w: invalid frozen builder Agent graph or step states", ErrConflict)
	if len(def.Nodes) < 2 || len(def.Nodes) > builderNodeLimit || len(states) != len(def.Nodes) || def.Validate() != nil {
		return BuilderAgentWave{}, invalid
	}
	wave := BuilderAgentWave{ReadyWorkers: []string{}, WaitingOn: map[string][]string{}}
	used := make(map[string]bool, len(def.Nodes)-1)
	for i, node := range def.Nodes {
		human := i == len(def.Nodes)-1
		if human && (node.Kind != StepKindAccept || len(node.Inputs) == 0) ||
			!human && (node.Kind != StepKindExecute || !node.ReadOnly) || node.MaxAttempts != 1 || node.RetryFrom != "" {
			return BuilderAgentWave{}, invalid
		}
		state := states[node.ID]
		for _, prior := range node.Inputs {
			used[prior] = true
			if state != StepPending && state != StepCancelled && states[prior] != StepSucceeded {
				return BuilderAgentWave{}, invalid
			}
		}
		switch state {
		case StepSucceeded, StepRunning, StepFailed, StepUncertain, StepCancelled:
			continue
		case StepPending:
		default:
			return BuilderAgentWave{}, invalid
		}
		blocked := BuilderAgentBlockedNode{ID: node.ID}
		for _, prior := range node.Inputs {
			if upstream := states[prior]; upstream != StepSucceeded {
				wave.WaitingOn[node.ID] = append(wave.WaitingOn[node.ID], prior)
				blocked.Upstream = append(blocked.Upstream, BuilderAgentUpstream{ID: prior, State: upstream})
			}
		}
		if len(blocked.Upstream) != 0 {
			wave.BlockedNodes = append(wave.BlockedNodes, blocked)
			continue
		}
		if human {
			wave.HumanReview = node.ID
		} else {
			wave.ReadyWorkers = append(wave.ReadyWorkers, node.ID)
		}
	}
	// 除人工门外不能有独立终点，否则人审会遗漏未完成分支。
	if len(used) != len(def.Nodes)-1 {
		return BuilderAgentWave{}, invalid
	}
	return wave, nil
}
