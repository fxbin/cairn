// [INPUT]: 冻结草案与调用方显式提供的每个根节点的有界文本。
// [OUTPUT]: 既有本地固定文本运算的绑定 JSON，不含审阅摘要或执行凭据。
// [POS]: 仅构造和编译检查，不运行节点，也不读写任何状态或制品。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package workflow

import (
	"encoding/json"
	"fmt"
)

// ConstructBuilderDataBindings 按同一固定操作合同为明确提供的根文本构造绑定。
func ConstructBuilderDataBindings(draft BuilderDraft, raw []byte) (json.RawMessage, error) {
	if len(draft.Nodes) < 2 || len(draft.Nodes) > builderNodeLimit {
		return nil, ErrConflict
	}
	nodes, _, err := normalizeBuilderGraph(draft.Nodes)
	if err != nil {
		return nil, err
	}
	texts, err := decodeBuilderRootTexts(raw)
	if err != nil {
		return nil, err
	}
	bad := fmt.Errorf("%w: provide one explicit text per supported data root", ErrConflict)
	data := struct {
		Bindings []BuilderDataBinding `json:"bindings"`
	}{Bindings: make([]BuilderDataBinding, 0, len(nodes)-1)}
	for _, node := range nodes {
		if node.Kind == "human" {
			continue
		}
		op := builderDataLocalOperation(node)
		if op == "" {
			return nil, bad
		}
		text, supplied := texts[node.ID]
		if supplied != (op == builderNormalize) {
			return nil, bad
		}
		delete(texts, node.ID)
		data.Bindings = append(data.Bindings, BuilderDataBinding{NodeID: node.ID, Operation: op, Text: text})
	}
	if len(texts) != 0 {
		return nil, bad
	}
	body, err := json.Marshal(data)
	// 预留 stdout 的一个换行；整行另存后必须仍能交给既有预览入口。
	if err != nil || len(body) >= builderDataLimit {
		return nil, fmt.Errorf("%w: generated data bindings exceed the 16 KiB JSON line limit", ErrConflict)
	}
	if _, err := CompileBuilderDataPlan(draft, body); err != nil {
		return nil, err
	}
	return body, nil
}

// decodeBuilderRootTexts 只接受显式字符串，空串与缺省/null 不等价。
func decodeBuilderRootTexts(raw []byte) (map[string]*string, error) {
	entries, err := decodeBuilderDataEntries(raw, "inputs")
	if err != nil {
		return nil, err
	}
	bad := fmt.Errorf("%w: each root input requires an exact unique node_id and a string text", ErrConflict)
	texts := make(map[string]*string, len(entries))
	for _, entry := range entries {
		var fields map[string]json.RawMessage
		var id string
		var text *string
		if json.Unmarshal(entry, &fields) != nil || len(fields) != 2 ||
			json.Unmarshal(fields["node_id"], &id) != nil || !validDefinitionID(id) ||
			json.Unmarshal(fields["text"], &text) != nil || text == nil {
			return nil, bad
		}
		if _, found := texts[id]; found {
			return nil, bad
		}
		texts[id] = text
	}
	return texts, nil
}
