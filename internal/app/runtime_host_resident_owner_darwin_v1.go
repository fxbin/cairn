//go:build darwin

// [INPUT]: 原控制范围、实体 Mac 进程、单次宿主选择及已冻结的启动摘要。
// [OUTPUT]: 稳定私有文件租约、不可变所有者记录及仅观察的新恢复租约。
// [POS]: 所有者身份和锁是独立观测；不加载 Provider，不启动或重派任务。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package app

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"

	"github.com/fxbin/cairn/internal/runtime/lock"
	"github.com/fxbin/cairn/internal/runtime/processowner"
)

const (
	residentOwnerLockV1       = "resident-owner-v1.lock"
	residentOwnerReceiptV1    = "resident-owner-v1.json"
	residentOwnerCurrentV1    = "resident-owner-current-v1.json"
	residentOwnerReceiptMaxV1 = 2048
	residentOwnerAttemptV1    = "resident-launch-v1.json"
	residentOwnerAttemptMaxV1 = 1024
)

// ResidentHostLease 是启动者在宿主整个生存期持有的非阻塞实体锁；不能转移给其他进程。
type ResidentHostLease struct {
	scope    RuntimeHostControlScope
	base     *os.Root
	baseInfo os.FileInfo
	lockInfo os.FileInfo
	held     *lock.Lock
	owner    processowner.BirthIdentity
	recorded *ResidentHostOwnerReceipt
}

// residentObjectIdentity 对本地产生的底层设备号和 inode 取摘要；不输出路径。
func residentObjectIdentity(info os.FileInfo) string {
	if info == nil {
		return ""
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st.Ino == 0 {
		return ""
	}
	digest := sha256.Sum256([]byte(fmt.Sprintf("cairn-resident-object-v1:%d:%d", st.Dev, st.Ino)))
	return fmt.Sprintf("sha256:%x", digest)
}

// residentPrivateFile 严格限制原记录文件为同账号、无硬链接的 0600 普通文件。
func residentPrivateFile(info os.FileInfo) bool {
	if info == nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		return false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && st.Uid == uint32(os.Geteuid()) && st.Nlink == 1
}

// residentPrivateDir 确认打开的真实控制目录归同一账号所有。
func residentPrivateDir(info os.FileInfo) bool {
	if info == nil || !info.IsDir() || info.Mode().Perm() != 0700 {
		return false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && st.Uid == uint32(os.Geteuid())
}

// openResidentBase 再读实际控制根与原工作区、状态目录身份。
func openResidentBase(scope RuntimeHostControlScope, create bool) (*os.Root, os.FileInfo, error) {
	if scope.workspaceInfo == nil || scope.stateInfo == nil || !scope.RuntimeHostWorkspaceUnchanged() {
		return nil, nil, ErrResidentHostOwnerUnknown
	}
	root, err := scope.OpenRuntimeHostControlBase(create)
	if err != nil {
		return nil, nil, err
	}
	info, e := root.Stat(".")
	if e != nil || !residentPrivateDir(info) {
		_ = root.Close()
		return nil, nil, ErrResidentHostOwnerUnknown
	}
	return root, info, nil
}

// createResidentLock 仅显式新宿主可创建稳定空锁文件；已有文件不覆盖。
func createResidentLock(base *os.Root) error {
	// 已有所有者登记却缺失稳定锁属于损坏，不重新建立并冒充同一物理租约。
	if _, err := base.Lstat(residentOwnerLockV1); errors.Is(err, os.ErrNotExist) {
		if _, currentErr := base.Lstat(residentOwnerCurrentV1); !errors.Is(currentErr, os.ErrNotExist) {
			return ErrResidentHostOwnerUnknown
		}
	} else if err != nil {
		return err
	}

	f, err := base.OpenFile(residentOwnerLockV1, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if errors.Is(err, os.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}

// acquireResidentExisting 获取已存在且私有的固定实体锁，拒绝目录或锁替换。
func acquireResidentExisting(base *os.Root) (*lock.Lock, os.FileInfo, error) {
	info, err := base.Lstat(residentOwnerLockV1)
	if err != nil || !residentPrivateFile(info) || info.Size() != 0 {
		return nil, nil, ErrResidentHostOwnerUnknown
	}
	held, err := lock.AcquireExistingPinned(filepath.Join(base.Name(), residentOwnerLockV1), info)
	if err != nil {
		return nil, info, err
	}
	after, e := base.Lstat(residentOwnerLockV1)
	if e != nil || !residentPrivateFile(after) || after.Size() != 0 || !os.SameFile(info, after) {
		_ = held.Release()
		return nil, nil, ErrResidentHostOwnerUnknown
	}
	return held, info, nil
}

// residentScopeUnchanged 重新打开固定控制根并核对实体锁仍为同一文件。
func residentScopeUnchanged(scope RuntimeHostControlScope, base *os.Root, baseInfo, lockInfo os.FileInfo) bool {
	if base == nil || baseInfo == nil || lockInfo == nil {
		return false
	}
	current, info, err := openResidentBase(scope, false)
	if err != nil {
		return false
	}
	defer current.Close()
	if !os.SameFile(baseInfo, info) {
		return false
	}
	a, e := base.Lstat(residentOwnerLockV1)
	b, f := current.Lstat(residentOwnerLockV1)
	return e == nil && f == nil && residentPrivateFile(a) && residentPrivateFile(b) && a.Size() == 0 && b.Size() == 0 && os.SameFile(lockInfo, a) && os.SameFile(lockInfo, b)
}

// AcquireResidentHostLease 新显式宿主先获得固定范围私有实体锁；竞争不等待或回退。
func AcquireResidentHostLease(scope RuntimeHostControlScope) (*ResidentHostLease, error) {
	owner, err := processowner.ReadBirthIdentity(os.Getpid())
	if err != nil {
		return nil, err
	}
	base, info, err := openResidentBase(scope, true)
	if err != nil {
		return nil, err
	}
	if err = createResidentLock(base); err != nil {
		_ = base.Close()
		return nil, err
	}
	held, lockInfo, err := acquireResidentExisting(base)
	if err != nil {
		_ = base.Close()
		return nil, err
	}
	lease := &ResidentHostLease{scope: scope, base: base, baseInfo: info, lockInfo: lockInfo, held: held, owner: owner}
	if !lease.stillBound() {
		_ = lease.Close()
		return nil, ErrResidentHostOwnerUnknown
	}
	return lease, nil
}

// stillBound 仅在实际创建租约的原进程中确认锁、目录和出生身份。
func (lease *ResidentHostLease) stillBound() bool {
	return lease != nil && lease.held != nil && lease.owner.PID == os.Getpid() &&
		processowner.ObserveBirthIdentity(lease.owner) == processowner.BirthPresent &&
		residentScopeUnchanged(lease.scope, lease.base, lease.baseInfo, lease.lockInfo)
}

// validResidentOwner 检查规范原记录，不把记录单独解释为真实运行。
func validResidentOwner(r ResidentHostOwnerReceipt) bool {
	return r.Version == 1 && ValidRuntimeHostControlID(r.HostID) && r.Epoch == r.HostID &&
		validRuntimeHostSelection(r.Selection) && validIssueDigest(r.AttemptDigest) && r.Owner.Valid() &&
		validIssueDigest(r.WorkspaceIdentity) && validIssueDigest(r.StateIdentity) && validIssueDigest(r.LeaseIdentity)
}

// residentOwnerBytes 读取同账号的不可变规范记录，拒绝链接、缺失或变化。
func residentOwnerBytes(root *os.Root, name string) ([]byte, error) {
	before, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !residentPrivateFile(before) {
		return nil, ErrResidentHostOwnerUnknown
	}
	return readResidentOwnerPinned(root, name, before)
}

// readResidentOwnerPinned 核对实际只读描述符就是 outer 观察的同一私有文件，防止两层路径读取的 A-B-A。
func readResidentOwnerPinned(root *os.Root, name string, expected os.FileInfo) ([]byte, error) {
	if !residentPrivateFile(expected) || expected.Size() < 0 || expected.Size() > residentOwnerReceiptMaxV1 {
		return nil, ErrResidentHostOwnerUnknown
	}
	file, err := openRuntimeHostReceipt(root, name)
	if err != nil {
		return nil, ErrResidentHostOwnerUnknown
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !residentPrivateFile(opened) || !os.SameFile(expected, opened) || opened.Size() != expected.Size() || !opened.ModTime().Equal(expected.ModTime()) {
		return nil, ErrResidentHostOwnerUnknown
	}
	body, err := io.ReadAll(io.LimitReader(file, residentOwnerReceiptMaxV1+1))
	held, heldErr := file.Stat()
	after, readErr := root.Lstat(name)
	if err != nil || heldErr != nil || readErr != nil || !residentPrivateFile(held) || !residentPrivateFile(after) ||
		!os.SameFile(expected, held) || !os.SameFile(expected, after) || !expected.ModTime().Equal(held.ModTime()) || !expected.ModTime().Equal(after.ModTime()) ||
		expected.Size() != held.Size() || expected.Size() != after.Size() || int64(len(body)) != expected.Size() {
		return nil, ErrResidentHostOwnerUnknown
	}
	return body, nil
}

// decodeResidentOwner 要求完整规范 JSON 编码，拒绝未知字段、多余字节和伪造形状。
func decodeResidentOwner(raw []byte) (ResidentHostOwnerReceipt, error) {
	var r ResidentHostOwnerReceipt
	if json.Unmarshal(raw, &r) != nil || !validResidentOwner(r) {
		return r, ErrResidentHostOwnerUnknown
	}
	canonical, err := json.Marshal(r)
	if err != nil || !bytes.Equal(canonical, raw) {
		return r, ErrResidentHostOwnerUnknown
	}
	return r, nil
}

// writeResidentOwner 独占写入并同步收据；任何部分失败均不授予继续。
func writeResidentOwner(root *os.Root, name string, body []byte) error {
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	n, w := f.Write(body)
	if n != len(body) && w == nil {
		w = errors.New("short owner receipt write")
	}
	return errors.Join(w, f.Sync(), f.Close())
}

// syncResidentRoot 同步目录项持久化，未知结果不继续首启。
func syncResidentRoot(root *os.Root) error {
	f, err := root.Open(".")
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}

// residentAttemptMatches 冷读原冻结启动文件的确切字节摘要，不接受仅有调用方声明的摘要。
func residentAttemptMatches(host *os.Root, digest string) bool {
	body, err := residentOwnerBytes(host, residentOwnerAttemptV1)
	if err != nil || len(body) == 0 || len(body) > residentOwnerAttemptMaxV1 {
		return false
	}
	return fmt.Sprintf("sha256:%x", sha256.Sum256(body)) == digest
}

// ownerRecordScopeMatches 确认同一工作区、状态目录和稳定实体锁。
func ownerRecordScopeMatches(r ResidentHostOwnerReceipt, scope RuntimeHostControlScope, lockInfo os.FileInfo) bool {
	return r.WorkspaceIdentity == residentObjectIdentity(scope.workspaceInfo) &&
		r.StateIdentity == residentObjectIdentity(scope.stateInfo) &&
		r.LeaseIdentity == residentObjectIdentity(lockInfo)
}

// readResidentOriginal 从原宿主与当前登记两处冷读相同规范记录；旧世代不允许接管最新宿主。
func readResidentOriginal(scope RuntimeHostControlScope, base *os.Root, lockInfo os.FileInfo, hostID string, selection RuntimeHostSelectedTask, attemptDigest string) (ResidentHostOwnerReceipt, error) {
	if !ValidRuntimeHostControlID(hostID) || !validRuntimeHostSelection(selection) || !validIssueDigest(attemptDigest) {
		return ResidentHostOwnerReceipt{}, ErrResidentHostOwnerUnknown
	}
	host, info, err := OpenRuntimeHostPrivateDirectory(base, hostID)
	if err != nil {
		return ResidentHostOwnerReceipt{}, err
	}
	defer host.Close()
	if !residentPrivateDir(info) {
		return ResidentHostOwnerReceipt{}, ErrResidentHostOwnerUnknown
	}
	original, err := residentOwnerBytes(host, residentOwnerReceiptV1)
	if err != nil {
		return ResidentHostOwnerReceipt{}, err
	}
	latest, err := residentOwnerBytes(base, residentOwnerCurrentV1)
	if err != nil || !bytes.Equal(original, latest) {
		return ResidentHostOwnerReceipt{}, ErrResidentHostOwnerUnknown
	}
	r, err := decodeResidentOwner(original)
	selected, selectionErr := readRuntimeHostSelection(host, hostID)
	after, e := base.Lstat(hostID)
	if err != nil || selectionErr != nil || selected == nil || *selected != selection || !residentAttemptMatches(host, attemptDigest) || r.HostID != hostID || r.Selection != selection || r.AttemptDigest != attemptDigest ||
		!ownerRecordScopeMatches(r, scope, lockInfo) || e != nil || !residentPrivateDir(after) || !os.SameFile(info, after) {
		return ResidentHostOwnerReceipt{}, ErrResidentHostOwnerUnknown
	}
	return r, nil
}

// RecordOwner 登记原唯一宿主身份，再原子发布当前所有者索引。索引只供观察，不是执行凭据。
func (lease *ResidentHostLease) RecordOwner(hostID string, selection RuntimeHostSelectedTask, attemptDigest string) error {
	if !lease.stillBound() || lease.recorded != nil || !ValidRuntimeHostControlID(hostID) ||
		!validRuntimeHostSelection(selection) || !validIssueDigest(attemptDigest) {
		return ErrResidentHostOwnerUnknown
	}
	host, hostInfo, err := OpenRuntimeHostPrivateDirectory(lease.base, hostID)
	if err != nil {
		return err
	}
	defer host.Close()
	if !residentPrivateDir(hostInfo) {
		return ErrResidentHostOwnerUnknown
	}
	selected, err := readRuntimeHostSelection(host, hostID)
	if err != nil || selected == nil || *selected != selection || !residentAttemptMatches(host, attemptDigest) {
		return ErrResidentHostOwnerUnknown
	}
	prior, err := residentOwnerBytes(lease.base, residentOwnerCurrentV1)
	if err == nil {
		r, e := decodeResidentOwner(prior)
		if e != nil || r.HostID == hostID || !ownerRecordScopeMatches(r, lease.scope, lease.lockInfo) {
			return ErrResidentHostOwnerUnknown
		}
		// 旧索引必须能回到原记录，不能以损坏、缺失的旧记录推进新索引。
		if _, e = readResidentOriginal(lease.scope, lease.base, lease.lockInfo, r.HostID, r.Selection, r.AttemptDigest); e != nil {
			return ErrResidentHostOwnerUnknown
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	r := ResidentHostOwnerReceipt{Version: 1, Epoch: hostID, HostID: hostID, Selection: selection, AttemptDigest: attemptDigest, Owner: lease.owner,
		WorkspaceIdentity: residentObjectIdentity(lease.scope.workspaceInfo), StateIdentity: residentObjectIdentity(lease.scope.stateInfo), LeaseIdentity: residentObjectIdentity(lease.lockInfo)}
	if !validResidentOwner(r) {
		return ErrResidentHostOwnerUnknown
	}
	raw, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if err = writeResidentOwner(host, residentOwnerReceiptV1, raw); err != nil {
		return err
	}
	if err = syncResidentRoot(host); err != nil {
		return err
	}
	tmp := "resident-owner-" + hostID + ".pending"
	if err = writeResidentOwner(lease.base, tmp, raw); err != nil {
		return err
	}
	if !lease.stillBound() {
		return ErrResidentHostOwnerUnknown
	}
	// 覆盖的只有最新索引；每个原宿主的收据永不覆盖。失败的临时证据保留。
	if err = lease.base.Rename(tmp, residentOwnerCurrentV1); err != nil {
		return err
	}
	if err = syncResidentRoot(lease.base); err != nil {
		return err
	}
	lease.recorded = &r
	return lease.ValidateOwner(hostID, selection, attemptDigest)
}

// ValidateOwner 在实际首启边界重新核对原收据、最新索引、进程出生身份及完整物理锁。
func (lease *ResidentHostLease) ValidateOwner(hostID string, selection RuntimeHostSelectedTask, attemptDigest string) error {
	if !lease.stillBound() || lease.recorded == nil {
		return ErrResidentHostOwnerUnknown
	}
	r, err := readResidentOriginal(lease.scope, lease.base, lease.lockInfo, hostID, selection, attemptDigest)
	if err != nil || r != *lease.recorded || !lease.stillBound() {
		return ErrResidentHostOwnerUnknown
	}
	return nil
}

// Close 释放实体锁及固定控制根，不删除原记录、不转移授权。
func (lease *ResidentHostLease) Close() error {
	if lease == nil {
		return nil
	}
	var a, b error
	if lease.held != nil {
		a = lease.held.Release()
		lease.held = nil
	}
	if lease.base != nil {
		b = lease.base.Close()
		lease.base = nil
	}
	return errors.Join(a, b)
}

// InspectResidentHostOwner 两轮冷读原记录，锁状态与 PID 观察彼此独立；验证未包含原 Journal 结算。
func InspectResidentHostOwner(scope RuntimeHostControlScope, hostID string, selection RuntimeHostSelectedTask, attemptDigest string) (ResidentHostOwnerObservation, error) {
	base, baseInfo, err := openResidentBase(scope, false)
	if err != nil {
		return ResidentHostOwnerObservation{}, err
	}
	defer base.Close()
	lockInfo, err := base.Lstat(residentOwnerLockV1)
	if err != nil || !residentPrivateFile(lockInfo) || lockInfo.Size() != 0 {
		return ResidentHostOwnerObservation{}, ErrResidentHostOwnerUnknown
	}
	first, err := readResidentOriginal(scope, base, lockInfo, hostID, selection, attemptDigest)
	if err != nil {
		return ResidentHostOwnerObservation{}, err
	}
	held, observed, err := acquireResidentExisting(base)
	leaseState := ResidentLeaseUnknown
	if err == nil {
		defer held.Release()
		leaseState = ResidentLeaseFree
	} else if errors.Is(err, lock.ErrHeld) {
		leaseState = ResidentLeaseHeld
	}
	if observed == nil || !os.SameFile(lockInfo, observed) {
		return ResidentHostOwnerObservation{}, ErrResidentHostOwnerUnknown
	}
	p1 := processowner.ObserveBirthIdentity(first.Owner)
	second, err := readResidentOriginal(scope, base, lockInfo, hostID, selection, attemptDigest)
	p2 := processowner.ObserveBirthIdentity(first.Owner)
	if err != nil || first != second || !residentScopeUnchanged(scope, base, baseInfo, lockInfo) {
		return ResidentHostOwnerObservation{}, ErrResidentHostOwnerUnknown
	}
	if p1 != p2 {
		p2 = processowner.BirthUnknown
	}
	return ResidentHostOwnerObservation{Receipt: first, OwnerState: p2, LeaseState: leaseState,
		RecoveryOnlyEligible: leaseState == ResidentLeaseFree && p2 == processowner.BirthAbsent, DispatchAuthorized: false, RequiresOriginalJournalReview: true}, nil
}

// ResidentHostRecoveryObserver 持有仅供检查原 Journal 的实体锁；无启动、记录所有者或恢复执行接口。
type ResidentHostRecoveryObserver struct {
	observation     ResidentHostOwnerObservation
	release         func() error
	inspectDispatch func(ResidentHostLaunchAttempt, string) error
}

// AcquireResidentHostRecovery 独占原实体锁，并在两轮精确原记录及确定缺席证据下允许冷查；不创建或替换任何记录。
func AcquireResidentHostRecovery(scope RuntimeHostControlScope, hostID string, selection RuntimeHostSelectedTask, attemptDigest string) (*ResidentHostRecoveryObserver, error) {
	base, baseInfo, err := openResidentBase(scope, false)
	if err != nil {
		return nil, err
	}
	held, lockInfo, err := acquireResidentExisting(base)
	if err != nil {
		_ = base.Close()
		return nil, errors.Join(ErrResidentHostRecoveryBlocked, err)
	}
	release := func() error { return errors.Join(held.Release(), base.Close()) }
	deny := func() (*ResidentHostRecoveryObserver, error) {
		_ = release()
		return nil, ErrResidentHostRecoveryBlocked
	}
	first, err := readResidentOriginal(scope, base, lockInfo, hostID, selection, attemptDigest)
	if err != nil || processowner.ObserveBirthIdentity(first.Owner) != processowner.BirthAbsent {
		return deny()
	}
	second, err := readResidentOriginal(scope, base, lockInfo, hostID, selection, attemptDigest)
	if err != nil || first != second || processowner.ObserveBirthIdentity(first.Owner) != processowner.BirthAbsent ||
		!residentScopeUnchanged(scope, base, baseInfo, lockInfo) {
		return deny()
	}
	host, hostInfo, err := OpenRuntimeHostPrivateDirectory(base, hostID)
	if err != nil || !residentPrivateDir(hostInfo) {
		if host != nil {
			_ = host.Close()
		}
		return deny()
	}
	inspectDispatch := func(attempt ResidentHostLaunchAttempt, digest string) error {
		if !residentScopeUnchanged(scope, base, baseInfo, lockInfo) {
			return ErrResidentHostRecoveryBlocked
		}
		current, err := base.Lstat(hostID)
		if err != nil || !os.SameFile(hostInfo, current) || !residentPrivateDir(current) {
			return ErrResidentHostRecoveryBlocked
		}
		raw, err := residentOwnerBytes(host, residentOwnerReceiptV1)
		pinned, pinErr := decodeResidentOwner(raw)
		if err != nil || pinErr != nil || pinned != first {
			return ErrResidentHostRecoveryBlocked
		}
		r, err := readResidentOriginal(scope, base, lockInfo, hostID, selection, attemptDigest)
		if err != nil || r != first || processowner.ObserveBirthIdentity(r.Owner) != processowner.BirthAbsent || digest != attemptDigest || VerifyResidentHostDispatch(base, host, attempt, digest) != nil {
			return ErrResidentHostRecoveryBlocked
		}
		after, err := base.Lstat(hostID)
		if err != nil || !os.SameFile(hostInfo, after) || !residentScopeUnchanged(scope, base, baseInfo, lockInfo) {
			return ErrResidentHostRecoveryBlocked
		}
		return nil
	}
	return &ResidentHostRecoveryObserver{observation: ResidentHostOwnerObservation{Receipt: first, OwnerState: processowner.BirthAbsent, LeaseState: ResidentLeaseFree,
		RecoveryOnlyEligible: true, DispatchAuthorized: false, RequiresOriginalJournalReview: true}, release: func() error { return errors.Join(host.Close(), release()) }, inspectDispatch: inspectDispatch}, nil
}

// Observation 返回获得恢复观察锁时的原记录，不宣称仍未发生后续 Journal 变化。
func (observer *ResidentHostRecoveryObserver) Observation() ResidentHostOwnerObservation {
	if observer == nil {
		return ResidentHostOwnerObservation{}
	}
	return observer.observation
}

// Close 只释放观察锁，不删除原记录、执行操作或授权重试。
func (observer *ResidentHostRecoveryObserver) Close() error {
	if observer == nil || observer.release == nil {
		return nil
	}
	release := observer.release
	observer.release = nil
	observer.inspectDispatch = nil
	return release()
}
