// [INPUT]: 专属新模式原 Run 提议、已消费的预授事实及来源摘要。
// [OUTPUT]: 独立审批事件与严格来源/原 Ask 形状校验；不认证用户，不授予执行。
// [POS]: 新事件只允许专属 schema7 创建媒体，历史 approval_granted 不变。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

const (
	BoundedApprovalSourceV1       = "bounded-user-grant"
	BoundedApprovalPolicyRuleV1   = "approved_bounded_once"
	BoundedApprovalRunMediaV1     = "application/vnd.cairn.task-parallel-decision-through-review-bounded-run-v3+json"
	BoundedApprovalProgramMediaV1 = "application/vnd.cairn.task-parallel-decision-through-review-bounded-program-v3+json"
)

// BoundedApprovalGrantedPayloadV1 只记录原已消费预授权及真实工作流/Run 锚点。
type BoundedApprovalGrantedPayloadV1 struct {
	AuthorizationSource       string    `json:"authorization_source"`
	UserDecisionID            string    `json:"user_decision_id"`
	UserDecisionProofSHA256   string    `json:"user_decision_proof_sha256"`
	ConsentReviewDigest       string    `json:"consent_review_digest"`
	GrantDigest               string    `json:"grant_digest"`
	WorkflowID                string    `json:"workflow_id"`
	ExecutionDigest           string    `json:"execution_digest"`
	HostLaunchSHA256          string    `json:"host_launch_sha256"`
	ClaimEventHash            string    `json:"claim_event_hash"`
	ApprovalScopeDigest       string    `json:"approval_scope_digest"`
	WorkflowAskEventHash      string    `json:"workflow_ask_event_hash"`
	WorkflowApprovalEventHash string    `json:"workflow_approval_event_hash"`
	GrantConsumeEventHash     string    `json:"grant_consume_event_hash"`
	Fingerprint               string    `json:"fingerprint"`
	ArgumentsSHA256           string    `json:"arguments_sha256"`
	ConfigFingerprint         string    `json:"config_fingerprint"`
	WorkspaceObservation      string    `json:"workspace_observation"`
	RunAskEventHash           string    `json:"run_ask_event_hash"`
	ToolName                  string    `json:"tool_name"`
	VerificationID            string    `json:"verification_id"`
	PlanSHA256                string    `json:"plan_sha256"`
	SlotIndex                 int       `json:"slot_index"`
	WorkflowApprovalSequence  uint64    `json:"workflow_approval_sequence"`
	GrantConsumeSequence      uint64    `json:"grant_consume_sequence"`
	RunAskSequence            uint64    `json:"run_ask_sequence"`
	ArgumentsBytes            int64     `json:"arguments_bytes"`
	CommandIndex              int       `json:"command_index"`
	StoreDevice               uint64    `json:"store_device"`
	StoreInode                uint64    `json:"store_inode"`
	GrantExpiresAt            time.Time `json:"grant_expires_at"`
}

func boundedApprovalBareV1(v string) bool {
	b, e := hex.DecodeString(v)
	return e == nil && len(b) == 32 && hex.EncodeToString(b) == v && v != GenesisHash
}
func boundedApprovalDigestV1(v string) bool {
	s, ok := strings.CutPrefix(v, "sha256:")
	return ok && boundedApprovalBareV1(s)
}
func boundedApprovalIdentifierV1(v, prefix string) bool {
	s, ok := strings.CutPrefix(v, prefix)
	if !ok || len(s) == 0 || len(v) > 128 {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-') {
			return false
		}
	}
	return true
}

// BoundedApprovalArgumentsV1 返回专属固定的两个参数原字节；不授权、不执行。
func BoundedApprovalArgumentsV1(slot int) []byte {
	switch slot {
	case 1:
		return []byte(`{"content":"fixture-result\n","expected_sha256":"absent","mode":"create","path":"answer.txt"}`)
	case 2:
		return []byte(`{"argv":["/usr/bin/grep","-x","fixture-result","answer.txt"],"cwd":".","env":null,"max_output_bytes":1024,"timeout_ms":1000}`)
	}
	return nil
}
func (p BoundedApprovalGrantedPayloadV1) Validate() error {
	s, ok := strings.CutPrefix(p.WorkflowID, "wf_task_parallel_v2_decision_through_review_bounded_v3_")
	if p.AuthorizationSource != BoundedApprovalSourceV1 || !boundedApprovalIdentifierV1(p.UserDecisionID, "consent_") || !ok || !boundedApprovalBareV1(s) ||
		p.RunAskSequence == 0 || p.ArgumentsBytes <= 0 || p.ArgumentsBytes > 8192 || p.CommandIndex != 0 || p.StoreDevice == 0 || p.StoreInode == 0 || p.GrantExpiresAt.IsZero() || p.GrantExpiresAt.Location() != time.UTC {
		return errors.New("invalid bounded approval source")
	}
	for _, v := range []string{p.UserDecisionProofSHA256, p.ConsentReviewDigest, p.GrantDigest, p.ExecutionDigest, p.HostLaunchSHA256, p.ApprovalScopeDigest, p.Fingerprint, p.ArgumentsSHA256, p.ConfigFingerprint, p.WorkspaceObservation} {
		if !boundedApprovalDigestV1(v) {
			return errors.New("invalid bounded approval digest")
		}
	}
	for _, v := range []string{p.ClaimEventHash, p.WorkflowAskEventHash, p.WorkflowApprovalEventHash, p.GrantConsumeEventHash, p.RunAskEventHash} {
		if !boundedApprovalBareV1(v) {
			return errors.New("invalid bounded approval event anchor")
		}
	}
	args := BoundedApprovalArgumentsV1(p.SlotIndex)
	h := sha256.Sum256(args)
	if len(args) == 0 || p.ArgumentsBytes != int64(len(args)) || p.ArgumentsSHA256 != "sha256:"+hex.EncodeToString(h[:]) {
		return errors.New("bounded approval arguments outside fixed scope")
	}
	if p.WorkflowAskEventHash == p.WorkflowApprovalEventHash {
		return errors.New("bounded approval must follow its Ask")
	}
	switch p.SlotIndex {
	case 1:
		if p.ToolName != "apply_patch" || p.WorkflowApprovalSequence != 16 || p.GrantConsumeSequence != 1 || p.VerificationID != "" || p.PlanSHA256 != "" {
			return errors.New("invalid bounded Writer approval")
		}
	case 2:
		if p.ToolName != "exec_command" || p.WorkflowApprovalSequence != 22 || p.GrantConsumeSequence != 2 || !boundedApprovalIdentifierV1(p.VerificationID, "verify_") || !boundedApprovalDigestV1(p.PlanSHA256) {
			return errors.New("invalid bounded Program approval")
		}
	default:
		return errors.New("invalid bounded approval slot")
	}
	return nil
}

// BoundedApprovalCreatedMediaV1 仅识别专属创建事件的精确任务制品媒体。
// 媒体本身不认证实际工作流所有权。
func BoundedApprovalCreatedMediaV1(e Event) string {
	if e.Type != EventRunCreated || e.Seq != 1 {
		return ""
	}
	var p struct {
		TaskRef *struct {
			MediaType string `json:"media_type"`
		} `json:"task_ref"`
	}
	if json.Unmarshal(e.Payload, &p) != nil || p.TaskRef == nil {
		return ""
	}
	switch p.TaskRef.MediaType {
	case BoundedApprovalRunMediaV1, BoundedApprovalProgramMediaV1:
		return p.TaskRef.MediaType
	}
	return ""
}

type boundedApprovalProposalV1 struct {
	tool, argsHash, verificationID, planSHA string
	argsBytes                               int64
	commandIndex                            int
}

func boundedApprovalProposalFromEventV1(e Event) boundedApprovalProposalV1 {
	var out boundedApprovalProposalV1
	var p struct {
		ToolName       string          `json:"tool_name"`
		Arguments      json.RawMessage `json:"arguments"`
		VerificationID string          `json:"verification_id"`
		PlanRef        *struct {
			SHA256 string `json:"sha256"`
		} `json:"plan_ref"`
		CommandIndex int `json:"command_index"`
	}
	if json.Unmarshal(e.Payload, &p) != nil || len(p.Arguments) == 0 {
		return out
	}
	out.tool = p.ToolName
	out.argsBytes = int64(len(p.Arguments))
	digest := sha256.Sum256(p.Arguments)
	out.argsHash = "sha256:" + hex.EncodeToString(digest[:])
	if e.Type == EventVerificationCommandProposed {
		out.tool = "exec_command"
		out.verificationID = p.VerificationID
		out.commandIndex = p.CommandIndex
		if p.PlanRef != nil {
			out.planSHA = p.PlanRef.SHA256
		}
	}
	return out
}
