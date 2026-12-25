//go:build darwin || linux

// [INPUT]: 独立合成已结算及未知回执与私有临时查询库。
// [OUTPUT]: 旧领取、不同标识竞争、制品缺口及容量的拒绝回归。
// [POS]: 不创建真实任务、Provider、程序或 Host；合成回执不证明 Docker 实测。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/cairn/internal/capabilities/workflow/storage/sqlite"
)

func TestProjectVerificationPairReservationSnapshotV1(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name    string
		mutate  func(*pairReviewTestFixture)
		launch  string
		allowed bool
	}{
		{"fully verified prior pair", nil, "launch_new", true},
		{"same launch never reused", nil, "launch_review", false},
		{"claim only blocks another launch", func(f *pairReviewTestFixture) { delete(f.records, "result:"+f.plan.LaunchID) }, "launch_new", false},
		{"orphan terminal", func(f *pairReviewTestFixture) { delete(f.records, "start:"+f.plan.LaunchID) }, "launch_new", false},
		{"unknown record", func(f *pairReviewTestFixture) { f.records["other:unexpected"] = f.records["start:"+f.plan.LaunchID] }, "launch_new", false},
		{"foreign claim key", func(f *pairReviewTestFixture) { f.records["start:unrelated"] = f.records["start:"+f.plan.LaunchID] }, "launch_new", false},
		{"revoked terminal", func(f *pairReviewTestFixture) {
			key := "result:" + f.plan.LaunchID
			row := f.records[key]
			at := row.ConfirmedAt.Add(time.Second)
			row.RevokedAt = &at
			f.records[key] = row
		}, "launch_new", false},
		{"changed claim digest", func(f *pairReviewTestFixture) {
			key := "start:" + f.plan.LaunchID
			row := f.records[key]
			row.Digest = pairReviewTestPin("9")
			f.records[key] = row
		}, "launch_new", false},
		{"missing original plan", func(f *pairReviewTestFixture) { delete(f.reader, f.claim.PlanRef.SHA256) }, "launch_new", false},
		{"missing original result", func(f *pairReviewTestFixture) { delete(f.reader, f.terminal.ResultRefs[1].SHA256) }, "launch_new", false},
		{"missing original output", func(f *pairReviewTestFixture) { delete(f.reader, f.results[0].OutputRef.SHA256) }, "launch_new", false},
		{"mismatched historical state", func(f *pairReviewTestFixture) { f.plan.StateScopeHash = pairReviewTestPin("9") }, "launch_new", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newPairReviewTestFixture(t)
			if tc.mutate != nil {
				tc.mutate(&f)
			}
			err := validateProjectVerificationPairReservationSnapshotV1(ctx, f.reader, f.plan.WorkspaceHash, f.plan.StateScopeHash, tc.launch, f.records)
			if (err == nil) != tc.allowed {
				t.Fatalf("unexpected reservation outcome: allowed=%v err=%v", tc.allowed, err)
			}
		})
	}
	t.Run("confirmed business failure still settled", func(t *testing.T) {
		f := newPairReviewTestFixture(t)
		f.results[0].Receipt.Outcome = "failed"
		f.results[0].Receipt.ExitCode = 1
		f.rerecordResult(t, 0)
		if err := validateProjectVerificationPairReservationSnapshotV1(ctx, f.reader, f.plan.WorkspaceHash, f.plan.StateScopeHash, "launch_new", f.records); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("cleanup not confirmed even with rehashed terminal", func(t *testing.T) {
		f := newPairReviewTestFixture(t)
		f.terminal.CleanupConfirmed = false
		f.records["result:"+f.plan.LaunchID] = pairReviewTestRecord(t, projectVerificationPairReviewTerminalDomain, f.terminal, f.claim.StartedAt)
		if err := validateProjectVerificationPairReservationSnapshotV1(ctx, f.reader, f.plan.WorkspaceHash, f.plan.StateScopeHash, "launch_new", f.records); err == nil {
			t.Fatal("unconfirmed cleanup cleared reservation")
		}
	})
}

func TestProjectVerificationPairReservationPrivateStoreV1(t *testing.T) {
	ctx := context.Background()
	f := newPairReviewTestFixture(t)
	state, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	scope := TaskScope{StateDir: state}
	hash, stateHash := f.plan.WorkspaceHash, f.plan.StateScopeHash
	if err := os.MkdirAll(filepath.Dir(scope.databasePath(hash)), 0700); err != nil {
		t.Fatal(err)
	}
	store, err := openProjectVerificationPairStore(ctx, scope, hash, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	// Empty private store is not a source of execution authority, but has no unresolved reservation.
	if err := projectVerificationPairReservationsAvailable(ctx, store, scope, hash, stateHash, "launch_new"); err != nil {
		t.Fatal(err)
	}
	// An existing directory or symlink is not proof of a fresh empty history.
	root := projectVerificationPairArtifactRoot(scope, hash)
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := projectVerificationPairReservationsAvailable(ctx, store, scope, hash, stateHash, "launch_new"); !errors.Is(err, ErrStateCorrupt) {
		t.Fatalf("empty artifact root not rejected: %v", err)
	}
	if err := os.Remove(root); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(state, "absent_synthetic_target"), root); err != nil {
		t.Fatal(err)
	}
	if err := projectVerificationPairReservationsAvailable(ctx, store, scope, hash, stateHash, "launch_new"); !errors.Is(err, ErrStateCorrupt) {
		t.Fatalf("dangling artifact root not rejected: %v", err)
	}
	if err := os.Remove(root); err != nil {
		t.Fatal(err)
	}
	// Persist only the prior test's synthetic artifacts into their exact private content-addressed locations.
	for digest, raw := range f.reader {
		media := "application/json"
		if digest == f.results[0].OutputRef.SHA256 || digest == f.results[1].OutputRef.SHA256 {
			media = "application/octet-stream"
		}
		ref, err := putProjectVerificationPairArtifact(scope, hash, raw, media)
		if err != nil || ref.SHA256 != digest {
			t.Fatalf("synthetic artifact: %v", err)
		}
	}
	// Actual synthetic retained artifact files with no start or result must also deny a new launch.
	if err := projectVerificationPairReservationsAvailable(ctx, store, scope, hash, stateHash, "launch_new"); !errors.Is(err, ErrStateCorrupt) {
		t.Fatalf("retained artifacts with empty history not rejected: %v", err)
	}
	if err := store.InsertOnce(ctx, "start:"+f.plan.LaunchID, f.records["start:"+f.plan.LaunchID]); err != nil {
		t.Fatal(err)
	}
	if err := projectVerificationPairReservationsAvailable(ctx, store, scope, hash, stateHash, "launch_new"); err == nil {
		t.Fatal("unresolved old launch accepted a new launch ID")
	}
	if err := store.InsertOnce(ctx, "result:"+f.plan.LaunchID, f.records["result:"+f.plan.LaunchID]); err != nil {
		t.Fatal(err)
	}
	if err := projectVerificationPairReservationsAvailable(ctx, store, scope, hash, stateHash, "launch_new"); err != nil {
		t.Fatal(err)
	}
	if err := projectVerificationPairReservationsAvailable(ctx, store, scope, hash, stateHash, f.plan.LaunchID); err == nil {
		t.Fatal("terminal launch reused")
	}
	// An orphan row anywhere in the private store denies even a different requested task/launch.
	orphan := workflowsqlite.ScheduleContinuationRecord{Body: []byte("{}"), Digest: pairReviewTestPin("a"), ConfirmedAt: f.claim.StartedAt}
	if err := store.InsertOnce(ctx, "result:other", orphan); err != nil {
		t.Fatal(err)
	}
	if err := projectVerificationPairReservationsAvailable(ctx, store, scope, hash, stateHash, "launch_new"); err == nil {
		t.Fatal("orphan history was ignored")
	}
}

// pairReservationTestSecondLaunchV1 constructs a second fully rehashed synthetic historical launch,
// preserving the identical output bytes. It is declaration evidence only, not an actual container.
func pairReservationTestSecondLaunchV1(t *testing.T, duplicate bool) pairReviewTestFixture {
	t.Helper()
	f := newPairReviewTestFixtureMode(t, workflow.ProjectVerificationPairLocalModeV1)
	f.plan.LaunchID = "launch_second"
	raw, err := workflow.EncodeProjectVerificationPairPlanV1(f.plan)
	if err != nil {
		t.Fatal(err)
	}
	digest, err := f.plan.Digest()
	if err != nil {
		t.Fatal(err)
	}
	f.claim.LaunchID, f.claim.PlanDigest = f.plan.LaunchID, digest
	f.claim.PlanRef = pairReviewTestRawArtifact(f.reader, raw, "application/json")
	f.claim.ReviewDigest, err = projectVerificationPairReviewDigest(ProjectVerificationPairPreview{
		Version: 1, Plan: f.plan, Anchor: f.claim.Anchor, Definition: f.claim.Definition,
		PlanDigest: digest, Approvals: f.claim.Approvals, ReviewOnly: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	start := pairReviewTestRecord(t, projectVerificationPairReviewClaimDomain, f.claim, f.claim.StartedAt)
	f.records = map[string]workflowsqlite.ScheduleContinuationRecord{"start:" + f.plan.LaunchID: start}
	f.terminal.LaunchID, f.terminal.PlanDigest, f.terminal.ClaimDigest = f.plan.LaunchID, digest, start.Digest
	f.terminal.ClaimRef = pairReviewTestArtifact(t, f.reader, f.claim)
	for i := range f.results {
		r := &f.results[i]
		r.LaunchID, r.PlanDigest, r.ClaimDigest = f.plan.LaunchID, digest, start.Digest
		r.Receipt.ContainerID = strings.Repeat(string('a'+rune(i)), 64)
		if duplicate && i == 0 {
			r.Receipt.ContainerID = strings.Repeat("7", 64)
		}
		f.rerecordResult(t, i)
	}
	f.request = ProjectVerificationPairReviewRequest{LaunchID: f.plan.LaunchID, ExpectedPlanDigest: digest, CriterionID: f.plan.CriterionID}
	if _, err := f.evidence(); err != nil {
		t.Fatalf("independent synthetic historical evidence is invalid: %v", err)
	}
	return f
}

func TestProjectVerificationPairReservationCrossLaunchContainerV1(t *testing.T) {
	for _, duplicate := range []bool{false, true} {
		t.Run(fmt.Sprintf("duplicate=%v", duplicate), func(t *testing.T) {
			first := newPairReviewTestFixture(t)
			if _, err := first.evidence(); err != nil {
				t.Fatal(err)
			}
			second := pairReservationTestSecondLaunchV1(t, duplicate)
			if first.results[0].OutputRef != second.results[0].OutputRef {
				t.Fatal("identical allowed output evidence expected")
			}
			for k, v := range second.reader {
				first.reader[k] = v
			}
			for k, v := range second.records {
				first.records[k] = v
			}
			err := validateProjectVerificationPairReservationSnapshotV1(context.Background(), first.reader, first.plan.WorkspaceHash, first.plan.StateScopeHash, "launch_new", first.records)
			if duplicate && !errors.Is(err, ErrStateCorrupt) {
				t.Fatalf("cross-launch container reuse not rejected: %v", err)
			}
			if !duplicate && err != nil {
				t.Fatalf("distinct historical containers with shared content denied: %v", err)
			}
		})
	}
}

func TestProjectVerificationPairReservationReservesTwoRowsV1(t *testing.T) {
	for _, n := range []int{workflowsqlite.ProjectVerificationPairReservationRecordLimit - 2, workflowsqlite.ProjectVerificationPairReservationRecordLimit - 1, workflowsqlite.ProjectVerificationPairReservationRecordLimit} {
		t.Run(fmt.Sprintf("rows=%d", n), func(t *testing.T) {
			// Intentionally invalid rows are not historical evidence. At the exact capacity
			// boundary, the separate capacity check must fire before interpreting any row.
			recs := make(map[string]workflowsqlite.ScheduleContinuationRecord, n)
			for i := 0; i < n; i++ {
				recs[fmt.Sprintf("invalid:%d", i)] = workflowsqlite.ScheduleContinuationRecord{}
			}
			err := validateProjectVerificationPairReservationSnapshotV1(context.Background(), pairReviewTestReader{}, pairReviewTestPin("a"), pairReviewTestPin("b"), "launch_new", recs)
			if n > workflowsqlite.ProjectVerificationPairReservationRecordLimit-2 {
				if !errors.Is(err, ErrTaskConflict) {
					t.Fatalf("two-row reserve not enforced: %v", err)
				}
			} else if !errors.Is(err, ErrStateCorrupt) {
				t.Fatalf("remaining capacity must still validate all history: %v", err)
			}
		})
	}
}
