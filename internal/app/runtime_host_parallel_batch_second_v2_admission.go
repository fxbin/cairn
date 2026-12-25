// [INPUT]: 明确 B 首次入场的声明锚点、两份固定配置及原定义/批/来源/材料原字节。
// [OUTPUT]: 仅纯声明一致性审阅；不证明真实准备、历史接受或执行权限。
// [POS]: 旧 A/V2 路径不变；未来锁内须核真实 B binding、原来源及专属 identity。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"encoding/hex"
	"math"
	"strings"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/contract"
)

// RuntimeHostParallelBatchSecondV2AdmissionPins 是未来 B 专属入场的明确声明，不代表与真实 Task 绑定。
type RuntimeHostParallelBatchSecondV2AdmissionPins struct {
	TaskID                   TaskID
	PreparedRevision         uint64
	WorkflowID               workflow.ID
	DefinitionRevision       uint64
	BatchPlanDomainDigest    string
	BatchPlanSHA256          string
	TargetPinDigest          string
	SourceReceiptSHA256      string
	SourceReviewDomainDigest string
	MaterialSHA256           string
	MaterialDomainDigest     string
	AcceptedProofDigest      string
}

// RuntimeHostParallelBatchSecondV2OriginalBytes 只接收内存中的既有原字节；本层不访问路径，亦不构造来源正文。
type RuntimeHostParallelBatchSecondV2OriginalBytes struct {
	ConfigA, ConfigB, Definition, BatchPlan, SourceReceipt, Material []byte
}

// RuntimeHostParallelBatchSecondV2AdmissionReview 是可审阅的声明匹配结果；所有实际授权和持久绑定验证字段固定为 false。
type RuntimeHostParallelBatchSecondV2AdmissionReview struct {
	ReviewOnly               bool
	ExecutionAvailable       bool
	PreparedBindingVerified  bool
	WorkflowIdentityVerified bool
	ConfigFingerprints       [2]string
	SourceReceiptRef         contract.Ref
	MaterialRef              contract.Ref
	AcceptedProofDigest      string
}

// runtimeHostBatchSecondV2LexicalID 仅识别新保留字面命名；完整派生由工作流领域统一核验。
func runtimeHostBatchSecondV2LexicalID(id workflow.ID) bool {
	raw, ok := strings.CutPrefix(string(id), workflow.TaskParallelBatchSecondWorkflowIDPrefixV2)
	b, err := hex.DecodeString(raw)
	return ok && err == nil && len(b) == 32 && hex.EncodeToString(b) == raw && strings.Trim(raw, "0") != ""
}

// CheckRuntimeHostParallelBatchSecondV2Pins 在任何外部读取前拒绝旧模式和缺少的独立来源声明。
func CheckRuntimeHostParallelBatchSecondV2Pins(p RuntimeHostParallelBatchSecondV2AdmissionPins) error {
	if p.PreparedRevision != 2 || p.DefinitionRevision == 0 || p.DefinitionRevision > math.MaxInt64 || !strings.HasPrefix(string(p.TaskID), "task_") || len(p.TaskID) <= len("task_") || !workflow.DefinitionID(p.TaskID).Valid() || !runtimeHostBatchSecondV2LexicalID(p.WorkflowID) {
		return ErrTaskConflict
	}
	for _, d := range []string{p.BatchPlanDomainDigest, p.BatchPlanSHA256, p.TargetPinDigest, p.SourceReceiptSHA256, p.SourceReviewDomainDigest, p.MaterialSHA256, p.MaterialDomainDigest, p.AcceptedProofDigest} {
		if !runtimeHostParallelBatchDigestV1(d) {
			return ErrTaskConflict
		}
	}
	return nil
}

// runtimeHostBatchSecondV2Ref 仅从确切原字节计算候选引用，无持久化事实。
func runtimeHostBatchSecondV2Ref(raw []byte) contract.Ref {
	return contract.Ref{SHA256: taskParallelEvidenceDigestV2(raw), Bytes: int64(len(raw)), MediaType: "application/json"}
}

// ReviewRuntimeHostParallelBatchSecondV2Admission 仅核原定义/来源/材料声明与严格配置。
// 使用 schema4 的同一专属原制品校验和 WID 派生；仍未核真实 B 准备、A 历史、物理路径、Host 或准入。
func ReviewRuntimeHostParallelBatchSecondV2Admission(p RuntimeHostParallelBatchSecondV2AdmissionPins, input RuntimeHostParallelBatchSecondV2OriginalBytes) (RuntimeHostParallelBatchSecondV2AdmissionReview, error) {
	var empty RuntimeHostParallelBatchSecondV2AdmissionReview
	if err := CheckRuntimeHostParallelBatchSecondV2Pins(p); err != nil {
		return empty, err
	}
	if len(input.Definition) == 0 || len(input.Definition) > TaskPlannerCandidateMaxBytes || len(input.BatchPlan) > TaskPlannerCandidateMaxBytes || len(input.SourceReceipt) > goalParallelBatchPredecessorReceiptMaxV1 || len(input.Material) > goalParallelBatchPredecessorMaterialMaxV1 {
		return empty, ErrTaskConflict
	}
	planRef, sourceRef, materialRef := runtimeHostBatchSecondV2Ref(input.BatchPlan), runtimeHostBatchSecondV2Ref(input.SourceReceipt), runtimeHostBatchSecondV2Ref(input.Material)
	if planRef.SHA256 != p.BatchPlanSHA256 || sourceRef.SHA256 != p.SourceReceiptSHA256 || materialRef.SHA256 != p.MaterialSHA256 {
		return empty, ErrTaskConflict
	}
	var plan GoalParallelBatchPlanV1
	var receipt GoalParallelBatchPredecessorSourceReceiptV1
	// 仅为构造 typed identity 解码原闭合 wire；实际形状、摘要和跨引用规则全部由下方同一领域校验执行。
	if decodeGoalParallelBatchJSONV1(input.BatchPlan, &plan) != nil || len(plan.Items) != 2 || decodeGoalParallelBatchJSONV1(input.SourceReceipt, &receipt) != nil {
		return empty, ErrTaskConflict
	}
	b := plan.Items[1]
	if b.TaskID != p.TaskID || b.Plan.DefinitionRevision != p.DefinitionRevision || b.TargetPinDigest != p.TargetPinDigest {
		return empty, ErrTaskConflict
	}
	x := receipt.AcceptedA.Anchor
	source := workflow.TaskParallelBatchSecondSourceBindingV1{Version: receipt.Version, GoalTaskID: string(receipt.GoalTaskID), GoalRevision: receipt.GoalRevision,
		SourceTaskID: string(x.TaskID), SourceTaskRevision: x.TaskRevision, SourceWorkflowID: x.WorkflowID, SourceReceiptRef: sourceRef, SourceReviewDomainDigest: p.SourceReviewDomainDigest,
		AcceptedProofDigest: p.AcceptedProofDigest, MaterialRef: materialRef, MaterialDomainDigest: p.MaterialDomainDigest, Recipient: receipt.Recipient, RecipientPromptSHA256: receipt.RecipientPromptSHA256}
	identity := workflow.TaskParallelBatchSecondIdentityV2{WorkspaceHash: plan.WorkspaceHash, TaskID: string(p.TaskID), AuthorizedRevision: p.PreparedRevision - 1,
		BatchPlanRef: planRef, BatchPlanDomainDigest: p.BatchPlanDomainDigest, Ordinal: 2, ReviewedPlanDigest: b.Plan.Digest, Definition: b.Definition,
		ConfigFingerprint: b.ConfigFingerprint, TargetPinDigest: p.TargetPinDigest, RowCap: b.MaxModelRequests, TotalCap: plan.MaxModelRequests, Source: source}
	wid, err := workflow.TaskParallelBatchSecondWorkflowIDV2(identity)
	if err != nil || wid != p.WorkflowID {
		return empty, ErrTaskConflict
	}
	if err := workflow.ValidateTaskParallelBatchSecondPreparedArtifactsV2(identity, input.Definition, input.BatchPlan, input.SourceReceipt, input.Material); err != nil {
		return empty, ErrTaskConflict
	}
	var fps [2]string
	for i, raw := range [][]byte{input.ConfigA, input.ConfigB} {
		// A 配置只计算原冻结身份；B 直接解析自己的原始 argv/cwd，不替换为 A。
		cfg, err := config.LoadRuntimeHostParallelBatchFixtureJSONV1(raw, i+1)
		if err != nil {
			return empty, err
		}
		target, err := expectedGoalParallelBatchTargetPinV1(i+1, cfg)
		if err != nil || target != plan.Items[i].Target || cfg.Fingerprint() != plan.Items[i].ConfigFingerprint {
			return empty, ErrTaskConflict
		}
		fps[i] = cfg.Fingerprint()
	}
	return RuntimeHostParallelBatchSecondV2AdmissionReview{ReviewOnly: true, ConfigFingerprints: fps, SourceReceiptRef: sourceRef, MaterialRef: materialRef, AcceptedProofDigest: source.AcceptedProofDigest}, nil
}
