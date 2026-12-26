//go:build darwin || linux

// [INPUT]: 原限定操作者同意声明、精确链头和真实 pending 资料。
// [OUTPUT]: 独立私库排他创建、一次消费/撤销 CAS、独立冷读和提交未知回执。
// [POS]: 不修改旧库或 Journal，不认证操作者、不返回 Core Approval、不执行或重试。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package sqlite

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

const (
	boundedGrantApplicationIDV2 = 0x43424732
	boundedGrantSchemaVersionV2 = 2
	boundedGrantScopeSQLV2      = `CREATE TABLE bounded_workflow_grant_scope_v2 (
		scope INTEGER PRIMARY KEY CHECK(scope=1),
		digest TEXT NOT NULL,
		body BLOB NOT NULL CHECK(length(body) BETWEEN 1 AND 8192)
	)`
	boundedGrantEventsSQLV2 = `CREATE TABLE bounded_workflow_grant_events_v2 (
		seq INTEGER PRIMARY KEY CHECK(seq BETWEEN 1 AND 3),
		event_hash TEXT NOT NULL UNIQUE,
		body BLOB NOT NULL CHECK(length(body) BETWEEN 1 AND 16384)
	)`
)

var ErrBoundedWorkflowOperationGrantCommitUnconfirmedV2 = errors.New("bounded operation grant commit or cold readback unconfirmed; do not retry")

// BoundedWorkflowOperationGrantFilenameV2 固定单一原 WID 的私库名，不以同意 ID 或槽构造新库绕过撤销。
func BoundedWorkflowOperationGrantFilenameV2(wid workflow.ID) (string, error) {
	s, ok := strings.CutPrefix(string(wid), workflow.TaskParallelDecisionDeliveryWorkflowIDPrefixV3)
	raw, e := hex.DecodeString(s)
	if !ok || e != nil || len(raw) != 32 || hex.EncodeToString(raw) != s || s == workflow.GenesisHash {
		return "", workflow.ErrConflict
	}
	return "bounded-workflow-operation-grant-v2-" + string(wid) + ".db", nil
}

func boundedGrantFileNameV2(path string, wid workflow.ID) error {
	want, e := BoundedWorkflowOperationGrantFilenameV2(wid)
	if e != nil || filepath.Base(path) != want {
		return workflow.ErrConflict
	}
	return nil
}

// BoundedWorkflowOperationGrantStoreV2 复用既有 0600/0700、链接/边车拒绝和 FULL DELETE 私库机械约束，
// 但应用 ID、表、规范事实和固定文件名独立，不读取或迁移原决策交接库。
type BoundedWorkflowOperationGrantStoreV2 struct {
	db       *sql.DB
	path     string
	file     os.FileInfo
	readOnly bool
}

type BoundedWorkflowOperationGrantReadV2 struct {
	Grant    workflow.BoundedWorkflowOperationGrantV2
	Events   []workflow.BoundedWorkflowOperationGrantEventV2
	Snapshot workflow.BoundedWorkflowOperationGrantSnapshotV2
}

type BoundedWorkflowOperationGrantAppendReceiptV2 struct {
	Attempted    workflow.BoundedWorkflowOperationGrantEventV2
	Confirmed    bool
	ReadbackHead workflow.WorkerDecisionHandoffHeadV1
}

// CreateBoundedWorkflowOperationGrantStoreV2 只落一个真实调用方明确提供的同意声明。
// 来源认证须由未来调用方完成；本接口不提供任何实际工具许可或替代旧审批。
func CreateBoundedWorkflowOperationGrantStoreV2(ctx context.Context, path string, grant workflow.BoundedWorkflowOperationGrantV2) (*BoundedWorkflowOperationGrantStoreV2, error) {
	body, e := workflow.EncodeBoundedWorkflowOperationGrantV2(grant)
	if e != nil {
		return nil, e
	}
	digest, e := grant.Digest()
	if e != nil {
		return nil, e
	}
	now := time.Now().UTC()
	if now.Before(grant.Scope.IssuedAt) || !now.Before(grant.Scope.ExpiresAt) {
		return nil, workflow.ErrConflict
	}
	if e = ctx.Err(); e != nil {
		return nil, e
	}
	if e = boundedGrantFileNameV2(path, grant.Scope.WorkflowID); e != nil {
		return nil, e
	}
	if e = workerDecisionHandoffPathV1(path); e != nil {
		return nil, e
	}
	if e = workerDecisionHandoffNoSidecarsV1(path); e != nil {
		return nil, e
	}
	f, e := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return nil, e
	}
	info, se := f.Stat()
	if e = errors.Join(se, f.Close()); e != nil {
		return nil, e
	}
	if _, e = workerDecisionHandoffFileV1(path, info); e != nil {
		return nil, e
	}
	db, e := openWorkerDecisionHandoffDBV1(path, false)
	if e != nil {
		return nil, e
	}
	defer db.Close()
	tx, e := db.BeginTx(ctx, nil)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	var id, version, objects int
	if e = tx.QueryRowContext(ctx, "PRAGMA application_id").Scan(&id); e != nil {
		return nil, e
	}
	if e = tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); e != nil {
		return nil, e
	}
	if e = tx.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_schema").Scan(&objects); e != nil {
		return nil, e
	}
	if id != 0 || version != 0 || objects != 0 {
		return nil, ErrPersistedContent
	}
	for _, stmt := range []string{boundedGrantScopeSQLV2, boundedGrantEventsSQLV2, fmt.Sprintf("PRAGMA application_id=%d", boundedGrantApplicationIDV2), fmt.Sprintf("PRAGMA user_version=%d", boundedGrantSchemaVersionV2)} {
		if _, e = tx.ExecContext(ctx, stmt); e != nil {
			return nil, e
		}
	}
	if _, e = tx.ExecContext(ctx, "INSERT INTO bounded_workflow_grant_scope_v2(scope,digest,body) VALUES(1,?,?)", digest, body); e != nil {
		return nil, e
	}
	if !time.Now().UTC().Before(grant.Scope.ExpiresAt) {
		return nil, workflow.ErrConflict
	}
	if e = tx.Commit(); e != nil {
		return nil, errors.Join(ErrBoundedWorkflowOperationGrantCommitUnconfirmedV2, e)
	}
	if e = db.Close(); e != nil {
		return nil, errors.Join(ErrBoundedWorkflowOperationGrantCommitUnconfirmedV2, e)
	}
	parent, e := os.Open(filepath.Dir(path))
	if e != nil {
		return nil, errors.Join(ErrBoundedWorkflowOperationGrantCommitUnconfirmedV2, e)
	}
	if e = errors.Join(parent.Sync(), parent.Close()); e != nil {
		return nil, errors.Join(ErrBoundedWorkflowOperationGrantCommitUnconfirmedV2, e)
	}
	s, e := OpenBoundedWorkflowOperationGrantStoreV2(ctx, path, false)
	if e != nil {
		return nil, errors.Join(ErrBoundedWorkflowOperationGrantCommitUnconfirmedV2, e)
	}
	if !os.SameFile(info, s.file) {
		_ = s.Close()
		return nil, ErrBoundedWorkflowOperationGrantCommitUnconfirmedV2
	}
	r, e := s.ReadBoundedWorkflowOperationGrantV2(ctx, grant)
	if e != nil || len(r.Events) != 0 || r.Snapshot.Head != (workflow.WorkerDecisionHandoffHeadV1{Hash: workflow.GenesisHash}) ||
		!time.Now().UTC().Before(grant.Scope.ExpiresAt) {
		_ = s.Close()
		return nil, errors.Join(ErrBoundedWorkflowOperationGrantCommitUnconfirmedV2, e)
	}
	return s, nil
}

// OpenBoundedWorkflowOperationGrantStoreV2 只开完整原私库；不创建、重新初始化或自动修复。
func OpenBoundedWorkflowOperationGrantStoreV2(ctx context.Context, path string, readOnly bool) (*BoundedWorkflowOperationGrantStoreV2, error) {
	info, e := workerDecisionHandoffFileV1(path, nil)
	if e != nil {
		return nil, e
	}
	if info.Size() == 0 {
		return nil, ErrPersistedContent
	}
	db, e := openWorkerDecisionHandoffDBV1(path, readOnly)
	if e != nil {
		return nil, e
	}
	s := &BoundedWorkflowOperationGrantStoreV2{db: db, path: path, file: info, readOnly: readOnly}
	if _, e = s.readColdBoundedGrantV2(ctx, nil); e != nil {
		_ = db.Close()
		return nil, e
	}
	return s, nil
}
func (s *BoundedWorkflowOperationGrantStoreV2) Close() error { return s.db.Close() }

// BoundedWorkflowOperationGrantStoreIdentityV2 固定最初创建的物理私库身份；合法内容副本也不能替代。
type BoundedWorkflowOperationGrantStoreIdentityV2 struct {
	Device uint64
	Inode  uint64
}

// IdentityV2 在原打开身份上重查文件；未来认证入口须冻结 Create 返回的原值，不能从新 Open 自行生成期望。
func (s *BoundedWorkflowOperationGrantStoreV2) IdentityV2() (BoundedWorkflowOperationGrantStoreIdentityV2, error) {
	var zero BoundedWorkflowOperationGrantStoreIdentityV2
	if s == nil || s.db == nil {
		return zero, ErrPersistedContent
	}
	info, e := workerDecisionHandoffFileV1(s.path, s.file)
	if e != nil {
		return zero, e
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st.Dev == 0 || st.Ino == 0 {
		return zero, ErrPersistedContent
	}
	return BoundedWorkflowOperationGrantStoreIdentityV2{Device: uint64(st.Dev), Inode: uint64(st.Ino)}, nil
}

func checkBoundedGrantSchemaV2(ctx context.Context, tx *sql.Tx) error {
	var id, version int
	var mode string
	if e := tx.QueryRowContext(ctx, "PRAGMA application_id").Scan(&id); e != nil {
		return e
	}
	if e := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); e != nil {
		return e
	}
	if e := tx.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&mode); e != nil {
		return e
	}
	if id != boundedGrantApplicationIDV2 || version != boundedGrantSchemaVersionV2 || mode != "delete" {
		return ErrPersistedContent
	}
	rows, e := tx.QueryContext(ctx, "SELECT type,name,tbl_name,sql FROM sqlite_schema ORDER BY type,name LIMIT 4")
	if e != nil {
		return e
	}
	defer rows.Close()
	type object struct {
		kind, name, table string
		sql               sql.NullString
	}
	want := []object{
		{"index", "sqlite_autoindex_bounded_workflow_grant_events_v2_1", "bounded_workflow_grant_events_v2", sql.NullString{}},
		{"table", "bounded_workflow_grant_events_v2", "bounded_workflow_grant_events_v2", sql.NullString{String: boundedGrantEventsSQLV2, Valid: true}},
		{"table", "bounded_workflow_grant_scope_v2", "bounded_workflow_grant_scope_v2", sql.NullString{String: boundedGrantScopeSQLV2, Valid: true}},
	}
	n := 0
	for rows.Next() {
		var actual object
		if n == len(want) || rows.Scan(&actual.kind, &actual.name, &actual.table, &actual.sql) != nil || actual != want[n] {
			return ErrPersistedContent
		}
		n++
	}
	if e = rows.Err(); e != nil {
		return e
	}
	if n != len(want) {
		return ErrPersistedContent
	}
	return rows.Close()
}

func loadBoundedGrantV2(ctx context.Context, tx *sql.Tx, path string, expected *workflow.BoundedWorkflowOperationGrantV2) (BoundedWorkflowOperationGrantReadV2, error) {
	var out BoundedWorkflowOperationGrantReadV2
	if e := checkBoundedGrantSchemaV2(ctx, tx); e != nil {
		return out, e
	}
	var integrity string
	if e := tx.QueryRowContext(ctx, "PRAGMA integrity_check(1)").Scan(&integrity); e != nil {
		return out, e
	}
	if integrity != "ok" {
		return out, ErrPersistedContent
	}
	rows, e := tx.QueryContext(ctx, `SELECT CASE WHEN typeof(scope)='integer' THEN scope END,
		CASE WHEN typeof(digest)='text' AND length(CAST(digest AS BLOB))=71 THEN digest END,
		CASE WHEN typeof(body)='blob' AND length(body) BETWEEN 1 AND ? THEN body END FROM bounded_workflow_grant_scope_v2 ORDER BY scope LIMIT 2`, workflow.BoundedWorkflowOperationGrantMaxBytesV2)
	if e != nil {
		return out, e
	}
	defer rows.Close()
	var scope int
	var digest string
	var raw []byte
	if !rows.Next() {
		if e := rows.Err(); e != nil {
			return out, e
		}
		return out, ErrPersistedContent
	}
	if rows.Scan(&scope, &digest, &raw) != nil || scope != 1 || len(raw) == 0 || rows.Next() {
		return out, ErrPersistedContent
	}
	if e = rows.Err(); e != nil {
		return out, e
	}
	if e = rows.Close(); e != nil {
		return out, e
	}
	g, e := workflow.DecodeBoundedWorkflowOperationGrantV2(raw)
	if e != nil || boundedGrantFileNameV2(path, g.Scope.WorkflowID) != nil {
		return out, ErrPersistedContent
	}
	d, e := g.Digest()
	if e != nil || d != digest {
		return out, ErrPersistedContent
	}
	if expected != nil && !reflect.DeepEqual(*expected, g) {
		return out, workflow.ErrConflict
	}
	events, e := tx.QueryContext(ctx, `SELECT CASE WHEN typeof(seq)='integer' AND seq BETWEEN 1 AND ? THEN seq END,
		CASE WHEN typeof(event_hash)='text' AND length(CAST(event_hash AS BLOB))=64 THEN event_hash END,
		CASE WHEN typeof(body)='blob' AND length(body) BETWEEN 1 AND ? THEN body END FROM bounded_workflow_grant_events_v2 ORDER BY seq LIMIT ?`,
		workflow.BoundedWorkflowOperationGrantMaxEventsV2, workflow.BoundedWorkflowOperationGrantMaxEventBytesV2, workflow.BoundedWorkflowOperationGrantMaxEventsV2+1)
	if e != nil {
		return out, e
	}
	defer events.Close()
	res := BoundedWorkflowOperationGrantReadV2{Grant: g, Events: make([]workflow.BoundedWorkflowOperationGrantEventV2, 0, workflow.BoundedWorkflowOperationGrantMaxEventsV2)}
	for events.Next() {
		if e = ctx.Err(); e != nil {
			return out, e
		}
		var seq uint64
		var h string
		var body []byte
		if len(res.Events) >= workflow.BoundedWorkflowOperationGrantMaxEventsV2 || events.Scan(&seq, &h, &body) != nil || len(body) == 0 {
			return out, ErrPersistedContent
		}
		ev, e := workflow.DecodeBoundedWorkflowOperationGrantEventV2(body)
		if e != nil || ev.Sequence != seq || ev.EventHash != h {
			return out, ErrPersistedContent
		}
		res.Events = append(res.Events, ev)
	}
	if e = events.Err(); e != nil {
		return out, e
	}
	if e = events.Close(); e != nil {
		return out, e
	}
	res.Snapshot, e = workflow.ProjectBoundedWorkflowOperationGrantV2(g, res.Events)
	if e != nil {
		return out, ErrPersistedContent
	}
	if e = ctx.Err(); e != nil {
		return out, e
	}
	return res, nil
}

func (s *BoundedWorkflowOperationGrantStoreV2) readColdBoundedGrantV2(ctx context.Context, expected *workflow.BoundedWorkflowOperationGrantV2) (BoundedWorkflowOperationGrantReadV2, error) {
	var out BoundedWorkflowOperationGrantReadV2
	if s == nil || s.db == nil {
		return out, ErrPersistedContent
	}
	if _, e := workerDecisionHandoffFileV1(s.path, s.file); e != nil {
		return out, e
	}
	db, e := openWorkerDecisionHandoffDBV1(s.path, true)
	if e != nil {
		return out, e
	}
	defer db.Close()
	tx, e := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	r, e := loadBoundedGrantV2(ctx, tx, s.path, expected)
	if e != nil {
		return out, e
	}
	if e = tx.Commit(); e != nil {
		return out, e
	}
	if e = db.Close(); e != nil {
		return out, e
	}
	if _, e = workerDecisionHandoffFileV1(s.path, s.file); e != nil {
		return out, e
	}
	if e = ctx.Err(); e != nil {
		return out, e
	}
	identity, e := s.IdentityV2()
	if e != nil {
		return out, e
	}
	for _, consumed := range r.Snapshot.Consumed {
		if consumed.Consumption == nil || consumed.Consumption.Pin.StoreDevice != identity.Device || consumed.Consumption.Pin.StoreInode != identity.Inode {
			return out, ErrPersistedContent
		}
	}
	return r, nil
}

// ReadBoundedWorkflowOperationGrantV2 冷读原同意声明与全部消费/撤销；不判断可用权限。
func (s *BoundedWorkflowOperationGrantStoreV2) ReadBoundedWorkflowOperationGrantV2(ctx context.Context, g workflow.BoundedWorkflowOperationGrantV2) (BoundedWorkflowOperationGrantReadV2, error) {
	if e := g.Validate(); e != nil {
		return BoundedWorkflowOperationGrantReadV2{}, e
	}
	return s.readColdBoundedGrantV2(ctx, &g)
}

// ReadBoundedWorkflowOperationGrantPinnedV2 冷核真实创建 pin 与原库事实，不提供任何进程许可。
func (s *BoundedWorkflowOperationGrantStoreV2) ReadBoundedWorkflowOperationGrantPinnedV2(ctx context.Context, expected workflow.BoundedWorkflowOperationGrantPinV2) (BoundedWorkflowOperationGrantReadV2, error) {
	if err := expected.Validate(); err != nil {
		return BoundedWorkflowOperationGrantReadV2{}, err
	}
	id, e := s.IdentityV2()
	if e != nil || id.Device != expected.StoreDevice || id.Inode != expected.StoreInode {
		return BoundedWorkflowOperationGrantReadV2{}, workflow.ErrConflict
	}
	r, e := s.readColdBoundedGrantV2(ctx, nil)
	if e != nil {
		return BoundedWorkflowOperationGrantReadV2{}, e
	}
	p, e := r.Grant.Pin(id.Device, id.Inode)
	if e != nil || p != expected {
		return BoundedWorkflowOperationGrantReadV2{}, workflow.ErrConflict
	}
	return r, nil
}

// ConsumeBoundedWorkflowOperationGrantV2 在当前私库确切头下一次消费原实际 Ask 声明；
// 真实 Journal/Policy/Host/同意认证须由专属 App 调用方另行核验。确认不授予实际操作权。
func (s *BoundedWorkflowOperationGrantStoreV2) ConsumeBoundedWorkflowOperationGrantV2(ctx context.Context, expected workflow.WorkerDecisionHandoffHeadV1, g workflow.BoundedWorkflowOperationGrantV2, request workflow.TaskParallelDecisionDeliveryApprovalRequestV3, ledger []workflow.Event, definitionJSON []byte) (BoundedWorkflowOperationGrantAppendReceiptV2, error) {
	return s.appendBoundedGrantV2(ctx, expected, g, &request, ledger, definitionJSON, nil, nil)
}

// RevokeBoundedWorkflowOperationGrantV2 只减少剩余许可；已消费不回滚、不声称停止在途效果。
func (s *BoundedWorkflowOperationGrantStoreV2) RevokeBoundedWorkflowOperationGrantV2(ctx context.Context, expected workflow.WorkerDecisionHandoffHeadV1, g workflow.BoundedWorkflowOperationGrantV2, revocation workflow.BoundedWorkflowOperationRevocationV2) (BoundedWorkflowOperationGrantAppendReceiptV2, error) {
	return s.appendBoundedGrantV2(ctx, expected, g, nil, nil, nil, &revocation, nil)
}

// afterCommit 仅供同包隔离测试模拟提交已发生而回执丢失。生产调用固定 nil，绝不重放。
func (s *BoundedWorkflowOperationGrantStoreV2) appendBoundedGrantV2(ctx context.Context, expected workflow.WorkerDecisionHandoffHeadV1, g workflow.BoundedWorkflowOperationGrantV2, request *workflow.TaskParallelDecisionDeliveryApprovalRequestV3, ledger []workflow.Event, definitionJSON []byte, revocation *workflow.BoundedWorkflowOperationRevocationV2, afterCommit func() error) (BoundedWorkflowOperationGrantAppendReceiptV2, error) {
	var out BoundedWorkflowOperationGrantAppendReceiptV2
	if s == nil || s.db == nil || s.readOnly || (request == nil) == (revocation == nil) {
		return out, workflow.ErrConflict
	}
	if e := g.Validate(); e != nil {
		return out, e
	}
	if _, e := workerDecisionHandoffFileV1(s.path, s.file); e != nil {
		return out, e
	}
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	current, e := loadBoundedGrantV2(ctx, tx, s.path, &g)
	if e != nil {
		return out, e
	}
	if current.Snapshot.Head != expected || current.Snapshot.Revoked != nil || len(current.Events) >= workflow.BoundedWorkflowOperationGrantMaxEventsV2 {
		return out, workflow.ErrConflict
	}
	var consumption *workflow.BoundedWorkflowOperationConsumptionV2
	if request != nil {
		v, e := workflow.BuildBoundedWorkflowOperationConsumptionV2(g, *request, ledger, definitionJSON)
		if e != nil {
			return out, e
		}
		identity, e := s.IdentityV2()
		if e != nil || v.Pin.StoreDevice != identity.Device || v.Pin.StoreInode != identity.Inode {
			return out, workflow.ErrConflict
		}
		consumption = &v
	}
	// 真实 UTC 在获得写事务并核验原头后读；不接受调用方回填消费时刻。
	at := time.Now().UTC()
	ev, e := workflow.NewBoundedWorkflowOperationGrantEventV2(g, expected, at, consumption, revocation)
	if e != nil {
		return out, e
	}
	if _, e = workflow.ProjectBoundedWorkflowOperationGrantV2(g, append(current.Events, ev)); e != nil {
		return out, e
	}
	raw, e := workflow.EncodeBoundedWorkflowOperationGrantEventV2(ev)
	if e != nil {
		return out, e
	}
	if e = ctx.Err(); e != nil {
		return out, e
	}
	if consumption != nil && !time.Now().UTC().Before(g.Scope.ExpiresAt) {
		return out, workflow.ErrConflict
	}
	if _, e = tx.ExecContext(ctx, "INSERT INTO bounded_workflow_grant_events_v2(seq,event_hash,body) VALUES(?,?,?)", ev.Sequence, ev.EventHash, raw); e != nil {
		return out, e
	}
	out.Attempted = ev
	if e = tx.Commit(); e != nil {
		return out, errors.Join(ErrBoundedWorkflowOperationGrantCommitUnconfirmedV2, e)
	}
	if afterCommit != nil {
		if e = afterCommit(); e != nil {
			return out, errors.Join(ErrBoundedWorkflowOperationGrantCommitUnconfirmedV2, e)
		}
	}
	recovered, e := s.ReadBoundedWorkflowOperationGrantV2(ctx, g)
	want := workflow.WorkerDecisionHandoffHeadV1{Sequence: ev.Sequence, Hash: ev.EventHash}
	if e != nil || recovered.Snapshot.Head != want || uint64(len(recovered.Events)) != ev.Sequence {
		return out, errors.Join(ErrBoundedWorkflowOperationGrantCommitUnconfirmedV2, e)
	}
	last, e := workflow.EncodeBoundedWorkflowOperationGrantEventV2(recovered.Events[len(recovered.Events)-1])
	if e != nil || !bytes.Equal(last, raw) || ctx.Err() != nil || (consumption != nil && !time.Now().UTC().Before(g.Scope.ExpiresAt)) {
		return out, ErrBoundedWorkflowOperationGrantCommitUnconfirmedV2
	}
	out.Confirmed = true
	out.ReadbackHead = want
	return out, nil
}
