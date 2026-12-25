//go:build darwin

// [INPUT]: 未来显式认证的操作者清单 pin、同一原 Host、实际 pending Ask 与独立预授私库。
// [OUTPUT]: 仅确认或拒绝一次消费/撤销声明；不输出 ports.Approval，不调用 Core、Provider 或工具。
// [POS]: 当前 schema6 实时审批生产路径不接本适配器；未来需独立版本化实际授权来源及审阅入口。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/cairn/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/ports"
)

// boundedWorkflowAuthenticatedSelectionV1 是未来已认证交互入口的精确选择 pin。
// 此私有值不认证用户；当前没有生产入口构造它，也不允许模型或旧现场恢复创建许可。
type boundedWorkflowAuthenticatedSelectionV1 struct {
	StoreIdentity           workflowsqlite.BoundedWorkflowOperationGrantStoreIdentityV1
	GrantDigest             string
	UserDecisionID          string
	UserDecisionProofSHA256 string
	ConsentReviewDigest     string
}

func (p boundedWorkflowAuthenticatedSelectionV1) matches(g workflow.BoundedWorkflowOperationGrantV1) bool {
	d, e := g.Digest()
	return e == nil && p.StoreIdentity.Device != 0 && p.StoreIdentity.Inode != 0 && d == p.GrantDigest && p.UserDecisionID == g.UserDecisionID &&
		p.UserDecisionProofSHA256 == g.UserDecisionProofSHA256 && p.ConsentReviewDigest == g.ConsentReviewDigest
}

// matchStore 只接受认证选择已冻结的创建物理身份，不以本次 Open 自行确立期望。
func (p boundedWorkflowAuthenticatedSelectionV1) matchStore(db *workflowsqlite.BoundedWorkflowOperationGrantStoreV1) error {
	got, e := db.IdentityV1()
	if e != nil || got != p.StoreIdentity {
		return errors.Join(ErrTaskConflict, e)
	}
	return nil
}

func boundedWorkflowGrantPathV1(state, hash string, wid workflow.ID) (string, error) {
	basename, e := workflowsqlite.BoundedWorkflowOperationGrantFilenameV1(wid)
	if e != nil {
		return "", e
	}
	return filepath.Join(filepath.Dir(workflowDBPath(state, hash)), basename), nil
}

// boundedWorkflowCurrentPolicyV1 在真实未执行 Ask 之外再次走原 Policy。
// Deny、非 Ask 或任何指纹偏离均拒绝，不修改 Gate、配置或 Core 的 approved_once。
func boundedWorkflowCurrentPolicyV1(boot *Boot, request TaskParallelDecisionThroughReviewApprovalRequestV2) error {
	if boot == nil || boot.Gate == nil {
		return ErrTaskConflict
	}
	a := request.Ask
	var d contract.AuthorizationDecision
	raw, e := workflow.WorkerDecisionDeliveryPatchArgumentsV2()
	if e != nil {
		return e
	}
	switch a.StepID {
	case "worker":
		d, e = boot.Gate.Decide("apply_patch", raw)
	case "program":
		if a.PlanRef == nil {
			return ErrTaskConflict
		}
		raw, e = workflow.WorkerDecisionDeliveryProgramArgumentsV2()
		if e != nil {
			return e
		}
		d, e = boot.Gate.DecideVerificationWithObservation(raw, a.PlanRef.SHA256, a.CommandIndex, a.ConfigFingerprint, a.ClaimObservation)
	default:
		return ErrTaskConflict
	}
	if e != nil || d.Effect != contract.AuthorizationAsk || d.Fingerprint != a.Fingerprint {
		return errors.Join(ErrTaskConflict, e)
	}
	return nil
}

// boundedWorkflowCurrentDeclarationV1 再构造实际原 Ask、完整 ledger 及 Writer 已结算物理证明。
// 调用方持原 w.mu；只做独立读回，不能创建新 Run 或使用旧人机批准。
func (p *taskParallelRunV2) boundedWorkflowCurrentDeclarationV1(ctx context.Context, boot *Boot, pending *ports.WaitingApprovalError, grant workflow.BoundedWorkflowOperationGrantV1, marker os.FileInfo) (TaskParallelDecisionThroughReviewApprovalRequestV2, []workflow.Event, os.FileInfo, error) {
	var zero TaskParallelDecisionThroughReviewApprovalRequestV2
	w := p.wave
	if w == nil || w.deliveryReview == nil || w.gate == nil || w.lease == nil || !w.active || p.node.Claim == nil ||
		w.members[p.node.Claim.RunID] != p || grant.WorkspaceHash != w.hash || grant.WorkflowID != w.id ||
		!reflect.DeepEqual(grant.Created, w.deliveryReview.created) || grant.Created.HostLaunch != w.gate.LaunchRecord() ||
		grant.Created.LaunchReviewDigest != w.deliveryReview.choice.Digest || grant.AdmissionDecisionFingerprint != w.deliveryReview.choice.AdmissionDecision ||
		grant.AdmissionEvidenceFingerprint != w.deliveryReview.choice.AdmissionEvidence {
		return zero, nil, nil, ErrTaskConflict
	}
	req, _, actualMarker, e := p.decisionThroughReviewPendingV2(ctx, boot, pending, nil, marker)
	if e != nil {
		return zero, nil, nil, e
	}
	if e = boundedWorkflowCurrentPolicyV1(boot, req); e != nil {
		return zero, nil, nil, e
	}
	r, e := w.deliveryReviewReadV2(ctx)
	if e != nil || r.Snapshot == nil {
		return zero, nil, nil, errors.Join(ErrTaskConflict, e)
	}
	s := r.Snapshot
	if _, e = workflow.BuildBoundedWorkflowOperationConsumptionV1(grant, req, r.Events, w.body); e != nil {
		return zero, nil, nil, e
	}

	// Program 只能匹配已真实结算且完整读回的原 Writer。该证明不冒充其由预授导致；
	// 未来受限授权来源必须在新的版本化 Core/Workflow 事实中单独认证。
	if req.Ask.StepID == "program" {
		if s.WriterAsk == nil || s.WriterObserved == nil || s.WriterAsk.PhysicalReceiptRef == nil || s.WriterAsk.ResponseAnchor == nil {
			return zero, nil, nil, ErrTaskUnverified
		}
		n, run, events, e := decisionThroughReviewCompletedV2(ctx, w.scope.StateDir, s, w.deliveryReview.definition, "worker", r.Events, w.body, w.deliveryReview.choice.Provider)
		if e != nil {
			return zero, nil, nil, e
		}
		if e = w.deliveryReviewOwnerV2(ctx, s, n); e != nil {
			return zero, nil, nil, e
		}
		proof, e := decisionThroughReviewWriterPatchV2(w.scope.StateDir, w.hash, s, run, events)
		o := s.WriterObserved
		if e != nil || proof.OperationID != s.WriterAsk.OperationID || proof.Granted != o.ApprovalGranted || proof.Started != o.OperationStarted ||
			proof.Succeeded != o.OperationSucceeded || proof.Appended != o.ToolResult || proof.Ref != o.ToolResultRef {
			return zero, nil, nil, errors.Join(ErrTaskUnverified, e)
		}
		if _, e = readDecisionThroughReviewPhysicalV2(w.scope.StateDir, s, n, events, 1, *s.WriterAsk.PhysicalReceiptRef, *s.WriterAsk.ResponseAnchor, w.deliveryReview.choice.Provider); e != nil {
			return zero, nil, nil, e
		}
		if _, e = readDecisionThroughReviewPhysicalV2(w.scope.StateDir, s, n, events, 2, o.PhysicalReceiptRef, o.ResponseAnchor, w.deliveryReview.choice.Provider); e != nil {
			return zero, nil, nil, e
		}
		if e = requireDecisionThroughReviewCurrentMarkerV2(w.scope, o.WorkspaceObservation); e != nil {
			return zero, nil, nil, e
		}
	}
	return req, r.Events, actualMarker, nil
}

// consumeBoundedWorkflowOperationGrantV1 是未来专属生产者可调用的窄事实消费适配器。
// 此版本无任何实际调用点。它不输出 Approval、不追加旧 schema6 的互动批准事实、不执行任何副作用。
// 同一实际 Ask 先核验，原 dispatch 锁内再核验并只尝试一次新私库 CAS；未知或后续失败保留已消费事实。
func (p *taskParallelRunV2) consumeBoundedWorkflowOperationGrantV1(ctx context.Context, boot *Boot, pending *ports.WaitingApprovalError, selection boundedWorkflowAuthenticatedSelectionV1, grant workflow.BoundedWorkflowOperationGrantV1, expected workflow.WorkerDecisionHandoffHeadV1) (workflowsqlite.BoundedWorkflowOperationGrantAppendReceiptV1, error) {
	var out workflowsqlite.BoundedWorkflowOperationGrantAppendReceiptV1
	if p == nil || p.wave == nil || !selection.matches(grant) || !time.Now().UTC().Before(grant.ExpiresAt) {
		return out, ErrTaskConflict
	}
	w := p.wave
	w.mu.Lock()
	defer w.mu.Unlock()
	// 显式拒绝现有实时审批入口已经占用的同一准备。
	if p.deliveryReviewApprovalUsed {
		return out, ErrTaskConflict
	}
	first, _, marker, e := p.boundedWorkflowCurrentDeclarationV1(ctx, boot, pending, grant, nil)
	if e != nil {
		return out, e
	}
	path, e := boundedWorkflowGrantPathV1(w.scope.StateDir, w.hash, w.id)
	if e != nil {
		return out, e
	}
	db, e := workflowsqlite.OpenBoundedWorkflowOperationGrantStoreV1(ctx, path, false)
	if e != nil {
		return out, e
	}
	defer db.Close()
	if e = selection.matchStore(db); e != nil {
		return out, e
	}
	e = w.gate.WithHostClaimGate(ctx, func() error {
		req, ledger, _, err := p.boundedWorkflowCurrentDeclarationV1(ctx, boot, pending, grant, marker)
		if err != nil || !reflect.DeepEqual(req, first) || !time.Now().UTC().Before(grant.ExpiresAt) {
			return errors.Join(ErrTaskConflict, err)
		}
		if err = selection.matchStore(db); err != nil {
			return err
		}
		// 即便回执不明，也不回到已有实时批准流程或再次尝试本槽。
		p.deliveryReviewApprovalUsed = true
		out, err = db.ConsumeBoundedWorkflowOperationGrantV1(ctx, expected, grant, req, ledger, w.body)
		if err != nil {
			return err
		}
		if !out.Confirmed || selection.matchStore(db) != nil {
			return workflowsqlite.ErrBoundedWorkflowOperationGrantCommitUnconfirmedV1
		}
		return nil
	})
	if e != nil {
		return out, e
	}
	post, _, _, e := p.boundedWorkflowCurrentDeclarationV1(ctx, boot, pending, grant, marker)
	if e != nil || !reflect.DeepEqual(post, first) || !time.Now().UTC().Before(grant.ExpiresAt) || w.gate.check(ctx) != nil || selection.matchStore(db) != nil {
		return out, errors.Join(workflowsqlite.ErrBoundedWorkflowOperationGrantCommitUnconfirmedV1, e)
	}
	// 这只是已消费声明；下一步实际授权来源/流程链原子性尚未接入，绝不调用 Resume。
	return out, nil
}

// boundedWorkflowAuthenticatedRevocationV1 也是未来认证入口的精确外部 pin；不能从模型生成。
type boundedWorkflowAuthenticatedRevocationV1 struct {
	UserDecisionID          string
	UserDecisionProofSHA256 string
}

// revokeBoundedWorkflowOperationGrantForActiveHostV1 复用原 dispatch 短锁线性化撤销与消费。
// 已停止/关闭 Host 本身不可继续消费；已消费动作可能在途。此适配器无当前生产调用点。
func revokeBoundedWorkflowOperationGrantForActiveHostV1(ctx context.Context, gate *RuntimeHostParallelV2ClaimGate, selection boundedWorkflowAuthenticatedSelectionV1, grant workflow.BoundedWorkflowOperationGrantV1, expected workflow.WorkerDecisionHandoffHeadV1, auth boundedWorkflowAuthenticatedRevocationV1, revocation workflow.BoundedWorkflowOperationRevocationV1) (workflowsqlite.BoundedWorkflowOperationGrantAppendReceiptV1, error) {
	var out workflowsqlite.BoundedWorkflowOperationGrantAppendReceiptV1
	if gate == nil || !selection.matches(grant) || gate.LaunchRecord() != grant.Created.HostLaunch ||
		gate.selection.Workflow != string(grant.WorkflowID) || taskParallelEvidenceDigestV2([]byte(gate.scope.Workspace)) != grant.WorkspaceHash ||
		revocation.UserDecisionID != auth.UserDecisionID || revocation.UserDecisionProofSHA256 != auth.UserDecisionProofSHA256 {
		return out, ErrTaskConflict
	}
	path, e := boundedWorkflowGrantPathV1(gate.scope.StateDir, grant.WorkspaceHash, grant.WorkflowID)
	if e != nil {
		return out, e
	}
	e = gate.WithHostClaimGate(ctx, func() error {
		db, err := workflowsqlite.OpenBoundedWorkflowOperationGrantStoreV1(ctx, path, false)
		if err != nil {
			return err
		}
		defer db.Close()
		if err = selection.matchStore(db); err != nil {
			return err
		}
		out, err = db.RevokeBoundedWorkflowOperationGrantV1(ctx, expected, grant, revocation)
		if err != nil {
			return err
		}
		if !out.Confirmed || selection.matchStore(db) != nil {
			return workflowsqlite.ErrBoundedWorkflowOperationGrantCommitUnconfirmedV1
		}
		return nil
	})
	return out, e
}
