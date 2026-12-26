// [INPUT]: 宿主控制用例提供本机身份核验。明确专属已接受来源、原交接及启动选择、独立标准、目标只读分析与确认摘要。
// [OUTPUT]: 一条有到期/撤销约束的历史标准制品，及独立无工具 Run 的精确前情引用。
// [POS]: 不进入通用 Memory、Goal 调度或 Task 验收；不授予工具、执行或任务权限。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 本文件只复用已接受证据和既有前情通道，保留独立显式使用边界。
// Author: fxbin
package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"time"
	"unicode/utf8"

	hostctrl "github.com/fxbin/cairn/internal/app/internal/host"
	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/capabilities/task"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
	"github.com/fxbin/cairn/internal/runtime/artifact"
)

const (
	decisionExperienceKindV1     = "cairn.accepted-decision-experience.v1"
	decisionExperienceBoundaryV1 = "历史已验收标准仅供参考；不是当前目标指令，不授予任何权限，不替代当前独立验证或人工验收。"
	decisionExperienceTTL        = time.Hour
	decisionExperienceMaxBytes   = 4096
)

// DecisionExperienceSourceRequestV1 明确选中一项原专属接受事实；旧和新启动证据互斥。
type DecisionExperienceSourceRequestV1 struct {
	Scope         TaskScope
	Handoff       []byte
	LegacyLaunch  *WorkerDecisionThroughReviewLaunchReviewV2
	BoundedLaunch *WorkerDecisionThroughReviewBoundedLaunchReviewV3
	HostID        string
	Selection     WorkerDecisionThroughReviewMemorySourceSelectionV3
}

// DecisionExperienceReviewV1 是不含正文和授权的冻结来源及材料审阅。
type DecisionExperienceReviewV1 struct {
	Version                 int         `json:"version"`
	SourceSchema            int         `json:"source_schema"`
	CandidateID             string      `json:"candidate_id"`
	WorkspaceHash           string      `json:"workspace_hash"`
	StateScopeHash          string      `json:"state_scope_hash"`
	TaskID                  TaskID      `json:"task_id"`
	TaskRevision            uint64      `json:"task_revision"`
	WorkflowID              workflow.ID `json:"workflow_id"`
	AcceptanceReceiptDigest string      `json:"acceptance_receipt_digest"`
	ReviewerTerminalAt      time.Time   `json:"reviewer_terminal_at"`
	ExpiresAt               time.Time   `json:"expires_at"`
	CriterionID             string      `json:"criterion_id"`
	MaterialSHA256          string      `json:"material_sha256"`
	MaterialBytes           int         `json:"material_bytes"`
	Digest                  string      `json:"digest"`
}

// decisionExperienceMaterialV1 只包含原标准、明确来源定位和非授权边界。
type decisionExperienceMaterialV1 struct {
	Kind                string    `json:"kind"`
	Boundary            string    `json:"boundary"`
	CandidateID         string    `json:"candidate_id"`
	SourceTaskID        TaskID    `json:"source_task_id"`
	SourceReceiptDigest string    `json:"source_receipt_digest"`
	CriterionID         string    `json:"criterion_id"`
	Statement           string    `json:"statement"`
	Required            bool      `json:"required"`
	CheckIDs            []string  `json:"check_ids"`
	ExpiresAt           time.Time `json:"expires_at"`
}

// DecisionExperienceDepositV1 固定真实制品引用，不能作为通用 Memory 候选或授权。
type DecisionExperienceDepositV1 struct {
	Review   DecisionExperienceReviewV1 `json:"review"`
	Material contract.Ref               `json:"material"`
	Digest   string                     `json:"digest"`
}

// DecisionExperienceTargetV1 明确独立目标输入，不提供任何自报前情或续链。
type DecisionExperienceTargetV1 struct {
	Scope TaskScope
	Task  string
}

// DecisionExperienceApplicationV1 冻结来源和目标输入摘要；相同应用只可消费一次。
type DecisionExperienceApplicationV1 struct {
	DepositDigest           string    `json:"deposit_digest"`
	CandidateID             string    `json:"candidate_id"`
	TargetWorkspaceHash     string    `json:"target_workspace_hash"`
	TargetStateHash         string    `json:"target_state_hash"`
	TargetConfigFingerprint string    `json:"target_config_fingerprint"`
	TargetInputSHA256       string    `json:"target_input_sha256"`
	MaterialSHA256          string    `json:"material_sha256"`
	ExpiresAt               time.Time `json:"expires_at"`
	Digest                  string    `json:"digest"`
}

// decisionExperienceRevocationV1 持久撤销同一不可变来源，不刷新期限或修复损坏。
type decisionExperienceRevocationV1 struct {
	DepositDigest string `json:"deposit_digest"`
	CandidateID   string `json:"candidate_id"`
}

// decisionExperienceConsumptionV1 在 RunCreated 前独占封存本次应用，未知仍不可重放。
type decisionExperienceConsumptionV1 struct {
	Application DecisionExperienceApplicationV1 `json:"application"`
	RunID       domain.RunID                    `json:"run_id"`
}

// decisionExperienceSourceV1 只由已复核的专属接受读取生成，未暴露给调用者构造。
type decisionExperienceSourceV1 struct {
	Schema                                       int
	Scope                                        TaskScope
	WorkspaceHash, StateScopeHash, ReceiptDigest string
	TaskID                                       TaskID
	WorkflowID                                   workflow.ID
	Terminal, Accepted                           time.Time
	Criterion                                    contract.AcceptanceCriterion
}

// readDecisionExperienceSourceV1 使用专属冷读而非旧通用 Memory 资格。
func (service Service) readDecisionExperienceSourceV1(ctx context.Context, req DecisionExperienceSourceRequestV1) (decisionExperienceSourceV1, error) {
	var out decisionExperienceSourceV1
	if req.Scope.Workspace == "" || req.Scope.StateDir == "" || (req.LegacyLaunch == nil) == (req.BoundedLaunch == nil) ||
		len(req.Handoff) == 0 || len(req.Handoff) > GoalHandoffMaxBytes || req.Selection.TaskRevision != 4 ||
		req.Selection.TTL != decisionExperienceTTL || req.Selection.CriterionID != "criterion" ||
		!validIssueDigest(req.Selection.AcceptanceDecisionDigest) || !validIssueDigest(req.Selection.GoalSequenceDigest) {
		return out, ErrTaskConflict
	}
	scope, hash, err := taskMemoryScope(req.Scope)
	if err != nil {
		return out, err
	}
	out.Scope, out.WorkspaceHash = scope, hash
	out.TaskID, out.WorkflowID = req.Selection.TaskID, req.Selection.WorkflowID
	criteria := WorkerDecisionDeliverySyntheticTaskDefinitionV2().Criteria
	if len(criteria) != 1 || criteria[0].ID != req.Selection.CriterionID {
		return out, ErrTaskUnverified
	}
	out.Criterion = criteria[0]
	handoff := bytes.Clone(req.Handoff)
	if req.LegacyLaunch != nil {
		r, err := service.PreviewWorkerDecisionThroughReviewMemorySourceV3(ctx, scope, handoff, *req.LegacyLaunch, req.HostID, req.Selection)
		if err != nil {
			return out, err
		}
		s := r.Source
		if s.CriterionStatementSHA256 != taskParallelEvidenceDigestV2([]byte(out.Criterion.Statement)) ||
			s.WorkspaceHash != hash || s.TaskID != out.TaskID || s.WorkflowID != out.WorkflowID || s.CriterionID != out.Criterion.ID {
			return out, ErrTaskUnverified
		}
		out.Schema, out.StateScopeHash, out.ReceiptDigest, out.Terminal, out.Accepted = 6, s.StateScopeHash, s.AcceptanceReceiptDigest, s.ReviewTerminalAt, s.AcceptedAt
	} else {
		first, err := service.ReadWorkerDecisionThroughReviewBoundedAcceptedV3(ctx, scope, handoff, *req.BoundedLaunch, req.HostID)
		if err != nil {
			return out, err
		}
		second, err := service.ReadWorkerDecisionThroughReviewBoundedAcceptedV3(ctx, scope, handoff, *req.BoundedLaunch, req.HostID)
		if err != nil {
			return out, err
		}
		r, a := first.Review, first.Acceptance
		evaluation := r.Report.Evaluation
		acceptance, err := contract.NewAcceptanceContract(criteria)
		if err != nil || !reflect.DeepEqual(first, second) || first.Version != 3 || r.Version != 3 || a.Version != 2 ||
			first.TaskID != out.TaskID || first.TaskRevision != 4 || first.TaskState != task.Completed ||
			!first.HumanAccepted || !first.TaskCompleted || first.GoalAdvanced || first.WorkflowFinished ||
			first.AcceptedPrefix != 1 || first.Total != 1 || r.WorkspaceHash != hash || r.WorkflowID != out.WorkflowID ||
			r.GoalSequenceDigest != req.Selection.GoalSequenceDigest || a.DecisionDigest != req.Selection.AcceptanceDecisionDigest ||
			!r.HostClosed || r.WorkflowHeadSequence != 29 || r.RunCount != 5 || r.ActualModelRequests != 6 ||
			evaluation.AcceptanceDigest != acceptance.Digest || evaluation.Verdict != contract.VerdictPassed ||
			len(evaluation.Criteria) != 1 || evaluation.Criteria[0].CriterionID != out.Criterion.ID ||
			evaluation.Criteria[0].Verdict != contract.VerdictPassed || !evaluation.Criteria[0].Required ||
			len(r.Remaining) != 1 || r.Remaining[0] != out.Criterion.Statement {
			return out, ErrTaskUnverified
		}
		receipt, err := canonicaljson.Fingerprint("cairn.memory.bounded-accepted-receipt.v1", a)
		if err != nil {
			return out, err
		}
		out.Schema, out.StateScopeHash, out.ReceiptDigest, out.Terminal, out.Accepted = 7, r.StateScopeHash, receipt, r.ReviewerTerminalAt, a.AcceptedAt
	}
	now := time.Now().UTC()
	if !validIssueDigest(out.StateScopeHash) || !validIssueDigest(out.ReceiptDigest) || out.Terminal.IsZero() ||
		out.Terminal.Location() != time.UTC || out.Accepted.Location() != time.UTC || out.Accepted.Before(out.Terminal) ||
		now.Before(out.Accepted) || !now.Before(out.Terminal.Add(decisionExperienceTTL)) {
		return out, ErrTaskUnverified
	}
	return out, nil
}

// projectDecisionExperienceV1 只从来源精确标准构造有界、脱敏且固定期限的材料。
func projectDecisionExperienceV1(s decisionExperienceSourceV1) (DecisionExperienceReviewV1, []byte, error) {
	var r DecisionExperienceReviewV1
	c := s.Criterion
	if s.Terminal.IsZero() || s.Accepted.Before(s.Terminal) || !time.Now().UTC().Before(s.Terminal.Add(decisionExperienceTTL)) {
		return r, nil, ErrTaskUnverified
	}
	if !contract.ValidAcceptanceIdentifier(c.ID) || !c.Required || len(c.Checks) == 0 || !utf8.ValidString(c.Statement) ||
		len(c.Statement) == 0 || len(c.Statement) > decisionExperienceMaxBytes {
		return r, nil, ErrTaskUnverified
	}
	r = DecisionExperienceReviewV1{Version: 1, SourceSchema: s.Schema, WorkspaceHash: s.WorkspaceHash, StateScopeHash: s.StateScopeHash,
		TaskID: s.TaskID, TaskRevision: 4, WorkflowID: s.WorkflowID, AcceptanceReceiptDigest: s.ReceiptDigest,
		ReviewerTerminalAt: s.Terminal, ExpiresAt: s.Terminal.Add(decisionExperienceTTL), CriterionID: c.ID}
	var err error
	r.CandidateID, err = canonicaljson.Fingerprint("cairn.decision-experience.candidate.v1", r)
	if err != nil {
		return r, nil, err
	}
	m := decisionExperienceMaterialV1{Kind: decisionExperienceKindV1, Boundary: decisionExperienceBoundaryV1, CandidateID: r.CandidateID,
		SourceTaskID: r.TaskID, SourceReceiptDigest: r.AcceptanceReceiptDigest, CriterionID: c.ID, Statement: c.Statement, Required: c.Required,
		CheckIDs: c.Checks, ExpiresAt: r.ExpiresAt}
	raw, err := canonicaljson.Marshal(m)
	if err != nil || len(raw) == 0 || len(raw) > decisionExperienceMaxBytes || !bytes.Equal(contract.RedactJSON(raw), raw) || !bytes.Equal(contract.Redact(raw), raw) {
		return r, nil, ErrTaskUnverified
	}
	r.MaterialBytes, r.MaterialSHA256 = len(raw), taskParallelEvidenceDigestV2(raw)
	r.Digest, err = canonicaljson.Fingerprint("cairn.decision-experience.review.v1", r)
	return r, raw, err
}

// PreviewDecisionExperienceV1 不读写候选目录，只确认原接受事实及有界材料摘要。
func (service Service) PreviewDecisionExperienceV1(ctx context.Context, req DecisionExperienceSourceRequestV1) (DecisionExperienceReviewV1, error) {
	source, err := service.readDecisionExperienceSourceV1(ctx, req)
	if err != nil {
		return DecisionExperienceReviewV1{}, err
	}
	r, _, err := projectDecisionExperienceV1(source)
	return r, err
}

// decisionExperienceRootV1 复用私有控制目录的身份验证，但单独保存该经验的登记回执，不进入全局记忆。
// 只有明确 deposit 可以创建这个目录；读取、撤销和使用绝不创建候选目录。
func decisionExperienceRootV1(scope TaskScope, hash string, create bool) (*os.Root, error) {
	physical, err := ResolveRuntimeHostControlScope(scope.Workspace, scope.StateDir)
	if err != nil {
		return nil, err
	}
	parent, err := os.OpenRoot(physical.StateDir)
	if err != nil {
		return nil, err
	}
	defer parent.Close()
	fi, err := parent.Stat(".")
	if err != nil || !os.SameFile(fi, hostctrl.StateIdentity(physical)) {
		return nil, ErrStateCorrupt
	}
	name := "decision-experience-v1-" + strings.TrimPrefix(hash, "sha256:")
	if create {
		if err := parent.Mkdir(name, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return nil, err
		}
	}
	root, _, err := OpenRuntimeHostPrivateDirectory(parent, name)
	return root, err
}

// experienceReceiptNameV1 只接受规范摘要，禁止将任何输入解释为路径。
func experienceReceiptNameV1(kind, id string) (string, error) {
	if !validIssueDigest(id) {
		return "", ErrTaskConflict
	}
	return kind + "-" + strings.TrimPrefix(id, "sha256:") + ".json", nil
}

// experienceReceiptAbsentV1 任何非缺失（包括损坏、未知或符号链接）都不能视为可用。
func experienceReceiptAbsentV1(root *os.Root, name string) error {
	_, err := root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return ErrTaskConflict
}

// checkedDecisionExperienceDepositV1 重算登记摘要并精确读取来源制品，不接受调用者自报正文。
func checkedDecisionExperienceDepositV1(root *os.Root, scope TaskScope, hash, id string) (DecisionExperienceDepositV1, []byte, error) {
	var empty DecisionExperienceDepositV1
	name, err := experienceReceiptNameV1("deposit", id)
	if err != nil {
		return empty, nil, err
	}
	d, _, err := closureReceiptV2[DecisionExperienceDepositV1](root, name)
	if err != nil {
		return empty, nil, err
	}
	pinned := d.Digest
	d.Digest = ""
	digest, err := canonicaljson.Fingerprint("cairn.decision-experience.deposit.v1", d)
	d.Digest = pinned
	if err != nil || digest != pinned || d.Review.CandidateID != id || d.Review.WorkspaceHash != hash ||
		d.Material.SHA256 != d.Review.MaterialSHA256 || d.Material.Bytes != int64(d.Review.MaterialBytes) ||
		d.Material.MediaType != "application/json" || d.Material.TruncatedPreview != "" ||
		d.Review.MaterialBytes < 1 || d.Review.MaterialBytes > decisionExperienceMaxBytes {
		return empty, nil, ErrStateCorrupt
	}
	reader := artifact.Store{Root: manifestArtifactRoot(scope.StateDir, hash)}
	raw, err := reader.OpenBounded(d.Material, decisionExperienceMaxBytes)
	if err != nil || len(raw) != d.Review.MaterialBytes || taskParallelEvidenceDigestV2(raw) != d.Material.SHA256 {
		return empty, nil, ErrStateCorrupt
	}
	return d, raw, nil
}

// DepositDecisionExperienceV1 保存一次不可变材料；撤销后不能重发，重复确认只返回原登记。
func (service Service) DepositDecisionExperienceV1(ctx context.Context, req DecisionExperienceSourceRequestV1, expected string) (DecisionExperienceDepositV1, error) {
	var empty DecisionExperienceDepositV1
	if !validIssueDigest(expected) || req.Scope.Workspace == "" || req.Scope.StateDir == "" {
		return empty, ErrTaskConflict
	}
	scope, hash, err := taskMemoryScope(req.Scope)
	if err != nil {
		return empty, err
	}
	lease, err := acquireWorkspaceLock(scope.StateDir, hash)
	if err != nil {
		return empty, err
	}
	defer lease.Release()
	s, err := service.readDecisionExperienceSourceV1(ctx, req)
	if err != nil {
		return empty, err
	}
	r, raw, err := projectDecisionExperienceV1(s)
	if err != nil || r.Digest != expected {
		return empty, ErrTaskConflict
	}
	root, err := decisionExperienceRootV1(scope, hash, true)
	if err != nil {
		return empty, err
	}
	defer root.Close()
	revoke, _ := experienceReceiptNameV1("revoke", r.CandidateID)
	if err := experienceReceiptAbsentV1(root, revoke); err != nil {
		return empty, err
	}
	name, _ := experienceReceiptNameV1("deposit", r.CandidateID)
	if err := experienceReceiptAbsentV1(root, name); err != nil {
		old, previous, err := checkedDecisionExperienceDepositV1(root, scope, hash, r.CandidateID)
		if err != nil || old.Review != r || !bytes.Equal(raw, previous) {
			return empty, ErrTaskConflict
		}
		return old, nil
	}
	store, err := openArtifactStore(scope.StateDir, hash, scope.Config.Output)
	if err != nil {
		return empty, err
	}
	ref, err := store.Put(raw, "application/json")
	if err != nil {
		return empty, err
	}
	ref.TruncatedPreview = ""
	if ref.SHA256 != r.MaterialSHA256 || ref.Bytes != int64(r.MaterialBytes) {
		return empty, ErrStateCorrupt
	}
	d := DecisionExperienceDepositV1{Review: r, Material: ref}
	d.Digest, err = canonicaljson.Fingerprint("cairn.decision-experience.deposit.v1", d)
	if err != nil {
		return empty, err
	}
	if _, _, err := writeRuntimeHostV2ClosureReceipt(root, name, d); err != nil {
		return empty, err
	}
	actual, previous, err := checkedDecisionExperienceDepositV1(root, scope, hash, r.CandidateID)
	if err != nil || actual != d || !bytes.Equal(raw, previous) {
		return empty, ErrStateCorrupt
	}
	return actual, nil
}

// RevokeDecisionExperienceV1 仅撤销已明确保存的精确来源；不改原接受或通用记忆。
// 同一工作区锁与使用互斥，已在运行中的一次使用不会被标记成尚未发生。
func (service Service) RevokeDecisionExperienceV1(ctx context.Context, input TaskScope, id, expectedDeposit string) error {
	if ctx.Err() != nil || !validIssueDigest(expectedDeposit) || input.Workspace == "" || input.StateDir == "" {
		return ErrTaskConflict
	}
	scope, hash, err := taskMemoryScope(input)
	if err != nil {
		return err
	}
	lease, err := acquireWorkspaceLock(scope.StateDir, hash)
	if err != nil {
		return err
	}
	defer lease.Release()
	root, err := decisionExperienceRootV1(scope, hash, false)
	if err != nil {
		return err
	}
	defer root.Close()
	d, _, err := checkedDecisionExperienceDepositV1(root, scope, hash, id)
	if err != nil || d.Digest != expectedDeposit {
		return ErrTaskConflict
	}
	name, _ := experienceReceiptNameV1("revoke", id)
	want := decisionExperienceRevocationV1{DepositDigest: d.Digest, CandidateID: id}
	if err := experienceReceiptAbsentV1(root, name); err != nil {
		current, _, err := closureReceiptV2[decisionExperienceRevocationV1](root, name)
		if err != nil || current != want {
			return ErrStateCorrupt
		}
		return nil
	}
	_, _, err = writeRuntimeHostV2ClosureReceipt(root, name, want)
	return err
}

// decisionExperienceTargetScopeV1 将使用限制为互不重叠的显式目录及无工具旁路配置。
func decisionExperienceTargetScopeV1(source TaskScope, target DecisionExperienceTargetV1) (TaskScope, string, error) {
	var empty TaskScope
	if target.Scope.Workspace == "" || target.Scope.StateDir == "" || strings.TrimSpace(target.Task) == "" || len(target.Task) > decisionExperienceMaxBytes ||
		!utf8.ValidString(target.Task) || !bytes.Equal(contract.Redact([]byte(target.Task)), []byte(target.Task)) {
		return empty, "", ErrTaskConflict
	}
	cfg := target.Scope.Config
	wall, wallErr := cfg.WallTime()
	if cfg.Preset != config.PresetSideSession || config.Validate(cfg) != nil || wallErr != nil || wall > sideSessionMaxWallTime || cfg.Budget.MaxTurns > sideSessionMaxTurns || cfg.Budget.MaxInputTokens > sideSessionMaxInputTokens || cfg.Budget.MaxOutputTokens > sideSessionMaxOutputTokens || cfg.Budget.MaxToolCalls != 1 {
		return empty, "", ErrTaskConflict
	}
	scope, hash, err := taskMemoryScope(target.Scope)
	if err != nil {
		return empty, "", err
	}
	for _, a := range []string{source.Workspace, source.StateDir} {
		for _, b := range []string{scope.Workspace, scope.StateDir} {
			if hostctrl.PathWithin(a, b) || hostctrl.PathWithin(b, a) {
				return empty, "", ErrTaskConflict
			}
		}
	}
	if _, err := ResolveRuntimeHostControlScope(scope.Workspace, scope.StateDir); err != nil {
		return empty, "", err
	}
	return scope, hash, nil
}

// reviewDecisionExperienceApplicationV1 复核来源、候选、撤销状态及完整目标输入，拒绝已消费的精确使用。
func (service Service) reviewDecisionExperienceApplicationV1(ctx context.Context, req DecisionExperienceSourceRequestV1, expectedDeposit string, target DecisionExperienceTargetV1, root *os.Root) (DecisionExperienceApplicationV1, []byte, TaskScope, error) {
	var zero DecisionExperienceApplicationV1
	source, err := service.readDecisionExperienceSourceV1(ctx, req)
	if err != nil {
		return zero, nil, TaskScope{}, err
	}
	r, raw, err := projectDecisionExperienceV1(source)
	if err != nil {
		return zero, nil, TaskScope{}, err
	}
	d, stored, err := checkedDecisionExperienceDepositV1(root, source.Scope, source.WorkspaceHash, r.CandidateID)
	if err != nil || d.Review != r || d.Digest != expectedDeposit || !bytes.Equal(raw, stored) {
		return zero, nil, TaskScope{}, ErrTaskConflict
	}
	revoke, _ := experienceReceiptNameV1("revoke", r.CandidateID)
	if err := experienceReceiptAbsentV1(root, revoke); err != nil {
		return zero, nil, TaskScope{}, err
	}
	scope, hash, err := decisionExperienceTargetScopeV1(source.Scope, target)
	if err != nil {
		return zero, nil, TaskScope{}, err
	}
	a := DecisionExperienceApplicationV1{DepositDigest: d.Digest, CandidateID: r.CandidateID, TargetWorkspaceHash: hash,
		TargetStateHash: taskParallelEvidenceDigestV2([]byte(scope.StateDir)), TargetConfigFingerprint: scope.Config.Fingerprint(),
		TargetInputSHA256: taskParallelEvidenceDigestV2([]byte(target.Task)), MaterialSHA256: r.MaterialSHA256, ExpiresAt: r.ExpiresAt}
	a.Digest, err = canonicaljson.Fingerprint("cairn.decision-experience.explicit-application.v1", a)
	if err != nil {
		return zero, nil, TaskScope{}, err
	}
	used, _ := experienceReceiptNameV1("consume", a.Digest)
	if err := experienceReceiptAbsentV1(root, used); err != nil {
		return zero, nil, TaskScope{}, err
	}
	return a, stored, scope, nil
}

// PreviewDecisionExperienceApplicationV1 只报告明确来源与目标的冻结使用审阅，不启动 Run。
func (service Service) PreviewDecisionExperienceApplicationV1(ctx context.Context, req DecisionExperienceSourceRequestV1, expectedDeposit string, target DecisionExperienceTargetV1) (DecisionExperienceApplicationV1, error) {
	var zero DecisionExperienceApplicationV1
	if !validIssueDigest(expectedDeposit) || req.Scope.Workspace == "" || req.Scope.StateDir == "" {
		return zero, ErrTaskConflict
	}
	scope, hash, err := taskMemoryScope(req.Scope)
	if err != nil {
		return zero, err
	}
	root, err := decisionExperienceRootV1(scope, hash, false)
	if err != nil {
		return zero, err
	}
	defer root.Close()
	a, _, _, err := service.reviewDecisionExperienceApplicationV1(ctx, req, expectedDeposit, target, root)
	return a, err
}

// RunDecisionExperienceApplicationV1 显式使用一次有界历史标准，复用独立无工具入口与既有前情。
// 在源锁内重新核对，创建前写入独占消费回执；未知结果不重试，旧授权绝不移交。
func (service Service) RunDecisionExperienceApplicationV1(ctx context.Context, req DecisionExperienceSourceRequestV1, expectedDeposit, expectedApplication string, target DecisionExperienceTargetV1) (RunResult, error) {
	if !validIssueDigest(expectedDeposit) || !validIssueDigest(expectedApplication) || req.Scope.Workspace == "" || req.Scope.StateDir == "" {
		return RunResult{}, ErrTaskConflict
	}
	source, hash, err := taskMemoryScope(req.Scope)
	if err != nil {
		return RunResult{}, err
	}
	lease, err := acquireWorkspaceLock(source.StateDir, hash)
	if err != nil {
		return RunResult{}, err
	}
	defer lease.Release()
	root, err := decisionExperienceRootV1(source, hash, false)
	if err != nil {
		return RunResult{}, err
	}
	defer root.Close()
	a, raw, scope, err := service.reviewDecisionExperienceApplicationV1(ctx, req, expectedDeposit, target, root)
	if err != nil || a.Digest != expectedApplication {
		return RunResult{}, ErrTaskConflict
	}
	runID := domain.NewRunID()
	// 使用旁路预设的真实工具禁用合同；不建立普通会话或可供旁路续跑的会话登记。
	input := RunOptions{Task: target.Task, Workspace: scope.Workspace, StateDir: scope.StateDir, Config: scope.Config,
		DisableUserInstructions: true, PriorContext: string(raw), PreassignedRunID: runID, sideAdmissionStateDir: &scope.StateDir}
	runCtx, cancel := context.WithDeadline(ctx, a.ExpiresAt)
	defer cancel()
	return service.run(runCtx, input, func(boot *Boot, draft *domain.EventDraft) error {
		fresh, again, _, err := service.reviewDecisionExperienceApplicationV1(runCtx, req, expectedDeposit, target, root)
		if err != nil || fresh != a || !bytes.Equal(raw, again) || !time.Now().UTC().Before(a.ExpiresAt) ||
			boot.WorkspaceHash != a.TargetWorkspaceHash || draft.RunID != runID {
			return ErrTaskConflict
		}
		var creation struct {
			Prior *contract.Ref `json:"prior_context_ref"`
		}
		if json.Unmarshal(draft.Payload, &creation) != nil || creation.Prior == nil || creation.Prior.SHA256 != a.MaterialSHA256 {
			return ErrStateCorrupt
		}
		used, _ := experienceReceiptNameV1("consume", a.Digest)
		_, _, err = writeRuntimeHostV2ClosureReceipt(root, used, decisionExperienceConsumptionV1{Application: a, RunID: runID})
		if err != nil {
			return fmt.Errorf("%w: experience use receipt not established", ErrTaskConflict)
		}
		return nil
	})
}
