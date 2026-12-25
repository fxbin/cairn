//go:build darwin || linux

// [INPUT]: 独立合成声明与不可执行的内存制品读取器。
// [OUTPUT]: 冷读检查结果、错误身份/摘要/缺失/超限和未知结果失败关闭回归。
// [POS]: 仅纯合同测试，不创建真实领取、Task、运行、容器或权限。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/capabilities/task"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/cairn/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/runtime/tools"
)

type pairReviewTestReader map[string][]byte

func (r pairReviewTestReader) OpenBounded(ref contract.Ref, max int64) ([]byte, error) {
	raw, ok := r[ref.SHA256]
	if !ok || int64(len(raw)) > max {
		return nil, errors.New("synthetic missing or oversized artifact")
	}
	return raw, nil
}

func pairReviewTestPin(c string) string { return "sha256:" + strings.Repeat(c, 64) }

func pairReviewTestBytes(t *testing.T, value any) []byte {
	t.Helper()
	raw, err := canonicaljson.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func pairReviewTestArtifact(t *testing.T, r pairReviewTestReader, value any) contract.Ref {
	t.Helper()
	return pairReviewTestRawArtifact(r, pairReviewTestBytes(t, value), "application/json")
}

func pairReviewTestRawArtifact(r pairReviewTestReader, raw []byte, media string) contract.Ref {
	ref := contract.Ref{SHA256: projectVerificationPairReviewSHA(raw), Bytes: int64(len(raw)), MediaType: media}
	r[ref.SHA256] = raw
	return ref
}

func pairReviewTestRecord(t *testing.T, domain string, v any, started time.Time) workflowsqlite.ScheduleContinuationRecord {
	t.Helper()
	digest, err := canonicaljson.Fingerprint(domain, v)
	if err != nil {
		t.Fatal(err)
	}
	return workflowsqlite.ScheduleContinuationRecord{Body: pairReviewTestBytes(t, v), Digest: digest, ConfirmedAt: started}
}

type pairReviewTestFixture struct {
	request    ProjectVerificationPairReviewRequest
	plan       workflow.ProjectVerificationPairPlanV1
	claim      ProjectVerificationPairClaim
	terminal   ProjectVerificationPairTerminal
	results    [2]ProjectVerificationPairCommandResult
	acceptance contract.AcceptanceContract
	reader     pairReviewTestReader
	records    map[string]workflowsqlite.ScheduleContinuationRecord
}

func newPairReviewTestFixture(t *testing.T) pairReviewTestFixture {
	t.Helper()
	return newPairReviewTestFixtureMode(t, workflow.ProjectVerificationPairModeV1)
}

func newPairReviewTestFixtureMode(t *testing.T, mode string) pairReviewTestFixture {
	t.Helper()
	acceptance, err := contract.NewAcceptanceContract([]contract.AcceptanceCriterion{
		{ID: "checks", Statement: "Synthetic criterion", Required: true, Checks: []string{"first", "second"}},
		{ID: "one", Statement: "Synthetic other check", Required: true, Checks: []string{"first"}},
		{ID: "alternate", Statement: "Synthetic alternate criterion with same checks", Required: true, Checks: []string{"first", "second"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	plan := workflow.ProjectVerificationPairPlanV1{
		Version: 1, Mode: mode,
		LaunchID: "launch_review", WorkspaceHash: pairReviewTestPin("a"), StateScopeHash: pairReviewTestPin("b"),
		TaskID: "task_review", TaskRevision: 1, AcceptanceDigest: acceptance.Digest, CriterionID: "checks",
		ReadScope: workflow.ProjectVerificationPairReadScopeV1,
		Baseline: workflow.ProjectedPlanBaseline{Base: strings.Repeat("a", 40), Tree: strings.Repeat("b", 40),
			Observation: pairReviewTestPin("c"), Files: 2, Bytes: 20, Projection: "protected-absent-v1",
			Omitted: 0, ProtectedDigest: pairReviewTestPin("d"), ConfigFingerprint: pairReviewTestPin("e")},
		Program: workflow.ProjectVerificationPairProgramV1{ImageID: pairReviewTestPin("f"), UID: 501, GID: 20, MaxPIDs: 64,
			DockerBinaryPath: "/private/synthetic/docker", DockerBinarySHA256: pairReviewTestPin("1"),
			DockerSocketPath: "/private/synthetic/docker.sock", DockerDaemonID: "synthetic-daemon",
			DockerSocketDevice: 1, DockerSocketInode: 2},
		Commands: []contract.VerificationCommandSpec{
			{ID: "first", Arguments: json.RawMessage(pairReviewTestBytes(t, contract.ExecArguments{Argv: []string{"/usr/bin/true"}, CWD: ".", TimeoutMS: 1000, MaxOutputBytes: 32}))},
			{ID: "second", Arguments: json.RawMessage(pairReviewTestBytes(t, contract.ExecArguments{Argv: []string{"/usr/bin/grep", "synthetic", "file.txt"}, CWD: ".", TimeoutMS: 1000, MaxOutputBytes: 32}))},
		},
		Files:       []workflow.ProjectVerificationPairFileV1{{Path: "file.txt", SHA256: pairReviewTestPin("2"), Bytes: 10, Mode: "100644"}},
		MaxCommands: 2,
	}
	raw, err := workflow.EncodeProjectVerificationPairPlanV1(plan)
	if err != nil {
		t.Fatal(err)
	}
	digest, err := plan.Digest()
	if err != nil {
		t.Fatal(err)
	}
	reader := pairReviewTestReader{}
	started := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	claim := ProjectVerificationPairClaim{
		Version: 1, LaunchID: plan.LaunchID, WorkspaceHash: plan.WorkspaceHash, StateScopeHash: plan.StateScopeHash,
		PlanDigest: digest, TaskID: plan.TaskID, TaskRevision: plan.TaskRevision, AcceptanceDigest: plan.AcceptanceDigest,
		PlanRef: pairReviewTestRawArtifact(reader, raw, "application/json"),
		Anchor:  TaskPlanReviewAnchor{TaskRevision: 1, DefinitionRevision: 1, Digest: pairReviewTestPin("3")},
		Definition: WorkflowDefinitionRef{ID: "synthetic_definition", Revision: 1,
			Artifact: contract.Ref{SHA256: pairReviewTestPin("4"), Bytes: 20, MediaType: "application/json"}},
		Approvals: [2]ProjectVerificationPairAsk{
			{CommandID: "first", Fingerprint: pairReviewTestPin("5"), RuleID: "synthetic", Effect: "ask"},
			{CommandID: "second", Fingerprint: pairReviewTestPin("6"), RuleID: "synthetic", Effect: "ask"},
		}, StartedAt: started,
	}
	claim.ReviewDigest, err = projectVerificationPairReviewDigest(ProjectVerificationPairPreview{
		Version: 1, Plan: plan, Anchor: claim.Anchor, Definition: claim.Definition, PlanDigest: digest, Approvals: claim.Approvals, ReviewOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	start := pairReviewTestRecord(t, projectVerificationPairReviewClaimDomain, claim, started)
	terminal := ProjectVerificationPairTerminal{
		Version: 1, LaunchID: claim.LaunchID, WorkspaceHash: claim.WorkspaceHash, StateScopeHash: claim.StateScopeHash,
		PlanDigest: digest, ClaimDigest: start.Digest, ClaimRef: pairReviewTestArtifact(t, reader, claim),
		StartedAt: started, FinishedAt: started.Add(time.Second), CleanupConfirmed: true, State: "results_recorded",
	}
	var results [2]ProjectVerificationPairCommandResult
	for i, spec := range plan.Commands {
		// Two independent declared outputs can have identical content, including zero bytes.
		output := pairReviewTestRawArtifact(reader, []byte{}, "application/octet-stream")
		results[i] = ProjectVerificationPairCommandResult{
			Version: 1, LaunchID: claim.LaunchID, WorkspaceHash: claim.WorkspaceHash, StateScopeHash: claim.StateScopeHash,
			PlanDigest: digest, ClaimDigest: start.Digest, CommandIndex: i, CommandID: spec.ID,
			ApprovalFingerprint: claim.Approvals[i].Fingerprint, OutputRef: output,
			Receipt: tools.ProjectedProgramPairCommandReceiptV1{
				ID: spec.ID, CommandIndex: i, ArgumentsSHA256: projectVerificationPairReviewSHA(spec.Arguments),
				ContainerID: strings.Repeat(string('7'+rune(i)), 64), Outcome: "completed", ExitCode: 0,
				OutputSHA256: output.SHA256, OutputBytes: output.Bytes, Started: true, Terminal: true,
				ContainerRemoved: true, RuntimeVerified: true, MountVerified: true,
				ImageID: plan.Program.ImageID, DaemonID: plan.Program.DockerDaemonID,
				BeforeObservation: plan.Baseline.Observation, AfterObservation: plan.Baseline.Observation,
			},
		}
		terminal.ResultRefs[i] = pairReviewTestArtifact(t, reader, results[i])
	}
	return pairReviewTestFixture{request: ProjectVerificationPairReviewRequest{LaunchID: plan.LaunchID, ExpectedPlanDigest: digest, CriterionID: "checks"},
		plan: plan, claim: claim, terminal: terminal, results: results, reader: reader, acceptance: acceptance,
		records: map[string]workflowsqlite.ScheduleContinuationRecord{"start:" + plan.LaunchID: start,
			"result:" + plan.LaunchID: pairReviewTestRecord(t, projectVerificationPairReviewTerminalDomain, terminal, started)}}
}

func (f *pairReviewTestFixture) rerecordResult(t *testing.T, i int) {
	t.Helper()
	f.terminal.ResultRefs[i] = pairReviewTestArtifact(t, f.reader, f.results[i])
	f.records["result:"+f.plan.LaunchID] = pairReviewTestRecord(t, projectVerificationPairReviewTerminalDomain, f.terminal, f.claim.StartedAt)
}
func (f *pairReviewTestFixture) evidence() (projectVerificationPairReviewEvidence, error) {
	return readProjectVerificationPairReviewEvidence(f.reader, f.request, f.plan.WorkspaceHash, f.plan.StateScopeHash, f.records)
}

func TestProjectVerificationPairReviewSyntheticOnly(t *testing.T) {
	f := newPairReviewTestFixture(t)
	e, err := f.evidence()
	if err != nil {
		t.Fatal(err)
	}
	got, err := projectVerificationPairCriterionReview(e, f.acceptance, "checks")
	if err != nil || !got.ChecksPassed || got.Status != "checks_passed" || !got.ReviewOnly ||
		got.AcceptanceGranted || got.ExecutionAuthority || got.TaskCompletionAuthorized || got.MemoryWriteAuthorized {
		t.Fatalf("unexpected review boundary: %+v %v", got, err)
	}
	if _, err := projectVerificationPairCriterionReview(e, f.acceptance, "one"); err == nil {
		t.Fatal("partial criterion accepted")
	}
	if _, err := projectVerificationPairCriterionReview(e, f.acceptance, "alternate"); err == nil {
		t.Fatal("another criterion sharing the same checks was accepted")
	}
	f.results[1].Receipt.Outcome, f.results[1].Receipt.ExitCode = "failed", 2
	f.rerecordResult(t, 1)
	e, err = f.evidence()
	if err != nil {
		t.Fatal(err)
	}
	got, err = projectVerificationPairCriterionReview(e, f.acceptance, "checks")
	if err != nil || got.ChecksPassed || got.Status != "checks_failed" || got.AcceptanceGranted {
		t.Fatal("known actual failure cannot give passed check review", err)
	}
}

func TestProjectVerificationPairReviewRejectsBadEvidence(t *testing.T) {
	tests := map[string]func(*testing.T, *pairReviewTestFixture){
		"claim_only":             func(t *testing.T, f *pairReviewTestFixture) { delete(f.records, "result:"+f.plan.LaunchID) },
		"terminal_without_claim": func(t *testing.T, f *pairReviewTestFixture) { delete(f.records, "start:"+f.plan.LaunchID) },
		"missing_plan":           func(t *testing.T, f *pairReviewTestFixture) { delete(f.reader, f.claim.PlanRef.SHA256) },
		"missing_output":         func(t *testing.T, f *pairReviewTestFixture) { delete(f.reader, f.results[0].OutputRef.SHA256) },
		"tampered_output": func(t *testing.T, f *pairReviewTestFixture) {
			f.reader[f.results[0].OutputRef.SHA256] = []byte("changed")
		},
		"missing_claim_artifact":      func(t *testing.T, f *pairReviewTestFixture) { delete(f.reader, f.terminal.ClaimRef.SHA256) },
		"wrong_plan_pin":              func(t *testing.T, f *pairReviewTestFixture) { f.request.ExpectedPlanDigest = pairReviewTestPin("9") },
		"wrong_criterion_same_checks": func(t *testing.T, f *pairReviewTestFixture) { f.request.CriterionID = "alternate" },
		"revoked_claim": func(t *testing.T, f *pairReviewTestFixture) {
			r := f.records["start:"+f.plan.LaunchID]
			v := f.claim.StartedAt
			r.RevokedAt = &v
			f.records["start:"+f.plan.LaunchID] = r
		},
		"wrong_record_digest": func(t *testing.T, f *pairReviewTestFixture) {
			r := f.records["result:"+f.plan.LaunchID]
			r.Digest = pairReviewTestPin("9")
			f.records["result:"+f.plan.LaunchID] = r
		},
		"wrong_record_time": func(t *testing.T, f *pairReviewTestFixture) {
			r := f.records["result:"+f.plan.LaunchID]
			r.ConfirmedAt = r.ConfirmedAt.Add(time.Second)
			f.records["result:"+f.plan.LaunchID] = r
		},
		"duplicated_result_ref": func(t *testing.T, f *pairReviewTestFixture) {
			f.terminal.ResultRefs[1] = f.terminal.ResultRefs[0]
			f.records["result:"+f.plan.LaunchID] = pairReviewTestRecord(t, projectVerificationPairReviewTerminalDomain, f.terminal, f.claim.StartedAt)
		},
		"swapped_results": func(t *testing.T, f *pairReviewTestFixture) {
			f.terminal.ResultRefs[0], f.terminal.ResultRefs[1] = f.terminal.ResultRefs[1], f.terminal.ResultRefs[0]
			f.records["result:"+f.plan.LaunchID] = pairReviewTestRecord(t, projectVerificationPairReviewTerminalDomain, f.terminal, f.claim.StartedAt)
		},
		"unknown": func(t *testing.T, f *pairReviewTestFixture) {
			f.results[1].Receipt.Outcome = "unknown"
			f.rerecordResult(t, 1)
		},
		"cancelled": func(t *testing.T, f *pairReviewTestFixture) {
			f.results[1].Receipt.Outcome = "cancelled"
			f.rerecordResult(t, 1)
		},
		"missing_cleanup": func(t *testing.T, f *pairReviewTestFixture) {
			f.results[1].Receipt.ContainerRemoved = false
			f.rerecordResult(t, 1)
		},
		"missing_mount": func(t *testing.T, f *pairReviewTestFixture) {
			f.results[1].Receipt.MountVerified = false
			f.rerecordResult(t, 1)
		},
		"missing_terminal": func(t *testing.T, f *pairReviewTestFixture) {
			f.results[1].Receipt.Terminal = false
			f.rerecordResult(t, 1)
		},
		"missing_start": func(t *testing.T, f *pairReviewTestFixture) {
			f.results[1].Receipt.Started = false
			f.rerecordResult(t, 1)
		},
		"capped": func(t *testing.T, f *pairReviewTestFixture) {
			f.results[1].Receipt.OutputCapped = true
			f.rerecordResult(t, 1)
		},
		"wrong_args": func(t *testing.T, f *pairReviewTestFixture) {
			f.results[1].Receipt.ArgumentsSHA256 = pairReviewTestPin("9")
			f.rerecordResult(t, 1)
		},
		"foreign_state": func(t *testing.T, f *pairReviewTestFixture) {
			f.results[1].StateScopeHash = pairReviewTestPin("9")
			f.rerecordResult(t, 1)
		},
		"wrong_image": func(t *testing.T, f *pairReviewTestFixture) {
			f.results[1].Receipt.ImageID = pairReviewTestPin("9")
			f.rerecordResult(t, 1)
		},
		"wrong_daemon": func(t *testing.T, f *pairReviewTestFixture) {
			f.results[1].Receipt.DaemonID = "other"
			f.rerecordResult(t, 1)
		},
		"changed_observation": func(t *testing.T, f *pairReviewTestFixture) {
			f.results[1].Receipt.AfterObservation = pairReviewTestPin("9")
			f.rerecordResult(t, 1)
		},
		"same_container": func(t *testing.T, f *pairReviewTestFixture) {
			f.results[1].Receipt.ContainerID = f.results[0].Receipt.ContainerID
			f.rerecordResult(t, 1)
		},
		"nonzero_success": func(t *testing.T, f *pairReviewTestFixture) {
			f.results[1].Receipt.ExitCode = 2
			f.rerecordResult(t, 1)
		},
		"missing_global_cleanup": func(t *testing.T, f *pairReviewTestFixture) {
			f.terminal.CleanupConfirmed = false
			f.records["result:"+f.plan.LaunchID] = pairReviewTestRecord(t, projectVerificationPairReviewTerminalDomain, f.terminal, f.claim.StartedAt)
		},
	}
	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			f := newPairReviewTestFixture(t)
			mutate(t, &f)
			if _, err := f.evidence(); err == nil {
				t.Fatal("accepted invalid synthetic evidence")
			}
		})
	}
}

func TestProjectVerificationPairReviewPrivateReaderRejectsAlias(t *testing.T) {
	// All files, link targets and directories are invented inside each private test directory.
	// In particular the symlink never points to any user, repository or external content.
	for _, mode := range []string{"regular", "symlink_bucket", "symlink_sha256", "hardlink"} {
		t.Run(mode, func(t *testing.T) {
			base, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			scope := TaskScope{StateDir: base}
			hash := pairReviewTestPin("a")
			raw := []byte("synthetic isolated evidence bytes")
			ref := contract.Ref{SHA256: projectVerificationPairReviewSHA(raw), Bytes: int64(len(raw)), MediaType: "application/octet-stream"}
			root := projectVerificationPairArtifactRoot(scope, hash)
			shaRoot := filepath.Join(root, "sha256")
			digest := strings.TrimPrefix(ref.SHA256, "sha256:")
			bucket := filepath.Join(shaRoot, digest[:2])
			ownPath := filepath.Join(bucket, digest)
			reader := projectVerificationPairReviewPrivateReader{scope: scope, hash: hash}
			mkdir := func(path string) {
				t.Helper()
				if err := os.MkdirAll(path, 0700); err != nil {
					t.Fatal(err)
				}
			}
			write := func(path string) {
				t.Helper()
				if err := os.WriteFile(path, raw, 0600); err != nil {
					t.Fatal(err)
				}
			}
			switch mode {
			case "regular":
				mkdir(bucket)
				write(ownPath)
			case "symlink_bucket":
				mkdir(shaRoot)
				target := filepath.Join(base, "synthetic-bucket")
				mkdir(target)
				write(filepath.Join(target, digest))
				if err := os.Symlink(target, bucket); err != nil {
					t.Fatal(err)
				}
			case "symlink_sha256":
				mkdir(root)
				target := filepath.Join(base, "synthetic-sha256")
				mkdir(filepath.Join(target, digest[:2]))
				write(filepath.Join(target, digest[:2], digest))
				if err := os.Symlink(target, shaRoot); err != nil {
					t.Fatal(err)
				}
			case "hardlink":
				mkdir(bucket)
				target := filepath.Join(base, "synthetic-link-target")
				write(target)
				if err := os.Link(target, ownPath); err != nil {
					t.Fatal(err)
				}
			}
			got, err := projectVerificationPairReviewRef(reader, ref, "application/octet-stream", 256, true)
			if mode == "regular" {
				if err != nil || !bytes.Equal(got, raw) {
					t.Fatal("private regular synthetic artifact rejected", err)
				}
				return
			}
			if err == nil || got != nil {
				t.Fatal("aliased artifact could be read through private reviewer")
			}
		})
	}
}

func TestProjectVerificationPairReviewLocalFrozenMode(t *testing.T) {
	legacy := newPairReviewTestFixture(t)
	local := newPairReviewTestFixtureMode(t, workflow.ProjectVerificationPairLocalModeV1)
	if local.request.ExpectedPlanDigest == legacy.request.ExpectedPlanDigest {
		t.Fatal("explicit project verification mode must change frozen plan digest")
	}
	le, err := legacy.evidence()
	if err != nil {
		t.Fatal(err)
	}
	ee, err := local.evidence()
	if err != nil {
		t.Fatal(err)
	}
	base, err := projectVerificationPairReviewLocalBase(le.plan)
	if err != nil || base != "" {
		t.Fatal("historical Issue mode must retain its old reader", err)
	}
	base, err = projectVerificationPairReviewLocalBase(ee.plan)
	if err != nil || base != ee.plan.Baseline.Base {
		t.Fatal("local mode must use exact frozen local base", err)
	}
	unknown := ee.plan
	unknown.Mode = "unknown-project-verification-mode"
	if _, err := projectVerificationPairReviewLocalBase(unknown); err == nil {
		t.Fatal("unknown mode fell back to old Issue reader")
	}
	missing := ee.plan
	missing.Baseline.Base = ""
	if _, err := projectVerificationPairReviewLocalBase(missing); err == nil {
		t.Fatal("missing local base fell back to old Issue reader")
	}
	// Same fixture identities/criterion, but cross-mode digest or claim cannot index the other branch.
	local.request.ExpectedPlanDigest = legacy.request.ExpectedPlanDigest
	if _, err := local.evidence(); err == nil {
		t.Fatal("legacy digest accepted by local evidence")
	}
	legacy.request.ExpectedPlanDigest = ee.claim.PlanDigest
	if _, err := legacy.evidence(); err == nil {
		t.Fatal("local digest accepted by legacy evidence")
	}
	ready := TaskPlanReadiness{TaskID: TaskID(ee.claim.TaskID), Anchor: ee.claim.Anchor,
		Definition: ee.claim.Definition, ProjectedBaseline: &ee.plan.Baseline}
	view := TaskView{Task: task.Task{ID: TaskID(ee.claim.TaskID), Revision: ee.claim.TaskRevision,
		WorkspaceHash: ee.plan.WorkspaceHash, State: task.Active}}
	if !projectVerificationPairReviewTaskMatches(ee, ready, view, ee.plan.Baseline.ConfigFingerprint) {
		t.Fatal("exact synthetic active ordinary Task did not match local cold anchors")
	}
	if projectVerificationPairReviewTaskMatches(le, ready, view, le.plan.Baseline.ConfigFingerprint) {
		t.Fatal("ordinary Task without Issue source matched legacy Issue mode")
	}
	mutated := view
	mutated.Definition.IssueSource = &task.IssueSource{Repository: "fxbin/cairn"}
	if projectVerificationPairReviewTaskMatches(ee, ready, mutated, ee.plan.Baseline.ConfigFingerprint) {
		t.Fatal("Issue-shaped Task matched local ordinary mode")
	}
	mutated = view
	mutated.Revision++
	if projectVerificationPairReviewTaskMatches(ee, ready, mutated, ee.plan.Baseline.ConfigFingerprint) {
		t.Fatal("stale local Task revision accepted")
	}
	stale := ready
	staleBaseline := ee.plan.Baseline
	staleBaseline.Base = strings.Repeat("e", 40)
	stale.ProjectedBaseline = &staleBaseline
	if projectVerificationPairReviewTaskMatches(ee, stale, view, ee.plan.Baseline.ConfigFingerprint) {
		t.Fatal("stale local Git baseline accepted")
	}
	mutated = view
	mutated.State = task.Completed
	if projectVerificationPairReviewTaskMatches(ee, ready, mutated, ee.plan.Baseline.ConfigFingerprint) {
		t.Fatal("completed Task accepted by independent check-only mode")
	}
	got, err := projectVerificationPairCriterionReview(ee, local.acceptance, ee.plan.CriterionID)
	if err != nil || !got.ChecksPassed || got.Status != "checks_passed" || !got.ReviewOnly ||
		got.AcceptanceGranted || got.ExecutionAuthority || got.TaskCompletionAuthorized || got.MemoryWriteAuthorized {
		t.Fatalf("synthetic local evidence was misrepresented as execution/acceptance/memory authority: %+v %v", got, err)
	}
}
