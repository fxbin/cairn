// [INPUT]: 构建身份、会话来源与运行事件字段。
// [OUTPUT]: 构建指纹及创建、验证、压缩和终态载荷。
// [POS]: 保留既有 JSON 字段顺序与历史兼容。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
)

// BuildIdentity 描述实际启动 Run 的二进制身份；它仅保存修订、三态 dirty 状态
// （unknown/true/false）、明确的 plain/otelc flavor、可选观测工具链事实与这些
// 事实的确定性摘要，不承诺可选探针或构建标签存在。OtelcVersion 与
// InstrumentationDigest 仅在 otelc flavor 下非空，旧事件缺省合法。
type BuildIdentity struct {
	Revision    string `json:"revision"`
	Dirty       string `json:"dirty"`
	Flavor      string `json:"flavor"`
	Fingerprint string `json:"fingerprint"`
	// 可选观测工具链事实：otelc 构建注入的工具链版本与插桩集合摘要；
	// plain 构建恒为空且必须为空，防止构建身份证据自相矛盾。
	OtelcVersion          string `json:"otelc_version,omitempty"`
	InstrumentationDigest string `json:"instrumentation_digest,omitempty"`
}

// buildIdentityFingerprintPrefix 是构建身份摘要的版本化域前缀。
const buildIdentityFingerprintPrefix = "cairn-build-identity-v1"

// ComputeFingerprint 为身份事实计算稳定的版本化摘要：覆盖可公开的修订、
// dirty、flavor 与可选工具链事实，不读取环境变量、配置或任何凭据；可选字段
// 缺省不进入编码，plain 身份摘要与历史二进制逐字节一致。派生方在装配时把
// 结果写回 Fingerprint 字段。方法名刻意区别于同名字段。
func (identity BuildIdentity) ComputeFingerprint() string {
	view := struct {
		Revision              string `json:"revision"`
		Dirty                 string `json:"dirty"`
		Flavor                string `json:"flavor"`
		OtelcVersion          string `json:"otelc_version,omitempty"`
		InstrumentationDigest string `json:"instrumentation_digest,omitempty"`
	}{Revision: identity.Revision, Dirty: identity.Dirty, Flavor: identity.Flavor,
		OtelcVersion: identity.OtelcVersion, InstrumentationDigest: identity.InstrumentationDigest}
	encoded, err := json.Marshal(view)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(append([]byte(buildIdentityFingerprintPrefix+"\x00"), encoded...))
	return "sha256:" + hex.EncodeToString(sum[:])
}

// Validate 拒绝无法解释为当前二进制形态或摘要不自洽的新增 Run 身份；nil 是
// 旧 run 的合法兼容形式。Revision 可以为空、dirty 必须明确为
// unknown/true/false；工具链事实只在 otelc flavor 下允许出现，且 otelc 必须
// 同时携带版本与插桩摘要。Fingerprint 必须由其余身份事实确定性复算得到。
func (identity *BuildIdentity) Validate() error {
	if identity == nil {
		return nil
	}
	if identity.Flavor != "plain" && identity.Flavor != "otelc" {
		return fmt.Errorf("run build flavor %q is unsupported", identity.Flavor)
	}
	if identity.Dirty != "unknown" && identity.Dirty != "true" && identity.Dirty != "false" {
		return fmt.Errorf("run build dirty status %q is invalid", identity.Dirty)
	}
	if identity.Fingerprint == "" {
		return errors.New("run build fingerprint is required")
	}
	if identity.Flavor == "plain" && (identity.OtelcVersion != "" || identity.InstrumentationDigest != "") {
		return errors.New("plain build identity must not carry optional toolchain facts")
	}
	if identity.Flavor == "otelc" && (identity.OtelcVersion == "" || identity.InstrumentationDigest == "") {
		return errors.New("otelc build identity requires toolchain version and instrumentation digest")
	}
	if identity.Flavor == "otelc" {
		const digestPrefix = "sha256:"
		digest := identity.InstrumentationDigest
		if len(digest) != len(digestPrefix)+sha256.Size*2 || digest[:len(digestPrefix)] != digestPrefix {
			return errors.New("otelc instrumentation digest must be a sha256 digest")
		}
		if _, err := hex.DecodeString(digest[len(digestPrefix):]); err != nil {
			return errors.New("otelc instrumentation digest must be a sha256 digest")
		}
	}
	if expected := identity.ComputeFingerprint(); identity.Fingerprint != expected {
		return fmt.Errorf("run build fingerprint does not match identity facts: got %q want %q", identity.Fingerprint, expected)
	}
	return nil
}

// SessionForkSource 是跨会话分支根对历史终态 run 的来源锚点。它只允许出现在
// 新会话根运行的 run_created 上，与同 session 的 prev_run_id 互斥；锚点绑定
// 来源 run 标识、事件边界与工作区身份，创建前必须重新校验一致。
type SessionForkSource struct {
	// RunID 是被分支的历史终态 run。
	RunID RunID `json:"run_id"`
	// WorkspaceHash 是来源 run 的工作区身份摘要。
	WorkspaceHash string `json:"workspace_hash"`
	// LastSeq 是来源 run 末事件序号，界定事件边界。
	LastSeq uint64 `json:"last_seq"`
	// LastEventHash 是来源 run 末事件哈希链摘要，使用 sha256: 前缀规范形式。
	LastEventHash string `json:"last_event_hash"`
}

// RunCreatedPayload 是 run_created 事件的可回放业务字段。ConfigFingerprint 与
// Build 均为可选字段，使旧 Run 在升级后仍可完整回放。
type RunCreatedPayload struct {
	Task              string         `json:"task"`
	Workspace         string         `json:"workspace"`
	ConfigFingerprint string         `json:"config_fingerprint,omitempty"`
	Build             *BuildIdentity `json:"build,omitempty"`
	// 会话链关系为可选字段（ADR-0018）：session 是 run 链的投影，旧事件
	// 无字段合法，replay 不引入新规则；prior_context_ref 指向前情卡制品，
	// resume 按其回放注入会话前情。
	SessionID       string          `json:"session_id,omitempty"`
	PrevRunID       RunID           `json:"prev_run_id,omitempty"`
	PriorContextRef json.RawMessage `json:"prior_context_ref,omitempty"`
	// ProjectInstructionsRef 绑定本次运行的 AGENTS.md 快照；缺省表示旧运行不加载文件规约。
	ProjectInstructionsRef json.RawMessage `json:"project_instructions_ref,omitempty"`
	// ForkSource 绑定新会话分支根指向的历史终态 run；与 PrevRunID 互斥，
	// 只允许出现在新 session 的根运行上。
	ForkSource *SessionForkSource `json:"fork_source,omitempty"`
	// ParentRunID 标记子运行的父运行身份；不改变会话续链或授权语义。
	ParentRunID RunID `json:"parent_run_id,omitempty"`
}

// TurnClosedPayload 表示一次推理轮次的关闭结果。
type TurnClosedPayload struct {
	Outcome             string `json:"outcome"`
	OperationSignature  string `json:"operation_signature,omitempty"`
	ProgressFingerprint string `json:"progress_fingerprint,omitempty"`
}

// AssistantMessagePayload 保存模型输出给用户的文本。
type AssistantMessagePayload struct {
	Text string `json:"text"`
}

// VerificationFinishedPayload 记录一次验证是否通过。V1.1 起携带可选的
// 标准级证据引用、写入时的变更序号与工作区观察；旧事件缺省合法。可选字段
// 的存在不代表可信，消费方仍须引用 plan_ref 与哈希链完整核对。
type VerificationFinishedPayload struct {
	VerificationID       string          `json:"verification_id,omitempty"`
	OK                   bool            `json:"ok"`
	ResultFingerprint    string          `json:"result_fingerprint,omitempty"`
	EvidenceRef          json.RawMessage `json:"evidence_ref,omitempty"`
	VerifiedMutationSeq  *uint64         `json:"verified_mutation_seq,omitempty"`
	WorkspaceObservation string          `json:"workspace_observation,omitempty"`
}

// ContextCompactedPayload 保存一次可重放的对话检查点及其压缩范围。V1.3 起
// 追加可选证据字段（ADR-0007）：摘要格式版本、触发原因、估算器身份、最近
// 实际 Provider 输入计数、被替代与被完整保留的 turn 清单；旧事件缺省合法。
// retained_turn_ids 不带 omitempty——v1 摘要格式不保留任何完整轮次，该空
// 清单是显式设计事实，必须随新事件写入。
type ContextCompactedPayload struct {
	ThroughSeq               uint64   `json:"through_seq"`
	Summary                  string   `json:"summary"`
	EstimatedTokensBefore    int      `json:"estimated_units_before"`
	EstimatedTokensAfter     int      `json:"estimated_units_after"`
	Strategy                 string   `json:"strategy"`
	SummaryVersion           int      `json:"summary_version,omitempty"`
	Trigger                  string   `json:"trigger,omitempty"`
	UnitsSource              string   `json:"units_source,omitempty"`
	LastProviderPromptTokens int64    `json:"last_provider_prompt_tokens,omitempty"`
	CompactedTurnIDs         []string `json:"compacted_turn_ids,omitempty"`
	RetainedTurnIDs          []string `json:"retained_turn_ids"`
	RequestSeq               uint64   `json:"request_seq,omitempty"`
}

// RunCompletedPayload 保存已完成运行的最终回复。
type RunCompletedPayload struct {
	FinalResponse string `json:"final_response"`
}
