// [INPUT]: 原限定 schema7 冻结包、宿主标识与当前实际专属人工审阅摘要。
// [OUTPUT]: 冷核逐标准报告与独立 Task4 接受回执；保留 Goal 和 Workflow 未推进。
// [POS]: 只接专属 App CAS，不接通用验收、运行或 Memory；未知提交不重发。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package desktop

import (
	"context"
	"crypto/sha256"
	"fmt"
	"time"

	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/contract"
)

// NativeBoundedAcceptanceRequest 仅明确接受本次冷核的原 Task3 报告。
type NativeBoundedAcceptanceRequest struct {
	Workspace         string `json:"workspace"`
	BundleJSON        string `json:"bundle_json"`
	HostID            string `json:"host_id"`
	TaskID            string `json:"task_id"`
	ReviewDigest      string `json:"review_digest"`
	AcceptAndComplete bool   `json:"accept_and_complete"`
}

// NativeBoundedAcceptanceView 单独展示专属报告或真实 Task4 结算，不包含原审批密钥或运行许可。
type NativeBoundedAcceptanceView struct {
	Version              int                            `json:"version"`
	Workspace            string                         `json:"workspace"`
	HostID               string                         `json:"host_id"`
	TaskID               string                         `json:"task_id"`
	TaskRevision         uint64                         `json:"task_revision"`
	GoalID               string                         `json:"goal_id"`
	GoalRevision         uint64                         `json:"goal_revision"`
	WorkflowID           string                         `json:"workflow_id"`
	LaunchReviewDigest   string                         `json:"launch_review_digest"`
	State                string                         `json:"state"`
	ReviewDigest         string                         `json:"review_digest"`
	GrantDigest          string                         `json:"grant_digest"`
	GrantEventHashes     [2]string                      `json:"grant_event_hashes"`
	WorkflowHeadSequence uint64                         `json:"workflow_head_sequence"`
	WorkflowHeadHash     string                         `json:"workflow_head_hash"`
	ReportRef            DecisionAcceptanceRef          `json:"report_ref"`
	Report               app.WorkflowVerificationReport `json:"report"`
	AcceptanceAttempted  bool                           `json:"acceptance_attempted"`
	HumanAccepted        bool                           `json:"human_accepted"`
	TaskCompleted        bool                           `json:"task_completed"`
	GoalAdvanced         bool                           `json:"goal_advanced"`
	WorkflowFinished     bool                           `json:"workflow_finished"`
	TaskDigest           string                         `json:"task_digest,omitempty"`
}

// studioBoundedAcceptanceAnchor 固定本进程明确读过的精确报告；不保存许可。
type studioBoundedAcceptanceAnchor struct {
	bundle                                  [32]byte
	workspace, hostID, taskID, reviewDigest string
}

// boundedAcceptanceView 只在 App 已冷核真实报告、五个 Run 和原关闭宿主后投影。
func boundedAcceptanceView(req NativeBoundedRunReadRequest, launch app.WorkerDecisionThroughReviewBoundedLaunchReviewV3, r app.WorkerDecisionThroughReviewBoundedAcceptanceReviewV3) (NativeBoundedAcceptanceView, error) {
	var zero NativeBoundedAcceptanceView
	expected := workflow.HostLaunchRecordV1{LaunchSHA256: fmt.Sprintf("sha256:%x", sha256.Sum256([]byte("cairn-host-launch-v1:"+req.HostID))), PreparedRevision: 2}
	ref, ok := studioDecisionRef(r.ReportRef)
	if r.Version != 3 || r.VisibleStatus != "waiting_human" || r.TaskRevision != 3 || r.GoalRevision != 1 ||
		string(r.TaskID) != launch.Prepared.Identity.TaskID || string(r.GoalID) != launch.Prepared.Identity.GoalID || r.WorkflowID != launch.Prepared.WorkflowID ||
		r.WorkspaceHash != launch.Prepared.Identity.WorkspaceHash || r.StateScopeHash != launch.Prepared.Identity.StateScopeHash ||
		r.LaunchReviewDigest != launch.Digest || r.ProviderReviewDigest != launch.Provider.Digest || r.HostID != req.HostID || !r.HostClosed || r.HostLaunch != expected ||
		r.WorkflowHeadSequence != 29 || !studioDecisionHash(r.WorkflowHeadHash) || !studioDecisionDigest(r.ReviewDigest) || r.GrantPin.Validate() != nil ||
		!studioDecisionHash(r.GrantEventHashes[0]) || !studioDecisionHash(r.GrantEventHashes[1]) || r.GrantEventHashes[0] == r.GrantEventHashes[1] ||
		r.RunCount != 5 || len(r.Runs) != 5 || r.ActualModelRequests != 6 || !ok || ref.MediaType != "application/json" ||
		r.VerificationDigest != r.ReportRef.SHA256 || r.Report.Evaluation.Verdict != contract.VerdictPassed || len(r.Report.Evaluation.Criteria) == 0 ||
		r.Report.Evaluation.AcceptanceDigest != launch.Prepared.Identity.AcceptanceDigest {
		return zero, errInvalid("verified bounded acceptance report unavailable")
	}
	return NativeBoundedAcceptanceView{Version: 3, Workspace: req.Workspace, HostID: req.HostID, TaskID: string(r.TaskID), TaskRevision: 3, GoalID: string(r.GoalID), GoalRevision: 1,
		WorkflowID: string(r.WorkflowID), LaunchReviewDigest: launch.Digest, State: "waiting_human", ReviewDigest: r.ReviewDigest, GrantDigest: r.GrantPin.GrantDigest,
		GrantEventHashes: r.GrantEventHashes, WorkflowHeadSequence: 29, WorkflowHeadHash: r.WorkflowHeadHash, ReportRef: ref, Report: r.Report}, nil
}

// boundedAcceptedView 真实 Task4 结算必须与本次专属原报告等值。
func boundedAcceptedView(req NativeBoundedRunReadRequest, launch app.WorkerDecisionThroughReviewBoundedLaunchReviewV3, r app.WorkerDecisionThroughReviewBoundedAcceptanceResultV3) (NativeBoundedAcceptanceView, error) {
	out, err := boundedAcceptanceView(req, launch, r.Review)
	if err != nil || r.Version != 3 || r.TaskID != r.Review.TaskID || r.TaskRevision != 4 || string(r.TaskState) != "completed" ||
		r.GoalID != r.Review.GoalID || r.GoalRevision != 1 || r.AcceptedPrefix != 1 || r.Total != 1 || !r.HumanAccepted || !r.TaskCompleted ||
		r.GoalAdvanced || r.WorkflowFinished || !studioDecisionDigest(r.TaskDigest) || !r.Acceptance.Accepted || r.Acceptance.Version != 2 ||
		r.Acceptance.ReviewDigest != r.Review.ReviewDigest {
		return NativeBoundedAcceptanceView{}, errInvalid("verified bounded completion receipt unavailable")
	}
	out.State, out.TaskRevision, out.TaskDigest = "completed", 4, r.TaskDigest
	out.HumanAccepted, out.TaskCompleted = true, true
	return out, nil
}

// ReadNativeBoundedAcceptance 只冷核原报告；如已完成则只读独立 Task4 结算。
func (service *Service) ReadNativeBoundedAcceptance(ctx context.Context, req NativeBoundedRunReadRequest) (NativeBoundedAcceptanceView, error) {
	bridge, c := service.nativeBoundedConsentController()
	if c == nil || ctx == nil || ctx.Err() != nil {
		return NativeBoundedAcceptanceView{}, errInvalid("trusted native acceptance unavailable")
	}
	b, scope, launch, err := readBoundedRunScope(req)
	if err != nil {
		return NativeBoundedAcceptanceView{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, studioDecisionTimeout)
	defer cancel()
	r, err := service.api.service.ReviewWorkerDecisionThroughReviewBoundedAcceptanceV3(ctx, scope, []byte(b.HandoffJSON), launch, req.HostID)
	if err == nil && ctx.Err() == nil {
		out, e := boundedAcceptanceView(req, launch, r)
		if e != nil {
			return NativeBoundedAcceptanceView{}, e
		}
		bridge.mu.Lock()
		defer bridge.mu.Unlock()
		if bridge.selection == nil {
			bridge.coldObserved = true
		}
		bridge.acceptReview = &studioBoundedAcceptanceAnchor{bundle: sha256.Sum256([]byte(req.BundleJSON)), workspace: req.Workspace, hostID: req.HostID, taskID: out.TaskID, reviewDigest: out.ReviewDigest}
		out.AcceptanceAttempted = bridge.acceptAttempted
		return out, nil
	}
	if ctx.Err() != nil {
		return NativeBoundedAcceptanceView{}, errInvalid("bounded acceptance evidence unavailable")
	}
	accepted, err := service.api.service.ReadWorkerDecisionThroughReviewBoundedAcceptedV3(ctx, scope, []byte(b.HandoffJSON), launch, req.HostID)
	if err != nil || ctx.Err() != nil {
		return NativeBoundedAcceptanceView{}, errInvalid("bounded acceptance evidence unavailable")
	}
	out, e := boundedAcceptedView(req, launch, accepted)
	if e == nil {
		bridge.mu.Lock()
		if bridge.selection == nil {
			bridge.coldObserved = true
		}
		bridge.mu.Unlock()
	}
	return out, e
}

// claimBoundedAcceptance 在真实提交前冻结同一明确冷核的唯一尝试；未知回执只读。
func (b *nativeBoundedConsentBridge) claimBoundedAcceptance(req NativeBoundedAcceptanceRequest) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	a := b.acceptReview
	if b.acceptAttempted || a == nil || a.bundle != sha256.Sum256([]byte(req.BundleJSON)) || a.workspace != req.Workspace || a.hostID != req.HostID ||
		a.taskID != req.TaskID || a.reviewDigest != req.ReviewDigest || !req.AcceptAndComplete {
		return false
	}
	b.acceptAttempted = true
	return true
}

// AcceptNativeBoundedTask 显式接受本次原报告；不会推进 Goal、结束 Workflow 或进入旧通用入口。
func (service *Service) AcceptNativeBoundedTask(ctx context.Context, req NativeBoundedAcceptanceRequest) (NativeBoundedAcceptanceView, error) {
	bridge, c := service.nativeBoundedConsentController()
	if c == nil || ctx == nil || ctx.Err() != nil {
		return NativeBoundedAcceptanceView{}, errInvalid("trusted native acceptance unavailable")
	}
	loc := NativeBoundedRunReadRequest{Workspace: req.Workspace, BundleJSON: req.BundleJSON, HostID: req.HostID}
	b, scope, launch, err := readBoundedRunScope(loc)
	if err != nil {
		return NativeBoundedAcceptanceView{}, err
	}
	if !studioDecisionDigest(req.ReviewDigest) || req.TaskID != launch.Prepared.Identity.TaskID || !bridge.claimBoundedAcceptance(req) {
		return NativeBoundedAcceptanceView{}, errInvalid("exact reviewed bounded acceptance required; inspect without retry")
	}
	ctx, cancel := context.WithTimeout(ctx, studioDecisionTimeout)
	defer cancel()
	r, err := service.api.service.ReviewWorkerDecisionThroughReviewBoundedAcceptanceV3(ctx, scope, []byte(b.HandoffJSON), launch, req.HostID)
	if err != nil || r.ReviewDigest != req.ReviewDigest {
		return NativeBoundedAcceptanceView{}, errInvalid("bounded acceptance review changed; inspect without retry")
	}
	if _, err = boundedAcceptanceView(loc, launch, r); err != nil {
		return NativeBoundedAcceptanceView{}, err
	}
	choice := app.WorkerDecisionThroughReviewBoundedAcceptanceDecisionV3{Review: r, AcceptAndComplete: true, Reason: "用户在原生 Studio 明确接受此限定团队报告，仅完成原任务。", AcceptedAt: time.Now().UTC()}
	result, err := service.api.service.AcceptAndCompleteWorkerDecisionThroughReviewBoundedV3(ctx, scope, []byte(b.HandoffJSON), launch, choice)
	if err != nil || ctx.Err() != nil || result.Review.ReviewDigest != req.ReviewDigest {
		return NativeBoundedAcceptanceView{}, errInvalid("bounded completion receipt unconfirmed; inspect without retry")
	}
	return boundedAcceptedView(loc, launch, result)
}
