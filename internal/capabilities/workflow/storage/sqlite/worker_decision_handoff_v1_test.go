//go:build darwin || linux

// [INPUT]: 独立私有临时 SQLite 和仅用于持久化合同的合成来源声明。
// [OUTPUT]: 真实追加/冷读、精确 CAS、坏库及提交 ACK 丢失拒绝回归。
// [POS]: 无实际 Run、Provider、消费、派发或任务完成。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package sqlite

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
)

// workerDecisionHandoffSQLiteFixtureV1 只是合法的领域形状，不能充当实际 Run 证明。
func workerDecisionHandoffSQLiteFixtureV1(t *testing.T) workflow.WorkerDecisionHandoffSourceV1 {
	t.Helper()
	pin := func(c string) string { return "sha256:" + strings.Repeat(c, 64) }
	bare := func(c string) string { return strings.Repeat(c, 64) }
	id, err := workflow.TaskParallelWorkflowIDV2(pin("1"), pin("2"), pin("3"), 4)
	if err != nil {
		t.Fatal(err)
	}
	return workflow.WorkerDecisionHandoffSourceV1{
		WorkspaceHash: pin("4"), StateScopeHash: pin("5"), TaskID: "task_fixture", TaskRevision: 3, WorkflowID: id,
		GoalID: "task_goal", GoalRevision: 1, GoalSequenceDigest: pin("6"), ReviewedPlanDigest: pin("1"), AcceptanceDigest: pin("7"), BaseConfigFingerprint: pin("3"),
		Definition: workflow.DefinitionRef{ID: workflow.DefinitionID(workflow.TaskParallelPlanDefinitionPrefix + "task_fixture"), Revision: 1, Artifact: contract.Ref{SHA256: pin("2"), Bytes: 150, MediaType: "application/json"}},
		HostLaunch: workflow.HostLaunchRecordV1{LaunchSHA256: pin("8"), PreparedRevision: 2}, AuthorizedRevision: 1, TotalModelRequests: 4,
		SourceHead: workflow.WorkerDecisionHandoffHeadV1{Sequence: 6, Hash: bare("9")}, RootObservation: pin("a"),
		StepID: "research-a", Attempt: 1, RunID: domain.RunID("run_fixture"), CreationEventID: "event_fixture", SessionID: "session_fixture", ConfigFingerprint: pin("b"), ClaimEventHash: bare("c"),
		CreationAnchor: workflow.RunAnchor{Sequence: 1, EventHash: bare("d")}, TerminalAnchor: workflow.RunAnchor{Sequence: 9, EventHash: bare("e")},
		Output: contract.Ref{SHA256: pin("f"), Bytes: 100, MediaType: "application/json"}, RecipientStepID: "worker", RecipientAttempt: 1,
		QuestionSHA256: fmt.Sprintf("sha256:%x", sha256.Sum256([]byte("Which fixture?"))), QuestionBytes: int64(len("Which fixture?")),
	}
}

func workerDecisionHandoffSQLitePathV1(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, "handoff.db")
}

func workerDecisionHandoffSQLiteDraftsV1(src workflow.WorkerDecisionHandoffSourceV1) []workflow.WorkerDecisionHandoffDraftV1 {
	at := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	return []workflow.WorkerDecisionHandoffDraftV1{
		{Source: src, Kind: workflow.WorkerDecisionHandoffQuestionKindV1, Question: "Which fixture?", OccurredAt: at},
		{Source: src, Kind: workflow.WorkerDecisionHandoffProposalKindV1, Proposal: &workflow.WorkerDecisionHandoffProposalV1{Text: "Alpha", Rationale: "First proposal"}, OccurredAt: at.Add(time.Second)},
		{Source: src, Kind: workflow.WorkerDecisionHandoffSupersessionKindV1, Proposal: &workflow.WorkerDecisionHandoffProposalV1{Text: "Beta", Rationale: "Revised proposal"}, OccurredAt: at.Add(2 * time.Second)},
	}
}

func workerDecisionHandoffSQLiteCreateV1(t *testing.T) (string, *WorkerDecisionHandoffStoreV1, workflow.WorkerDecisionHandoffSourceV1) {
	t.Helper()
	path := workerDecisionHandoffSQLitePathV1(t)
	src := workerDecisionHandoffSQLiteFixtureV1(t)
	s, err := CreateWorkerDecisionHandoffStoreV1(context.Background(), path, src)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return path, s, src
}

func workerDecisionHandoffSQLiteBytesV1(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func workerDecisionHandoffSQLiteUnchangedV1(t *testing.T, path string, before []byte) {
	t.Helper()
	if !bytes.Equal(before, workerDecisionHandoffSQLiteBytesV1(t, path)) {
		t.Fatal("rejected/read-only call rewrote SQLite")
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if _, err := os.Lstat(path + suffix); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("unexpected sidecar %s: %v", suffix, err)
		}
	}
}

func TestWorkerDecisionHandoffSQLiteExactCASV1(t *testing.T) {
	ctx := context.Background()
	path, s, src := workerDecisionHandoffSQLiteCreateV1(t)
	genesis := workflow.WorkerDecisionHandoffHeadV1{Hash: workflow.GenesisHash}
	current := genesis
	drafts := workerDecisionHandoffSQLiteDraftsV1(src)
	var pinned []workflow.WorkerDecisionHandoffEventV1
	for i, draft := range drafts {
		if i == 2 {
			draft.Supersedes = current.Hash
		}
		before := workerDecisionHandoffSQLiteBytesV1(t, path)
		// 外来但形状合法的同类绑定、错误链头、旧接收尝试和错误数据均在写前拒绝。
		foreign := draft
		foreign.Source.HostLaunch.LaunchSHA256 = "sha256:" + strings.Repeat("1", 64)
		if _, err := s.AppendWorkerDecisionHandoffV1(ctx, current, foreign); !errors.Is(err, workflow.ErrConflict) {
			t.Fatalf("foreign: %v", err)
		}
		foreign = draft
		foreign.Source.RecipientAttempt = 2
		if _, err := s.AppendWorkerDecisionHandoffV1(ctx, current, foreign); err == nil {
			t.Fatal("attempt accepted")
		}
		if _, err := s.AppendWorkerDecisionHandoffV1(ctx, workflow.WorkerDecisionHandoffHeadV1{Sequence: current.Sequence, Hash: strings.Repeat("1", 64)}, draft); !errors.Is(err, workflow.ErrConflict) {
			t.Fatalf("head: %v", err)
		}
		bad := draft
		switch i {
		case 0:
			bad.Question = "Wrong"
		case 1:
			bad.OccurredAt = drafts[0].OccurredAt
		case 2:
			bad.Supersedes = pinned[0].EventHash
		}
		if _, err := s.AppendWorkerDecisionHandoffV1(ctx, current, bad); err == nil {
			t.Fatal("invalid draft accepted")
		}
		workerDecisionHandoffSQLiteUnchangedV1(t, path, before)
		out, err := s.AppendWorkerDecisionHandoffV1(ctx, current, draft)
		if err != nil || !out.Confirmed || out.Attempted.PreviousHash != current.Hash || out.ReadbackHead.Sequence != uint64(i+1) || out.ReadbackHead.Hash != out.Attempted.EventHash {
			t.Fatalf("append %d: %v", i, err)
		}
		pinned = append(pinned, out.Attempted)
		stale := current
		current = out.ReadbackHead
		before = workerDecisionHandoffSQLiteBytesV1(t, path)
		if _, err := s.AppendWorkerDecisionHandoffV1(ctx, stale, draft); !errors.Is(err, workflow.ErrConflict) {
			t.Fatalf("stale replay: %v", err)
		}
		cold, err := OpenWorkerDecisionHandoffStoreV1(ctx, path, true)
		if err != nil {
			t.Fatal(err)
		}
		v, err := cold.ReadWorkerDecisionHandoffV1(ctx, src)
		if err != nil || v.Snapshot.Head != current || !reflect.DeepEqual(v.Events, pinned) {
			t.Fatalf("cold mismatch: %v", err)
		}
		if _, err := cold.AppendWorkerDecisionHandoffV1(ctx, current, draft); !errors.Is(err, workflow.ErrConflict) {
			t.Fatalf("readonly append: %v", err)
		}
		if err := cold.Close(); err != nil {
			t.Fatal(err)
		}
		workerDecisionHandoffSQLiteUnchangedV1(t, path, before)
	}
	before := workerDecisionHandoffSQLiteBytesV1(t, path)
	v, err := s.ReadWorkerDecisionHandoffV1(ctx, src)
	if err != nil || len(v.Events) != 3 || v.Snapshot.Proposal.Draft.Proposal.Text != "Alpha" || v.Snapshot.Supersession.Draft.Proposal.Text != "Beta" || v.Snapshot.Supersession.Draft.Supersedes != pinned[1].EventHash {
		t.Fatalf("original D1 missing: %v", err)
	}
	if _, err := s.AppendWorkerDecisionHandoffV1(ctx, current, drafts[2]); !errors.Is(err, workflow.ErrConflict) {
		t.Fatalf("fourth event: %v", err)
	}
	if _, err := CreateWorkerDecisionHandoffStoreV1(ctx, path, src); err == nil {
		t.Fatal("existing DB re-created")
	}
	workerDecisionHandoffSQLiteUnchangedV1(t, path, before)
}

func TestWorkerDecisionHandoffSQLiteCommitUnknownV1(t *testing.T) {
	ctx := context.Background()
	if os.Getenv("CAIRN_HANDOFF_SQLITE_TEST_CHILD") == "cold-only" {
		path := os.Getenv("CAIRN_HANDOFF_SQLITE_TEST_PATH")
		s, err := OpenWorkerDecisionHandoffStoreV1(ctx, path, true)
		if err != nil {
			t.Fatal(err)
		}
		v, err := s.ReadWorkerDecisionHandoffV1(ctx, workerDecisionHandoffSQLiteFixtureV1(t))
		if err != nil || len(v.Events) != 1 || v.Snapshot.Head.Hash != os.Getenv("CAIRN_HANDOFF_SQLITE_TEST_HASH") {
			t.Fatalf("cold subprocess: %v", err)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		fmt.Printf("COLD_FACT:%d:%s\n", os.Getpid(), v.Snapshot.Head.Hash)
		return
	}
	path, s, src := workerDecisionHandoffSQLiteCreateV1(t)
	genesis := workflow.WorkerDecisionHandoffHeadV1{Hash: workflow.GenesisHash}
	q := workerDecisionHandoffSQLiteDraftsV1(src)[0]
	injected := errors.New("test-only acknowledgement loss after commit")
	out, err := s.appendWorkerDecisionHandoffV1(ctx, genesis, q, func() error { return injected })
	if !errors.Is(err, ErrWorkerDecisionHandoffCommitUnconfirmedV1) || !errors.Is(err, injected) || out.Confirmed || out.Attempted.Sequence != 1 || out.ReadbackHead != (workflow.WorkerDecisionHandoffHeadV1{}) {
		t.Fatalf("wrong unknown receipt: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	before := workerDecisionHandoffSQLiteBytesV1(t, path)
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	childCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(childCtx, executable, "-test.run=^TestWorkerDecisionHandoffSQLiteCommitUnknownV1$", "-test.v")
	cmd.Env = []string{"HOME=" + filepath.Dir(path), "TMPDIR=" + filepath.Dir(path), "PATH=/usr/bin:/bin", "CAIRN_HANDOFF_SQLITE_TEST_CHILD=cold-only", "CAIRN_HANDOFF_SQLITE_TEST_PATH=" + path, "CAIRN_HANDOFF_SQLITE_TEST_HASH=" + out.Attempted.EventHash}
	log, err := cmd.CombinedOutput()
	if err != nil || cmd.ProcessState == nil || cmd.ProcessState.Pid() == os.Getpid() || !strings.Contains(string(log), fmt.Sprintf("COLD_FACT:%d:%s", cmd.ProcessState.Pid(), out.Attempted.EventHash)) {
		t.Fatalf("separate cold process: %v %s", err, log)
	}
	t.Logf("committed unconfirmed head cold-verified by distinct pid %d, not replayed", cmd.ProcessState.Pid())
	rw, err := OpenWorkerDecisionHandoffStoreV1(ctx, path, false)
	if err != nil {
		t.Fatal(err)
	}
	defer rw.Close()
	if _, err := rw.AppendWorkerDecisionHandoffV1(ctx, genesis, q); !errors.Is(err, workflow.ErrConflict) {
		t.Fatalf("old attempt became available: %v", err)
	}
	workerDecisionHandoffSQLiteUnchangedV1(t, path, before)
}

func TestWorkerDecisionHandoffSQLiteConcurrentCASV1(t *testing.T) {
	ctx := context.Background()
	path, a, src := workerDecisionHandoffSQLiteCreateV1(t)
	b, err := OpenWorkerDecisionHandoffStoreV1(ctx, path, false)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	q := workerDecisionHandoffSQLiteDraftsV1(src)[0]
	genesis := workflow.WorkerDecisionHandoffHeadV1{Hash: workflow.GenesisHash}
	ready := make(chan struct{})
	type result struct {
		receipt WorkerDecisionHandoffAppendReceiptV1
		err     error
	}
	results := make(chan result, 2)
	var wg sync.WaitGroup
	for _, s := range []*WorkerDecisionHandoffStoreV1{a, b} {
		wg.Add(1)
		go func(s *WorkerDecisionHandoffStoreV1) {
			defer wg.Done()
			<-ready
			out, err := s.AppendWorkerDecisionHandoffV1(ctx, genesis, q)
			results <- result{out, err}
		}(s)
	}
	close(ready)
	wg.Wait()
	close(results)
	confirmed := 0
	var hash string
	for row := range results {
		if row.err == nil && row.receipt.Confirmed {
			confirmed++
			hash = row.receipt.Attempted.EventHash
		}
		if row.err == nil && !row.receipt.Confirmed {
			t.Fatal("unconfirmed nil error")
		}
	}
	v, err := a.ReadWorkerDecisionHandoffV1(ctx, src)
	if err != nil || confirmed != 1 || len(v.Events) != 1 || v.Snapshot.Head.Hash != hash {
		t.Fatalf("concurrent CAS: %d %v", confirmed, err)
	}
}

func TestWorkerDecisionHandoffSQLitePrivateAndForeignV1(t *testing.T) {
	ctx := context.Background()
	src := workerDecisionHandoffSQLiteFixtureV1(t)
	path := workerDecisionHandoffSQLitePathV1(t)
	if _, err := OpenWorkerDecisionHandoffStoreV1(ctx, path, true); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing read: %v", err)
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("cold read created DB")
	}
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := CreateWorkerDecisionHandoffStoreV1(ctx, path, src); err == nil {
		t.Fatal("empty existing file initialized")
	}
	if _, err := OpenWorkerDecisionHandoffStoreV1(ctx, path, false); err == nil {
		t.Fatal("empty existing file opened")
	}
	if b := workerDecisionHandoffSQLiteBytesV1(t, path); len(b) != 0 {
		t.Fatal("old empty file changed")
	}
	path, s, src := workerDecisionHandoffSQLiteCreateV1(t)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	before := workerDecisionHandoffSQLiteBytesV1(t, path)
	symlink := path + ".link"
	if err := os.Symlink(path, symlink); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenWorkerDecisionHandoffStoreV1(ctx, symlink, true); err == nil {
		t.Fatal("symlink opened")
	}
	hardlink := path + ".hard"
	if err := os.Link(path, hardlink); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenWorkerDecisionHandoffStoreV1(ctx, path, true); err == nil {
		t.Fatal("multiply linked file opened")
	}
	if err := os.Remove(hardlink); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenWorkerDecisionHandoffStoreV1(ctx, path, true); err == nil {
		t.Fatal("insecure file opened")
	}
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if err := os.WriteFile(path+suffix, []byte("unknown"), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := OpenWorkerDecisionHandoffStoreV1(ctx, path, false); err == nil {
			t.Fatal("unknown sidecar accepted")
		}
		if !bytes.Equal(workerDecisionHandoffSQLiteBytesV1(t, path+suffix), []byte("unknown")) {
			t.Fatal("unknown sidecar modified")
		}
		if err := os.Remove(path + suffix); err != nil {
			t.Fatal(err)
		}
	}
	workerDecisionHandoffSQLiteUnchangedV1(t, path, before)
	foreign := workerDecisionHandoffSQLitePathV1(t)
	f, err := os.OpenFile(foreign, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	old, err := OpenScheduleContinuationStore(ctx, foreign, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	prior := workerDecisionHandoffSQLiteBytesV1(t, foreign)
	if _, err := OpenWorkerDecisionHandoffStoreV1(ctx, foreign, false); err == nil {
		t.Fatal("old schema opened")
	}
	if _, err := CreateWorkerDecisionHandoffStoreV1(ctx, foreign, src); err == nil {
		t.Fatal("old schema overwritten")
	}
	workerDecisionHandoffSQLiteUnchangedV1(t, foreign, prior)
}

func TestWorkerDecisionHandoffSQLiteCorruptionV1(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct{ name, sql string }{
		{"scope_digest", "UPDATE worker_decision_handoff_scope SET digest='sha256:'||replace(hex(zeroblob(32)),'0','1')"},
		{"scope_text", "UPDATE worker_decision_handoff_scope SET body=CAST(body AS TEXT)"},
		{"event_text", "UPDATE worker_decision_handoff_events SET body=CAST(body AS TEXT)"},
		{"event_index", "UPDATE worker_decision_handoff_events SET event_hash=replace(hex(zeroblob(32)),'0','1')"},
		{"event_noncanonical", "UPDATE worker_decision_handoff_events SET body=CAST(' '||body AS BLOB)"},
		{"schema_extra", "CREATE TABLE foreign_history(body BLOB)"},
		{"schema_version", "PRAGMA user_version=99"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path, s, src := workerDecisionHandoffSQLiteCreateV1(t)
			genesis := workflow.WorkerDecisionHandoffHeadV1{Hash: workflow.GenesisHash}
			if _, err := s.AppendWorkerDecisionHandoffV1(ctx, genesis, workerDecisionHandoffSQLiteDraftsV1(src)[0]); err != nil {
				t.Fatal(err)
			}
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			db, err := sql.Open("sqlite", sqliteDSN(path, "mode=rw"))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(tc.sql); err != nil {
				t.Fatal(err)
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			before := workerDecisionHandoffSQLiteBytesV1(t, path)
			if _, err := OpenWorkerDecisionHandoffStoreV1(ctx, path, true); err == nil {
				t.Fatal("corrupt scope/chain accepted")
			}
			if _, err := OpenWorkerDecisionHandoffStoreV1(ctx, path, false); err == nil {
				t.Fatal("corrupt scope eligible for append")
			}
			workerDecisionHandoffSQLiteUnchangedV1(t, path, before)
		})
	}
}

func TestWorkerDecisionHandoffSQLiteCancellationV1(t *testing.T) {
	path, s, src := workerDecisionHandoffSQLiteCreateV1(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	before := workerDecisionHandoffSQLiteBytesV1(t, path)
	if _, err := s.ReadWorkerDecisionHandoffV1(ctx, src); err == nil {
		t.Fatal("cancelled read confirmed")
	}
	if out, err := s.AppendWorkerDecisionHandoffV1(ctx, workflow.WorkerDecisionHandoffHeadV1{Hash: workflow.GenesisHash}, workerDecisionHandoffSQLiteDraftsV1(src)[0]); err == nil || out.Confirmed || out.Attempted.Sequence != 0 {
		t.Fatal("cancelled append attempted")
	}
	workerDecisionHandoffSQLiteUnchangedV1(t, path, before)
}
