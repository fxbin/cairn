// [INPUT]: 宿主控制用例提供本机身份核验。原单任务宿主控制根、精确 V2 计划模式与选择坐标，以及已授权的有界领取消费方。
// [OUTPUT]: 与原停止请求互斥的领取提交机会及创建来源摘要，不签发任务、Run 或 Provider 权限。
// [POS]: 无通用执行路由；调用方必须另行验证真实 Task、Goal、冻结定义和唯一持久领取。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	hostctrl "github.com/fxbin/cairn/internal/app/internal/host"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

const runtimeHostParallelV2PlanMode = "task-parallel-v2"
const runtimeHostParallelV2WorkflowPrefix = "wf_task_parallel_v2_"

// ErrRuntimeHostParallelV2Control 表示原控制身份或回执不再匹配；不得据此补领。
var ErrRuntimeHostParallelV2Control = errors.New("parallel V2 host control unavailable or changed")

// RuntimeHostParallelV2ClaimGate 固定本次借用的原私有控制根；不拥有 root，不创建任何文件或任务。
type RuntimeHostParallelV2ClaimGate struct {
	scope                                       RuntimeHostControlScope
	root                                        *os.Root
	hostID                                      string
	selection                                   RuntimeHostSelectedTask
	baseInfo, rootInfo, selectionInfo, lockInfo os.FileInfo
}

// OpenRuntimeHostParallelV2ClaimGate 只核对已存在的控制回执。planMode 和选择不是任务准入证据，
// 调用方仍须在原工作区及实例锁内从真实任务与冻结定义核验 V2 归属。
func OpenRuntimeHostParallelV2ClaimGate(ctx context.Context, workspace, stateDir, hostID, planMode string, selection RuntimeHostSelectedTask, root *os.Root) (*RuntimeHostParallelV2ClaimGate, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	digest, ok := strings.CutPrefix(selection.Workflow, runtimeHostParallelV2WorkflowPrefix)
	raw, decodeErr := hex.DecodeString(digest)
	if root == nil || !ValidRuntimeHostControlID(hostID) || planMode != runtimeHostParallelV2PlanMode ||
		!hostctrl.ValidSelection(selection) || !ok || decodeErr != nil || len(raw) != sha256.Size ||
		hex.EncodeToString(raw) != digest {
		return nil, ErrRuntimeHostParallelV2Control
	}
	scope, err := ResolveRuntimeHostControlScope(workspace, stateDir)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrRuntimeHostParallelV2Control, err)
	}
	if filepath.Clean(root.Name()) != hostctrl.ControlPath(scope, hostID) {
		return nil, ErrRuntimeHostParallelV2Control
	}
	base, err := scope.OpenRuntimeHostControlBase(false)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrRuntimeHostParallelV2Control, err)
	}
	defer base.Close()
	baseInfo, err := base.Stat(".")
	if err != nil {
		return nil, ErrRuntimeHostParallelV2Control
	}
	rootInfo, err := root.Stat(".")
	if err != nil || !rootInfo.IsDir() || rootInfo.Mode().Perm() != 0700 {
		return nil, ErrRuntimeHostParallelV2Control
	}
	selectionInfo, err := root.Lstat(hostctrl.SelectionFile)
	if err != nil {
		return nil, ErrRuntimeHostParallelV2Control
	}
	lockInfo, err := root.Lstat(HostControlDispatchLock)
	if err != nil {
		return nil, ErrRuntimeHostParallelV2Control
	}
	gate := &RuntimeHostParallelV2ClaimGate{scope: scope, root: root, hostID: hostID, selection: selection,
		baseInfo: baseInfo, rootInfo: rootInfo, selectionInfo: selectionInfo, lockInfo: lockInfo}
	if err := gate.check(ctx); err != nil {
		return nil, err
	}
	return gate, nil
}

// LaunchRecord 返回与原单任务宿主一致的创建来源；不是领取、进程存活或运行凭据。
func (gate *RuntimeHostParallelV2ClaimGate) LaunchRecord() workflow.HostLaunchRecordV1 {
	if gate == nil || gate.root == nil {
		return workflow.HostLaunchRecordV1{}
	}
	return workflow.HostLaunchRecordV1{LaunchSHA256: fmt.Sprintf("sha256:%x", sha256.Sum256([]byte("cairn-host-launch-v1:"+gate.hostID))), PreparedRevision: gate.selection.Revision}
}

// check 在领取前与锁内重复核对目录、选择、原 dispatch.lock 和停止标记。
func (gate *RuntimeHostParallelV2ClaimGate) check(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if gate == nil || gate.root == nil || !gate.scope.RuntimeHostWorkspaceUnchanged() {
		return ErrRuntimeHostParallelV2Control
	}
	base, err := gate.scope.OpenRuntimeHostControlBase(false)
	if err != nil {
		return ErrRuntimeHostParallelV2Control
	}
	defer base.Close()
	bi, err := base.Stat(".")
	if err != nil || !os.SameFile(gate.baseInfo, bi) {
		return ErrRuntimeHostParallelV2Control
	}
	ri, err := base.Lstat(gate.hostID)
	if err != nil || !ri.IsDir() || ri.Mode().Perm() != 0700 || !os.SameFile(gate.rootInfo, ri) {
		return ErrRuntimeHostParallelV2Control
	}
	opened, err := gate.root.Stat(".")
	if err != nil || !os.SameFile(gate.rootInfo, opened) || opened.Mode().Perm() != 0700 {
		return ErrRuntimeHostParallelV2Control
	}
	pathInfo, err := os.Lstat(gate.root.Name())
	if err != nil || !pathInfo.IsDir() || !os.SameFile(gate.rootInfo, pathInfo) {
		return ErrRuntimeHostParallelV2Control
	}
	if !gate.sameControlFiles() {
		return ErrRuntimeHostParallelV2Control
	}
	view, err := hostctrl.ReadObservation(gate.root, gate.hostID)
	if err != nil || view.ScopeRecorded || view.SelectedTask == nil || *view.SelectedTask != gate.selection || !gate.sameControlFiles() {
		return ErrRuntimeHostParallelV2Control
	}
	if view.CloseRecorded {
		return ErrRuntimeHostParallelV2Control
	}
	if view.StopRequestRecorded {
		return context.Canceled
	}
	return ctx.Err()
}

func (gate *RuntimeHostParallelV2ClaimGate) sameControlFiles() bool {
	si, err := gate.root.Lstat(hostctrl.SelectionFile)
	if err != nil || !si.Mode().IsRegular() || si.Mode().Perm() != 0600 || !os.SameFile(gate.selectionInfo, si) ||
		si.Size() != gate.selectionInfo.Size() || !si.ModTime().Equal(gate.selectionInfo.ModTime()) {
		return false
	}
	li, err := gate.root.Lstat(HostControlDispatchLock)
	return err == nil && li.Mode().IsRegular() && li.Mode().Perm() == 0600 && li.Size() == 0 && os.SameFile(gate.lockInfo, li)
}

// WithHostClaimGate 仅在原私有入场锁内运行调用方已授权的一次有界 typed CAS。
// 不得在回调中装配、执行 Provider 或等待 Run。回调失败或提交回执丢失须冷读原领取，
// 锁释放不证明副作用终态，停止后禁止新领；绝不在这里重试回调。
func (gate *RuntimeHostParallelV2ClaimGate) WithHostClaimGate(ctx context.Context, appendClaim func() error) error {
	if appendClaim == nil {
		return ErrRuntimeHostParallelV2Control
	}
	if err := gate.check(ctx); err != nil {
		return err
	}
	release, err := AcquireHostControlDispatchGate(ctx, gate.root, true)
	if err != nil {
		return err
	}
	defer release()
	if err := gate.check(ctx); err != nil {
		return err
	}
	if err := appendClaim(); err != nil {
		return err
	}
	if err := gate.check(ctx); err != nil {
		return fmt.Errorf("parallel V2 claim may be committed; inspect exact original history: %w", err)
	}
	return nil
}
