//go:build (darwin || linux) && cairn_project_verification_pair_e2e

// [INPUT]: 与既有真实 E2E 相同的显式本机 Docker 身份，独立普通任务和合成 Git 仓库。
// [OUTPUT]: 局部项目模式的真实双检查、冷读复核及已知运行边界错误在领取前失败关闭。
// [POS]: 只在测试私有状态和工作区运行，无 Issue、Provider、远端、任务完成或隐式重试。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/ports"
)

type localPairE2EFixture struct {
	service  Service
	scope    TaskScope
	hash     string
	request  ProjectVerificationPairRequest
	original TaskView
	source   map[string]string
}

// 本地项目使用真实普通 Task 和明确保存的普通任务计划，而不是虚构 Cairn Issue 来源。
func newLocalPairE2EFixture(t *testing.T, ctx context.Context, program ProjectVerificationPairProgram, failed bool) localPairE2EFixture {
	t.Helper()
	root, base := projectPairE2ERepo(t, ctx)
	cfg := config.Defaults()
	// 只为既有有效配置合同提供无凭据的离线占位身份；不读取配置文件或环境，
	// 服务工厂若被调用则测试失败。此配置不声明任何模型能力。
	cfg.Provider.BaseURL = "https://offline-fixture.example.invalid/v1"
	cfg.Provider.Model = "offline-verification-unused"
	cfg.Provider.Protocol = config.ProtocolOpenAIChatCompletions
	cfg.Provider.APIKeyEnv = "CAIRN_PROJECT_VERIFY_UNUSED_KEY"
	cfg.Policy.Exec = "ask"
	cfg.Policy.Write = "ask"
	cfg.Policy.EnvAllow = nil
	cfg.Verification.VolatilePaths = nil
	cfg.Sandbox = config.SandboxConfig{Backend: "docker", DockerImage: program.ImageID, MaxPIDs: program.MaxPIDs}
	pattern := "fixture-beta-needle"
	if failed {
		pattern = "fixture-no-match"
	}
	cfg.Verification.Commands = []config.VerificationCommand{
		{ID: "read-alpha", Argv: []string{"/bin/cat", "alpha.txt"}, CWD: ".", Timeout: "15s", MaxOutputBytes: 4096},
		{ID: "check-beta", Argv: []string{"/bin/grep", "-F", pattern, "beta.txt"}, CWD: ".", Timeout: "15s", MaxOutputBytes: 4096},
	}
	scope := TaskScope{Workspace: root, StateDir: projectPairE2ECanonicalDir(t), Config: cfg}
	var providerCalls atomic.Int32
	service := Service{NewProvider: func(config.Config) (ports.Provider, error) {
		providerCalls.Add(1)
		return nil, errors.New("Provider forbidden in local offline verification E2E")
	}}
	t.Cleanup(func() {
		if providerCalls.Load() != 0 {
			t.Errorf("unexpected Provider construction: %d", providerCalls.Load())
		}
	})
	created, err := service.CreateTask(ctx, scope, TaskDefinition{
		Goal: "独立本地项目只读核验（合成数据）",
		Criteria: []contract.AcceptanceCriterion{
			{ID: "local-checks", Statement: "两项独立本地检查", Required: true, Checks: []string{"read-alpha", "check-beta"}},
			{ID: "only-alpha", Statement: "仅检查 alpha", Required: false, Checks: []string{"read-alpha"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if created.Definition.IssueSource != nil {
		t.Fatal("ordinary local Task unexpectedly has remote Issue source")
	}
	draft, err := service.PreviewTaskPlan(ctx, scope, created.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if draft.IssueSource != nil || draft.Definition.IssueSourceDigest != "" || draft.Definition.ProjectedBaseline != nil {
		t.Fatal("local task must not create legacy projected Issue plan")
	}
	saved, err := service.SaveTaskPlanWithLimit(ctx, scope, created.ID, created.Revision, 0, draft.Digest, 0)
	if err != nil {
		t.Fatal(err)
	}
	if saved.ProjectedBaseline != nil || saved.IssueSourceDigest != "" || saved.MaxModelRequests != 0 {
		t.Fatal("local source must remain ordinary saved plan")
	}
	original, err := service.GetTask(ctx, scope, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, hash, err := scope.resolve()
	if err != nil {
		t.Fatal(err)
	}
	fixture := localPairE2EFixture{service: service, scope: scope, hash: hash, original: original, source: projectPairE2ESnapshot(t, root),
		request: ProjectVerificationPairRequest{
			TaskID: created.ID, LaunchID: "local-pair-fixture", Program: program, LocalBase: base, CriterionID: "local-checks",
			FilePaths: []string{"alpha.txt", "beta.txt"},
			Anchor:    TaskPlanReviewAnchor{TaskRevision: created.Revision, DefinitionRevision: saved.Revision, Digest: draft.Digest},
		},
	}
	fixture.assertOriginal(t, ctx)
	return fixture
}

func (f localPairE2EFixture) assertOriginal(t *testing.T, ctx context.Context) {
	t.Helper()
	projectPairE2EAssertOriginal(t, ctx, f.service, f.scope, f.original, f.source)
	ready, err := f.service.CheckTaskPlanReadiness(ctx, f.scope, f.original.ID, f.request.Anchor)
	if err != nil || ready.IssueSourceDigest != "" || ready.ProjectedBaseline != nil || ready.Anchor != f.request.Anchor {
		t.Fatalf("ordinary saved plan changed or became legacy projected source: %v", err)
	}
}

func (f localPairE2EFixture) preview(t *testing.T, ctx context.Context, request ProjectVerificationPairRequest) ProjectVerificationPairPreview {
	t.Helper()
	preview, err := f.service.PreviewWorkflowProjectVerificationPair(ctx, f.scope, request)
	if err != nil {
		t.Fatalf("local pair preview: %v", err)
	}
	p := preview.Plan
	if p.Mode != workflow.ProjectVerificationPairLocalModeV1 || p.Baseline.Base != request.LocalBase ||
		p.Baseline.ConfigFingerprint != f.scope.Config.Fingerprint() || p.TaskID != string(request.TaskID) ||
		p.TaskRevision != request.Anchor.TaskRevision || p.CriterionID != request.CriterionID || p.WorkspaceHash != f.hash ||
		p.ReadScope != workflow.ProjectVerificationPairReadScopeV1 || p.Baseline.Files != 2 || len(p.Commands) != 2 ||
		len(p.Files) != 2 || p.Files[0].Path != "alpha.txt" || p.Files[1].Path != "beta.txt" ||
		p.Files[0].SHA256 != projectPairE2EDigest([]byte(projectPairAlpha)) || p.Files[1].SHA256 != projectPairE2EDigest([]byte(projectPairBeta)) ||
		!preview.ReviewOnly || preview.PlanDigest == "" || preview.ReviewDigest == "" || preview.Anchor != request.Anchor ||
		preview.Approvals[0].CommandID != "read-alpha" || preview.Approvals[1].CommandID != "check-beta" ||
		preview.Approvals[0].Effect != "ask" || preview.Approvals[1].Effect != "ask" ||
		preview.Approvals[0].RuleID != "verification_process_execution" || preview.Approvals[1].RuleID != "verification_process_execution" ||
		preview.Approvals[0].Fingerprint == "" || preview.Approvals[1].Fingerprint == "" || preview.Approvals[0].Fingerprint == preview.Approvals[1].Fingerprint {
		t.Fatal("local plan must bind exact source, ordinary task/criterion, full projection and two independent Ask fingerprints")
	}
	return preview
}

func (f localPairE2EFixture) reviewRequest(preview ProjectVerificationPairPreview) ProjectVerificationPairReviewRequest {
	return ProjectVerificationPairReviewRequest{LaunchID: preview.Plan.LaunchID, ExpectedPlanDigest: preview.PlanDigest, CriterionID: preview.Plan.CriterionID}
}

func (f localPairE2EFixture) assertNoClaimStore(t *testing.T) {
	t.Helper()
	for _, path := range []string{filepath.Join(filepath.Dir(f.scope.databasePath(f.hash)), "project-verification-pair.db"), projectVerificationPairArtifactRoot(f.scope, f.hash)} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("preclaim failure created pair state at %s: %v", filepath.Base(path), err)
		}
	}
}

func (f localPairE2EFixture) assertPreclaimNegatives(t *testing.T, ctx context.Context, preview ProjectVerificationPairPreview) {
	t.Helper()
	valid := f.request
	approval := projectPairE2EApproval(preview)
	// 不能删除 LocalBase 退回旧 Issue 模式，也不能从仓库 HEAD 补猜未知基线。
	for _, test := range []struct {
		name   string
		change func(*ProjectVerificationPairRequest)
	}{
		{"wrong-source-mode", func(r *ProjectVerificationPairRequest) { r.LocalBase = "" }},
		{"unknown-base", func(r *ProjectVerificationPairRequest) { r.LocalBase = strings.Repeat("a", 40) }},
		{"abbreviated-base", func(r *ProjectVerificationPairRequest) { r.LocalBase = valid.LocalBase[:8] }},
		{"stale-task-revision", func(r *ProjectVerificationPairRequest) { r.Anchor.TaskRevision++ }},
		{"wrong-criterion", func(r *ProjectVerificationPairRequest) { r.CriterionID = "only-alpha" }},
		{"unknown-criterion", func(r *ProjectVerificationPairRequest) { r.CriterionID = "absent" }},
	} {
		bad := valid
		test.change(&bad)
		if _, err := f.service.PreviewWorkflowProjectVerificationPair(ctx, f.scope, bad); err == nil {
			t.Fatalf("%s preview accepted", test.name)
		}
		if r, err := f.service.RunWorkflowProjectVerificationPair(ctx, f.scope, bad, approval); err == nil || r.Claim.LaunchID != "" {
			t.Fatalf("%s crossed claim gate", test.name)
		}
	}
	swapped := approval
	swapped.Fingerprints[0], swapped.Fingerprints[1] = swapped.Fingerprints[1], swapped.Fingerprints[0]
	if r, err := f.service.RunWorkflowProjectVerificationPair(ctx, f.scope, valid, swapped); err == nil || r.Claim.LaunchID != "" {
		t.Fatal("wrong ordered approvals reached a claim")
	}
	drifted := f.scope
	drifted.Config.Budget.MaxTurns++
	if r, err := f.service.RunWorkflowProjectVerificationPair(ctx, drifted, valid, approval); err == nil || r.Claim.LaunchID != "" {
		t.Fatal("changed config reused approval")
	}
	f.assertNoClaimStore(t)
	f.assertOriginal(t, ctx)
}

func (f localPairE2EFixture) assertKnownResults(t *testing.T, ctx context.Context, preview ProjectVerificationPairPreview, run ProjectVerificationPairRun, failed bool) {
	t.Helper()
	terminal := run.Terminal
	if terminal == nil || !terminal.CleanupConfirmed || terminal.State != "results_recorded" || terminal.PlanDigest != preview.PlanDigest ||
		terminal.ClaimDigest != run.ClaimDigest || terminal.ResultRefs[0].SHA256 == terminal.ResultRefs[1].SHA256 {
		t.Fatal("two independently settled real checks are required")
	}
	raw, err := readProjectVerificationPairArtifact(f.scope, f.hash, run.Claim.PlanRef, projectVerificationPairArtifactLimit)
	if err != nil {
		t.Fatal(err)
	}
	frozen, err := workflow.DecodeProjectVerificationPairPlanV1(raw)
	if err != nil || frozen.Mode != workflow.ProjectVerificationPairLocalModeV1 || !reflect.DeepEqual(frozen, preview.Plan) {
		t.Fatalf("actual durable claim lost exact local provenance: %v", err)
	}
	wantOutput := [2]string{projectPairAlpha, projectPairBetaMatch}
	wantExit := [2]int{0, 0}
	if failed {
		wantOutput[1] = ""
		wantExit[1] = 1
	}
	var results [2]ProjectVerificationPairCommandResult
	for i, ref := range terminal.ResultRefs {
		raw, err := readProjectVerificationPairArtifact(f.scope, f.hash, ref, projectVerificationPairArtifactLimit)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, &results[i]); err != nil {
			t.Fatal(err)
		}
		row := results[i]
		r := row.Receipt
		outcome := "completed"
		if wantExit[i] != 0 {
			outcome = "failed"
		}
		if row.CommandIndex != i || row.CommandID != preview.Plan.Commands[i].ID || row.ApprovalFingerprint != preview.Approvals[i].Fingerprint ||
			row.ClaimDigest != run.ClaimDigest || row.PlanDigest != preview.PlanDigest ||
			r.CommandIndex != i || r.ID != row.CommandID || r.ArgumentsSHA256 != projectPairE2EDigest(preview.Plan.Commands[i].Arguments) ||
			r.Outcome != outcome || r.ExitCode != wantExit[i] || r.ContainerID == "" ||
			!r.Started || !r.Terminal || !r.ContainerRemoved || !r.RuntimeVerified || !r.MountVerified || r.OutputCapped ||
			r.ImageID != preview.Plan.Program.ImageID || r.DaemonID != preview.Plan.Program.DockerDaemonID ||
			r.BeforeObservation != preview.Plan.Baseline.Observation || r.AfterObservation != r.BeforeObservation ||
			r.OutputBytes != int64(len(wantOutput[i])) || r.OutputSHA256 != projectPairE2EDigest([]byte(wantOutput[i])) {
			t.Fatalf("actual local isolated result %d invalid: %+v", i, r)
		}
		output, err := readProjectVerificationPairArtifact(f.scope, f.hash, row.OutputRef, projectVerificationPairArtifactLimit)
		if err != nil || string(output) != wantOutput[i] || row.OutputRef.SHA256 != r.OutputSHA256 || row.OutputRef.Bytes != r.OutputBytes {
			t.Fatalf("actual output %d mismatch: %v", i, err)
		}
	}
	if results[0].Receipt.ContainerID == results[1].Receipt.ContainerID {
		t.Fatal("same container cannot prove two independent checks")
	}
	review, err := (Service{}).ReviewWorkflowProjectVerificationPair(ctx, f.scope, f.reviewRequest(preview))
	status := "checks_passed"
	if failed {
		status = "checks_failed"
	}
	if err != nil || review.Status != status || review.ChecksPassed != !failed || !review.ReviewOnly ||
		review.AcceptanceGranted || review.ExecutionAuthority || review.TaskCompletionAuthorized || review.MemoryWriteAuthorized ||
		review.TaskID != string(f.original.ID) || review.PlanDigest != preview.PlanDigest || review.ClaimDigest != run.ClaimDigest ||
		review.CriterionID != f.request.CriterionID {
		t.Fatalf("cold local review overclaimed or lost receipt: %v %+v", err, review)
	}
	for i, check := range review.Checks {
		if check.CommandID != results[i].CommandID || check.CommandIndex != i || check.ContainerID != results[i].Receipt.ContainerID ||
			check.Outcome != results[i].Receipt.Outcome || check.ExitCode != wantExit[i] || check.ResultRef != terminal.ResultRefs[i] ||
			check.OutputRef != results[i].OutputRef || check.OutputSHA256 != results[i].Receipt.OutputSHA256 {
			t.Fatalf("cold local check %d not bound to actual result", i)
		}
	}
	t.Logf("local mode %s, checks %s, distinct actual containers %s/%s, exits %d/%d, claim %s", frozen.Mode, status, results[0].Receipt.ContainerID, results[1].Receipt.ContainerID, wantExit[0], wantExit[1], run.ClaimDigest)
	f.assertOriginal(t, ctx)
}

func TestWorkflowLocalProjectVerificationPairRealOfflineE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	program := projectPairE2EProgram(t, ctx)
	for _, failed := range []bool{false, true} {
		name := "local-both-zero"
		if failed {
			name = "local-one-nonzero"
		}
		t.Run(name, func(t *testing.T) {
			f := newLocalPairE2EFixture(t, ctx, program, failed)
			preview := f.preview(t, ctx, f.request)
			f.assertPreclaimNegatives(t, ctx, preview)
			run, err := f.service.RunWorkflowProjectVerificationPair(ctx, f.scope, f.request, projectPairE2EApproval(preview))
			if err != nil || run.Terminal == nil {
				t.Fatalf("real local execution blocked/unsettled, not a pass: %v", err)
			}
			f.assertKnownResults(t, ctx, preview, run, failed)
		})
	}
	t.Run("known-pin-rejection-before-claim", func(t *testing.T) {
		f := newLocalPairE2EFixture(t, ctx, program, false)
		badRequest := f.request
		badRequest.LaunchID = "local-pair-known-bad-pin"
		// 已审阅的形状相符但实际二进制 SHA 不符，在任何 Docker CLI 调用、
		// 专属数据库、制品或领取之前拒绝；不能把已知未启动伪装成未决执行。
		badRequest.Program.DockerBinarySHA256 = projectPairE2EDigest([]byte("intentionally different synthetic binary pin"))
		badPreview := f.preview(t, ctx, badRequest)
		run, err := f.service.RunWorkflowProjectVerificationPair(ctx, f.scope, badRequest, projectPairE2EApproval(badPreview))
		if err == nil || run.Claim.LaunchID != "" || run.ClaimDigest != "" || run.ClaimRef.SHA256 != "" || run.Terminal != nil {
			t.Fatalf("known runtime identity rejection must not cross the claim gate: %v", err)
		}
		projectPairE2EReviewBlocked(t, ctx, Service{}, f.scope, f.reviewRequest(badPreview))
		f.assertNoClaimStore(t)
		// 仅重新审阅另一个真正正确的本机固定身份，不启动第三组命令。
		// 真实的领取后未决历史由独立持久状态测试覆盖，不在此制造假收据。
		nextRequest := f.request
		nextRequest.LaunchID = "local-pair-valid-after-known-rejection"
		nextPreview := f.preview(t, ctx, nextRequest)
		if nextPreview.PlanDigest == badPreview.PlanDigest || nextPreview.Plan.Program != program {
			t.Fatal("corrected distinct preview must bind its own real reviewed runtime identity")
		}
		projectPairE2EReviewBlocked(t, ctx, Service{}, f.scope, f.reviewRequest(nextPreview))
		f.assertNoClaimStore(t)
		f.assertOriginal(t, ctx)
		t.Log("known binary identity failure before claim; corrected distinct preview available without a new workload")
	})
}
