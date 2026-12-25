// [INPUT]: 独立临时 SQLite 专属回执库的合成记录。
// [OUTPUT]: 全历史容量、撤销、非规范行及异常 schema 的失败关闭回归。
// [POS]: 不读取实际项目、执行程序或修改原数据库。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package sqlite

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func pairReservationTestStoreV1(t *testing.T) *ScheduleContinuationStore {
	t.Helper()
	store, err := OpenScheduleContinuationStore(context.Background(), filepath.Join(t.TempDir(), "pair.db"), false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	return store
}

func TestProjectVerificationPairReservationSnapshotCapacityV1(t *testing.T) {
	ctx := context.Background()
	store := pairReservationTestStoreV1(t)
	digest := "sha256:" + strings.Repeat("a", 64)
	confirmed := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC).Format(time.RFC3339Nano)
	// One test-owned SQLite statement inserts the exact bounded fixture, not 2048 separate fsyncs.
	_, err := store.db.ExecContext(ctx, `WITH RECURSIVE seq(i) AS (
		SELECT 1 UNION ALL SELECT i+1 FROM seq WHERE i < ?
	) INSERT INTO schedule_continuations (workflow_id,digest,body,confirmed_at)
	SELECT printf('start:fixture_%04d',i),?,CAST('{}' AS BLOB),? FROM seq`, ProjectVerificationPairReservationRecordLimit, digest, confirmed)
	if err != nil {
		t.Fatal(err)
	}
	r, err := store.ReadProjectVerificationPairReservationSnapshotV1(ctx)
	if err != nil || len(r) != ProjectVerificationPairReservationRecordLimit {
		t.Fatalf("expected full exact capacity, got %d, %v", len(r), err)
	}
	if err := store.InsertOnce(ctx, "start:overflow", ScheduleContinuationRecord{Body: []byte("{}"), Digest: digest, ConfirmedAt: time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)}); err != nil {
		t.Fatal(err)
	}
	r, err = store.ReadProjectVerificationPairReservationSnapshotV1(ctx)
	if !errors.Is(err, ErrPersistedContent) || r != nil {
		t.Fatalf("overflow must return no partial snapshot: %d, %v", len(r), err)
	}
	var count int
	if err := store.db.QueryRowContext(ctx, "SELECT count(*) FROM schedule_continuations").Scan(&count); err != nil || count != ProjectVerificationPairReservationRecordLimit+1 {
		t.Fatalf("unexpected mutation of history: %d %v", count, err)
	}
}

func TestProjectVerificationPairReservationSnapshotRejectsMalformedV1(t *testing.T) {
	for _, tc := range []struct {
		name string
		sql  string
	}{
		{"non-BLOB body", `INSERT INTO schedule_continuations VALUES ('start:fixture', ?, '{}', ?, NULL)`},
		{"revoked", `INSERT INTO schedule_continuations VALUES ('start:fixture', ?, CAST('{}' AS BLOB), ?, '2026-12-25T00:00:01Z')`},
		{"oversize key", `INSERT INTO schedule_continuations VALUES (printf('%0200d',1), ?, CAST('{}' AS BLOB), ?, NULL)`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := pairReservationTestStoreV1(t)
			ctx := context.Background()
			if _, err := store.db.ExecContext(ctx, tc.sql, "sha256:"+strings.Repeat("a", 64), "2026-12-25T00:00:00Z"); err != nil {
				t.Fatal(err)
			}
			r, err := store.ReadProjectVerificationPairReservationSnapshotV1(ctx)
			if !errors.Is(err, ErrPersistedContent) || r != nil {
				t.Fatalf("malformed history was not rejected: %d %v", len(r), err)
			}
		})
	}
	t.Run("unknown schema", func(t *testing.T) {
		store := pairReservationTestStoreV1(t)
		ctx := context.Background()
		if _, err := store.db.ExecContext(ctx, "CREATE VIEW extra_receipts AS SELECT workflow_id FROM schedule_continuations"); err != nil {
			t.Fatal(err)
		}
		if r, err := store.ReadProjectVerificationPairReservationSnapshotV1(ctx); !errors.Is(err, ErrPersistedContent) || r != nil {
			t.Fatalf("unknown schema accepted: %d %v", len(r), err)
		}
	})
	t.Run("cancelled", func(t *testing.T) {
		store := pairReservationTestStoreV1(t)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if r, err := store.ReadProjectVerificationPairReservationSnapshotV1(ctx); err == nil || r != nil {
			t.Fatalf("cancelled read cleared: %d %v", len(r), err)
		}
	})
}
