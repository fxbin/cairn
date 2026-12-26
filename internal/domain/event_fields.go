// [INPUT]: 事件原始载荷、字段表和版本。
// [OUTPUT]: JSON 归一化、字段形状及复用校验。
// [POS]: 不改变哈希编码或解释运行状态。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package domain

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

// normalizePayload 补齐版本字段并将事件 payload 规整为受限 JSON 对象。
func normalizePayload(eventType EventType, raw json.RawMessage) (json.RawMessage, error) {
	object := make(map[string]json.RawMessage)
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) != 0 && !bytes.Equal(trimmed, []byte("null")) {
		if err := json.Unmarshal(trimmed, &object); err != nil {
			return nil, fmt.Errorf("event payload must be an object: %w", err)
		}
		if object == nil {
			return nil, fmt.Errorf("event payload must be an object")
		}
	}
	if _, exists := object["payload_version"]; !exists {
		object["payload_version"] = json.RawMessage("1")
	}
	encoded, err := json.Marshal(object)
	if err != nil {
		return nil, fmt.Errorf("encode event payload: %w", err)
	}
	if _, _, err := validatePayloadShape(eventType, encoded); err != nil {
		return nil, err
	}
	return encoded, nil
}

// validatePayload 拒绝未知事件种类、版本不符、schema 外字段或类型与语义
// 不合法的 payload。信封版本策略为单一 SchemaVersion + 可选字段演进
// （ADR-0007），不按 payload_version 分叉实现。
func validatePayload(eventType EventType, raw json.RawMessage) error {
	object, _, err := validatePayloadShape(eventType, raw)
	if err != nil {
		return err
	}
	return validatePayloadSemantics(eventType, raw, object)
}

// validatePayloadShape 校验事件种类、版本与封闭字段集合；NewEvent 只执行此层，
// 完整强类型语义由 ValidateDraft 与 VerifyChain 在写入前和回放前分别验证。
func validatePayloadShape(eventType EventType, raw json.RawMessage) (map[string]json.RawMessage, uint32, error) {
	allowed, known := payloadSchemas[eventType]
	if !known {
		return nil, 0, fmt.Errorf("unknown event type %q", eventType)
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(raw, &object); err != nil || object == nil {
		if err == nil {
			err = fmt.Errorf("payload must be an object")
		}
		return nil, 0, fmt.Errorf("decode payload: %w", err)
	}
	var version uint32
	value, present := object["payload_version"]
	// 与 VerifyChain 一致：接受当前及更旧 payload 版本，只拒绝未来版本；写入
	// 路径经 normalizePayload 固定补齐当前版本，旧版本只会出现在历史日志中。
	if !present || json.Unmarshal(value, &version) != nil || version < 1 || version > SchemaVersion {
		return nil, 0, fmt.Errorf("unsupported or missing payload_version")
	}
	for field := range object {
		if _, allowed := allowed[field]; !allowed {
			return nil, 0, fmt.Errorf("unknown field %q for %s", field, eventType)
		}
	}
	return object, version, nil
}

// requirePayloadFields 校验当前版本必须显式出现的字段，避免零值掩盖缺失字段。
func requirePayloadFields(eventType EventType, object map[string]json.RawMessage, fields ...string) error {
	for _, field := range fields {
		if _, exists := object[field]; !exists {
			return fmt.Errorf("%s requires field %q", eventType, field)
		}
	}
	return nil
}

// requireAnyPayloadField 校验一组兼容字段中至少有一个被显式记录。
func requireAnyPayloadField(eventType EventType, object map[string]json.RawMessage, fields ...string) error {
	for _, field := range fields {
		if _, exists := object[field]; exists {
			return nil
		}
	}
	return fmt.Errorf("%s requires at least one semantic field", eventType)
}

// validateRequiredPayloadString 解码必填字符串，并按字段语义决定是否允许空值。
func validateRequiredPayloadString(eventType EventType, object map[string]json.RawMessage, field string, allowEmpty bool) (string, error) {
	value, err := validateOptionalPayloadString(eventType, object, field, allowEmpty)
	if err != nil {
		return "", err
	}
	if value == nil {
		return "", fmt.Errorf("%s requires field %q", eventType, field)
	}
	return *value, nil
}

// validateOptionalPayloadString 校验可选字符串的 JSON 类型与空值约束。
func validateOptionalPayloadString(eventType EventType, object map[string]json.RawMessage, field string, allowEmpty bool) (*string, error) {
	raw, exists := object[field]
	if !exists {
		return nil, nil
	}
	var value *string
	if err := json.Unmarshal(raw, &value); err != nil || value == nil {
		if err == nil {
			err = fmt.Errorf("value must be a string")
		}
		return nil, fmt.Errorf("%s field %q: %w", eventType, field, err)
	}
	if !allowEmpty && strings.TrimSpace(*value) == "" {
		return nil, fmt.Errorf("%s field %q must not be empty", eventType, field)
	}
	return value, nil
}

// validateOptionalPayloadBool 校验可选布尔字段，显式 null 不视为缺省。
func validateOptionalPayloadBool(eventType EventType, object map[string]json.RawMessage, field string) (*bool, error) {
	raw, exists := object[field]
	if !exists {
		return nil, nil
	}
	var value *bool
	if err := json.Unmarshal(raw, &value); err != nil || value == nil {
		if err == nil {
			err = fmt.Errorf("value must be a boolean")
		}
		return nil, fmt.Errorf("%s field %q: %w", eventType, field, err)
	}
	return value, nil
}

// validateRequiredPayloadInteger 校验必填整数及其最小允许值。
func validateRequiredPayloadInteger(eventType EventType, object map[string]json.RawMessage, field string, minimum int64) (int64, error) {
	value, err := validateOptionalPayloadInteger(eventType, object, field, minimum)
	if err != nil {
		return 0, err
	}
	if value == nil {
		return 0, fmt.Errorf("%s requires field %q", eventType, field)
	}
	return *value, nil
}

// validateOptionalPayloadInteger 校验可选整数及其最小允许值。
func validateOptionalPayloadInteger(eventType EventType, object map[string]json.RawMessage, field string, minimum int64) (*int64, error) {
	raw, exists := object[field]
	if !exists {
		return nil, nil
	}
	var value *int64
	if err := json.Unmarshal(raw, &value); err != nil || value == nil {
		if err == nil {
			err = fmt.Errorf("value must be an integer")
		}
		return nil, fmt.Errorf("%s field %q: %w", eventType, field, err)
	}
	if *value < minimum {
		return nil, fmt.Errorf("%s field %q must be at least %d", eventType, field, minimum)
	}
	return value, nil
}

// validateRequiredPayloadObject 校验必填字段为非 null JSON 对象。
func validateRequiredPayloadObject(eventType EventType, object map[string]json.RawMessage, field string) error {
	if _, exists := object[field]; !exists {
		return fmt.Errorf("%s requires field %q", eventType, field)
	}
	return validateOptionalPayloadObject(eventType, object, field)
}

// validateOptionalPayloadObject 校验可选字段一旦出现就必须是非 null JSON 对象。
func validateOptionalPayloadObject(eventType EventType, object map[string]json.RawMessage, field string) error {
	raw, exists := object[field]
	if !exists {
		return nil
	}
	var value map[string]json.RawMessage
	if err := json.Unmarshal(raw, &value); err != nil || value == nil {
		if err == nil {
			err = fmt.Errorf("value must be an object")
		}
		return fmt.Errorf("%s field %q: %w", eventType, field, err)
	}
	if digestRaw, exists := value["sha256"]; exists {
		var digest string
		if err := json.Unmarshal(digestRaw, &digest); err != nil {
			return fmt.Errorf("%s field %q sha256 must be a string", eventType, field)
		}
		if err := validateDigest(digest); err != nil {
			return fmt.Errorf("%s field %q: %w", eventType, field, err)
		}
	}
	return nil
}

// validateRequiredPayloadDigest 校验必填摘要字段的字符串类型与摘要格式。
func validateRequiredPayloadDigest(eventType EventType, object map[string]json.RawMessage, field string) error {
	value, err := validateRequiredPayloadString(eventType, object, field, false)
	if err != nil {
		return err
	}
	if err := validateDigest(value); err != nil {
		return fmt.Errorf("%s field %q: %w", eventType, field, err)
	}
	return nil
}

// validateOptionalPayloadDigestField 校验 map 中可选摘要字段，显式 null 非法。
func validateOptionalPayloadDigestField(eventType EventType, object map[string]json.RawMessage, field string) error {
	value, err := validateOptionalPayloadString(eventType, object, field, false)
	if err != nil || value == nil {
		return err
	}
	if err := validateDigest(*value); err != nil {
		return fmt.Errorf("%s field %q: %w", eventType, field, err)
	}
	return nil
}

// validateOptionalPayloadDigest 校验可选摘要字段；字段缺失兼容旧事件，出现时
// 必须是带 sha256 域前缀且不含空白或控制字符的字符串。
func validateOptionalPayloadDigest(eventType EventType, field string, value *string) error {
	if value == nil {
		return nil
	}
	if err := validateDigest(*value); err != nil {
		return fmt.Errorf("%s field %q: %w", eventType, field, err)
	}
	return nil
}

// validateOptionalBudgetDimension 校验预算维度的封闭枚举。
func validateOptionalBudgetDimension(eventType EventType, object map[string]json.RawMessage) error {
	value, err := validateOptionalPayloadString(eventType, object, "budget_dimension", false)
	if err != nil || value == nil {
		return err
	}
	if !oneOf(*value, "turns", "input_tokens", "output_tokens", "cost_usd", "tool_calls", "wall_time", BudgetWorkflowModelRequests) {
		return fmt.Errorf("%s has invalid budget_dimension %q", eventType, *value)
	}
	return nil
}

// validateRawJSONObject 校验原始 JSON 为非 null 对象。
func validateRawJSONObject(raw json.RawMessage) error {
	var object map[string]json.RawMessage
	if len(raw) == 0 {
		return fmt.Errorf("value must be an object")
	}
	if err := json.Unmarshal(raw, &object); err != nil || object == nil {
		if err == nil {
			err = fmt.Errorf("value must be an object")
		}
		return err
	}
	return nil
}

// validateModelUsage 校验模型 token 计数类型、非负性与汇总一致性。
func validateModelUsage(eventType EventType, raw json.RawMessage) error {
	var object map[string]json.RawMessage
	if err := json.Unmarshal(raw, &object); err != nil || object == nil {
		if err == nil {
			err = fmt.Errorf("value must be an object")
		}
		return fmt.Errorf("%s field %q: %w", eventType, "usage", err)
	}
	values := make(map[string]int64, 3)
	for _, field := range []string{"prompt_tokens", "completion_tokens", "total_tokens"} {
		value, err := validateOptionalPayloadInteger(eventType, object, field, 0)
		if err != nil {
			return fmt.Errorf("%s usage: %w", eventType, err)
		}
		if value != nil {
			values[field] = *value
		}
	}
	for field := range object {
		if !oneOf(field, "prompt_tokens", "completion_tokens", "total_tokens") {
			return fmt.Errorf("%s usage has unknown field %q", eventType, field)
		}
	}
	if total, exists := values["total_tokens"]; exists && total != 0 && total != values["prompt_tokens"]+values["completion_tokens"] {
		return fmt.Errorf("%s usage total_tokens must equal prompt_tokens plus completion_tokens", eventType)
	}
	return nil
}

// validateOperationTerminalPayload 校验操作终态的工具名、结果、制品引用与耗时。
func validateOperationTerminalPayload(eventType EventType, object map[string]json.RawMessage) (*bool, error) {
	if _, err := validateRequiredPayloadString(eventType, object, "tool_name", false); err != nil {
		return nil, err
	}
	var resultOK *bool
	if raw, exists := object["result"]; exists {
		var result map[string]json.RawMessage
		if err := json.Unmarshal(raw, &result); err != nil || result == nil {
			if err == nil {
				err = fmt.Errorf("value must be an object")
			}
			return nil, fmt.Errorf("%s field %q: %w", eventType, "result", err)
		}
		ok, err := validateToolResultObject(eventType, result)
		if err != nil {
			return nil, fmt.Errorf("%s field %q: %w", eventType, "result", err)
		}
		resultOK = &ok
	}
	if err := validateOptionalPayloadObject(eventType, object, "result_ref"); err != nil {
		return nil, err
	}
	if _, err := validateOptionalPayloadString(eventType, object, "result_storage_error", false); err != nil {
		return nil, err
	}
	if _, err := validateOptionalPayloadInteger(eventType, object, "duration_ms", 0); err != nil {
		return nil, err
	}
	return resultOK, nil
}

// validateToolResultObject 校验工具结果的稳定字段，同时允许历史最小结果仅含 ok。
func validateToolResultObject(eventType EventType, object map[string]json.RawMessage) (bool, error) {
	ok, err := validateOptionalPayloadBool(eventType, object, "ok")
	if err != nil {
		return false, err
	}
	if ok == nil {
		return false, fmt.Errorf("%s requires boolean field %q", eventType, "ok")
	}
	if _, err := validateOptionalPayloadString(eventType, object, "code", true); err != nil {
		return false, err
	}
	if _, err := validateOptionalPayloadString(eventType, object, "preview", true); err != nil {
		return false, err
	}
	if _, err := validateOptionalPayloadBool(eventType, object, "truncated"); err != nil {
		return false, err
	}
	if _, err := validateOptionalPayloadInteger(eventType, object, "bytes", 0); err != nil {
		return false, err
	}
	if err := validateOptionalPayloadDigestField(eventType, object, "sha256"); err != nil {
		return false, err
	}
	for field := range object {
		if field == "payload_version" && eventType == EventToolResultAppended {
			continue
		}
		if !oneOf(field, "ok", "code", "data", "preview", "truncated", "bytes", "sha256", "result_ref", "is_error") {
			return false, fmt.Errorf("%s tool result has unknown field %q", eventType, field)
		}
	}
	return *ok, nil
}

// validateSessionForkSource 校验 run_created 的可选 fork_source 锚点：字段
// 一旦出现必须完整，绑定来源 run、工作区身份与事件边界摘要；与 prev_run_id
// 的互斥在调用方已判定。
func validateSessionForkSource(eventType EventType, object map[string]json.RawMessage, source *SessionForkSource) error {
	if _, exists := object["fork_source"]; !exists {
		return nil
	}
	if source == nil {
		return fmt.Errorf("%s fork_source must be an object", eventType)
	}
	if strings.TrimSpace(string(source.RunID)) == "" {
		return fmt.Errorf("%s fork_source run_id must not be empty", eventType)
	}
	if err := validateDigest(source.WorkspaceHash); err != nil {
		return fmt.Errorf("%s fork_source workspace_hash: %w", eventType, err)
	}
	if source.LastSeq == 0 {
		return fmt.Errorf("%s fork_source last_seq must be positive", eventType)
	}
	if err := validateDigest(source.LastEventHash); err != nil {
		return fmt.Errorf("%s fork_source last_event_hash: %w", eventType, err)
	}
	return nil
}

// validateDigest 接受正式十六进制摘要及历史测试/迁移使用的短安全占位值。
func validateDigest(value string) error {
	const prefix = "sha256:"
	if !strings.HasPrefix(value, prefix) || len(value) == len(prefix) {
		return fmt.Errorf("must be a non-empty sha256 digest")
	}
	for _, character := range value[len(prefix):] {
		if (character >= 'a' && character <= 'z') ||
			(character >= 'A' && character <= 'Z') ||
			(character >= '0' && character <= '9') ||
			character == '-' || character == '_' || character == '.' {
			continue
		}
		return fmt.Errorf("must be a non-empty sha256 digest")
	}
	return nil
}

// oneOf 报告值是否属于封闭枚举。
func oneOf(value string, allowed ...string) bool {
	for _, candidate := range allowed {
		if value == candidate {
			return true
		}
	}
	return false
}
