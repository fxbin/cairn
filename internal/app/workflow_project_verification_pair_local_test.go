//go:build darwin || linux

// [INPUT]: 无远端的合成 Git 与独立临时 Task 状态。
// [OUTPUT]: 本地源绑定、原普通计划保存、拒绝跨模式/漂移及只读预览的回归。
// [POS]: 不运行双检查、容器、模型或真实项目，不宣称验收。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/task"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/ports"
)

// pairLocalTestScope 仅初始化新的受限合成 Git，不查询任何实际项目或远端。
func pairLocalTestScope(t *testing.T) (TaskScope, string, string) {
	t.Helper()
	canonical := func() string {
		dir, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dir, 0700); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	root, state, home := canonical(), canonical(), canonical()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal("local Git prerequisite unavailable")
	}
	run := func(args ...string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, git, append([]string{"-c", "commit.gpgSign=false", "-c", "index.version=2", "-c", "core.hooksPath=" + home}, args...)...)
		cmd.Dir = root
		cmd.Env = []string{"HOME=" + home, "PATH=/usr/bin:/bin", "LC_ALL=C", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_COUNT=0", "GIT_ALLOW_PROTOCOL=", "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0",
			"GIT_AUTHOR_NAME=Local Synthetic Fixture", "GIT_AUTHOR_EMAIL=fixture@example.invalid", "GIT_COMMITTER_NAME=Local Synthetic Fixture", "GIT_COMMITTER_EMAIL=fixture@example.invalid",
			"GIT_AUTHOR_DATE=2026-12-25T00:00:00Z", "GIT_COMMITTER_DATE=2026-12-25T00:00:00Z"}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("synthetic Git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	run("init", "--object-format=sha1", "--template="+home, "--initial-branch=main")
	for path, body := range map[string]string{"alpha.txt": "alpha\n", "beta.txt": "beta\n"} {
		if err := os.WriteFile(filepath.Join(root, path), []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
	run("add", "--", "alpha.txt", "beta.txt")
	run("commit", "-m", "synthetic local read-only verification")
	if run("status", "--porcelain=v1", "--untracked-files=all") != "" || run("remote") != "" {
		t.Fatal("unexpected synthetic repository state")
	}
	cfg := withTestProvider(config.Defaults())
	cfg.Provider.BaseURL = "https://offline-fixture.example.invalid/v1"
	cfg.Policy.Exec, cfg.Policy.Write, cfg.Policy.EnvAllow = "ask", "ask", nil
	cfg.Verification.VolatilePaths = nil
	cfg.Verification.Commands = []config.VerificationCommand{
		{ID: "check-a", Argv: []string{"/bin/cat", "alpha.txt"}, CWD: ".", Timeout: "10s", MaxOutputBytes: 1024},
		{ID: "check-b", Argv: []string{"/bin/grep", "-F", "beta", "beta.txt"}, CWD: ".", Timeout: "10s", MaxOutputBytes: 1024},
	}
	cfg.Sandbox = config.SandboxConfig{Backend: "docker", DockerImage: projectVerificationPairSHA([]byte("synthetic image pin")), MaxPIDs: 32}
	scope := TaskScope{Workspace: root, StateDir: state, Config: cfg}
	_, hash, err := scope.resolve()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(scope.databasePath(hash)), 0700); err != nil {
		t.Fatal(err)
	}
	return scope, hash, run("rev-parse", "HEAD")
}

func pairLocalTestDefinition() TaskDefinition {
	return TaskDefinition{Goal: "合成本地双检查", Criteria: []contract.AcceptanceCriterion{
		{ID: "both", Statement: "两个独立只读检查", Required: true, Checks: []string{"check-a", "check-b"}},
	}}
}

func TestProjectVerificationPairLocalAdmission(t *testing.T) {
	ctx := context.Background()
	scope, hash, base := pairLocalTestScope(t)
	service := Service{NewProvider: func(config.Config) (ports.Provider, error) {
		t.Fatal("Provider forbidden")
		return nil, errors.New("forbidden")
	}}
	definition := pairLocalTestDefinition()
	absent := func(path string) {
		t.Helper()
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("unexpected state at %s: %v", filepath.Base(path), err)
		}
	}
	for _, bad := range []string{"", "HEAD", base[:10], strings.ToUpper(base), strings.Repeat("0", 40), strings.Repeat("f", 40)} {
		if _, err := service.CreateLocalProjectVerificationPairTask(ctx, scope, definition, bad); err == nil {
			t.Fatalf("invalid base accepted: %q", bad)
		}
	}
	for _, removeBudget := range []func(*config.VerificationCommand){
		func(c *config.VerificationCommand) { c.Timeout = "" },
		func(c *config.VerificationCommand) { c.MaxOutputBytes = 0 },
	} {
		badScope := scope
		badScope.Config.Verification.Commands = append([]config.VerificationCommand(nil), scope.Config.Verification.Commands...)
		removeBudget(&badScope.Config.Verification.Commands[0])
		if _, err := service.CreateLocalProjectVerificationPairTask(ctx, badScope, definition, base); err == nil {
			t.Fatal("local create accepted an implicit command budget")
		}
	}
	issue := definition
	issue.IssueSource = &TaskIssueSource{Repository: "fxbin/cairn", RepositoryID: 1339594836, Issue: 999999999, IssueID: 999999999, IssueRevision: projectVerificationPairSHA([]byte("synthetic declaration"))}
	if _, err := service.CreateLocalProjectVerificationPairTask(ctx, scope, issue, base); err == nil {
		t.Fatal("local create accepted Issue source")
	}
	split := definition
	split.Criteria = []contract.AcceptanceCriterion{
		{ID: "one", Statement: "first", Required: true, Checks: []string{"check-a"}},
		{ID: "two", Statement: "second", Required: true, Checks: []string{"check-b"}},
	}
	if _, err := service.CreateLocalProjectVerificationPairTask(ctx, scope, split, base); err == nil {
		t.Fatal("local create accepted split criteria")
	}
	absent(scope.databasePath(hash))
	absent(workspaceLockPath(scope.StateDir, hash))
	created, err := service.CreateLocalProjectVerificationPairTask(ctx, scope, definition, base)
	if err != nil {
		t.Fatal(err)
	}
	if created.SchemaVersion != task.SchemaVersion || created.Definition.IssueSource != nil || created.WorkflowBinding != nil || created.Completion != nil || created.Revision != 1 {
		t.Fatal("local source must stay ordinary task")
	}
	draft, err := service.PreviewLocalProjectVerificationPairTaskPlan(ctx, scope, created.ID, 0, base)
	if err != nil {
		t.Fatal(err)
	}
	ordinary, err := service.PreviewTaskPlan(ctx, scope, created.ID, 0)
	if err != nil || !reflect.DeepEqual(draft, ordinary) {
		t.Fatalf("ordinary plan changed: %v", err)
	}
	absent(workflowDBPath(scope.StateDir, hash))
	if _, err := service.SaveLocalProjectVerificationPairTaskPlan(ctx, scope, created.ID, 2, 0, draft.Digest, base); err == nil {
		t.Fatal("stale task revision accepted")
	}
	if _, err := service.SaveLocalProjectVerificationPairTaskPlan(ctx, scope, created.ID, 1, 0, projectVerificationPairSHA([]byte("wrong")), base); err == nil {
		t.Fatal("wrong plan accepted")
	}
	absent(workflowDBPath(scope.StateDir, hash))
	saved, err := service.SaveLocalProjectVerificationPairTaskPlan(ctx, scope, created.ID, 1, 0, draft.Digest, base)
	if err != nil {
		t.Fatal(err)
	}
	if !projectVerificationPairOrdinaryDefinition(saved) || saved.Revision != 1 {
		t.Fatal("local mode leaked into ordinary saved plan")
	}
	anchor := TaskPlanReviewAnchor{TaskRevision: 1, DefinitionRevision: 1, Digest: draft.Digest}
	ready, view, err := readProjectVerificationPairPlan(ctx, scope, created.ID, anchor, base)
	if err != nil || ready.ProjectedBaseline == nil || ready.ProjectedBaseline.Base != base || view.Definition.IssueSource != nil {
		t.Fatalf("cold local reader: %v", err)
	}
	plain, err := service.CheckTaskPlanReadiness(ctx, scope, created.ID, anchor)
	if err != nil || plain.ProjectedBaseline != nil || plain.Definition != ready.Definition {
		t.Fatalf("ordinary reader acquired local baseline: %v", err)
	}
	if _, _, err := readProjectVerificationPairPlan(ctx, scope, created.ID, anchor, ""); err == nil {
		t.Fatal("local task fell back to Issue mode")
	}
	req := ProjectVerificationPairRequest{TaskID: created.ID, Anchor: anchor, LaunchID: "local-synthetic-pair", CriterionID: "both", FilePaths: []string{"alpha.txt", "beta.txt"}, LocalBase: base,
		Program: ProjectVerificationPairProgram{ImageID: scope.Config.Sandbox.DockerImage, UID: 1000, GID: 1000, MaxPIDs: 32, DockerBinaryPath: "/synthetic/docker", DockerBinarySHA256: projectVerificationPairSHA([]byte("synthetic binary pin")), DockerSocketPath: "/synthetic/docker.sock", DockerDaemonID: "synthetic-daemon", DockerSocketDevice: 1, DockerSocketInode: 2}}
	preview, err := service.PreviewWorkflowProjectVerificationPair(ctx, scope, req)
	if err != nil {
		t.Fatal(err)
	}
	if preview.Plan.Mode != workflow.ProjectVerificationPairLocalModeV1 || preview.Plan.Baseline.Base != base || !preview.ReviewOnly {
		t.Fatal("explicit local pair preview mismatch")
	}
	req.LocalBase = ""
	if _, err := service.PreviewWorkflowProjectVerificationPair(ctx, scope, req); err == nil {
		t.Fatal("local preview accepted Issue mode")
	}
	raw, err := json.Marshal(req)
	if err != nil || bytes.Contains(raw, []byte("\"local_base\"")) {
		t.Fatal("old request wire changed")
	}
	if _, err := service.PreviewLocalProjectVerificationPairTaskPlan(ctx, scope, created.ID, 0, base); err == nil {
		t.Fatal("stale definition revision accepted")
	}
	if err := os.WriteFile(filepath.Join(scope.Workspace, "alpha.txt"), []byte("changed\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := readProjectVerificationPairPlan(ctx, scope, created.ID, anchor, base); err == nil {
		t.Fatal("dirty source accepted")
	}
	if err := os.WriteFile(filepath.Join(scope.Workspace, "alpha.txt"), []byte("alpha\n"), 0644); err != nil {
		t.Fatal(err)
	}
	// 不创建双检查存储，也不尝试程序/模型。
	absent(filepath.Join(filepath.Dir(scope.databasePath(hash)), "project-verification-pair.db"))
	absent(projectVerificationPairArtifactRoot(scope, hash))
	final, err := service.GetTask(ctx, scope, created.ID)
	if err != nil || !reflect.DeepEqual(final.Task, created) || len(final.Assignments) != 0 || final.Workflow != nil {
		t.Fatalf("preview altered Task: %v", err)
	}
}

func TestProjectVerificationPairLocalRolesReject(t *testing.T) {
	scope, hash, _ := pairLocalTestScope(t)
	current, err := task.New(hash, pairLocalTestDefinition(), time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if err := projectVerificationPairLocalTask(scope, hash, current, 0); err != nil {
		t.Fatal(err)
	}
	for _, state := range []task.State{task.Paused, task.Cancelled, task.Completed} {
		bad := current
		bad.State = state
		if projectVerificationPairLocalTask(scope, hash, bad, 0) == nil {
			t.Fatalf("terminal/paused shape accepted: %s", state)
		}
	}
	bad := current
	bad.Completion = &task.Evidence{}
	if projectVerificationPairLocalTask(scope, hash, bad, 0) == nil {
		t.Fatal("completion accepted")
	}
	bad = current
	bad.WorkflowBinding = &task.WorkflowBinding{}
	if projectVerificationPairLocalTask(scope, hash, bad, 0) == nil {
		t.Fatal("binding accepted")
	}
	if projectVerificationPairLocalTask(scope, hash, current, 1) == nil {
		t.Fatal("assignment accepted")
	}
	bad = current
	bad.WorkspaceHash = projectVerificationPairSHA([]byte("other workspace"))
	if projectVerificationPairLocalTask(scope, hash, bad, 0) == nil {
		t.Fatal("foreign task accepted")
	}
}
