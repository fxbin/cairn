//go:build darwin

// [INPUT]: 宿主控制用例提供本机身份核验。私有空白合成工作区、已持久双程准入及累计输出、严格准备 Task 与选定凭据文件。
// [OUTPUT]: 单次居留首步审阅和保留、独立 Worker 结果；不推进 Program、Review 或验收。
// [POS]: Darwin 专属一次性模型试点；以原 Host 租约、Task/Run 及物理传输事实实现失败关闭。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	hostctrl "github.com/fxbin/cairn/internal/app/internal/host"
	"github.com/fxbin/cairn/internal/capabilities/task"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/runtime/credential"
)

// residentMiniMaxCredentialIdentityV1 检查明确文件的物理身份和权限；不读取其内容。
func residentMiniMaxCredentialIdentityV1(scope TaskScope, path string) (string, string, error) {
	if path == "" || !filepath.IsAbs(path) || filepath.Clean(path) != path ||
		hostctrl.PathWithin(scope.Workspace, path) || hostctrl.PathWithin(scope.StateDir, path) {
		return "", "", ErrTaskConflict
	}
	actual, err := filepath.EvalSymlinks(path)
	info, statErr := os.Lstat(path)
	if err != nil || actual != path || statErr != nil || !residentPrivateFile(info) {
		return "", "", ErrTaskConflict
	}
	identity := residentObjectIdentity(info)
	if !validResidentDigest(identity) {
		return "", "", ErrTaskConflict
	}
	return residentDigest([]byte(path)), identity, nil
}

// residentMiniMaxExactScopeV1 验证专属固定私有范围、目录实体和选定直连 MiniMax 路由。
func residentMiniMaxExactScopeV1(scope TaskScope) (TaskParallelModelPilotProviderReviewV1, RuntimeHostControlScope, error) {
	if !residentMiniMaxTaggedStateV1(scope.StateDir) {
		return TaskParallelModelPilotProviderReviewV1{}, RuntimeHostControlScope{}, ErrTaskConflict
	}
	cfg := scope.Config
	url := strings.TrimRight(cfg.Provider.BaseURL, "/")
	if (url != "https://api.minimax.cn/anthropic" && url != "https://api.minimax.io/anthropic" && url != "https://api.minimaxi.com/anthropic") ||
		cfg.Provider.Generation == nil || cfg.Provider.Generation.TemperatureMilli != nil || cfg.Provider.Generation.TopPMilli != nil ||
		cfg.Provider.Generation.ReasoningEffort != "" || cfg.Provider.Generation.ToolChoice != "" {
		return TaskParallelModelPilotProviderReviewV1{}, RuntimeHostControlScope{}, ErrTaskConflict
	}
	provider, err := ReviewTaskParallelDecisionThroughReviewProviderV2(scope)
	if err != nil {
		return provider, RuntimeHostControlScope{}, err
	}
	control, err := ResolveRuntimeHostControlScope(scope.Workspace, scope.StateDir)
	if err != nil || control.Workspace != scope.Workspace || control.StateDir != scope.StateDir ||
		!residentPrivateDir(hostctrl.WorkspaceIdentity(control)) || !residentPrivateDir(hostctrl.StateIdentity(control)) {
		return provider, RuntimeHostControlScope{}, ErrTaskConflict
	}
	return provider, control, nil
}

// ReviewResidentMiniMaxProviderV1 只审阅本次固定高输出范围，未读取凭据或发送请求。
func ReviewResidentMiniMaxProviderV1(scope TaskScope) (TaskParallelModelPilotProviderReviewV1, error) {
	provider, _, err := residentMiniMaxExactScopeV1(scope)
	return provider, err
}

// ProbeResidentMiniMaxProviderV1 复用独立一次性双程准入槽；只接受已明确放入进程的指定引用。
func (service Service) ProbeResidentMiniMaxProviderV1(ctx context.Context, scope TaskScope, expectedDigest string) (TaskParallelModelPilotProbeV1, error) {
	review, err := ReviewResidentMiniMaxProviderV1(scope)
	if err != nil || review.Digest != expectedDigest {
		return TaskParallelModelPilotProbeV1{}, ErrTaskConflict
	}
	return service.probeResidentMiniMaxStrictV2(ctx, scope, review, expectedDigest)
}

// residentMiniMaxReviewBytesV1 只产生规范有限的审阅记录，禁止输入伪造摘要、额度或旧模式。
func residentMiniMaxReviewBytesV1(review ResidentMiniMaxPilotReviewV1) ([]byte, error) {
	if !validResidentDigest(review.ProbeReceiptSHA256) || !residentWorkerFits(review.ProbeOutputTokens, review.Provider.MaxOutputTokens) || review.Version != 1 || review.BusinessRequestCap != residentMiniMaxRequestCapV1 ||
		review.Provider.Route != TaskParallelDecisionThroughReviewDirectV2 || !hostctrl.ValidSelection(review.Selection) {
		return nil, ErrTaskConflict
	}
	for _, value := range []string{review.DefinitionSHA256, review.PlanDigest, review.PromptSHA256, review.AdmissionDecision, review.AdmissionEvidence,
		review.WorkspaceIdentity, review.StateIdentity, review.CredentialPathSHA256, review.CredentialIdentity} {
		if !validResidentDigest(value) {
			return nil, ErrTaskConflict
		}
	}
	pinned := review.Digest
	review.Digest = ""
	body, err := json.Marshal(review)
	if err != nil {
		return nil, err
	}
	review.Digest = residentDigest(body)
	if pinned != "" && pinned != review.Digest {
		return nil, ErrTaskConflict
	}
	body, err = json.Marshal(review)
	if err != nil || len(body) > residentMiniMaxReceiptMaxV1 {
		return nil, ErrTaskConflict
	}
	return body, nil
}

// residentMiniMaxReviewDigestV1 返回同一规范审阅的摘要，不接受替换后的正文。
func residentMiniMaxReviewDigestV1(review ResidentMiniMaxPilotReviewV1) (ResidentMiniMaxPilotReviewV1, error) {
	body, err := residentMiniMaxReviewBytesV1(review)
	if err != nil {
		return ResidentMiniMaxPilotReviewV1{}, err
	}
	if err := json.Unmarshal(body, &review); err != nil {
		return ResidentMiniMaxPilotReviewV1{}, err
	}
	return review, nil
}

// ReviewResidentMiniMaxPilotV1 从原 Task、已保存定义、独立准入完成和凭据实体生成一次性审阅，不发请求。
func (service Service) ReviewResidentMiniMaxPilotV1(ctx context.Context, scope TaskScope, selection RuntimeHostSelectedTask, credentialFile string) (ResidentMiniMaxPilotReviewV1, error) {
	provider, control, err := residentMiniMaxExactScopeV1(scope)
	if err != nil || !hostctrl.ValidSelection(selection) {
		return ResidentMiniMaxPilotReviewV1{}, ErrTaskConflict
	}
	limit, err := service.PreviewManualHostPreparedTask(ctx, scope, RuntimeHostSupervisedAnchor(selection))
	if err != nil || limit != residentMiniMaxRequestCapV1 {
		return ResidentMiniMaxPilotReviewV1{}, ErrTaskConflict
	}
	view, err := service.GetTask(ctx, scope, selection.Task)
	if err != nil || view.WorkflowBinding == nil || view.State != task.Active || view.Definition.IssueSource != nil ||
		view.Definition.Goal != ResidentMiniMaxPilotGoalV1 || !slices.Equal(view.Definition.Acceptance, []string{ResidentMiniMaxPilotCriterionV1}) ||
		len(view.Definition.Criteria) != 1 || view.Definition.Criteria[0].ID != "criterion" || !view.Definition.Criteria[0].Required ||
		view.Definition.Criteria[0].Statement != ResidentMiniMaxPilotCriterionV1 || !slices.Equal(view.Definition.Criteria[0].Checks, []string{"check"}) ||
		view.Progress.Summary != "" || !slices.Equal(view.Progress.Remaining, []string{ResidentMiniMaxPilotCriterionV1}) || view.WorkflowBinding.PlanMode != "" ||
		view.WorkflowBinding.PreparedGoalSequenceDigest != "" || view.WorkflowBinding.GoalSequenceDigest != "" || view.WorkflowBinding.ReworkAttempts != 0 {
		return ResidentMiniMaxPilotReviewV1{}, ErrTaskConflict
	}
	ref := taskWorkflowDefinitionRef(*view.WorkflowBinding)
	def, err := readWorkflowDefinitionArtifact(scope.StateDir, provider.WorkspaceHash, ref)
	if err != nil || validateReviewedTaskExecutionDefinition(view.Task, def) != nil || def.MaxModelRequests != residentMiniMaxRequestCapV1 ||
		len(def.Nodes) != 4 || def.Nodes[0].Prompt != view.Prompt() {
		return ResidentMiniMaxPilotReviewV1{}, ErrTaskConflict
	}
	decision, evidence, err := taskParallelModelPilotAdmissionV1(scope, provider.WorkspaceHash, provider)
	if err != nil {
		return ResidentMiniMaxPilotReviewV1{}, ErrTaskConflict
	}
	proof, spent, err := readResidentMiniMaxStrictProbeV2(scope, provider, evidence)
	if err != nil || !residentWorkerFits(spent, provider.MaxOutputTokens) {
		return ResidentMiniMaxPilotReviewV1{}, ErrTaskConflict
	}
	pathSHA, credentialIdentity, err := residentMiniMaxCredentialIdentityV1(scope, credentialFile)
	if err != nil {
		return ResidentMiniMaxPilotReviewV1{}, err
	}
	return residentMiniMaxReviewDigestV1(ResidentMiniMaxPilotReviewV1{
		Version: 1, Provider: provider, Selection: selection, DefinitionSHA256: ref.Artifact.SHA256,
		PlanDigest: view.WorkflowBinding.ReviewedPlanDigest, PromptSHA256: residentDigest([]byte(def.Nodes[0].Prompt)),
		AdmissionDecision: decision, AdmissionEvidence: evidence, WorkspaceIdentity: residentObjectIdentity(hostctrl.WorkspaceIdentity(control)),
		StateIdentity: residentObjectIdentity(hostctrl.StateIdentity(control)), CredentialPathSHA256: pathSHA, CredentialIdentity: credentialIdentity,
		ProbeReceiptSHA256: proof, ProbeOutputTokens: spent, BusinessRequestCap: residentMiniMaxRequestCapV1,
	})
}

// residentMiniMaxPrivateReceiptV1 核对同账号、私有、非链接文件及双读身份，缺失和损坏均失败关闭。
func residentMiniMaxPrivateReceiptV1(root *os.Root, name string) ([]byte, error) {
	before, err := root.Lstat(name)
	if err != nil || !residentPrivateFile(before) {
		return nil, ErrTaskConflict
	}
	body, err := hostctrl.ReadReceipt(root, name, residentMiniMaxReceiptMaxV1)
	after, afterErr := root.Lstat(name)
	if err != nil || afterErr != nil || !residentPrivateFile(after) || !os.SameFile(before, after) || len(body) == 0 ||
		before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		return nil, ErrTaskConflict
	}
	return body, nil
}

// reserveResidentMiniMaxRootV1 打开审阅绑定的真实私有状态根；不创建或替换路径。
func reserveResidentMiniMaxRootV1(scope TaskScope, review ResidentMiniMaxPilotReviewV1) (*os.Root, error) {
	if !residentMiniMaxTaggedStateV1(scope.StateDir) {
		return nil, ErrTaskConflict
	}
	control, err := ResolveRuntimeHostControlScope(scope.Workspace, scope.StateDir)
	if err != nil || control.StateDir != scope.StateDir || control.Workspace != scope.Workspace ||
		residentObjectIdentity(hostctrl.StateIdentity(control)) != review.StateIdentity || residentObjectIdentity(hostctrl.WorkspaceIdentity(control)) != review.WorkspaceIdentity ||
		!residentPrivateDir(hostctrl.StateIdentity(control)) || !residentPrivateDir(hostctrl.WorkspaceIdentity(control)) {
		return nil, ErrTaskConflict
	}
	root, err := os.OpenRoot(scope.StateDir)
	if err != nil {
		return nil, err
	}
	opened, err := root.Stat(".")
	if err != nil || !os.SameFile(hostctrl.StateIdentity(control), opened) {
		_ = root.Close()
		return nil, ErrTaskConflict
	}
	return root, nil
}

// ReserveResidentMiniMaxPilotV1 在原工作区锁内保存唯一审阅声明，不挂接、不启动、不读凭据。
func (service Service) ReserveResidentMiniMaxPilotV1(ctx context.Context, scope TaskScope, selection RuntimeHostSelectedTask, credentialFile, expectedDigest string) (ResidentMiniMaxPilotReviewV1, error) {
	_, hash, err := taskParallelDisposableScopeV2(scope)
	if err != nil || !residentMiniMaxTaggedStateV1(scope.StateDir) {
		return ResidentMiniMaxPilotReviewV1{}, ErrTaskConflict
	}
	workspaceLease, err := acquireWorkspaceLock(scope.StateDir, hash)
	if err != nil {
		return ResidentMiniMaxPilotReviewV1{}, err
	}
	defer workspaceLease.Release()
	review, err := service.ReviewResidentMiniMaxPilotV1(ctx, scope, selection, credentialFile)
	if err != nil || review.Digest != expectedDigest {
		return ResidentMiniMaxPilotReviewV1{}, ErrTaskConflict
	}
	root, err := reserveResidentMiniMaxRootV1(scope, review)
	if err != nil {
		return ResidentMiniMaxPilotReviewV1{}, err
	}
	defer root.Close()
	body, err := residentMiniMaxReviewBytesV1(review)
	if err != nil || writeResidentReceipt(root, residentMiniMaxReservationV1, body) != nil {
		return ResidentMiniMaxPilotReviewV1{}, ErrTaskConflict
	}
	read, err := residentMiniMaxPrivateReceiptV1(root, residentMiniMaxReservationV1)
	if err != nil || !bytes.Equal(body, read) {
		return ResidentMiniMaxPilotReviewV1{}, ErrTaskConflict
	}
	return review, nil
}

// readResidentMiniMaxReservationV1 从原状态根核对确切审阅，不接受通用 Provider 准入代替。
func readResidentMiniMaxReservationV1(scope TaskScope, review ResidentMiniMaxPilotReviewV1) error {
	root, err := reserveResidentMiniMaxRootV1(scope, review)
	if err != nil {
		return err
	}
	defer root.Close()
	raw, err := residentMiniMaxPrivateReceiptV1(root, residentMiniMaxReservationV1)
	want, wantErr := residentMiniMaxReviewBytesV1(review)
	if err != nil || wantErr != nil || !bytes.Equal(raw, want) {
		return ErrWorkflowRunControlled
	}
	return nil
}

// validateResidentMiniMaxMutationV1 仅同进程 permit 持有者可通过原状态根实体和冻结保留的重读。
func (p *residentMiniMaxMutationPermitV1) validateResidentMiniMaxMutationV1() error {
	control, err := ResolveRuntimeHostControlScope(p.workspace, p.stateDir)
	if err != nil || control.Workspace != p.workspace || control.StateDir != p.stateDir ||
		!os.SameFile(hostctrl.WorkspaceIdentity(control), p.workspaceInfo) || !os.SameFile(hostctrl.StateIdentity(control), p.stateInfo) {
		return ErrWorkflowRunControlled
	}
	if err := readResidentMiniMaxReservationV1(TaskScope{Workspace: p.workspace, StateDir: p.stateDir}, p.review); err != nil {
		return ErrWorkflowRunControlled
	}
	return nil
}

// PreviewResidentMiniMaxPilotLaunchV1 仅核对原 review/lease 范围，生成独立握手意图。
func (service Service) PreviewResidentMiniMaxPilotLaunchV1(ctx context.Context, scope TaskScope, control RuntimeHostControlScope, hostID string, selection RuntimeHostSelectedTask, expectedDigest, credentialFile string) (ResidentHostLaunchAttempt, error) {
	review, err := service.ReviewResidentMiniMaxPilotV1(ctx, scope, selection, credentialFile)
	if err != nil || review.Digest != expectedDigest || readResidentMiniMaxReservationV1(scope, review) != nil {
		return ResidentHostLaunchAttempt{}, ErrTaskConflict
	}
	attempt, err := service.previewResidentHostLaunch(ctx, scope, control, hostID, selection)
	if err != nil {
		return attempt, err
	}
	attempt.PilotDigest = review.Digest
	return attempt, nil
}

// residentMiniMaxCredentialV1 只在已确认原 GO 和准备审阅之后解析选定文件的一个命名引用，不加载宿主全部凭据。
func residentMiniMaxCredentialV1(scope TaskScope, review ResidentMiniMaxPilotReviewV1, path string) (string, error) {
	pathSHA, identity, err := residentMiniMaxCredentialIdentityV1(scope, path)
	if err != nil || pathSHA != review.CredentialPathSHA256 || identity != review.CredentialIdentity {
		return "", ErrTaskConflict
	}
	name := scope.Config.Provider.APIKeyEnv
	if _, exists := os.LookupEnv(name); exists {
		return "", ErrTaskConflict
	}
	if credential.ValidateEnvReference(name) != nil {
		return "", ErrTaskConflict
	}
	f, err := os.Open(path)
	if err != nil {
		return "", ErrTaskConflict
	}
	defer f.Close()
	before, err := f.Stat()
	if err != nil || !residentPrivateFile(before) || residentObjectIdentity(before) != identity || before.Size() > 1024*1024 {
		return "", ErrTaskConflict
	}
	raw, err := io.ReadAll(io.LimitReader(f, 1024*1024+1))
	if err != nil || len(raw) > 1024*1024 {
		return "", ErrTaskConflict
	}
	after, err := f.Stat()
	pathAfter, identityAfter, afterErr := residentMiniMaxCredentialIdentityV1(scope, path)
	if err != nil || afterErr != nil || !residentPrivateFile(after) || !os.SameFile(before, after) || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) || pathSHA != pathAfter || identityAfter != identity {
		return "", ErrTaskConflict
	}
	var secret string
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok || credential.ValidateEnvReference(key) != nil {
			return "", ErrTaskConflict
		}
		if key == name {
			if secret != "" || value == "" {
				return "", ErrTaskConflict
			}
			secret = value
		}
	}
	if secret == "" {
		return "", ErrTaskConflict
	}
	return secret, nil
}

// residentMiniMaxDirectTransportV1 使用已验证的原专属网络约束；无代理、连接复用和协议替换。
func residentMiniMaxDirectTransportV1() http.RoundTripper {
	return &http.Transport{Proxy: nil, DisableKeepAlives: true, TLSHandshakeTimeout: 30 * time.Second}
}

// StartResidentMiniMaxPilotWorkerV1 仅显式宿主有效 GO 后读取选定凭据并执行原 Worker，禁止后续派发。
func (service Service) StartResidentMiniMaxPilotWorkerV1(ctx context.Context, scope TaskScope, control RuntimeHostControlScope, lease *ResidentHostLease, base, host *os.Root, attempt ResidentHostLaunchAttempt, attemptDigest, credentialFile string) (TaskView, error) {
	review, err := service.ReviewResidentMiniMaxPilotV1(ctx, scope, attempt.Selection, credentialFile)
	if err != nil || service.NewProvider != nil || service.residentMiniMaxPermit != nil || review.Digest != attempt.PilotDigest ||
		readResidentMiniMaxReservationV1(scope, review) != nil || lease == nil || lease.ValidateOwner(attempt.HostID, attempt.Selection, attemptDigest) != nil ||
		VerifyResidentHostDispatch(base, host, attempt, attemptDigest) != nil || ctx.Err() != nil {
		return TaskView{}, ErrTaskConflict
	}
	secret, err := residentMiniMaxCredentialV1(scope, review, credentialFile)
	if err != nil {
		return TaskView{}, ErrTaskConflict
	}
	return service.startResidentMiniMaxWorkerV1(ctx, scope, control, lease, base, host, attempt, attemptDigest, review, secret, residentMiniMaxDirectTransportV1())
}

// startResidentMiniMaxWorkerV1 复用原准备挂接、实例锁和首次 Worker。内部 transport 注入仅用于定向离线验收。
func (service Service) startResidentMiniMaxWorkerV1(ctx context.Context, scope TaskScope, control RuntimeHostControlScope, lease *ResidentHostLease, base, host *os.Root,
	attempt ResidentHostLaunchAttempt, attemptDigest string, review ResidentMiniMaxPilotReviewV1, secret string, next http.RoundTripper) (TaskView, error) {
	if secret == "" || next == nil || lease == nil || lease.ValidateOwner(attempt.HostID, attempt.Selection, attemptDigest) != nil ||
		VerifyResidentHostDispatch(base, host, attempt, attemptDigest) != nil || readResidentMiniMaxReservationV1(scope, review) != nil {
		return TaskView{}, ErrTaskConflict
	}
	selection := attempt.Selection
	permit := &residentMiniMaxMutationPermitV1{review: review, stateDir: scope.StateDir, stateInfo: hostctrl.StateIdentity(control), workspace: scope.Workspace, workspaceInfo: hostctrl.WorkspaceIdentity(control)}
	runtime := &residentMiniMaxRuntimeV1{scope: scope, review: review, attempt: attempt, attemptDigest: attemptDigest, lease: lease, base: base, host: host, secret: secret, next: next, audit: &taskParallelPilotAuditV1{}}
	service.residentMiniMaxPermit = permit
	service.isolatedRehearsal = true
	service.NewProvider = runtime.provider
	options := PreparedTaskFirstStartOptions{Revision: selection.Revision, WorkflowID: workflow.ID(selection.Workflow), DefinitionRevision: selection.DefinitionRevision,
		manualHost: true, hostLaunchDigest: fmt.Sprintf("sha256:%x", sha256.Sum256([]byte("cairn-host-launch-v1:"+attempt.HostID)))}
	scope, hash, err := scope.resolve()
	if err != nil {
		return TaskView{}, err
	}
	view, attached, err := service.attachTaskWorkflow(ctx, scope, hash, selection.Task, nil, &options)
	if err != nil || !attached {
		return view, errors.Join(err, ErrTaskConflict)
	}
	execution, snapshot, release, err := service.openWorkflowMutation(ctx, WorkflowScope(scope), options.WorkflowID, nil)
	if err != nil {
		return view, err
	}
	defer release()
	if snapshot.TaskID != string(selection.Task) || snapshot.LastSeq != firstDispatchSequence || snapshot.Paused || snapshot.ResumeIndex != 0 ||
		len(snapshot.Steps) != 4 || len(snapshot.Attempts[taskWorkerStepID]) != 0 || snapshot.Steps[0].State != workflow.StepPending {
		return view, ErrTaskConflict
	}
	node := execution.definition.Nodes[0]
	if node.ID != taskWorkerStepID || node.Kind != workflow.StepKindExecute || residentDigest([]byte(node.Prompt)) != review.PromptSHA256 {
		return view, ErrTaskConflict
	}
	configuration, err := workflowConfiguredNode(scope.Config, execution.definition, node)
	if err != nil {
		return view, err
	}
	runtime.workerConfigFingerprint, runtime.prompt = configuration.Fingerprint(), node.Prompt
	runErr := execution.startVersionedStepRun(ctx, snapshot, node, configuration, runtime.reserveWorker)
	// 只冷读原任务，不进入 driveTaskWorkflow / Resume，不派发 Program 或 Reviewer。
	queryCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), taskResultQueryTimeout)
	defer cancel()
	settled, settledErr := execution.reload(queryCtx, snapshot.WorkflowID)
	if settledErr != nil || runtime.send == nil || len(taskParallelPilotRoleRowsV1(runtime.audit, residentWorkerRoleV1)) != 1 {
		runErr = errors.Join(runErr, errors.New("resident worker completion unconfirmed"))
	} else {
		_, semanticErr := residentMiniMaxPrivateReceiptV1(host, residentMiniMaxSemanticV1)
		if semanticErr != nil || len(settled.Steps) != 4 || settled.Steps[0].State != workflow.StepSucceeded || settled.Steps[1].State != workflow.StepPending || settled.Steps[2].State != workflow.StepPending || settled.Steps[3].State != workflow.StepPending || len(settled.Attempts[taskWorkerStepID]) != 1 {
			runErr = errors.Join(runErr, errors.New("resident worker result unconfirmed; do not retry"))
		}
	}
	latest, queryErr := service.GetTask(queryCtx, scope, selection.Task)
	if queryErr != nil {
		return view, errors.Join(runErr, queryErr)
	}
	return latest, runErr
}
