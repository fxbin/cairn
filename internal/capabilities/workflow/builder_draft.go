// [INPUT]: 显式自然语言需求及成员名精确、无重复的有界新流程建议。
// [OUTPUT]: 可复核的标准依赖图与建议周期，不是可执行定义。
// [POS]: 不接受脚本、命令、权限或触发设置，不写状态。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package workflow

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/contract"
)

const (
	// BuilderIntentLimit 限制明确传入的自然语言需求。
	BuilderIntentLimit = 2048
	// BuilderProposalLimit 限制不受信任的生成候选。
	BuilderProposalLimit = 8192
	// builderNodeLimit 约束只读原型的节点数。
	builderNodeLimit = 8
	// BuilderNodeTextLimit 约束单个名称和阶段描述的字节数。
	BuilderNodeTextLimit = 512
)

// BuilderNode 只描述步骤目的和结果依赖；没有执行配置。
type BuilderNode struct {
	ID        string   `json:"id"`
	Kind      string   `json:"kind"`
	Goal      string   `json:"goal"`
	DependsOn []string `json:"depends_on,omitempty"`
}

// BuilderDraft 是人工审阅的图，不可传给 Definition 存储或执行器。
type BuilderDraft struct {
	Name                     string        `json:"name"`
	Nodes                    []BuilderNode `json:"nodes"`
	SuggestedIntervalMinutes int           `json:"suggested_interval_minutes,omitempty"`
}

// ReviewedBuilderDraft 绑定同工作区和需求的只读预览。
type ReviewedBuilderDraft struct {
	Draft        BuilderDraft `json:"draft"`
	Waves        [][]string   `json:"dependency_waves"`
	Digest       string       `json:"digest"`
	IntentDigest string       `json:"intent_digest"`
	ReviewOnly   bool         `json:"review_only"`
}

// ValidateBuilderIntent 拒绝无法审阅或含已识别凭据的需求；不会推断或启动任务。
func ValidateBuilderIntent(intent string) (string, error) {
	value := strings.TrimSpace(intent)
	if value == "" || len(intent) > BuilderIntentLimit || !utf8.ValidString(intent) || string(contract.Redact([]byte(value))) != value ||
		strings.ContainsFunc(value, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' && r != '\r' }) {
		return "", fmt.Errorf("%w: builder needs bounded non-sensitive intent", ErrConflict)
	}
	return value, nil
}

// ReviewBuilderDraft 严格校验形状、依赖和人工门；输出顺序只表示依赖，不会安排运行。
func ReviewBuilderDraft(workspaceHash, intent string, raw []byte) (ReviewedBuilderDraft, error) {
	intent, err := ValidateBuilderIntent(intent)
	if err != nil {
		return ReviewedBuilderDraft{}, err
	}
	if err := validateBuilderProposalMembers(raw); err != nil {
		return ReviewedBuilderDraft{}, err
	}
	sum := sha256.Sum256([]byte(intent))
	return RestoreBuilderDraft(workspaceHash, fmt.Sprintf("sha256:%x", sum), raw)
}

// validateBuilderProposalMembers 拒绝新候选的歧义 JSON 成员，不改变原始草案摘要口径。
func validateBuilderProposalMembers(raw []byte) error {
	invalid := fmt.Errorf("%w: unexpected builder proposal field or shape", ErrConflict)
	if len(raw) == 0 || len(raw) > BuilderProposalLimit || !utf8.Valid(raw) {
		return invalid
	}
	normal, err := canonicaljson.NormalizeObjectMembers(raw)
	if err != nil {
		return invalid
	}
	var root map[string]json.RawMessage
	if json.Unmarshal(normal, &root) != nil {
		return invalid
	}
	for key := range root {
		switch key {
		case "name", "nodes", "suggested_interval_minutes":
		default:
			return invalid
		}
	}
	var nodes []map[string]json.RawMessage
	if json.Unmarshal(root["nodes"], &nodes) != nil {
		return invalid
	}
	for _, node := range nodes {
		for key := range node {
			switch key {
			case "id", "kind", "goal", "depends_on":
			default:
				return invalid
			}
		}
	}
	return nil
}

// RestoreBuilderDraft 从冻结的需求摘要重算只读草案，不需要保存需求原文。
func RestoreBuilderDraft(workspaceHash, intentDigest string, raw []byte) (ReviewedBuilderDraft, error) {
	if !validDefinitionDigest(workspaceHash) || !validDefinitionDigest(intentDigest) || strings.ToLower(intentDigest) != intentDigest {
		return ReviewedBuilderDraft{}, ErrConflict
	}
	if len(raw) == 0 || len(raw) > BuilderProposalLimit || !utf8.Valid(raw) {
		return ReviewedBuilderDraft{}, ErrConflict
	}
	var draft BuilderDraft
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&draft); err != nil {
		return ReviewedBuilderDraft{}, fmt.Errorf("%w: unexpected builder proposal field or shape", ErrConflict)
	}
	var extra json.RawMessage
	if err := d.Decode(&extra); err != io.EOF {
		return ReviewedBuilderDraft{}, ErrConflict
	}
	draft.Name = strings.TrimSpace(draft.Name)
	if !validBuilderText(draft.Name) || len(draft.Nodes) < 2 || len(draft.Nodes) > builderNodeLimit ||
		draft.SuggestedIntervalMinutes < 0 || draft.SuggestedIntervalMinutes > 1440 {
		return ReviewedBuilderDraft{}, fmt.Errorf("%w: invalid builder bounds", ErrConflict)
	}
	nodes, waves, err := normalizeBuilderGraph(draft.Nodes)
	if err != nil {
		return ReviewedBuilderDraft{}, err
	}
	draft.Nodes = nodes
	body, err := json.Marshal(draft)
	if err != nil {
		return ReviewedBuilderDraft{}, err
	}
	digest := sha256.Sum256(append([]byte("cairn-builder-graph-v1\x00"+workspaceHash+"\x00"+strings.TrimPrefix(intentDigest, "sha256:")+"\x00"), body...))
	return ReviewedBuilderDraft{Draft: draft, Waves: waves, Digest: fmt.Sprintf("sha256:%x", digest), IntentDigest: intentDigest, ReviewOnly: true}, nil
}

// normalizeBuilderGraph 校验依赖、环及唯一收束的人审节点，产生稳定拓扑波次。
func normalizeBuilderGraph(nodes []BuilderNode) ([]BuilderNode, [][]string, error) {
	invalid := fmt.Errorf("%w: builder graph needs a valid acyclic dependency and a single terminal human gate", ErrConflict)
	byID := make(map[string]BuilderNode, len(nodes))
	var human string
	for _, node := range nodes {
		node.Goal = strings.TrimSpace(node.Goal)
		if !validDefinitionID(node.ID) || !validBuilderText(node.Goal) || len(node.DependsOn) >= len(nodes) {
			return nil, nil, invalid
		}
		if _, found := byID[node.ID]; found {
			return nil, nil, invalid
		}
		switch node.Kind {
		case "analyse", "summarize", "verify":
		case "human":
			if human != "" || len(node.DependsOn) == 0 {
				return nil, nil, invalid
			}
			human = node.ID
		default:
			return nil, nil, invalid
		}
		node.DependsOn = slices.Clone(node.DependsOn)
		slices.Sort(node.DependsOn)
		byID[node.ID] = node
	}
	if human == "" {
		return nil, nil, invalid
	}
	next := make(map[string][]string, len(nodes))
	indegree := make(map[string]int, len(nodes))
	for _, node := range byID {
		indegree[node.ID] = len(node.DependsOn)
		for index, prior := range node.DependsOn {
			if _, known := byID[prior]; !known || prior == human || prior == node.ID ||
				index > 0 && prior == node.DependsOn[index-1] {
				return nil, nil, invalid
			}
			next[prior] = append(next[prior], node.ID)
		}
	}
	for id := range byID {
		if id != human && len(next[id]) == 0 {
			return nil, nil, invalid
		}
	}
	ordered := make([]BuilderNode, 0, len(nodes))
	var waves [][]string
	for len(indegree) > 0 {
		var ready []string
		for id, count := range indegree {
			if count == 0 {
				ready = append(ready, id)
			}
		}
		if len(ready) == 0 {
			return nil, nil, invalid
		}
		slices.Sort(ready)
		waves = append(waves, ready)
		for _, id := range ready {
			ordered = append(ordered, byID[id])
			delete(indegree, id)
			for _, target := range next[id] {
				indegree[target]--
			}
		}
	}
	return ordered, waves, nil
}

// validBuilderText 不允许无意义、超量或识别到凭据的描述。
func validBuilderText(value string) bool {
	return len(value) > 0 && len(value) <= BuilderNodeTextLimit && utf8.ValidString(value) &&
		!strings.ContainsFunc(value, unicode.IsControl) && string(contract.Redact([]byte(value))) == value
}
