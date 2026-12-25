//go:build (darwin || linux) && cairn_project_verification_pair_e2e

// [INPUT]: 显式 opt-in 的已存在本机 Docker 镜像、二进制、socket 和 daemon 身份。
// [OUTPUT]: 两个真实独立只读命令的 App 运行、持久收据与复核，以及失败关闭。
// [POS]: 只在独立合成 Git/状态根执行；无 Provider、业务项目、远端或拉取镜像。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/task"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/ports"
)

const (
	projectPairImageEnv        = "CAIRN_PROJECT_VERIFICATION_PAIR_E2E_IMAGE_ID"
	projectPairDockerEnv       = "CAIRN_PROJECT_VERIFICATION_PAIR_E2E_DOCKER_BINARY"
	projectPairSocketEnv       = "CAIRN_PROJECT_VERIFICATION_PAIR_E2E_DOCKER_SOCKET"
	projectPairDaemonEnv       = "CAIRN_PROJECT_VERIFICATION_PAIR_E2E_DAEMON_ID"
	projectPairBinaryDigestEnv = "CAIRN_PROJECT_VERIFICATION_PAIR_E2E_DOCKER_SHA256"
	projectPairAlpha           = "fixture-alpha-readable\n"
	projectPairBeta            = "fixture-beta-needle\nfixture-beta-other\n"
	projectPairBetaMatch       = "fixture-beta-needle\n"
)

func projectPairE2EDigest(data []byte) string {
	return fmt.Sprintf("sha256:%x", sha256.Sum256(data))
}

func projectPairE2ECanonicalDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

// projectPairE2EProgram 不采用默认 Docker context、tag 或宿主环境。
// 独立前置查询仅核对明确的本地 Unix daemon/镜像，不启动容器、不拉取镜像。
func projectPairE2EProgram(t *testing.T, ctx context.Context) workflow.ProjectVerificationPairProgramV1 {
	t.Helper()
	image, binary, socket, daemon, digest := os.Getenv(projectPairImageEnv), os.Getenv(projectPairDockerEnv), os.Getenv(projectPairSocketEnv), os.Getenv(projectPairDaemonEnv), os.Getenv(projectPairBinaryDigestEnv)
	if image == "" || binary == "" || socket == "" || daemon == "" || digest == "" {
		t.Skip("未显式提供本机镜像完整 ID、Docker 二进制完整路径及 SHA256、Unix socket 和 daemon ID；真实双命令验收未运行")
	}
	fullSHA := regexp.MustCompile("^sha256:[0-9a-f]{64}$")
	if !fullSHA.MatchString(image) || !fullSHA.MatchString(digest) ||
		!filepath.IsAbs(binary) || !filepath.IsAbs(socket) ||
		filepath.Clean(binary) != binary || filepath.Clean(socket) != socket {
		t.Fatal("opt-in requires exact local image ID/binary digest and absolute canonical paths")
	}
	if os.Geteuid() == 0 || os.Getegid() == 0 {
		t.Skip("当前身份为 root，不能满足投影执行的非 root UID/GID 合同")
	}
	binaryReal, err := filepath.EvalSymlinks(binary)
	if err != nil {
		t.Skipf("已选择的 Docker 二进制不存在：%v", err)
	}
	socketReal, err := filepath.EvalSymlinks(socket)
	if err != nil {
		t.Skipf("已选择的本机 Unix socket 不存在：%v", err)
	}
	if binaryReal != binary || socketReal != socket {
		t.Fatal("opt-in must supply the canonical binary and local Unix socket, not aliases")
	}
	binInfo, err := os.Lstat(binary)
	if err != nil || !binInfo.Mode().IsRegular() || binInfo.Mode().Perm()&0o111 == 0 || binInfo.Size() > 256<<20 {
		t.Fatal("opt-in Docker binary is not a bounded regular executable")
	}
	binData, err := os.ReadFile(binary)
	binAfter, statErr := os.Lstat(binary)
	if err != nil || statErr != nil || !os.SameFile(binInfo, binAfter) || !binInfo.ModTime().Equal(binAfter.ModTime()) || projectPairE2EDigest(binData) != digest {
		t.Fatal("Docker binary does not match its explicit SHA256 pin")
	}
	sockInfo, err := os.Lstat(socket)
	if err != nil || sockInfo.Mode()&os.ModeSocket == 0 {
		t.Skip("已选择的 Docker Unix socket 不可用")
	}
	stat, ok := sockInfo.Sys().(*syscall.Stat_t)
	if !ok || stat.Dev == 0 || stat.Ino == 0 {
		t.Fatal("Docker Unix socket identity unavailable")
	}

	emptyConfig := projectPairE2ECanonicalDir(t)
	localQuery := func(args ...string) string {
		t.Helper()
		query, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		cli := exec.CommandContext(query, binary, append([]string{"--config", emptyConfig, "--host", "unix://" + socket}, args...)...)
		cli.Dir = emptyConfig
		cli.Env = []string{"HOME=" + emptyConfig, "PATH=/usr/bin:/bin", "LC_ALL=C"}
		cli.WaitDelay = time.Second
		out, err := cli.CombinedOutput()
		if err != nil {
			t.Skipf("显式本机 daemon/镜像不可用，未启动容器：%v", err)
		}
		return strings.TrimSpace(string(out))
	}
	if got := localQuery("info", "--format", "{{.ID}}"); got != daemon {
		t.Fatal("local daemon does not match the explicit identity")
	}
	if got := localQuery("image", "inspect", "--format", "{{.Id}}", image); got != image {
		t.Fatal("local image does not match the explicit complete ID")
	}
	if after, err := os.Lstat(socket); err != nil || !os.SameFile(sockInfo, after) {
		t.Fatal("local Docker socket changed during preflight")
	}
	return workflow.ProjectVerificationPairProgramV1{
		ImageID: image, UID: uint32(os.Geteuid()), GID: uint32(os.Getegid()), MaxPIDs: 32,
		DockerBinaryPath: binary, DockerBinarySHA256: digest, DockerSocketPath: socket,
		DockerSocketDevice: uint64(stat.Dev), DockerSocketInode: uint64(stat.Ino), DockerDaemonID: daemon,
	}
}

func projectPairE2ERepo(t *testing.T, ctx context.Context) (string, string) {
	t.Helper()
	root := projectPairE2ECanonicalDir(t)
	home := projectPairE2ECanonicalDir(t)
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal("local Git prerequisite unavailable")
	}
	// 只运行独立临时仓库中显式 Git 命令；空 HOME/模板，禁用系统配置、签名、hook、远端协议。
	run := func(args ...string) string {
		t.Helper()
		command := exec.CommandContext(ctx, git, append([]string{"-c", "commit.gpgSign=false", "-c", "index.version=2", "-c", "core.hooksPath=" + home}, args...)...)
		command.Dir = root
		command.Env = []string{
			"HOME=" + home, "PATH=/usr/bin:/bin", "LC_ALL=C",
			"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_COUNT=0",
			"GIT_ALLOW_PROTOCOL=", "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0",
			"GIT_AUTHOR_NAME=Local Synthetic Fixture", "GIT_AUTHOR_EMAIL=fixture@example.invalid",
			"GIT_COMMITTER_NAME=Local Synthetic Fixture", "GIT_COMMITTER_EMAIL=fixture@example.invalid",
			"GIT_AUTHOR_DATE=2026-12-25T00:00:00Z", "GIT_COMMITTER_DATE=2026-12-25T00:00:00Z",
		}
		command.WaitDelay = time.Second
		output, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("synthetic git setup %v: %v: %s", args, err, output)
		}
		return strings.TrimSpace(string(output))
	}
	run("init", "--object-format=sha1", "--template="+home, "--initial-branch=main")
	for path, text := range map[string]string{"alpha.txt": projectPairAlpha, "beta.txt": projectPairBeta} {
		if err := os.WriteFile(filepath.Join(root, path), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run("add", "--", "alpha.txt", "beta.txt")
	run("commit", "-m", "synthetic read-only verification inputs")
	if got := run("status", "--porcelain=v1", "--untracked-files=all"); got != "" {
		t.Fatalf("synthetic repository not clean: %s", got)
	}
	if got := run("remote"); got != "" {
		t.Fatal("synthetic repository must have no remote")
	}
	base := run("rev-parse", "HEAD")
	if !regexp.MustCompile("^[0-9a-f]{40}$").MatchString(base) {
		t.Fatal("synthetic Git requires exact SHA-1 commit")
	}
	return root, base
}

// 连同 .git 内元数据逐文件核对；不只检查工作树 status。
func projectPairE2ESnapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	out := make(map[string]string)
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if entry.IsDir() {
			out[rel] = fmt.Sprintf("dir:%o", info.Mode())
			return nil
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("unexpected synthetic fixture file %s", rel)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		out[rel] = fmt.Sprintf("%o:%s", info.Mode(), projectPairE2EDigest(data))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func projectPairE2EApproval(preview ProjectVerificationPairPreview) ProjectVerificationPairApproval {
	return ProjectVerificationPairApproval{
		ReviewDigest: preview.ReviewDigest, PlanDigest: preview.PlanDigest,
		Fingerprints: [2]string{preview.Approvals[0].Fingerprint, preview.Approvals[1].Fingerprint},
	}
}

func projectPairE2EArtifactPath(t *testing.T, scope TaskScope, hash string, ref contract.Ref) string {
	t.Helper()
	if !regexp.MustCompile("^sha256:[0-9a-f]{64}$").MatchString(ref.SHA256) {
		t.Fatal("invalid bound artifact digest")
	}
	digest := strings.TrimPrefix(ref.SHA256, "sha256:")
	return filepath.Join(filepath.Dir(scope.databasePath(hash)), "project-verification-pair-artifacts", "sha256", digest[:2], digest)
}

func projectPairE2EReviewBlocked(t *testing.T, ctx context.Context, service Service, scope TaskScope, request ProjectVerificationPairReviewRequest) {
	t.Helper()
	view, err := service.ReviewWorkflowProjectVerificationPair(ctx, scope, request)
	if err == nil || !reflect.DeepEqual(view, ProjectVerificationPairReview{}) {
		t.Fatalf("unverified review must fail closed without positive projection: err=%v view=%+v", err, view)
	}
}

func projectPairE2EAssertOriginal(t *testing.T, ctx context.Context, service Service, scope TaskScope, original TaskView, snap map[string]string) {
	t.Helper()
	actual, err := service.GetTask(ctx, scope, original.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(actual, original) || actual.State != task.Active || actual.Completion != nil ||
		actual.WorkflowBinding != nil || actual.Workflow != nil || len(actual.Assignments) != 0 {
		t.Fatalf("offline pair must not modify/complete the original task: %+v", actual)
	}
	runs, err := service.ListRuns(ctx, scope.Workspace, scope.StateDir, scope.Config)
	if err != nil || len(runs) != 0 {
		t.Fatalf("offline pair must not invent or start a model Run: runs=%d error=%v", len(runs), err)
	}
	if !reflect.DeepEqual(snap, projectPairE2ESnapshot(t, scope.Workspace)) {
		t.Fatal("synthetic Git source or its metadata changed")
	}
}

// 单独标签和五个明确 opt-in 配置均存在时，才访问本机 Docker。
// 真实启动后任何未结算/未知收据都使该验收失败，不以 mock/skip 代替。
func TestWorkflowProjectVerificationPairRealOfflineE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	program := projectPairE2EProgram(t, ctx)
	for _, failCheck := range []bool{false, true} {
		name := "two-real-zero-exits"
		if failCheck {
			name = "one-real-nonzero-exit"
		}
		t.Run(name, func(t *testing.T) {
			root, base := projectPairE2ERepo(t, ctx)
			state := projectPairE2ECanonicalDir(t)
			configure := withTestProvider(config.Defaults())
			configure.Provider.BaseURL = "https://offline-fixture.example.invalid/v1"
			configure.Policy.Exec = "ask"
			configure.Policy.Write = "ask"
			configure.Policy.EnvAllow = nil
			configure.Verification.VolatilePaths = nil
			configure.Sandbox = config.SandboxConfig{Backend: "docker", DockerImage: program.ImageID, MaxPIDs: program.MaxPIDs}
			pattern := "fixture-beta-needle"
			if failCheck {
				pattern = "fixture-no-match"
			}
			configure.Verification.Commands = []config.VerificationCommand{
				{ID: "read-alpha", Argv: []string{"/bin/cat", "alpha.txt"}, CWD: ".", Timeout: "15s", MaxOutputBytes: 4096},
				{ID: "check-beta", Argv: []string{"/bin/grep", "-F", pattern, "beta.txt"}, CWD: ".", Timeout: "15s", MaxOutputBytes: 4096},
			}
			scope := TaskScope{Workspace: root, StateDir: state, Config: configure}
			providerCalls := 0
			service := Service{NewProvider: func(config.Config) (ports.Provider, error) {
				providerCalls++
				return nil, errors.New("Provider forbidden in offline pair E2E")
			}}
			defer func() {
				if providerCalls != 0 {
					t.Errorf("unexpected Provider construction: %d", providerCalls)
				}
			}()
			criteria := []contract.AcceptanceCriterion{
				{ID: "synthetic-checks", Statement: "两项合成只读检查均完成", Required: true, Checks: []string{"read-alpha", "check-beta"}},
				{ID: "alpha-only", Statement: "仅核验 alpha 的可读性", Required: false, Checks: []string{"read-alpha"}},
			}
			// Issue 来源仅为 API 必需的合成声明；不访问 GitHub，也不表示真实 Issue。
			created, err := service.CreateTask(ctx, scope, TaskDefinition{
				Goal: "隔离合成仓库的离线程序验证", Criteria: criteria,
				IssueSource: &TaskIssueSource{Repository: "fxbin/cairn", RepositoryID: 1339594836, Issue: 999999999, IssueID: 999999999, IssueRevision: projectPairE2EDigest([]byte("synthetic issue declaration only"))},
			})
			if err != nil {
				t.Fatal(err)
			}
			draft, err := service.PreviewProjectedTaskPlan(ctx, scope, created.ID, 0, 0, base)
			if err != nil {
				t.Fatal(err)
			}
			saved, err := service.SaveProjectedTaskPlan(ctx, scope, created.ID, created.Revision, 0, draft.Digest, 0, base)
			if err != nil {
				t.Fatal(err)
			}
			original, err := service.GetTask(ctx, scope, created.ID)
			if err != nil {
				t.Fatal(err)
			}
			snap := projectPairE2ESnapshot(t, root)
			_, hash, err := scope.resolve()
			if err != nil {
				t.Fatal(err)
			}
			request := ProjectVerificationPairRequest{
				TaskID: created.ID, LaunchID: "offline-fixture-pair", Program: program,
				FilePaths:   []string{"alpha.txt", "beta.txt"},
				CriterionID: "synthetic-checks",
				Anchor:      TaskPlanReviewAnchor{TaskRevision: created.Revision, DefinitionRevision: saved.Revision, Digest: draft.Digest},
			}
			preview, err := service.PreviewWorkflowProjectVerificationPair(ctx, scope, request)
			if err != nil {
				t.Fatalf("real App preview unavailable: %v", err)
			}
			if !preview.ReviewOnly || preview.Plan.CriterionID != request.CriterionID || preview.PlanDigest == "" || preview.ReviewDigest == "" || len(preview.Plan.Commands) != 2 ||
				preview.Approvals[0].CommandID != "read-alpha" || preview.Approvals[1].CommandID != "check-beta" ||
				preview.Approvals[0].Effect != "ask" || preview.Approvals[1].Effect != "ask" ||
				preview.Approvals[0].RuleID != "verification_process_execution" || preview.Approvals[1].RuleID != "verification_process_execution" ||
				preview.Approvals[0].Fingerprint == "" || preview.Approvals[0].Fingerprint == preview.Approvals[1].Fingerprint {
				t.Fatal("two exact independently reviewed command authorizations required")
			}
			if preview.Plan.ReadScope != workflow.ProjectVerificationPairReadScopeV1 || preview.Plan.Baseline.Files != 2 ||
				len(preview.Plan.Files) != 2 || preview.Plan.Files[0].Path != "alpha.txt" || preview.Plan.Files[1].Path != "beta.txt" ||
				preview.Plan.Files[0].SHA256 != projectPairE2EDigest([]byte(projectPairAlpha)) ||
				preview.Plan.Files[1].SHA256 != projectPairE2EDigest([]byte(projectPairBeta)) ||
				preview.Plan.Files[0].Bytes != int64(len(projectPairAlpha)) || preview.Plan.Files[1].Bytes != int64(len(projectPairBeta)) {
				t.Fatal("selected evidence pins must bind exact visible inventory; read scope remains full projection")
			}
			approval := projectPairE2EApproval(preview)
			// 明确选中的同一标准必须包含两个独立检查；不能换成另一个只含单项的标准。
			for _, criterion := range []string{"", "unknown-criterion", "alpha-only"} {
				badCriterion := request
				badCriterion.CriterionID = criterion
				if _, err := service.PreviewWorkflowProjectVerificationPair(ctx, scope, badCriterion); err == nil {
					t.Fatalf("invalid chosen criterion accepted: %q", criterion)
				}
				if _, err := service.RunWorkflowProjectVerificationPair(ctx, scope, badCriterion, approval); err == nil {
					t.Fatalf("invalid chosen criterion received authority: %q", criterion)
				}
			}
			// 同一完整投影视图中选择的文件仅为证据锚，不是命令读取 ACL。
			// 错误、重复、无序或缺失锚均不得进入实际运行。
			for _, pins := range [][]string{nil, {"absent.txt"}, {"beta.txt", "alpha.txt"}, {"alpha.txt", "alpha.txt"}} {
				badPins := request
				badPins.FilePaths = pins
				if _, err := service.PreviewWorkflowProjectVerificationPair(ctx, scope, badPins); err == nil {
					t.Fatalf("invalid selected file pins accepted: %v", pins)
				}
				if _, err := service.RunWorkflowProjectVerificationPair(ctx, scope, badPins, approval); err == nil {
					t.Fatalf("invalid selected file pins received authority: %v", pins)
				}
			}
			subset := request
			subset.FilePaths = []string{"alpha.txt"}
			subsetPreview, err := service.PreviewWorkflowProjectVerificationPair(ctx, scope, subset)
			if err != nil || subsetPreview.PlanDigest == preview.PlanDigest || len(subsetPreview.Plan.Files) != 1 ||
				subsetPreview.Plan.Files[0].Path != "alpha.txt" || subsetPreview.Plan.Baseline != preview.Plan.Baseline ||
				subsetPreview.Plan.ReadScope != workflow.ProjectVerificationPairReadScopeV1 {
				t.Fatalf("explicit subset must change reviewed evidence, not silently narrow read scope: %v", err)
			}
			if _, err := service.RunWorkflowProjectVerificationPair(ctx, scope, subset, approval); err == nil {
				t.Fatal("changed selected file pins reused stale approvals")
			}
			wrong := request
			wrong.Program.ImageID = projectPairE2EDigest([]byte("never-authorized fixture image"))
			if _, err := service.RunWorkflowProjectVerificationPair(ctx, scope, wrong, approval); err == nil {
				t.Fatal("wrong image pin unexpectedly received authority")
			}
			reviewReq := ProjectVerificationPairReviewRequest{LaunchID: request.LaunchID, ExpectedPlanDigest: preview.PlanDigest, CriterionID: request.CriterionID}
			projectPairE2EReviewBlocked(t, ctx, service, scope, reviewReq)
			unknownReq := reviewReq
			unknownReq.LaunchID = "never-claimed-fixture-pair"
			projectPairE2EReviewBlocked(t, ctx, service, scope, unknownReq)
			swapped := approval
			swapped.Fingerprints[0], swapped.Fingerprints[1] = swapped.Fingerprints[1], swapped.Fingerprints[0]
			if _, err := service.RunWorkflowProjectVerificationPair(ctx, scope, request, swapped); err == nil {
				t.Fatal("swapped independent approvals unexpectedly authorized execution")
			}
			projectPairE2EReviewBlocked(t, ctx, service, scope, reviewReq)
			projectPairE2EAssertOriginal(t, ctx, service, scope, original, snap)
			run, err := service.RunWorkflowProjectVerificationPair(ctx, scope, request, approval)
			if err != nil || run.Terminal == nil {
				// 未知或未确认真实进程结果不能显示已通过。
				recoverCtx, recoverCancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer recoverCancel()
				projectPairE2EReviewBlocked(t, recoverCtx, service, scope, reviewReq)
				t.Fatalf("actual two-command execution blocked or unsettled, not an E2E pass: %v", err)
			}
			terminal := run.Terminal
			if terminal.State != "results_recorded" || !terminal.CleanupConfirmed || terminal.LaunchID != request.LaunchID ||
				terminal.PlanDigest != preview.PlanDigest || terminal.ClaimDigest != run.ClaimDigest ||
				terminal.ResultRefs[0].SHA256 == terminal.ResultRefs[1].SHA256 {
				t.Fatalf("two independently settled actual command results required: %+v", terminal)
			}
			var receipts [2]ProjectVerificationPairCommandResult
			wantOutputs := [2]string{projectPairAlpha, projectPairBetaMatch}
			wantExits := [2]int{0, 0}
			if failCheck {
				wantOutputs[1] = ""
				wantExits[1] = 1
			}
			for i, ref := range terminal.ResultRefs {
				raw, err := readProjectVerificationPairArtifact(scope, hash, ref, projectVerificationPairArtifactLimit)
				if err != nil {
					t.Fatal(err)
				}
				if err := json.Unmarshal(raw, &receipts[i]); err != nil {
					t.Fatal(err)
				}
				result := receipts[i]
				receipt := result.Receipt
				wantOutcome := "completed"
				if wantExits[i] != 0 {
					wantOutcome = "failed"
				}
				if result.CommandIndex != i || result.CommandID != preview.Plan.Commands[i].ID ||
					result.ApprovalFingerprint != approval.Fingerprints[i] || result.ClaimDigest != run.ClaimDigest ||
					receipt.CommandIndex != i || receipt.ID != result.CommandID || receipt.Outcome != wantOutcome ||
					receipt.ArgumentsSHA256 != projectPairE2EDigest(preview.Plan.Commands[i].Arguments) ||
					!receipt.Started || !receipt.Terminal || !receipt.ContainerRemoved ||
					!receipt.RuntimeVerified || !receipt.MountVerified || receipt.OutputCapped ||
					receipt.ExitCode != wantExits[i] || !regexp.MustCompile("^[0-9a-f]{64}$").MatchString(receipt.ContainerID) ||
					receipt.ImageID != program.ImageID || receipt.DaemonID != program.DockerDaemonID ||
					receipt.BeforeObservation != preview.Plan.Baseline.Observation || receipt.AfterObservation != receipt.BeforeObservation ||
					receipt.OutputBytes != int64(len(wantOutputs[i])) || receipt.OutputSHA256 != projectPairE2EDigest([]byte(wantOutputs[i])) {
					t.Fatalf("real isolated process receipt %d mismatch: %+v", i, receipt)
				}
				output, err := readProjectVerificationPairArtifact(scope, hash, result.OutputRef, projectVerificationPairArtifactLimit)
				if err != nil || string(output) != wantOutputs[i] || result.OutputRef.SHA256 != receipt.OutputSHA256 || result.OutputRef.Bytes != receipt.OutputBytes {
					t.Fatalf("actual output artifact %d differs from frozen synthetic expectation: %v", i, err)
				}
			}
			if receipts[0].Receipt.ContainerID == receipts[1].Receipt.ContainerID {
				t.Fatal("one container cannot stand in for two independent executions")
			}
			review, err := service.ReviewWorkflowProjectVerificationPair(ctx, scope, reviewReq)
			status := "checks_passed"
			if failCheck {
				status = "checks_failed"
			}
			if err != nil || review.Status != status || review.ChecksPassed != !failCheck || !review.ReviewOnly ||
				review.AcceptanceGranted || review.ExecutionAuthority || review.TaskCompletionAuthorized || review.MemoryWriteAuthorized ||
				review.TaskID != string(created.ID) || review.PlanDigest != preview.PlanDigest || review.ClaimDigest != run.ClaimDigest ||
				review.CriterionID != reviewReq.CriterionID {
				t.Fatalf("actual cold review must report local checks, never acceptance: %v %+v", err, review)
			}
			for i, check := range review.Checks {
				if check.CommandIndex != i || check.CommandID != receipts[i].CommandID ||
					check.ContainerID != receipts[i].Receipt.ContainerID || check.OutputSHA256 != receipts[i].Receipt.OutputSHA256 ||
					check.OutputBytes != receipts[i].Receipt.OutputBytes || check.ExitCode != wantExits[i] ||
					check.Outcome != receipts[i].Receipt.Outcome || check.ResultRef != terminal.ResultRefs[i] || check.OutputRef != receipts[i].OutputRef {
					t.Fatalf("cold review check %d not bound to actual command result", i)
				}
			}
			projectPairE2EReviewBlocked(t, ctx, service, scope, unknownReq)
			wrongReview := reviewReq
			wrongReview.ExpectedPlanDigest = projectPairE2EDigest([]byte("wrong reviewed plan"))
			projectPairE2EReviewBlocked(t, ctx, service, scope, wrongReview)
			wrongReview = reviewReq
			wrongReview.CriterionID = "unknown-criterion"
			projectPairE2EReviewBlocked(t, ctx, service, scope, wrongReview)
			// 重复同一已领取的 LaunchID 不能再启动命令。比较专属内容寻址制品和实际冷查结果。
			pairArtifacts := filepath.Join(filepath.Dir(scope.databasePath(hash)), "project-verification-pair-artifacts")
			beforeDuplicate := projectPairE2ESnapshot(t, pairArtifacts)
			if _, err := service.RunWorkflowProjectVerificationPair(ctx, scope, request, approval); err == nil {
				t.Fatal("duplicate launch accepted")
			}
			if !reflect.DeepEqual(beforeDuplicate, projectPairE2ESnapshot(t, pairArtifacts)) {
				t.Fatal("duplicate launch changed evidence artifacts")
			}
			reviewAgain, err := service.ReviewWorkflowProjectVerificationPair(ctx, scope, reviewReq)
			if err != nil || !reflect.DeepEqual(reviewAgain, review) {
				t.Fatalf("duplicate changed original cold review: %v", err)
			}
			// 只临时撤下一份本测试真实生成的专属输出制品，验证冷读不会把缺失当成通过。
			// 不制造收据；结束前按相同文件身份复位。
			missing := projectPairE2EArtifactPath(t, scope, hash, receipts[0].OutputRef)
			held := missing + ".e2e-held"
			if _, err := os.Lstat(held); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("fixture hold path occupied")
			}
			if err := os.Rename(missing, held); err != nil {
				t.Fatal(err)
			}
			func() {
				defer func() {
					if err := os.Rename(held, missing); err != nil {
						t.Errorf("restore fixture artifact: %v", err)
					}
				}()
				projectPairE2EReviewBlocked(t, ctx, service, scope, reviewReq)
			}()
			if !reflect.DeepEqual(beforeDuplicate, projectPairE2ESnapshot(t, pairArtifacts)) {
				t.Fatal("missing-output fixture did not restore exact evidence")
			}
			restored, err := service.ReviewWorkflowProjectVerificationPair(ctx, scope, reviewReq)
			if err != nil || !reflect.DeepEqual(restored, review) {
				t.Fatalf("restored output not reverified: %v", err)
			}
			if _, err := service.CheckTaskPlanReadiness(ctx, scope, created.ID, request.Anchor); err != nil {
				t.Fatalf("original saved plan changed: %v", err)
			}
			projectPairE2EAssertOriginal(t, ctx, service, scope, original, snap)
		})
	}
}
