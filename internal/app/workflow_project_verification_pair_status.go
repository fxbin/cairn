//go:build darwin || linux

// [INPUT]: 精确本机原工作区、状态目录、显式配置、领取标识及其计划摘要。
// [OUTPUT]: 有界双读的原领取与历史两检查结算状态，不返回参数或输出正文。
// [POS]: 只读观察；不装配模型、不查询 Docker、不判断活性、不授权验收或恢复。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/cairn/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/cairn/internal/contract"
)

const (
	ProjectVerificationPairNotObservedV1  = "not_observed_in_selected_scope"
	ProjectVerificationPairUnconfirmedV1  = "claim_recorded_result_unconfirmed"
	ProjectVerificationPairChecksPassedV1 = "settled_checks_passed"
	ProjectVerificationPairChecksFailedV1 = "settled_checks_failed"
	ProjectVerificationPairUnavailableV1  = "unavailable"
)

// ProjectVerificationPairStatusRequest 只选择原领取与独立提供的原计划摘要，不接受结果或审批。
type ProjectVerificationPairStatusRequest struct {
	LaunchID           string `json:"launch_id"`
	ExpectedPlanDigest string `json:"expected_plan_digest"`
}

// ProjectVerificationPairStatus 表示原历史证据观察，不重核当前任务或项目文件。
// 未决及不可用不证明程序未执行；任何返回状态均不产生执行、恢复或验收权限。
type ProjectVerificationPairStatus struct {
	Version                    int                                  `json:"version"`
	LaunchID                   string                               `json:"launch_id"`
	ExpectedPlanDigest         string                               `json:"expected_plan_digest"`
	Status                     string                               `json:"status"`
	WorkspaceHash              string                               `json:"workspace_hash,omitempty"`
	StateScopeHash             string                               `json:"state_scope_hash,omitempty"`
	ConfigFingerprint          string                               `json:"config_fingerprint,omitempty"`
	IndexObserved              bool                                 `json:"index_observed"`
	ObservationComplete        bool                                 `json:"observation_complete"`
	ClaimObserved              bool                                 `json:"claim_observed"`
	ResultObserved             bool                                 `json:"result_observed"`
	HistoricalClaimCount       int                                  `json:"historical_claim_count"`
	HistoricalUnconfirmedCount int                                  `json:"historical_unconfirmed_count"`
	HistoricalSettledCount     int                                  `json:"historical_settled_count"`
	ClaimDigest                string                               `json:"claim_digest,omitempty"`
	ClaimRef                   *contract.Ref                        `json:"claim_ref,omitempty"`
	ReviewDigest               string                               `json:"review_digest,omitempty"`
	TaskID                     string                               `json:"task_id,omitempty"`
	TaskRevision               uint64                               `json:"task_revision,omitempty"`
	CriterionID                string                               `json:"criterion_id,omitempty"`
	ClaimedAt                  *time.Time                           `json:"claimed_at,omitempty"`
	FinishedAt                 *time.Time                           `json:"finished_at,omitempty"`
	HistoricalChecks           []ProjectVerificationPairCheckReview `json:"historical_checks,omitempty"`
	ReadOnly                   bool                                 `json:"read_only"`
	HistoricalOnly             bool                                 `json:"historical_only"`
	CurrentTaskVerified        bool                                 `json:"current_task_verified"`
	CurrentWorkspaceVerified   bool                                 `json:"current_workspace_verified"`
	HostLiveness               string                               `json:"host_liveness"`
	ContainerLiveness          string                               `json:"container_liveness"`
	DispatchAuthorized         bool                                 `json:"dispatch_authorized"`
	RecoveryAuthorized         bool                                 `json:"recovery_authorized"`
	AcceptanceGranted          bool                                 `json:"acceptance_granted"`
	TaskCompletionAuthorized   bool                                 `json:"task_completion_authorized"`
	MemoryWriteAuthorized      bool                                 `json:"memory_write_authorized"`
}

// newProjectVerificationPairStatusV1 创建不含任何未核实领取或终态数据的默认不可用观察。
func newProjectVerificationPairStatusV1(req ProjectVerificationPairStatusRequest) ProjectVerificationPairStatus {
	v := ProjectVerificationPairStatus{Version: workflow.ProjectVerificationPairVersionV1,
		Status: ProjectVerificationPairUnavailableV1, ReadOnly: true, HistoricalOnly: true, HostLiveness: "not_observed", ContainerLiveness: "not_observed"}
	if validProjectVerificationPairStatusRequestV1(req) {
		v.LaunchID, v.ExpectedPlanDigest = req.LaunchID, req.ExpectedPlanDigest
	}
	return v
}

// validProjectVerificationPairStatusRequestV1 要求明确的合法领取身份与非零完整计划摘要。
func validProjectVerificationPairStatusRequestV1(req ProjectVerificationPairStatusRequest) bool {
	return workflow.DefinitionID(req.LaunchID).Valid() && projectVerificationPairReviewDigestPin(req.ExpectedPlanDigest)
}

// projectVerificationPairStatusHistoricalClaimV1 核对独立领取及其原计划。没有终态也必须实际
// 冷读原领取内容制品，校验时间、原摘要、原两 Ask 顺序和真实冻结审阅摘要。
func projectVerificationPairStatusHistoricalClaimV1(reader projectVerificationPairReviewReader, start workflowsqlite.ScheduleContinuationRecord, id, hash, stateHash string) (ProjectVerificationPairClaim, workflow.ProjectVerificationPairPlanV1, contract.Ref, error) {
	var empty ProjectVerificationPairClaim
	var emptyPlan workflow.ProjectVerificationPairPlanV1
	var emptyRef contract.Ref
	claim, err := decodeProjectVerificationPairReviewRecord[ProjectVerificationPairClaim](start, projectVerificationPairReviewClaimDomain)
	if err != nil || claim.Version != workflow.ProjectVerificationPairVersionV1 || claim.LaunchID != id ||
		claim.WorkspaceHash != hash || claim.StateScopeHash != stateHash || !claim.StartedAt.Equal(start.ConfirmedAt) ||
		claim.Anchor.TaskRevision != claim.TaskRevision || claim.Anchor.DefinitionRevision != claim.Definition.Revision ||
		!projectVerificationPairReviewDigestPin(claim.Anchor.Digest) || claim.Definition.Validate() != nil ||
		claim.Definition.ID != taskPlanDefinitionID(TaskID(claim.TaskID)) {
		return empty, emptyPlan, emptyRef, ErrStateCorrupt
	}
	ref := contract.Ref{SHA256: projectVerificationPairSHA(start.Body), Bytes: int64(len(start.Body)), MediaType: "application/json"}
	claimRaw, err := projectVerificationPairReviewRef(reader, ref, "application/json", projectVerificationPairReviewRecordMax, false)
	if err != nil || !bytes.Equal(claimRaw, start.Body) || ref.SHA256 == claim.PlanRef.SHA256 {
		return empty, emptyPlan, emptyRef, ErrStateCorrupt
	}
	planRaw, err := projectVerificationPairReviewRef(reader, claim.PlanRef, "application/json", workflow.ProjectVerificationPairMaxPlanBytesV1, false)
	if err != nil {
		return empty, emptyPlan, emptyRef, err
	}
	p, err := workflow.DecodeProjectVerificationPairPlanV1(planRaw)
	if err != nil {
		return empty, emptyPlan, emptyRef, err
	}
	digest, err := p.Digest()
	if err != nil || digest != claim.PlanDigest || p.LaunchID != id || p.WorkspaceHash != hash || p.StateScopeHash != stateHash ||
		p.TaskID != claim.TaskID || p.TaskRevision != claim.TaskRevision || p.AcceptanceDigest != claim.AcceptanceDigest {
		return empty, emptyPlan, emptyRef, ErrStateCorrupt
	}
	for i, ask := range claim.Approvals {
		if ask.CommandID != p.Commands[i].ID || ask.Effect != "ask" || ask.RuleID != "verification_process_execution" || !projectVerificationPairReviewDigestPin(ask.Fingerprint) {
			return empty, emptyPlan, emptyRef, ErrStateCorrupt
		}
	}
	if claim.Approvals[0].Fingerprint == claim.Approvals[1].Fingerprint {
		return empty, emptyPlan, emptyRef, ErrStateCorrupt
	}
	preview := ProjectVerificationPairPreview{Version: claim.Version, Plan: p, Anchor: claim.Anchor, Definition: claim.Definition,
		PlanDigest: digest, Approvals: claim.Approvals, ReviewOnly: true}
	review, err := projectVerificationPairReviewDigest(preview)
	if err != nil || review != claim.ReviewDigest || !projectVerificationPairReviewDigestPin(review) {
		return empty, emptyPlan, emptyRef, ErrStateCorrupt
	}
	return claim, p, ref, nil
}

// projectVerificationPairStatusSnapshotV1 严格遍历全有界私有索引，拒绝未知/孤立/冲突记录。
// 只对选择项从显式原配置重算 Ask；其它历史来自各自冻结配置，不反推当前策略或任务。
func projectVerificationPairStatusSnapshotV1(ctx context.Context, reader projectVerificationPairReviewReader, scope TaskScope, hash, stateHash string, req ProjectVerificationPairStatusRequest, records map[string]workflowsqlite.ScheduleContinuationRecord) (ProjectVerificationPairStatus, error) {
	unavailable := newProjectVerificationPairStatusV1(req)
	view := unavailable
	view.WorkspaceHash, view.StateScopeHash, view.ConfigFingerprint = hash, stateHash, scope.Config.Fingerprint()
	view.Status = ProjectVerificationPairNotObservedV1
	if reader == nil || len(records) > workflowsqlite.ProjectVerificationPairReservationRecordLimit {
		return unavailable, ErrStateCorrupt
	}
	launches := make(map[string]bool)
	for key := range records {
		prefix, id, ok := strings.Cut(key, ":")
		if !ok || (prefix != "start" && prefix != "result") || !workflow.DefinitionID(id).Valid() {
			return unavailable, ErrStateCorrupt
		}
		launches[id] = true
	}
	ids := make([]string, 0, len(launches))
	for id := range launches {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	containers := make(map[string]bool, len(records))
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return unavailable, err
		}
		start, found := records["start:"+id]
		if !found {
			return unavailable, ErrStateCorrupt
		}
		claim, plan, ref, err := projectVerificationPairStatusHistoricalClaimV1(reader, start, id, hash, stateHash)
		if err != nil {
			return unavailable, err
		}
		view.HistoricalClaimCount++
		_, settled := records["result:"+id]
		var evidence projectVerificationPairReviewEvidence
		if settled {
			evidence, err = readProjectVerificationPairReviewEvidence(reader, ProjectVerificationPairReviewRequest{LaunchID: id, ExpectedPlanDigest: claim.PlanDigest, CriterionID: plan.CriterionID}, hash, stateHash, records)
			if err != nil || evidence.claimDigest != start.Digest || !reflect.DeepEqual(evidence.plan, plan) || evidence.terminal.ClaimRef != ref {
				return unavailable, ErrStateCorrupt
			}
			for _, cmd := range evidence.results {
				if containers[cmd.Receipt.ContainerID] {
					return unavailable, ErrStateCorrupt
				}
				containers[cmd.Receipt.ContainerID] = true
			}
			view.HistoricalSettledCount++
		} else {
			view.HistoricalUnconfirmedCount++
		}
		if id != req.LaunchID {
			continue
		}
		if claim.PlanDigest != req.ExpectedPlanDigest || plan.Baseline.ConfigFingerprint != scope.Config.Fingerprint() {
			return unavailable, ErrTaskConflict
		}
		commands, err := projectVerificationPairCommands(scope.Config)
		if err != nil || !reflect.DeepEqual(commands, plan.Commands) {
			return unavailable, ErrTaskConflict
		}
		asks, err := projectVerificationPairAsks(scope, hash, plan)
		if err != nil || asks != claim.Approvals {
			return unavailable, ErrTaskConflict
		}
		view.ClaimObserved = true
		view.ClaimDigest, view.ClaimRef, view.ReviewDigest = start.Digest, &ref, claim.ReviewDigest
		view.TaskID, view.TaskRevision, view.CriterionID = claim.TaskID, claim.TaskRevision, plan.CriterionID
		view.ClaimedAt = &claim.StartedAt
		view.Status = ProjectVerificationPairUnconfirmedV1
		if settled {
			view.ResultObserved = true
			view.FinishedAt = &evidence.terminal.FinishedAt
			view.Status = ProjectVerificationPairChecksPassedV1
			for i, item := range evidence.results {
				r := item.Receipt
				view.HistoricalChecks = append(view.HistoricalChecks, ProjectVerificationPairCheckReview{
					CommandID: item.CommandID, CommandIndex: i, ArgumentsSHA256: r.ArgumentsSHA256, ContainerID: r.ContainerID,
					Outcome: r.Outcome, ExitCode: r.ExitCode, OutputSHA256: r.OutputSHA256, OutputBytes: r.OutputBytes,
					ResultRef: evidence.terminal.ResultRefs[i], OutputRef: item.OutputRef,
				})
				if r.Outcome != "completed" {
					view.Status = ProjectVerificationPairChecksFailedV1
				}
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return unavailable, err
	}
	view.IndexObserved, view.ObservationComplete = true, true
	return view, nil
}

// projectVerificationPairStatusAbsentV1 仅观察选定索引及其 SQLite 边车与制品根都准确不存在。
// 它不是原任务从未执行的证明；错误或链接均不解释为空。
func projectVerificationPairStatusAbsentV1(scope TaskScope, hash string) error {
	db := filepath.Join(filepath.Dir(scope.databasePath(hash)), "project-verification-pair.db")
	for _, p := range []string{db, db + "-wal", db + "-shm", db + "-journal", projectVerificationPairArtifactRoot(scope, hash)} {
		if _, err := os.Lstat(p); !errors.Is(err, os.ErrNotExist) {
			return ErrStateCorrupt
		}
	}
	return nil
}

// projectVerificationPairStatusSameFileV1 限制双读观察为同一次实际数据库文件身份。
// 不据此推断历史物理连续性，或把同一摘要转为执行许可。
func projectVerificationPairStatusSameFileV1(before, after os.FileInfo) bool {
	return before != nil && after != nil && os.SameFile(before, after) && before.Size() == after.Size() && before.Mode() == after.Mode() && before.ModTime().Equal(after.ModTime())
}

// InspectWorkflowProjectVerificationPairStatus 只读原独立索引及有界制品，在两个完整一致
// 的读窗口返回历史事实；不取得执行租约、不调用 Docker、不读当前 Task 或工作区正文。
// 无法核对的观察只返回安全 unavailable 及错误，不携带部分原领取或终态。
func (service Service) InspectWorkflowProjectVerificationPairStatus(ctx context.Context, input TaskScope, req ProjectVerificationPairStatusRequest) (view ProjectVerificationPairStatus, err error) {
	unavailable := newProjectVerificationPairStatusV1(req)
	view = unavailable
	if !validProjectVerificationPairStatusRequestV1(req) {
		return unavailable, ErrTaskConflict
	}
	if err := ctx.Err(); err != nil {
		return unavailable, err
	}
	scope, hash, stateHash, err := projectVerificationPairScope(input)
	if err != nil {
		return unavailable, err
	}
	workspaceInfo, err := os.Lstat(scope.Workspace)
	if err != nil || !workspaceInfo.IsDir() {
		return unavailable, ErrTaskConflict
	}
	confirmScope := func() error {
		current, h, s, err := projectVerificationPairScope(input)
		wi, e := os.Lstat(scope.Workspace)
		if err != nil || e != nil || current.Workspace != scope.Workspace || current.StateDir != scope.StateDir || h != hash || s != stateHash || !os.SameFile(workspaceInfo, wi) {
			return ErrTaskConflict
		}
		return ctx.Err()
	}
	db := filepath.Join(filepath.Dir(scope.databasePath(hash)), "project-verification-pair.db")
	before, statErr := projectVerificationPairPrivateFile(db)
	if errors.Is(statErr, os.ErrNotExist) {
		if err := projectVerificationPairStatusAbsentV1(scope, hash); err != nil {
			return unavailable, err
		}
		if err := confirmScope(); err != nil {
			return unavailable, err
		}
		if err := projectVerificationPairStatusAbsentV1(scope, hash); err != nil {
			return unavailable, err
		}
		view.WorkspaceHash, view.StateScopeHash, view.ConfigFingerprint = hash, stateHash, scope.Config.Fingerprint()
		view.Status = ProjectVerificationPairNotObservedV1
		view.ObservationComplete = true
		return view, nil
	}
	if statErr != nil {
		return unavailable, statErr
	}
	store, err := openProjectVerificationPairStore(ctx, scope, hash, true)
	if err != nil {
		return unavailable, err
	}
	defer func() {
		if e := store.Close(); e != nil {
			view = unavailable
			err = errors.Join(err, e)
		}
	}()
	reader := projectVerificationPairReviewPrivateReader{scope: scope, hash: hash}
	first, err := store.ReadProjectVerificationPairReservationSnapshotV1(ctx)
	if err != nil {
		return unavailable, err
	}
	if err := projectVerificationPairEmptyHistoryArtifactAbsentV1(scope, hash, first); err != nil {
		return unavailable, err
	}
	observed, err := projectVerificationPairStatusSnapshotV1(ctx, reader, scope, hash, stateHash, req, first)
	if err != nil {
		return unavailable, err
	}
	second, err := store.ReadProjectVerificationPairReservationSnapshotV1(ctx)
	if err != nil || !reflect.DeepEqual(first, second) {
		return unavailable, ErrTaskConflict
	}
	if err := projectVerificationPairEmptyHistoryArtifactAbsentV1(scope, hash, second); err != nil {
		return unavailable, err
	}
	confirmed, err := projectVerificationPairStatusSnapshotV1(ctx, reader, scope, hash, stateHash, req, second)
	if err != nil || !reflect.DeepEqual(observed, confirmed) {
		return unavailable, ErrTaskConflict
	}
	if err := confirmScope(); err != nil {
		return unavailable, err
	}
	after, err := projectVerificationPairPrivateFile(db)
	if err != nil || !projectVerificationPairStatusSameFileV1(before, after) {
		return unavailable, ErrTaskConflict
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if _, e := os.Lstat(db + suffix); !errors.Is(e, os.ErrNotExist) {
			return unavailable, ErrStateCorrupt
		}
	}
	if err := ctx.Err(); err != nil {
		return unavailable, err
	}
	return confirmed, nil
}
