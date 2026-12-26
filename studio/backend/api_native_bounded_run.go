// [INPUT]: 精确冻结包、当前本机签发和明确启动/停止选择。
// [OUTPUT]: 同进程单次启动尝试与原宿主冷核回执；不把授权消费等同于实际效果。
// [POS]: 仅原生受信控制器的原句柄；不恢复授权、不自动重试、不转普通运行。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package desktop

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"time"

	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

// NativeBoundedRunReadRequest 仅定位原冻结包和实际宿主，不承载授权。
type NativeBoundedRunReadRequest struct {
	Workspace  string `json:"workspace"`
	BundleJSON string `json:"bundle_json"`
	HostID     string `json:"host_id"`
}

// NativeBoundedRunStartRequest 固定明确点击时的同进程审阅和签发身份。
type NativeBoundedRunStartRequest struct {
	Workspace    string `json:"workspace"`
	BundleJSON   string `json:"bundle_json"`
	HostID       string `json:"host_id"`
	ChallengeID  string `json:"challenge_id"`
	ReviewDigest string `json:"review_digest"`
	GrantDigest  string `json:"grant_digest"`
}

// NativeBoundedRunAck 只确认桥已登记尝试，不证明任何运行、工具或验收结果。
type NativeBoundedRunAck struct {
	Workspace  string `json:"workspace"`
	HostID     string `json:"host_id"`
	WorkflowID string `json:"workflow_id"`
	TaskID     string `json:"task_id"`
	State      string `json:"state"`
}

// NativeBoundedRunView 只展示明确选择的持久宿主回执及同进程尝试事实。
type NativeBoundedRunView struct {
	Version              int                         `json:"version"`
	Workspace            string                      `json:"workspace"`
	HostID               string                      `json:"host_id"`
	WorkflowID           string                      `json:"workflow_id"`
	TaskID               string                      `json:"task_id"`
	GoalID               string                      `json:"goal_id"`
	LaunchReviewDigest   string                      `json:"launch_review_digest"`
	State                string                      `json:"state"`
	StopRequestRecorded  bool                        `json:"stop_request_recorded"`
	CloseRecorded        bool                        `json:"close_recorded"`
	LocalStartAttempted  bool                        `json:"local_start_attempted"`
	LocalCallbackActive  bool                        `json:"local_callback_active"`
	LocalStopAvailable   bool                        `json:"local_stop_available"`
	GrantDigest          string                      `json:"grant_digest,omitempty"`
	GrantEventHashes     []string                    `json:"grant_event_hashes,omitempty"`
	WorkflowHeadSequence uint64                      `json:"workflow_head_sequence,omitempty"`
	WorkflowHeadHash     string                      `json:"workflow_head_hash,omitempty"`
	VerifiedRuns         []DecisionAcceptanceRunView `json:"verified_runs,omitempty"`
	ActualModelRequests  uint64                      `json:"actual_model_requests,omitempty"`
	ReportRef            *DecisionAcceptanceRef      `json:"report_ref,omitempty"`
}

// nativeBoundedRunAttempt 只保存当前进程的尝试和合作式取消句柄；不得持久化为许可。
type nativeBoundedRunAttempt struct {
	active        bool
	stopAttempted bool
	host          *os.Root
	cancel        context.CancelFunc
}

// claimBoundedRun 在请求任何不透明权限之前消耗唯一启动机会，失败仍不得重试。
func (b *nativeBoundedConsentBridge) claimBoundedRun(req NativeBoundedRunStartRequest, launch app.WorkerDecisionThroughReviewBoundedLaunchReviewV3) (*nativeBoundedConsentSelection, *nativeBoundedRunAttempt, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.selection
	if s == nil || s.review == nil || s.workspace != req.Workspace || s.bundleHash != sha256.Sum256([]byte(req.BundleJSON)) ||
		s.review.ChallengeID != req.ChallengeID || s.review.ReviewDigest != req.ReviewDigest || s.review.HostID != req.HostID ||
		s.review.Scope.LaunchReviewDigest != launch.Digest || s.cancelAttempted || s.revokeAttempted || s.run != nil ||
		!studioDecisionDigest(req.GrantDigest) {
		return nil, nil, errInvalid("exact current native grant start required")
	}
	run := &nativeBoundedRunAttempt{}
	s.run = run
	return s, run, nil
}

// runAck 只投影原请求的稳定身份，不投影执行结果。
func runAck(req NativeBoundedRunReadRequest, launch app.WorkerDecisionThroughReviewBoundedLaunchReviewV3, state string) NativeBoundedRunAck {
	return NativeBoundedRunAck{Workspace: req.Workspace, HostID: req.HostID, WorkflowID: string(launch.Prepared.WorkflowID), TaskID: launch.Prepared.Identity.TaskID, State: state}
}

// readBoundedRunScope 不接收外部状态根替代或通用任务定位。
func readBoundedRunScope(req NativeBoundedRunReadRequest) (studioNativeBoundedBundle, app.TaskScope, app.WorkerDecisionThroughReviewBoundedLaunchReviewV3, error) {
	b, scope, launch, err := studioNativeBoundedScope(NativeBoundedConsentBundleRequest{Workspace: req.Workspace, BundleJSON: req.BundleJSON})
	if err != nil || !app.ValidRuntimeHostControlID(req.HostID) {
		return b, scope, launch, errInvalid("exact frozen bundle and original host locator required")
	}
	return b, scope, launch, nil
}

// StartNativeBoundedRun 仅同进程签发后显式触发；不接受外部 Host/root/许可真值。
func (service *Service) StartNativeBoundedRun(ctx context.Context, req NativeBoundedRunStartRequest) (NativeBoundedRunAck, error) {
	bridge, c := service.nativeBoundedConsentController()
	if c == nil || ctx == nil || ctx.Err() != nil {
		return NativeBoundedRunAck{}, errInvalid("trusted native run unavailable")
	}
	loc := NativeBoundedRunReadRequest{Workspace: req.Workspace, BundleJSON: req.BundleJSON, HostID: req.HostID}
	b, scope, launch, err := readBoundedRunScope(loc)
	if err != nil {
		return NativeBoundedRunAck{}, err
	}
	s, run, err := bridge.claimBoundedRun(req, launch)
	if err != nil {
		return NativeBoundedRunAck{}, err
	}
	unknown := errInvalid("native start attempt unconfirmed; inspect without retry")
	status, err := c.ReadNativeConsentStatus(req.ChallengeID, req.ReviewDigest)
	observed, e := studioNativeBoundedView(*s.review, status)
	if err != nil || e != nil || observed.State != "issued" || observed.GrantDigest != req.GrantDigest || !time.Now().UTC().Before(s.review.Scope.ExpiresAt) {
		return NativeBoundedRunAck{}, unknown
	}
	// 真实 App 仍独立检查进程 epoch、撤销、期限和唯一不透明句柄。
	authorization, err := c.AuthorizationForStart(ctx, req.ChallengeID, req.ReviewDigest)
	if err != nil || authorization == nil {
		return NativeBoundedRunAck{}, unknown
	}
	id, host, err := authorization.NativeHostForStart()
	if err != nil || id != req.HostID || host == nil {
		return NativeBoundedRunAck{}, unknown
	}
	controller := service.api.controller
	runCtx, cancel, err := controller.runContext()
	if err != nil {
		_ = closeStudioBoundedHost(host, nil)
		_ = host.Close()
		return NativeBoundedRunAck{}, unknown
	}
	bridge.mu.Lock()
	run.host, run.cancel, run.active = host, cancel, true
	bridge.mu.Unlock()
	// 只发送范围失效通知，不向 WebView 转发模型正文、参数或原事件。
	err = controller.launch(func() {
		bridge.finishBoundedRun(run, runCtx, func() {
			_, _ = service.api.service.StartWorkerDecisionThroughReviewBoundedV3(runCtx, scope, []byte(b.HandoffJSON), launch, launch.Digest, id, host, nil, authorization)
		})
		controller.push(StreamEvent{Kind: "workflow.status", Workspace: req.Workspace, WorkflowID: string(launch.Prepared.WorkflowID)})
	})
	if err != nil {
		bridge.finishBoundedRun(run, runCtx, func() {})
		return NativeBoundedRunAck{}, unknown
	}
	return runAck(loc, launch, "attempt_registered"), nil
}

// closeStudioBoundedHost 使用新鲜有界上下文，并与同一原物理调度锁的停止请求互斥。
// 调用失败不宣告关闭，随后只允许原宿主冷核，不重试。
func closeStudioBoundedHost(host *os.Root, runCtx context.Context) error {
	short, stop := context.WithTimeout(context.Background(), 2*time.Second)
	defer stop()
	return app.CloseNativeBoundedRuntimeHostV1(short, host, runCtx)
}

// finishBoundedRun 在 App 回调退出后留下原 Host 关闭标记；关闭不等于任务完成。
func (b *nativeBoundedConsentBridge) finishBoundedRun(run *nativeBoundedRunAttempt, ctx context.Context, work func()) {
	defer func() {
		// 生命周期取消与关闭标记在原物理调度锁内顺序确认；失败仅供冷核，不重试。
		_ = closeStudioBoundedHost(run.host, ctx)
		_ = run.host.Close()
		run.cancel()
		b.mu.Lock()
		run.active = false
		b.mu.Unlock()
	}()
	work()
}

// claimBoundedStop 仅返回本进程当前原尝试；重启后的宿主定位无停止权。
func (b *nativeBoundedConsentBridge) claimBoundedStop(req NativeBoundedRunReadRequest) (*nativeBoundedRunAttempt, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.selection
	if s == nil || s.review == nil || s.workspace != req.Workspace || s.bundleHash != sha256.Sum256([]byte(req.BundleJSON)) || s.review.HostID != req.HostID ||
		s.run == nil || !s.run.active || s.run.stopAttempted || s.run.host == nil || s.run.cancel == nil {
		return nil, errInvalid("exact active local attempt required; inspect without retry")
	}
	s.run.stopAttempted = true
	return s.run, nil
}

// StopNativeBoundedRun 只向实际同进程原宿主记录窄停止请求并合作式取消。
func (service *Service) StopNativeBoundedRun(ctx context.Context, req NativeBoundedRunReadRequest) (NativeBoundedRunAck, error) {
	bridge, c := service.nativeBoundedConsentController()
	if c == nil || ctx == nil || ctx.Err() != nil {
		return NativeBoundedRunAck{}, errInvalid("trusted native run unavailable")
	}
	_, _, launch, err := readBoundedRunScope(req)
	if err != nil {
		return NativeBoundedRunAck{}, err
	}
	run, err := bridge.claimBoundedStop(req)
	if err != nil {
		return NativeBoundedRunAck{}, err
	}
	defer run.cancel()
	short, stop := context.WithTimeout(ctx, 2*time.Second)
	defer stop()
	if err = app.RequestRuntimeHostStop(short, run.host, 0); err != nil {
		return NativeBoundedRunAck{}, errInvalid("native stop receipt unconfirmed; inspect without retry")
	}
	return runAck(req, launch, "stop_requested"), nil
}

// boundedHostMatches 核对原已准备坐标，不以控制文件存在推断授权或进程仍存活。
func boundedHostMatches(v app.RuntimeHostServiceStatus, req NativeBoundedRunReadRequest, launch app.WorkerDecisionThroughReviewBoundedLaunchReviewV3) bool {
	return v.HostID == req.HostID && !v.ScopeRecorded && v.SelectedTask != nil &&
		v.SelectedTask.Task == app.TaskID(launch.Prepared.Identity.TaskID) && v.SelectedTask.Revision == 2 &&
		v.SelectedTask.Workflow == string(launch.Prepared.WorkflowID) && v.SelectedTask.DefinitionRevision == launch.Prepared.Identity.Definition.Revision
}

// boundedRunEvidenceView 只有实际 App 全链冷核与原 Host 绑定同时成立时才投影已验证待验收。
func boundedRunEvidenceView(out *NativeBoundedRunView, e app.WorkerDecisionThroughReviewBoundedEvidenceV3, req NativeBoundedRunReadRequest, launch app.WorkerDecisionThroughReviewBoundedLaunchReviewV3) bool {
	expected := workflow.HostLaunchRecordV1{LaunchSHA256: fmt.Sprintf("sha256:%x", sha256.Sum256([]byte("cairn-host-launch-v1:"+req.HostID))), PreparedRevision: 2}
	if !out.CloseRecorded || out.StopRequestRecorded || e.Version != 3 || e.WorkflowID != launch.Prepared.WorkflowID || string(e.TaskID) != out.TaskID || e.TaskRevision != 3 ||
		string(e.GoalID) != out.GoalID || e.GoalRevision != 1 || e.Sequence != 29 || !studioDecisionHash(e.HeadHash) ||
		e.Phase != "waiting_human" || e.HumanAccepted || e.TaskCompleted || e.GoalAdvanced || e.ActualModelRequests != 6 || len(e.Runs) != 5 ||
		e.WriterApproval.Request.HostLaunch != expected || e.ProgramApproval.Request.HostLaunch != expected ||
		e.GrantPin.Validate() != nil || e.WriterApproval.GrantDigest != e.GrantPin.GrantDigest || e.ProgramApproval.GrantDigest != e.GrantPin.GrantDigest ||
		e.WriterApproval.SlotIndex != 1 || e.ProgramApproval.SlotIndex != 2 || e.WriterApproval.GrantEventSequence != 1 || e.ProgramApproval.GrantEventSequence != 2 ||
		!studioDecisionHash(e.WriterApproval.GrantEventHash) || !studioDecisionHash(e.ProgramApproval.GrantEventHash) ||
		e.WriterApproval.GrantEventHash == e.ProgramApproval.GrantEventHash || !studioDecisionDigest(e.ReportRef.SHA256) || e.ReportRef.Bytes <= 0 {
		return false
	}
	roles := []string{"research-a", "research-b", "worker", "program", "review"}
	counts := []uint64{1, 1, 2, 0, 2}
	seen := map[string]bool{}
	rows := make([]DecisionAcceptanceRunView, 0, 5)
	for i, r := range e.Runs {
		if r.StepID != roles[i] || r.RunID == "" || seen[string(r.RunID)] || r.ModelRequests != counts[i] || uint64(len(r.PhysicalRequests)) != counts[i] ||
			r.CreationAnchor.Sequence != 1 || !studioDecisionHash(r.CreationAnchor.EventHash) || r.RunHead.Sequence <= 1 || !studioDecisionHash(r.RunHead.EventHash) ||
			!studioDecisionDigest(r.Output.SHA256) || r.Output.Bytes <= 0 {
			return false
		}
		seen[string(r.RunID)] = true
		rows = append(rows, DecisionAcceptanceRunView{StepID: r.StepID, RunID: string(r.RunID), CreationAnchor: r.CreationAnchor, RunHead: r.RunHead,
			ModelRequests: r.ModelRequests, PhysicalRequests: uint64(len(r.PhysicalRequests)), OutputRef: DecisionAcceptanceRef{SHA256: r.Output.SHA256, Bytes: r.Output.Bytes, MediaType: r.Output.MediaType}})
	}
	out.State = "waiting_human"
	out.GrantDigest = e.GrantPin.GrantDigest
	out.GrantEventHashes = []string{e.WriterApproval.GrantEventHash, e.ProgramApproval.GrantEventHash}
	out.WorkflowHeadSequence = e.Sequence
	out.WorkflowHeadHash = e.HeadHash
	out.VerifiedRuns = rows
	out.ActualModelRequests = e.ActualModelRequests
	out.ReportRef = &DecisionAcceptanceRef{SHA256: e.ReportRef.SHA256, Bytes: e.ReportRef.Bytes, MediaType: e.ReportRef.MediaType}
	return true
}

// ReadNativeBoundedRun 只冷核明确宿主；重启、未知结果、关闭和已消耗均不重建许可。
func (service *Service) ReadNativeBoundedRun(ctx context.Context, req NativeBoundedRunReadRequest) (NativeBoundedRunView, error) {
	bridge, c := service.nativeBoundedConsentController()
	if c == nil || ctx == nil || ctx.Err() != nil {
		return NativeBoundedRunView{}, errInvalid("trusted native run unavailable")
	}
	b, scope, launch, err := readBoundedRunScope(req)
	if err != nil {
		return NativeBoundedRunView{}, err
	}
	out := NativeBoundedRunView{Version: 3, Workspace: req.Workspace, HostID: req.HostID, WorkflowID: string(launch.Prepared.WorkflowID), TaskID: launch.Prepared.Identity.TaskID,
		GoalID: launch.Prepared.Identity.GoalID, LaunchReviewDigest: launch.Digest, State: "host_receipt_only"}
	ctx, cancel := context.WithTimeout(ctx, studioDecisionTimeout)
	defer cancel()
	first, err := service.api.service.InspectRuntimeHostService(ctx, scope.Workspace, scope.StateDir, req.HostID, 0)
	if err != nil || !boundedHostMatches(first, req, launch) {
		return NativeBoundedRunView{}, errInvalid("exact host receipts unavailable; inspect again")
	}
	out.StopRequestRecorded, out.CloseRecorded = first.StopRequestRecorded, first.CloseRecorded
	if first.CloseRecorded {
		if !first.StopRequestRecorded {
			e, err := service.api.service.ReadWorkerDecisionThroughReviewBoundedEvidenceV3(ctx, scope, []byte(b.HandoffJSON), launch)
			if err == nil {
				boundedRunEvidenceView(&out, e, req, launch)
			}
		}
		again, err := service.api.service.InspectRuntimeHostService(ctx, scope.Workspace, scope.StateDir, req.HostID, 0)
		if err != nil || !boundedHostMatches(again, req, launch) || first.StopRequestRecorded != again.StopRequestRecorded || first.CloseRecorded != again.CloseRecorded {
			return NativeBoundedRunView{}, errInvalid("host receipts changed during read; inspect again")
		}
	}
	bridge.mu.Lock()
	defer bridge.mu.Unlock()
	s := bridge.selection
	if s == nil {
		bridge.coldObserved = true
	}
	if s != nil && s.review != nil && s.workspace == req.Workspace && s.bundleHash == sha256.Sum256([]byte(req.BundleJSON)) && s.review.HostID == req.HostID && s.run != nil {
		out.LocalStartAttempted = true
		out.LocalCallbackActive = s.run.active
		out.LocalStopAvailable = s.run.active && !s.run.stopAttempted && !first.CloseRecorded && !first.StopRequestRecorded
	}
	return out, ctx.Err()
}
