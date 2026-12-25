//go:build darwin || linux

// Author: fxbin
package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/runtime/tools"
)

// TestProjectVerificationPairApprovalExactOrder 验证仅作声明的顺序摘要，不启动 Worker。
func TestProjectVerificationPairApprovalExactOrder(t *testing.T) {
	p := ProjectVerificationPairPreview{ReviewOnly: true, PlanDigest: projectVerificationPairSHA([]byte("plan")), ReviewDigest: projectVerificationPairSHA([]byte("review")),
		Approvals: [2]ProjectVerificationPairAsk{{CommandID: "a", Effect: "ask", Fingerprint: projectVerificationPairSHA([]byte("a"))}, {CommandID: "b", Effect: "ask", Fingerprint: projectVerificationPairSHA([]byte("b"))}}}
	good := ProjectVerificationPairApproval{ReviewDigest: p.ReviewDigest, PlanDigest: p.PlanDigest, Fingerprints: [2]string{p.Approvals[0].Fingerprint, p.Approvals[1].Fingerprint}}
	if !projectVerificationPairApprovalMatches(p, good) {
		t.Fatal("exact approval rejected")
	}
	for _, wrong := range []ProjectVerificationPairApproval{
		{PlanDigest: good.PlanDigest, Fingerprints: good.Fingerprints},
		{ReviewDigest: good.ReviewDigest, PlanDigest: "wrong", Fingerprints: good.Fingerprints},
		{ReviewDigest: good.ReviewDigest, PlanDigest: good.PlanDigest, Fingerprints: [2]string{good.Fingerprints[1], good.Fingerprints[0]}},
		{ReviewDigest: good.ReviewDigest, PlanDigest: good.PlanDigest, Fingerprints: [2]string{good.Fingerprints[0], good.Fingerprints[0]}},
	} {
		if projectVerificationPairApprovalMatches(p, wrong) {
			t.Fatal("wrong approval accepted")
		}
	}
	p.Approvals[0].Effect = "allow"
	if projectVerificationPairApprovalMatches(p, good) {
		t.Fatal("non-Ask accepted")
	}
}

// projectVerificationPairTestScope 创建纯粹的独立持久化合同夹具，无工作区或执行证据。
func projectVerificationPairTestScope(t *testing.T) (TaskScope, string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	scope := TaskScope{StateDir: root}
	hash := projectVerificationPairSHA([]byte("isolated synthetic database scope"))
	for _, dir := range []string{filepath.Join(root, "workspaces"), filepath.Dir(scope.databasePath(hash))} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	return scope, hash
}

// TestProjectVerificationPairClaimUniqueReadBeforeArtifacts 验证真实 SQLite 领取不重发，不伪造已执行记录。
func TestProjectVerificationPairClaimUniqueReadBeforeArtifacts(t *testing.T) {
	ctx := context.Background()
	scope, hash := projectVerificationPairTestScope(t)
	stateHash := projectVerificationPairSHA([]byte("isolated synthetic state"))
	db := filepath.Join(filepath.Dir(scope.databasePath(hash)), "project-verification-pair.db")
	if err := projectVerificationPairCheckNewLaunch(ctx, scope, hash, stateHash, "synthetic-claim-one"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(db); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("read-only lookup created a database")
	}
	store, err := openProjectVerificationPairStore(ctx, scope, hash, false)
	if err != nil {
		t.Fatal(err)
	}
	claim := ProjectVerificationPairClaim{Version: 1, LaunchID: "synthetic-claim-one", WorkspaceHash: hash, StartedAt: time.Now().UTC()}
	digest, err := projectVerificationPairInsertOnce(ctx, store, "start:"+claim.LaunchID, projectVerificationPairClaimDomain, claim, claim.StartedAt)
	if err != nil || !validIssueDigest(digest) {
		t.Fatalf("claim: %v", err)
	}
	if err := projectVerificationPairLaunchAvailable(ctx, store, scope, hash, stateHash, claim.LaunchID); !errors.Is(err, ErrTaskConflict) {
		t.Fatal("already recorded launch not blocked")
	}
	proposed := claim
	proposed.StartedAt = claim.StartedAt.Add(time.Second)
	if _, err := projectVerificationPairInsertOnce(ctx, store, "start:"+claim.LaunchID, projectVerificationPairClaimDomain, proposed, proposed.StartedAt); err == nil {
		t.Fatal("duplicate claim succeeded")
	}
	after, err := store.Read(ctx, "start:"+claim.LaunchID)
	expected, _ := canonicaljson.Marshal(claim)
	if err != nil || after.Digest != digest || !bytes.Equal(after.Body, expected) {
		t.Fatal("original changed")
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	if err := projectVerificationPairCheckNewLaunch(ctx, scope, hash, stateHash, claim.LaunchID); !errors.Is(err, ErrTaskConflict) {
		t.Fatal("cold duplicate not blocked")
	}
	if _, err := os.Lstat(projectVerificationPairArtifactRoot(scope, hash)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("duplicate lookup created artifacts")
	}
	if err := projectVerificationPairCheckNewLaunch(ctx, scope, hash, stateHash, "synthetic-other-launch"); err == nil {
		t.Fatal("unsettled historical claim must block a different launch")
	}
}

// TestProjectVerificationPairMissingIndexWithArtifactsBlocks 保留残留制品，不重建丢失的索引。
func TestProjectVerificationPairMissingIndexWithArtifactsBlocks(t *testing.T) {
	ctx := context.Background()
	scope, hash := projectVerificationPairTestScope(t)
	stateHash := projectVerificationPairSHA([]byte("isolated synthetic state"))
	if err := projectVerificationPairCheckNewLaunch(ctx, scope, hash, stateHash, "first-launch"); err != nil {
		t.Fatal(err)
	}
	root := projectVerificationPairArtifactRoot(scope, hash)
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := projectVerificationPairCheckNewLaunch(ctx, scope, hash, stateHash, "first-launch"); !errors.Is(err, ErrTaskUnverified) {
		t.Fatalf("missing index with retained artifact root must block: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(filepath.Dir(scope.databasePath(hash)), "project-verification-pair.db")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("failed lookup recreated index")
	}
	if info, err := os.Lstat(root); err != nil || !info.IsDir() {
		t.Fatal("retained artifact root changed")
	}
}

// TestProjectVerificationPairResultShapeFailsClosed 仅测试静态回执形状，不声称实际执行。
func TestProjectVerificationPairResultShapeFailsClosed(t *testing.T) {
	args, err := canonicaljson.Marshal(contract.ExecArguments{Argv: []string{"/usr/bin/grep", "x", "file.txt"}, CWD: ".", TimeoutMS: 1000, MaxOutputBytes: 1024})
	if err != nil {
		t.Fatal(err)
	}
	plan := workflow.ProjectVerificationPairPlanV1{Commands: []contract.VerificationCommandSpec{{ID: "a", Arguments: args}},
		Program:  workflow.ProjectVerificationPairProgramV1{ImageID: projectVerificationPairSHA([]byte("image")), DockerDaemonID: "synthetic-daemon"},
		Baseline: workflow.ProjectedPlanBaseline{Observation: projectVerificationPairSHA([]byte("visible"))}}
	output := []byte("synthetic output")
	r := tools.ProjectedProgramPairCommandReceiptV1{ID: "a", CommandIndex: 0, ImageID: plan.Program.ImageID, DaemonID: plan.Program.DockerDaemonID,
		ArgumentsSHA256: projectVerificationPairSHA(args), ContainerID: projectVerificationPairSHA([]byte("container"))[7:], Outcome: "completed", Started: true, Terminal: true, ContainerRemoved: true, RuntimeVerified: true, MountVerified: true,
		BeforeObservation: plan.Baseline.Observation, AfterObservation: plan.Baseline.Observation, OutputSHA256: projectVerificationPairSHA(output), OutputBytes: int64(len(output))}
	if !projectVerificationPairReceiptKnown(plan, 0, projectVerificationPairObserved{receipt: r, output: output}) {
		t.Fatal("synthetic known receipt shape rejected")
	}
	for _, mutate := range []func(*tools.ProjectedProgramPairCommandReceiptV1){
		func(x *tools.ProjectedProgramPairCommandReceiptV1) { x.ContainerRemoved = false },
		func(x *tools.ProjectedProgramPairCommandReceiptV1) { x.OutputCapped = true },
		func(x *tools.ProjectedProgramPairCommandReceiptV1) { x.RuntimeVerified = false },
		func(x *tools.ProjectedProgramPairCommandReceiptV1) { x.MountVerified = false },
		func(x *tools.ProjectedProgramPairCommandReceiptV1) { x.Outcome = "unknown" },
		func(x *tools.ProjectedProgramPairCommandReceiptV1) { x.CommandIndex = 1 },
		func(x *tools.ProjectedProgramPairCommandReceiptV1) {
			x.OutputSHA256 = projectVerificationPairSHA([]byte("unrelated"))
		},
	} {
		bad := r
		mutate(&bad)
		if projectVerificationPairReceiptKnown(plan, 0, projectVerificationPairObserved{receipt: bad, output: output}) {
			t.Fatal("unconfirmed synthetic shape accepted")
		}
	}
	r.Outcome = "failed"
	r.ExitCode = 1
	if !projectVerificationPairReceiptKnown(plan, 0, projectVerificationPairObserved{receipt: r, output: output}) {
		t.Fatal("known failed exit must remain an actual result, not a passed check")
	}
}

// TestProjectVerificationPairArtifactExactOutput 验证完整输出制品，拒绝改变摘要的脱敏和错误引用。
func TestProjectVerificationPairArtifactExactOutput(t *testing.T) {
	scope, hash := projectVerificationPairTestScope(t)
	secretLike := []byte("Authorization: Bearer abcdefghijklmnop")
	if bytes.Equal(contract.Redact(secretLike), secretLike) {
		t.Fatal("redaction fixture is not sensitive")
	}
	if _, err := putProjectVerificationPairArtifact(scope, hash, secretLike, "application/octet-stream"); err == nil {
		t.Fatal("sensitive body persisted")
	}
	if _, err := os.Lstat(projectVerificationPairArtifactRoot(scope, hash)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("redaction rejection created artifacts")
	}
	for _, content := range [][]byte{[]byte("complete bounded output"), {}} {
		ref, err := putProjectVerificationPairArtifact(scope, hash, content, "application/octet-stream")
		if err != nil || ref.SHA256 != projectVerificationPairSHA(content) || ref.Bytes != int64(len(content)) || ref.TruncatedPreview != "" {
			t.Fatalf("exact artifact %v", err)
		}
		got, err := readProjectVerificationPairArtifact(scope, hash, ref, projectVerificationPairArtifactLimit)
		if err != nil || !bytes.Equal(got, content) {
			t.Fatal("exact readback")
		}
		ref.Bytes++
		if _, err := readProjectVerificationPairArtifact(scope, hash, ref, projectVerificationPairArtifactLimit); err == nil {
			t.Fatal("wrong output size accepted")
		}
	}
}

// TestProjectVerificationPairFileSelectionUsesFullInventorySubset 只测试库存选择，不虚构真实工作区或执行事实。
func TestProjectVerificationPairFileSelectionUsesFullInventorySubset(t *testing.T) {
	inventory := make([]tools.ProjectedProgramPairFileV1, 80)
	allPaths := make([]string, len(inventory))
	for i := range inventory {
		name := fmt.Sprintf("file%03d.txt", i)
		inventory[i] = tools.ProjectedProgramPairFileV1{Path: name, SHA256: projectVerificationPairSHA([]byte(name)), Bytes: int64(i), Mode: "100644"}
		allPaths[i] = name
	}
	selected := []string{"file000.txt", "file079.txt"}
	pins, err := projectVerificationPairSelectFilePins(inventory, selected)
	if err != nil || len(pins) != 2 || pins[0].Path != selected[0] || pins[1].Path != selected[1] || pins[1].SHA256 != inventory[79].SHA256 || pins[1].Bytes != 79 {
		t.Fatalf("valid selected subset from >64 inventory: %v", err)
	}
	for _, bad := range [][]string{nil, allPaths, {"file079.txt", "file000.txt"}, {"file000.txt", "file000.txt"},
		{"FILE000.txt", "file000.txt"}, {"missing.txt"}, {"../file000.txt"}, {"./file000.txt"}, {"file000.txt/"}, {"file000.txt", "path:bad"}} {
		if _, err := projectVerificationPairSelectFilePins(inventory, bad); err == nil {
			t.Fatalf("invalid selection accepted: %v", bad)
		}
	}
}

// TestProjectVerificationPairCriterionIsExplicit 防止两条不同标准各含一项检查却被当作可复核双检查。
func TestProjectVerificationPairCriterionIsExplicit(t *testing.T) {
	commands := []contract.VerificationCommandSpec{{ID: "check-a"}, {ID: "check-b"}}
	acceptance := contract.AcceptanceContract{Criteria: []contract.AcceptanceCriterion{
		{ID: "split-a", Checks: []string{"check-a"}},
		{ID: "split-b", Checks: []string{"check-b"}},
		{ID: "both", Checks: []string{"check-b", "check-a"}},
	}}
	if err := projectVerificationPairCriterion(acceptance, "both", commands); err != nil {
		t.Fatal("exact explicit two-check set rejected")
	}
	for _, id := range []string{"", "split-a", "split-b", "missing"} {
		if err := projectVerificationPairCriterion(acceptance, id, commands); err == nil {
			t.Fatalf("wrong criterion accepted: %s", id)
		}
	}
	acceptance.Criteria = acceptance.Criteria[:2]
	if err := projectVerificationPairCriterion(acceptance, "both", commands); err == nil {
		t.Fatal("across split criteria incorrectly accepted")
	}
}
