//go:build darwin || linux

// [INPUT]: 明确选择的单次离线验证、原任务修订和一条验收标准。
// [OUTPUT]: 冷读唯一领取、独立的两份实际命令结果及原始输出摘要，给出仅供审阅的检查结果。
// [POS]: 只读事实核验；不运行命令、创建制品、完成任务、复用权限或写入记忆。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/capabilities/task"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/cairn/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/cairn/internal/contract"
)

const (
	projectVerificationPairReviewClaimDomain    = "cairn.workflow.offline-project-verification-pair.claim.v1"
	projectVerificationPairReviewTerminalDomain = "cairn.workflow.offline-project-verification-pair.result.v1"
	projectVerificationPairReviewRecordMax      = 8192
	projectVerificationPairReviewOutputMax      = 256 << 10
)

// ProjectVerificationPairReviewRequest 只定位私有索引的原领取，不接受调用方自报结果引用。
type ProjectVerificationPairReviewRequest struct {
	LaunchID           string `json:"launch_id"`
	ExpectedPlanDigest string `json:"expected_plan_digest"`
	CriterionID        string `json:"criterion_id"`
}

// ProjectVerificationPairCheckReview 返回单个原命令的结果元数据，不返回参数、输出正文或授权。
type ProjectVerificationPairCheckReview struct {
	CommandID       string       `json:"command_id"`
	CommandIndex    int          `json:"command_index"`
	ArgumentsSHA256 string       `json:"arguments_sha256"`
	ContainerID     string       `json:"container_id"`
	Outcome         string       `json:"outcome"`
	ExitCode        int          `json:"exit_code"`
	OutputSHA256    string       `json:"output_sha256"`
	OutputBytes     int64        `json:"output_bytes"`
	ResultRef       contract.Ref `json:"result_ref"`
	OutputRef       contract.Ref `json:"output_ref"`
}

// ProjectVerificationPairReview 是局部、历史、只读检查结果，永远不是任务验收或新执行许可。
type ProjectVerificationPairReview struct {
	Version                  int                                   `json:"version"`
	LaunchID                 string                                `json:"launch_id"`
	PlanDigest               string                                `json:"plan_digest"`
	ClaimDigest              string                                `json:"claim_digest"`
	ClaimRef                 contract.Ref                          `json:"claim_ref"`
	TaskID                   string                                `json:"task_id"`
	TaskRevision             uint64                                `json:"task_revision"`
	AcceptanceDigest         string                                `json:"acceptance_digest"`
	CriterionID              string                                `json:"criterion_id"`
	Checks                   [2]ProjectVerificationPairCheckReview `json:"checks"`
	ChecksPassed             bool                                  `json:"checks_passed"`
	Status                   string                                `json:"status"`
	ReviewOnly               bool                                  `json:"review_only"`
	AcceptanceGranted        bool                                  `json:"acceptance_granted"`
	ExecutionAuthority       bool                                  `json:"execution_authority"`
	TaskCompletionAuthorized bool                                  `json:"task_completion_authorized"`
	MemoryWriteAuthorized    bool                                  `json:"memory_write_authorized"`
}

type projectVerificationPairReviewReader interface {
	OpenBounded(contract.Ref, int64) ([]byte, error)
}

// projectVerificationPairReviewPrivateReader 复用写入方的严格私有制品读口。
// 不跟随根或分桶符号链接，不接受多硬链接、非私有权限或变更实体。
type projectVerificationPairReviewPrivateReader struct {
	scope TaskScope
	hash  string
}

func (r projectVerificationPairReviewPrivateReader) OpenBounded(ref contract.Ref, maximum int64) ([]byte, error) {
	return readProjectVerificationPairArtifact(r.scope, r.hash, ref, maximum)
}

type projectVerificationPairReviewEvidence struct {
	plan        workflow.ProjectVerificationPairPlanV1
	claim       ProjectVerificationPairClaim
	claimDigest string
	terminal    ProjectVerificationPairTerminal
	results     [2]ProjectVerificationPairCommandResult
}

func projectVerificationPairReviewSHA(raw []byte) string {
	return fmt.Sprintf("sha256:%x", sha256.Sum256(raw))
}

func projectVerificationPairReviewHex(raw string) bool {
	if len(raw) != 64 || strings.Trim(raw, "0") == "" || strings.ToLower(raw) != raw {
		return false
	}
	_, err := hex.DecodeString(raw)
	return err == nil
}

func projectVerificationPairReviewDigestPin(s string) bool {
	raw, ok := strings.CutPrefix(s, "sha256:")
	return ok && projectVerificationPairReviewHex(raw)
}

func validProjectVerificationPairReviewRequest(r ProjectVerificationPairReviewRequest) bool {
	return workflow.DefinitionID(r.LaunchID).Valid() &&
		projectVerificationPairReviewDigestPin(r.ExpectedPlanDigest) &&
		contract.ValidAcceptanceIdentifier(r.CriterionID)
}

func projectVerificationPairReviewRef(reader projectVerificationPairReviewReader, ref contract.Ref, media string, maximum int64, allowEmpty bool) ([]byte, error) {
	if reader == nil || !projectVerificationPairReviewDigestPin(ref.SHA256) ||
		ref.MediaType != media || ref.TruncatedPreview != "" || ref.Bytes < 0 ||
		(!allowEmpty && ref.Bytes == 0) || ref.Bytes > maximum {
		return nil, ErrStateCorrupt
	}
	raw, err := reader.OpenBounded(ref, maximum)
	if err != nil || int64(len(raw)) != ref.Bytes || projectVerificationPairReviewSHA(raw) != ref.SHA256 {
		return nil, ErrStateCorrupt
	}
	return raw, nil
}

func decodeProjectVerificationPairReviewCanonical[T any](raw []byte) (T, error) {
	var zero T
	var v T
	if json.Unmarshal(raw, &v) != nil {
		return zero, ErrStateCorrupt
	}
	body, err := canonicaljson.Marshal(v)
	if err != nil || !bytes.Equal(body, raw) {
		return zero, ErrStateCorrupt
	}
	return v, nil
}

func decodeProjectVerificationPairReviewRecord[T any](record workflowsqlite.ScheduleContinuationRecord, domain string) (T, error) {
	var zero T
	if len(record.Body) < 1 || len(record.Body) > projectVerificationPairReviewRecordMax ||
		record.RevokedAt != nil || record.ConfirmedAt.IsZero() {
		return zero, ErrStateCorrupt
	}
	v, err := decodeProjectVerificationPairReviewCanonical[T](record.Body)
	if err != nil {
		return zero, err
	}
	digest, err := canonicaljson.Fingerprint(domain, v)
	if err != nil || !projectVerificationPairReviewDigestPin(record.Digest) || digest != record.Digest {
		return zero, ErrStateCorrupt
	}
	return v, nil
}

// readProjectVerificationPairReviewEvidence independently checks the only immutable start/result
// index pair and both original output artifacts. No evidence is inferred from a claim alone.
func readProjectVerificationPairReviewEvidence(reader projectVerificationPairReviewReader, request ProjectVerificationPairReviewRequest,
	hash, stateHash string, records map[string]workflowsqlite.ScheduleContinuationRecord) (projectVerificationPairReviewEvidence, error) {
	var empty projectVerificationPairReviewEvidence
	if !validProjectVerificationPairReviewRequest(request) {
		return empty, ErrTaskConflict
	}
	start, startFound := records["start:"+request.LaunchID]
	terminal, terminalFound := records["result:"+request.LaunchID]
	if !startFound && !terminalFound {
		return empty, ErrWorkflowNotFound
	}
	if !startFound {
		return empty, ErrStateCorrupt
	}
	if !terminalFound {
		return empty, fmt.Errorf("%w: project verification results not confirmed; do not retry", ErrTaskUnverified)
	}
	claim, err := decodeProjectVerificationPairReviewRecord[ProjectVerificationPairClaim](start, projectVerificationPairReviewClaimDomain)
	if err != nil {
		return empty, err
	}
	end, err := decodeProjectVerificationPairReviewRecord[ProjectVerificationPairTerminal](terminal, projectVerificationPairReviewTerminalDomain)
	if err != nil {
		return empty, err
	}
	if claim.Version != workflow.ProjectVerificationPairVersionV1 || end.Version != claim.Version ||
		claim.LaunchID != request.LaunchID || end.LaunchID != claim.LaunchID ||
		claim.WorkspaceHash != hash || end.WorkspaceHash != hash ||
		claim.StateScopeHash != stateHash || end.StateScopeHash != stateHash ||
		claim.PlanDigest != request.ExpectedPlanDigest || end.PlanDigest != claim.PlanDigest ||
		end.ClaimDigest != start.Digest || claim.StartedAt.IsZero() ||
		!claim.StartedAt.Equal(start.ConfirmedAt) || !end.StartedAt.Equal(claim.StartedAt) ||
		!end.StartedAt.Equal(terminal.ConfirmedAt) || !end.FinishedAt.After(end.StartedAt) ||
		!end.CleanupConfirmed || end.State != "results_recorded" ||
		claim.Anchor.TaskRevision != claim.TaskRevision || claim.Anchor.DefinitionRevision == 0 ||
		claim.Anchor.DefinitionRevision != claim.Definition.Revision || !projectVerificationPairReviewDigestPin(claim.Anchor.Digest) {
		return empty, ErrStateCorrupt
	}
	claimRaw, err := projectVerificationPairReviewRef(reader, end.ClaimRef, "application/json", projectVerificationPairReviewRecordMax, false)
	if err != nil || !bytes.Equal(claimRaw, start.Body) {
		return empty, ErrStateCorrupt
	}
	planRaw, err := projectVerificationPairReviewRef(reader, claim.PlanRef, "application/json", workflow.ProjectVerificationPairMaxPlanBytesV1, false)
	if err != nil {
		return empty, err
	}
	plan, err := workflow.DecodeProjectVerificationPairPlanV1(planRaw)
	if err != nil {
		return empty, err
	}
	planDigest, err := plan.Digest()
	if err != nil || planDigest != request.ExpectedPlanDigest || plan.LaunchID != claim.LaunchID ||
		plan.WorkspaceHash != hash || plan.StateScopeHash != stateHash ||
		plan.TaskID != claim.TaskID || plan.TaskRevision != claim.TaskRevision || plan.AcceptanceDigest != claim.AcceptanceDigest {
		return empty, ErrStateCorrupt
	}
	if plan.CriterionID != request.CriterionID {
		return empty, ErrTaskConflict
	}
	preview := ProjectVerificationPairPreview{Version: claim.Version, Plan: plan, Anchor: claim.Anchor,
		Definition: claim.Definition, PlanDigest: planDigest, Approvals: claim.Approvals, ReviewOnly: true}
	reviewDigest, err := projectVerificationPairReviewDigest(preview)
	if err != nil || reviewDigest != claim.ReviewDigest || !projectVerificationPairReviewDigestPin(claim.ReviewDigest) {
		return empty, ErrStateCorrupt
	}

	// 领取、计划及两个命令结果必须是不同证据。两个独立命令的原输出可以完全相同。
	seen := map[string]bool{end.ClaimRef.SHA256: true}
	for _, ref := range []contract.Ref{claim.PlanRef, end.ResultRefs[0], end.ResultRefs[1]} {
		if seen[ref.SHA256] {
			return empty, ErrStateCorrupt
		}
		seen[ref.SHA256] = true
	}
	var result [2]ProjectVerificationPairCommandResult
	for i, ref := range end.ResultRefs {
		raw, err := projectVerificationPairReviewRef(reader, ref, "application/json", projectVerificationPairReviewRecordMax, false)
		if err != nil {
			return empty, err
		}
		item, err := decodeProjectVerificationPairReviewCanonical[ProjectVerificationPairCommandResult](raw)
		if err != nil {
			return empty, err
		}
		cmd := plan.Commands[i]
		args, err := workflow.ProjectVerificationPairCommandArgumentsV1(cmd)
		approved := claim.Approvals[i]
		r := item.Receipt
		if err != nil || item.Version != claim.Version || item.LaunchID != claim.LaunchID ||
			item.WorkspaceHash != hash || item.StateScopeHash != stateHash ||
			item.PlanDigest != planDigest || item.ClaimDigest != start.Digest ||
			item.CommandIndex != i || item.CommandID != cmd.ID || approved.CommandID != cmd.ID ||
			approved.Effect != "ask" || approved.RuleID == "" ||
			!projectVerificationPairReviewDigestPin(approved.Fingerprint) || item.ApprovalFingerprint != approved.Fingerprint ||
			r.CommandIndex != i || r.ID != cmd.ID || r.ArgumentsSHA256 != projectVerificationPairReviewSHA(cmd.Arguments) ||
			!projectVerificationPairReviewHex(r.ContainerID) || !r.Started || !r.Terminal || !r.ContainerRemoved ||
			!r.RuntimeVerified || !r.MountVerified || r.OutputCapped ||
			r.ImageID != plan.Program.ImageID || r.DaemonID != plan.Program.DockerDaemonID ||
			r.BeforeObservation != plan.Baseline.Observation || r.AfterObservation != plan.Baseline.Observation ||
			r.ExitCode < 0 || r.ExitCode > 255 ||
			!(r.Outcome == "completed" && r.ExitCode == 0 || r.Outcome == "failed" && r.ExitCode != 0) ||
			r.OutputBytes != item.OutputRef.Bytes || r.OutputSHA256 != item.OutputRef.SHA256 ||
			seen[item.OutputRef.SHA256] || r.OutputBytes > int64(args.MaxOutputBytes) {
			return empty, ErrStateCorrupt
		}
		output, err := projectVerificationPairReviewRef(reader, item.OutputRef, "application/octet-stream", projectVerificationPairReviewOutputMax, true)
		if err != nil || !bytes.Equal(contract.Redact(output), output) {
			return empty, ErrStateCorrupt
		}
		result[i] = item
	}
	if result[0].Receipt.ContainerID == result[1].Receipt.ContainerID ||
		claim.Approvals[0].Fingerprint == claim.Approvals[1].Fingerprint {
		return empty, ErrStateCorrupt
	}
	return projectVerificationPairReviewEvidence{plan: plan, claim: claim, claimDigest: start.Digest, terminal: end, results: result}, nil
}

func projectVerificationPairCriterionReview(e projectVerificationPairReviewEvidence, acceptance contract.AcceptanceContract,
	criterionID string) (ProjectVerificationPairReview, error) {
	var empty ProjectVerificationPairReview
	if acceptance.Validate() != nil || acceptance.Digest != e.plan.AcceptanceDigest ||
		criterionID != e.plan.CriterionID || !contract.ValidAcceptanceIdentifier(criterionID) {
		return empty, ErrTaskUnverified
	}
	position := slices.IndexFunc(acceptance.Criteria, func(c contract.AcceptanceCriterion) bool {
		return c.ID == criterionID
	})
	if position < 0 {
		return empty, ErrTaskUnverified
	}
	criterion := acceptance.Criteria[position]
	if len(criterion.Checks) != 2 || !slices.Contains(criterion.Checks, e.plan.Commands[0].ID) ||
		!slices.Contains(criterion.Checks, e.plan.Commands[1].ID) {
		return empty, ErrTaskUnverified
	}
	result := ProjectVerificationPairReview{
		Version: e.claim.Version, LaunchID: e.claim.LaunchID, PlanDigest: e.claim.PlanDigest,
		ClaimDigest: e.claimDigest, ClaimRef: e.terminal.ClaimRef,
		TaskID: e.claim.TaskID, TaskRevision: e.claim.TaskRevision, AcceptanceDigest: acceptance.Digest,
		CriterionID: criterionID, Status: "checks_passed", ChecksPassed: true, ReviewOnly: true,
	}
	for i, item := range e.results {
		r := item.Receipt
		result.Checks[i] = ProjectVerificationPairCheckReview{CommandID: item.CommandID, CommandIndex: i,
			ArgumentsSHA256: r.ArgumentsSHA256, ContainerID: r.ContainerID, Outcome: r.Outcome, ExitCode: r.ExitCode,
			OutputSHA256: r.OutputSHA256, OutputBytes: r.OutputBytes, ResultRef: e.terminal.ResultRefs[i], OutputRef: item.OutputRef}
		if r.Outcome != "completed" {
			result.Status, result.ChecksPassed = "checks_failed", false
		}
	}
	return result, nil
}

// projectVerificationPairReviewLocalBase 仅按原规范计划中的明确模式分流。
// 不从任务来源是否存在推断模式，也不允许把未知模式交给旧 Issue 读取器。
func projectVerificationPairReviewLocalBase(plan workflow.ProjectVerificationPairPlanV1) (string, error) {
	switch plan.Mode {
	case workflow.ProjectVerificationPairModeV1:
		return "", nil
	case workflow.ProjectVerificationPairLocalModeV1:
		if plan.Baseline.Base == "" {
			return "", ErrTaskConflict
		}
		return plan.Baseline.Base, nil
	default:
		return "", ErrTaskConflict
	}
}

// projectVerificationPairReviewTaskMatches 只核已冷读的原 Task/计划，不产生任务验收或新权限。
func projectVerificationPairReviewTaskMatches(evidence projectVerificationPairReviewEvidence, ready TaskPlanReadiness,
	taskView TaskView, configFingerprint string) bool {
	if ready.TaskID != TaskID(evidence.claim.TaskID) || ready.Anchor != evidence.claim.Anchor ||
		ready.Definition != evidence.claim.Definition || ready.ProjectedBaseline == nil ||
		*ready.ProjectedBaseline != evidence.plan.Baseline || taskView.ID != ready.TaskID ||
		taskView.WorkspaceHash != evidence.plan.WorkspaceHash || taskView.Revision != evidence.claim.TaskRevision ||
		evidence.plan.Baseline.ConfigFingerprint != configFingerprint {
		return false
	}
	switch evidence.plan.Mode {
	case workflow.ProjectVerificationPairModeV1:
		return taskView.Definition.IssueSource != nil
	case workflow.ProjectVerificationPairLocalModeV1:
		return taskView.Definition.IssueSource == nil && taskView.State == task.Active &&
			taskView.WorkflowBinding == nil && taskView.Completion == nil && len(taskView.Assignments) == 0 && taskView.Workflow == nil
	default:
		return false
	}
}

// ReviewWorkflowProjectVerificationPair 仅冷核原本地事实。没有新任务、普通 Run、
// 人工门、模型、命令执行、制品写入或自动验收；已知失败只返回失败检查摘要。
func (service Service) ReviewWorkflowProjectVerificationPair(ctx context.Context, input TaskScope,
	request ProjectVerificationPairReviewRequest) (ProjectVerificationPairReview, error) {
	var empty ProjectVerificationPairReview
	if !validProjectVerificationPairReviewRequest(request) {
		return empty, ErrTaskConflict
	}
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	scope, hash, stateHash, err := projectVerificationPairScope(input)
	if err != nil {
		return empty, err
	}
	store, err := openProjectVerificationPairStore(ctx, scope, hash, true)
	if err != nil {
		return empty, err
	}
	defer store.Close()
	startID, endID := "start:"+request.LaunchID, "result:"+request.LaunchID
	records, err := store.ReadBatch(ctx, startID, endID)
	if err != nil {
		return empty, err
	}
	// 严格私有制品冷读，绝不绕过写入方同一目录和文件身份边界。
	reader := projectVerificationPairReviewPrivateReader{scope: scope, hash: hash}
	evidence, err := readProjectVerificationPairReviewEvidence(reader, request, hash, stateHash, records)
	if err != nil {
		return empty, err
	}
	localBase, err := projectVerificationPairReviewLocalBase(evidence.plan)
	if err != nil {
		return empty, err
	}
	ready, taskView, err := readProjectVerificationPairPlan(ctx, scope, TaskID(evidence.claim.TaskID), evidence.claim.Anchor, localBase)
	if err != nil {
		return empty, err
	}
	if !projectVerificationPairReviewTaskMatches(evidence, ready, taskView, scope.Config.Fingerprint()) {
		return empty, ErrTaskConflict
	}
	commands, err := projectVerificationPairCommands(scope.Config)
	if err != nil || !reflect.DeepEqual(commands, evidence.plan.Commands) {
		return empty, ErrTaskConflict
	}
	asks, err := projectVerificationPairAsks(scope, hash, evidence.plan)
	if err != nil || asks != evidence.claim.Approvals {
		return empty, ErrTaskConflict
	}
	// 从完整已验证投影中重新定位原计划明确选择的有序文件引用，而非把文件清单误作 ACL。
	files, err := projectVerificationPairFiles(ctx, scope, evidence.plan.Baseline, projectVerificationPairPinPaths(evidence.plan.Files))
	if err != nil {
		return empty, err
	}
	if !slices.Equal(files, evidence.plan.Files) {
		return empty, ErrTaskConflict
	}
	acceptance, found, err := taskView.Definition.Contract()
	if err != nil || !found {
		return empty, ErrTaskUnverified
	}
	view, err := projectVerificationPairCriterionReview(evidence, acceptance, request.CriterionID)
	if err != nil {
		return empty, err
	}
	// 再读原任务和相同唯一索引，避免不同修订、读窗口或文件漂移混成一份结果。
	confirmedReady, confirmedTask, err := readProjectVerificationPairPlan(ctx, scope, TaskID(evidence.claim.TaskID), evidence.claim.Anchor, localBase)
	if err != nil || !reflect.DeepEqual(ready, confirmedReady) || !reflect.DeepEqual(taskView.Task, confirmedTask.Task) {
		return empty, ErrTaskConflict
	}
	confirmed, err := store.ReadBatch(ctx, startID, endID)
	if err != nil || !reflect.DeepEqual(records, confirmed) {
		return empty, ErrTaskConflict
	}
	confirmedEvidence, err := readProjectVerificationPairReviewEvidence(reader, request, hash, stateHash, confirmed)
	if err != nil || !reflect.DeepEqual(evidence, confirmedEvidence) {
		return empty, ErrStateCorrupt
	}
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	return view, nil
}
