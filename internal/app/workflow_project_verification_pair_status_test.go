//go:build darwin || linux

// [INPUT]: 全新私有合成状态目录、规范规则及无真实执行的历史制品。
// [OUTPUT]: 实际 SQLite/私有制品双读状态、不同完整性负例与可选真实 CLI 路由。
// [POS]: 不启动 Docker 或模型，不伪造真实项目或实际执行证据。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/config"
)

type projectPairStatusFixture struct {
	scope           TaskScope
	hash, stateHash string
	f               pairReviewTestFixture
	req             ProjectVerificationPairStatusRequest
}

func newProjectPairStatusFixture(t *testing.T, failed bool) projectPairStatusFixture {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults()
	cfg.Provider.BaseURL = "https://offline.invalid/v1"
	cfg.Provider.Model = "synthetic-status-model"
	cfg.Provider.Protocol = config.ProtocolOpenAIChatCompletions
	cfg.Provider.APIKeyEnv = "CAIRN_STATUS_UNUSED_KEY"
	cfg.Policy.EnvAllow = nil
	cfg.Verification.VolatilePaths = nil
	cfg.Sandbox.Backend = "docker"
	cfg.Sandbox.DockerImage = pairReviewTestPin("f")
	cfg.Verification.Commands = []config.VerificationCommand{
		{ID: "first", Argv: []string{"/usr/bin/true"}, CWD: ".", Timeout: "1s", MaxOutputBytes: 32},
		{ID: "second", Argv: []string{"/usr/bin/grep", "synthetic", "file.txt"}, CWD: ".", Timeout: "1s", MaxOutputBytes: 32},
	}
	scope := TaskScope{Workspace: filepath.Join(root, "workspace"), StateDir: filepath.Join(root, "state"), Config: cfg}
	for _, p := range []string{scope.Workspace, scope.StateDir, filepath.Join(scope.StateDir, "workspaces")} {
		if err := os.Mkdir(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	_, hash, err := workspaceFor(scope.Workspace, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Dir(scope.databasePath(hash)), 0700); err != nil {
		t.Fatal(err)
	}
	scope, hash, stateHash, err := projectVerificationPairScope(scope)
	if err != nil {
		t.Fatal(err)
	}
	f := newPairReviewTestFixtureMode(t, workflow.ProjectVerificationPairLocalModeV1)
	f.plan.WorkspaceHash, f.plan.StateScopeHash, f.plan.Baseline.ConfigFingerprint = hash, stateHash, cfg.Fingerprint()
	f.plan.Program.MaxPIDs = cfg.Sandbox.MaxPIDs
	f.plan.Commands, err = projectVerificationPairCommands(cfg)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := workflow.EncodeProjectVerificationPairPlanV1(f.plan)
	if err != nil {
		t.Fatal(err)
	}
	digest, err := f.plan.Digest()
	if err != nil {
		t.Fatal(err)
	}
	f.reader = pairReviewTestReader{}
	f.claim.WorkspaceHash, f.claim.StateScopeHash, f.claim.PlanDigest = hash, stateHash, digest
	f.claim.Definition.ID = taskPlanDefinitionID(TaskID(f.claim.TaskID))
	f.claim.PlanRef = pairReviewTestRawArtifact(f.reader, raw, "application/json")
	f.claim.Approvals, err = projectVerificationPairAsks(scope, hash, f.plan)
	if err != nil {
		t.Fatal(err)
	}
	f.claim.ReviewDigest, err = projectVerificationPairReviewDigest(ProjectVerificationPairPreview{
		Version: 1, Plan: f.plan, Anchor: f.claim.Anchor, Definition: f.claim.Definition, PlanDigest: digest, Approvals: f.claim.Approvals, ReviewOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	start := pairReviewTestRecord(t, projectVerificationPairReviewClaimDomain, f.claim, f.claim.StartedAt)
	f.records["start:"+f.plan.LaunchID] = start
	f.terminal.WorkspaceHash, f.terminal.StateScopeHash, f.terminal.PlanDigest, f.terminal.ClaimDigest = hash, stateHash, digest, start.Digest
	f.terminal.ClaimRef = pairReviewTestArtifact(t, f.reader, f.claim)
	for i := range f.results {
		r := &f.results[i]
		r.WorkspaceHash, r.StateScopeHash, r.PlanDigest, r.ClaimDigest = hash, stateHash, digest, start.Digest
		r.ApprovalFingerprint = f.claim.Approvals[i].Fingerprint
		r.Receipt.ArgumentsSHA256 = projectVerificationPairSHA(f.plan.Commands[i].Arguments)
		r.OutputRef = pairReviewTestRawArtifact(f.reader, []byte{}, "application/octet-stream")
		r.Receipt.OutputSHA256 = r.OutputRef.SHA256
		if failed && i == 1 {
			r.Receipt.Outcome = "failed"
			r.Receipt.ExitCode = 1
		}
		f.rerecordResult(t, i)
	}
	f.request = ProjectVerificationPairReviewRequest{LaunchID: f.plan.LaunchID, ExpectedPlanDigest: digest, CriterionID: f.plan.CriterionID}
	if _, err := f.evidence(); err != nil {
		t.Fatalf("synthetic receipt invalid: %v", err)
	}
	return projectPairStatusFixture{scope: scope, hash: hash, stateHash: stateHash, f: f, req: ProjectVerificationPairStatusRequest{LaunchID: f.plan.LaunchID, ExpectedPlanDigest: digest}}
}

func (f projectPairStatusFixture) persist(t *testing.T, terminal bool) {
	t.Helper()
	ctx := context.Background()
	store, err := openProjectVerificationPairStore(ctx, f.scope, f.hash, false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	}()
	for sha, raw := range f.f.reader {
		if !terminal && sha != f.f.claim.PlanRef.SHA256 && sha != f.f.terminal.ClaimRef.SHA256 {
			continue
		}
		media := "application/json"
		if sha == f.f.results[0].OutputRef.SHA256 || sha == f.f.results[1].OutputRef.SHA256 {
			media = "application/octet-stream"
		}
		ref, err := putProjectVerificationPairArtifact(f.scope, f.hash, raw, media)
		if err != nil || ref.SHA256 != sha {
			t.Fatalf("synthetic artifact invalid: %v", err)
		}
	}
	key := "start:" + f.req.LaunchID
	if err := store.InsertOnce(ctx, key, f.f.records[key]); err != nil {
		t.Fatal(err)
	}
	if terminal {
		key = "result:" + f.req.LaunchID
		if err := store.InsertOnce(ctx, key, f.f.records[key]); err != nil {
			t.Fatal(err)
		}
	}
}

type projectPairStatusFilePin struct {
	SHA   string
	Mode  fs.FileMode
	Bytes int64
	Mtime int64
}

func projectPairStatusFilesystem(t *testing.T, root string) map[string]projectPairStatusFilePin {
	t.Helper()
	m := make(map[string]projectPairStatusFilePin)
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.IsDir() {
			rel, err := filepath.Rel(root, p)
			if err != nil {
				return err
			}
			m[rel] = projectPairStatusFilePin{Mode: info.Mode(), Bytes: info.Size(), Mtime: info.ModTime().UnixNano()}
			return nil
		}
		if !info.Mode().IsRegular() {
			t.Fatalf("unexpected synthetic file type: %s", d.Name())
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		h := sha256.Sum256(raw)
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		m[rel] = projectPairStatusFilePin{SHA: hex.EncodeToString(h[:]), Mode: info.Mode(), Bytes: info.Size(), Mtime: info.ModTime().UnixNano()}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func assertProjectPairStatusNoAuthority(t *testing.T, v ProjectVerificationPairStatus) {
	t.Helper()
	if !v.ReadOnly || !v.HistoricalOnly || v.DispatchAuthorized || v.RecoveryAuthorized || v.AcceptanceGranted || v.TaskCompletionAuthorized || v.MemoryWriteAuthorized ||
		v.CurrentTaskVerified || v.CurrentWorkspaceVerified || v.HostLiveness != "not_observed" || v.ContainerLiveness != "not_observed" {
		t.Fatal("status inferred current authority or owner")
	}
}

func TestProjectVerificationPairStatusColdV1(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		persist, terminal, failed bool
		want                      string
	}{
		{"fresh absent", false, false, false, ProjectVerificationPairNotObservedV1},
		{"claimed unresolved", true, false, false, ProjectVerificationPairUnconfirmedV1},
		{"settled passed declaration", true, true, false, ProjectVerificationPairChecksPassedV1},
		{"settled failed declaration", true, true, true, ProjectVerificationPairChecksFailedV1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newProjectPairStatusFixture(t, tc.failed)
			if tc.persist {
				f.persist(t, tc.terminal)
			}
			// No current Task, Git tree or project content is needed for historical status.
			before := projectPairStatusFilesystem(t, f.scope.StateDir)
			v, err := (Service{}).InspectWorkflowProjectVerificationPairStatus(context.Background(), f.scope, f.req)
			if err != nil || v.Status != tc.want || !v.ObservationComplete || v.ClaimObserved != tc.persist || v.ResultObserved != tc.terminal {
				t.Fatalf("unexpected status: %+v %v", v, err)
			}
			if (len(v.HistoricalChecks) == 2) != tc.terminal || v.IndexObserved != tc.persist {
				t.Fatal("invented history")
			}
			assertProjectPairStatusNoAuthority(t, v)
			if !reflect.DeepEqual(before, projectPairStatusFilesystem(t, f.scope.StateDir)) {
				t.Fatal("cold observation changed state")
			}
			projectPairStatusTestRealCLI(t, f, v, false)
			if !reflect.DeepEqual(before, projectPairStatusFilesystem(t, f.scope.StateDir)) {
				t.Fatal("CLI observation changed state")
			}
		})
	}
}

func TestProjectVerificationPairStatusUnavailableV1(t *testing.T) {
	for _, name := range []string{"wrong plan", "wrong configuration", "missing plan", "missing claim artifact", "missing terminal result", "unknown row", "orphan result", "revoked row", "retained root without index", "retained root with empty index", "unconfirmed sidecar", "rehashed wrong ask", "rehashed foreign definition"} {
		t.Run(name, func(t *testing.T) {
			f := newProjectPairStatusFixture(t, false)
			ctx := context.Background()
			if name == "retained root without index" || name == "retained root with empty index" {
				if name == "retained root with empty index" {
					s, err := openProjectVerificationPairStore(ctx, f.scope, f.hash, false)
					if err != nil {
						t.Fatal(err)
					}
					if err := s.Close(); err != nil {
						t.Fatal(err)
					}
				}
				if err := os.Mkdir(projectVerificationPairArtifactRoot(f.scope, f.hash), 0700); err != nil {
					t.Fatal(err)
				}
			} else {
				if name == "rehashed wrong ask" || name == "rehashed foreign definition" {
					if name == "rehashed wrong ask" {
						f.f.claim.Approvals[0].Fingerprint = pairReviewTestPin("9")
					} else {
						f.f.claim.Definition.ID = taskPlanDefinitionID(TaskID("task_foreign"))
						if err := f.f.claim.Definition.Validate(); err != nil {
							t.Fatal(err)
						}
					}
					var err error
					f.f.claim.ReviewDigest, err = projectVerificationPairReviewDigest(ProjectVerificationPairPreview{Version: 1, Plan: f.f.plan, Anchor: f.f.claim.Anchor,
						Definition: f.f.claim.Definition, PlanDigest: f.f.claim.PlanDigest, Approvals: f.f.claim.Approvals, ReviewOnly: true})
					if err != nil {
						t.Fatal(err)
					}
					f.f.terminal.ClaimRef = pairReviewTestArtifact(t, f.f.reader, f.f.claim)
					f.f.records["start:"+f.req.LaunchID] = pairReviewTestRecord(t, projectVerificationPairClaimDomain, f.f.claim, f.f.claim.StartedAt)
					if name == "rehashed foreign definition" {
						// Rehash both terminal result records as well; old historical reviewer
						// still accepts their structural proof, but the Task definition identity is foreign.
						f.f.terminal.ClaimDigest = f.f.records["start:"+f.req.LaunchID].Digest
						for i := range f.f.results {
							f.f.results[i].ClaimDigest = f.f.terminal.ClaimDigest
							f.f.rerecordResult(t, i)
						}
						if _, err := f.f.evidence(); err != nil {
							t.Fatalf("foreign fixture did not rehash: %v", err)
						}
					}
				}
				if name == "orphan result" {
					s, err := openProjectVerificationPairStore(ctx, f.scope, f.hash, false)
					if err != nil {
						t.Fatal(err)
					}
					if err := s.InsertOnce(ctx, "result:"+f.req.LaunchID, f.f.records["result:"+f.req.LaunchID]); err != nil {
						t.Fatal(err)
					}
					if err := s.Close(); err != nil {
						t.Fatal(err)
					}
				} else {
					f.persist(t, name == "missing terminal result" || name == "rehashed foreign definition")
				}
				switch name {
				case "wrong plan":
					f.req.ExpectedPlanDigest = pairReviewTestPin("9")
				case "wrong configuration":
					f.scope.Config.Provider.Model = "changed-config"
				case "missing plan":
					if err := os.Remove(projectVerificationPairArtifactPath(f.scope, f.hash, f.f.claim.PlanRef.SHA256)); err != nil {
						t.Fatal(err)
					}
				case "missing claim artifact":
					if err := os.Remove(projectVerificationPairArtifactPath(f.scope, f.hash, f.f.terminal.ClaimRef.SHA256)); err != nil {
						t.Fatal(err)
					}
				case "missing terminal result":
					if err := os.Remove(projectVerificationPairArtifactPath(f.scope, f.hash, f.f.terminal.ResultRefs[0].SHA256)); err != nil {
						t.Fatal(err)
					}
				case "unconfirmed sidecar":
					if err := os.WriteFile(filepath.Join(filepath.Dir(f.scope.databasePath(f.hash)), "project-verification-pair.db-wal"), []byte("synthetic"), 0600); err != nil {
						t.Fatal(err)
					}
				case "unknown row", "revoked row":
					s, err := openProjectVerificationPairStore(ctx, f.scope, f.hash, false)
					if err != nil {
						t.Fatal(err)
					}
					if name == "unknown row" {
						if err := s.InsertOnce(ctx, "foreign:row", f.f.records["start:"+f.req.LaunchID]); err != nil {
							t.Fatal(err)
						}
					} else {
						rec := f.f.records["start:"+f.req.LaunchID]
						if _, err := s.Revoke(ctx, "start:"+f.req.LaunchID, rec.Digest, rec.ConfirmedAt); err != nil {
							t.Fatal(err)
						}
					}
					if err := s.Close(); err != nil {
						t.Fatal(err)
					}
				}
			}
			before := projectPairStatusFilesystem(t, f.scope.StateDir)
			v, err := (Service{}).InspectWorkflowProjectVerificationPairStatus(ctx, f.scope, f.req)
			if err == nil || v.Status != ProjectVerificationPairUnavailableV1 || v.ObservationComplete || v.ClaimObserved || v.ResultObserved || v.ClaimDigest != "" || len(v.HistoricalChecks) != 0 {
				t.Fatalf("unsafe unavailable result: %+v %v", v, err)
			}
			assertProjectPairStatusNoAuthority(t, v)
			if !reflect.DeepEqual(before, projectPairStatusFilesystem(t, f.scope.StateDir)) {
				t.Fatal("unavailable observation mutated state")
			}
			if name == "wrong plan" {
				projectPairStatusTestRealCLI(t, f, v, true)
			}
		})
	}
}

func TestProjectVerificationPairStatusOtherUnconfirmedV1(t *testing.T) {
	f := newProjectPairStatusFixture(t, false)
	f.persist(t, false)
	req := ProjectVerificationPairStatusRequest{LaunchID: "different-explicit-launch", ExpectedPlanDigest: pairReviewTestPin("9")}
	v, err := (Service{}).InspectWorkflowProjectVerificationPairStatus(context.Background(), f.scope, req)
	if err != nil || v.Status != ProjectVerificationPairNotObservedV1 || v.HistoricalUnconfirmedCount != 1 || v.ClaimObserved {
		t.Fatalf("unresolved different launch concealed: %+v %v", v, err)
	}
	assertProjectPairStatusNoAuthority(t, v)
}

// projectPairStatusTestRealCLI optionally uses the explicitly provided just-built binary
// against this test's newly created synthetic private scope. No Docker/Provider command is run.
func projectPairStatusTestRealCLI(t *testing.T, f projectPairStatusFixture, want ProjectVerificationPairStatus, unavailable bool) {
	t.Helper()
	bin := os.Getenv("CAIRN_PROJECT_VERIFY_STATUS_TEST_CLI")
	if bin == "" {
		return
	}
	canonical, err := filepath.EvalSymlinks(bin)
	if err != nil || !filepath.IsAbs(bin) || canonical != bin {
		t.Fatal("explicit fresh CLI binary must be canonical")
	}
	info, err := os.Lstat(bin)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
		t.Fatal("explicit CLI binary invalid")
	}
	wire := struct {
		Version           int                                  `json:"version"`
		Phase             string                               `json:"phase"`
		Workspace         string                               `json:"workspace"`
		StateDir          string                               `json:"state_dir"`
		ConfigFingerprint string                               `json:"config_fingerprint"`
		Config            config.Config                        `json:"configuration"`
		Status            ProjectVerificationPairStatusRequest `json:"status"`
	}{1, "status", f.scope.Workspace, f.scope.StateDir, f.scope.Config.Fingerprint(), f.scope.Config, f.req}
	raw, err := json.Marshal(wire)
	if err != nil {
		t.Fatal(err)
	}
	cliCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cliCtx, bin, "workflow", "project-verify", "status", "--stdin")
	cmd.Dir = f.scope.Workspace
	home := t.TempDir()
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + home, "TMPDIR=" + home}
	cmd.Stdin = bytes.NewReader(raw)
	out, err := cmd.Output()
	if unavailable {
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() == 0 {
			t.Fatalf("unavailable CLI returned success: %v", err)
		}
	} else if err != nil {
		t.Fatalf("real status CLI failed: %v", err)
	}
	var got ProjectVerificationPairStatus
	if json.Unmarshal(out, &got) != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("real CLI status differs from App result: %s", strings.TrimSpace(string(out)))
	}
	t.Logf("actual CLI status route: %s", got.Status)
}
