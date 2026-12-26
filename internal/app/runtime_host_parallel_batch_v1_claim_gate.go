// [INPUT]: 宿主控制用例提供本机身份核验。专用 batch-v1 第一项的真实审核选择和私有原 Host 控制根。
// [OUTPUT]: 仅与原停止请求互斥的 schema3 领取 CAS 门；不签发执行或恢复权限。
// [POS]: 独立于旧 V2 的模式和选择；不读取或使用正常关闭证据。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	hostctrl "github.com/fxbin/cairn/internal/app/internal/host"
	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/capabilities/task"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/contract"
)

const runtimeHostParallelBatchSelectionFileV1 = "selected-parallel-batch-first-v1.json"
const runtimeHostParallelBatchSelectionMaxV1 = 8192

var ErrRuntimeHostParallelBatchV1Control = errors.New("parallel batch V1 first-task host control unavailable or changed")

// RuntimeHostParallelBatchSelectionV1 只声明原批第一项，第二项配置仅为审阅身份；原选择仍用于停止通道。
type RuntimeHostParallelBatchSelectionV1 struct {
	Version              int                     `json:"version"`
	PlanMode             string                  `json:"plan_mode"`
	Ordinal              int                     `json:"ordinal"`
	AcceptedPrefix       int                     `json:"accepted_prefix"`
	Total                int                     `json:"total"`
	Task                 RuntimeHostSelectedTask `json:"task"`
	GoalTaskID           TaskID                  `json:"goal_task_id"`
	GoalRevision         uint64                  `json:"goal_revision"`
	BatchDigest          string                  `json:"batch_digest"`
	BatchPlanRef         contract.Ref            `json:"batch_plan_ref"`
	TargetPinDigest      string                  `json:"target_pin_digest"`
	ConfigFingerprints   [2]string               `json:"config_fingerprints"`
	PredecessorSourceRef *contract.Ref           `json:"predecessor_source_ref"`
}

type runtimeHostParallelBatchSelectionReceiptV1 struct {
	HostID    string                              `json:"host_id"`
	Selection RuntimeHostParallelBatchSelectionV1 `json:"selection"`
}

func runtimeHostParallelBatchDigestV1(value string) bool {
	return validIssueDigest(value) && strings.Trim(strings.TrimPrefix(value, "sha256:"), "0") != ""
}

func validRuntimeHostParallelBatchSelectionV1(s RuntimeHostParallelBatchSelectionV1) bool {
	if s.Version != 1 || s.PlanMode != task.GoalParallelBatchBindingModeV1 || s.Ordinal != 1 || s.AcceptedPrefix != 0 || s.Total != 2 ||
		!hostctrl.ValidSelection(s.Task) || !workflow.IsTaskParallelBatchWorkflowIDV1(workflow.ID(s.Task.Workflow)) ||
		!taskPlannerTextAllowed(string(s.GoalTaskID)) || s.GoalTaskID == s.Task.Task || s.GoalRevision == 0 ||
		s.PredecessorSourceRef != nil || !runtimeHostParallelBatchDigestV1(s.BatchDigest) || !runtimeHostParallelBatchDigestV1(s.TargetPinDigest) ||
		!runtimeHostParallelBatchDigestV1(s.BatchPlanRef.SHA256) || s.BatchPlanRef.Bytes <= 0 || s.BatchPlanRef.Bytes > runtimeHostParallelBatchSelectionMaxV1 ||
		s.BatchPlanRef.MediaType != "application/json" || s.BatchPlanRef.TruncatedPreview != "" {
		return false
	}
	for _, v := range s.ConfigFingerprints {
		if !runtimeHostParallelBatchDigestV1(v) {
			return false
		}
	}
	return true
}

// WriteRuntimeHostParallelBatchSelectionV1 独占登记已验证的批选择，不替代原 selected-task，也不授权首启。
func WriteRuntimeHostParallelBatchSelectionV1(root *os.Root, hostID string, selection RuntimeHostParallelBatchSelectionV1) error {
	if root == nil || !ValidRuntimeHostControlID(hostID) || !validRuntimeHostParallelBatchSelectionV1(selection) {
		return ErrRuntimeHostParallelBatchV1Control
	}
	ri, err := root.Stat(".")
	if err != nil || !ri.IsDir() || ri.Mode().Perm() != 0700 {
		return ErrRuntimeHostParallelBatchV1Control
	}
	old, err := hostctrl.ReadSelection(root, hostID)
	if err != nil || old == nil || *old != selection.Task {
		return errors.Join(ErrRuntimeHostParallelBatchV1Control, err)
	}
	raw, err := canonicaljson.Marshal(runtimeHostParallelBatchSelectionReceiptV1{HostID: hostID, Selection: selection})
	if err != nil || len(raw) == 0 || len(raw) > runtimeHostParallelBatchSelectionMaxV1 {
		return errors.Join(ErrRuntimeHostParallelBatchV1Control, err)
	}
	f, err := root.OpenFile(runtimeHostParallelBatchSelectionFileV1, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	n, we := f.Write(raw)
	se := f.Sync()
	info, ie := f.Stat()
	ce := f.Close()
	if n != len(raw) || we != nil || se != nil || ie != nil || ce != nil || !validRuntimeHostV2EvidenceFile(info) {
		return errors.Join(ErrRuntimeHostParallelBatchV1Control, we, se, ie, ce)
	}
	dir, err := root.Open(".")
	if err != nil {
		return err
	}
	ds := dir.Sync()
	dc := dir.Close()
	if ds != nil || dc != nil {
		return errors.Join(ds, dc)
	}
	got, fi, err := readRuntimeHostParallelBatchSelectionV1(root, hostID)
	if err != nil || !os.SameFile(info, fi) || got != selection {
		return errors.Join(ErrRuntimeHostParallelBatchV1Control, err)
	}
	return nil
}

func readRuntimeHostParallelBatchSelectionV1(root *os.Root, hostID string) (RuntimeHostParallelBatchSelectionV1, os.FileInfo, error) {
	var empty RuntimeHostParallelBatchSelectionV1
	before, err := root.Lstat(runtimeHostParallelBatchSelectionFileV1)
	if err != nil || !validRuntimeHostV2EvidenceFile(before) {
		return empty, nil, ErrRuntimeHostParallelBatchV1Control
	}
	raw, err := hostctrl.ReadReceipt(root, runtimeHostParallelBatchSelectionFileV1, runtimeHostParallelBatchSelectionMaxV1)
	after, ae := root.Lstat(runtimeHostParallelBatchSelectionFileV1)
	if err != nil || ae != nil || !validRuntimeHostV2EvidenceFile(after) || !os.SameFile(before, after) || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		return empty, nil, ErrRuntimeHostParallelBatchV1Control
	}
	var receipt runtimeHostParallelBatchSelectionReceiptV1
	if json.Unmarshal(raw, &receipt) != nil || receipt.HostID != hostID || !validRuntimeHostParallelBatchSelectionV1(receipt.Selection) {
		return empty, nil, ErrRuntimeHostParallelBatchV1Control
	}
	exact, err := canonicaljson.Marshal(receipt)
	if err != nil || !bytes.Equal(raw, exact) {
		return empty, nil, ErrRuntimeHostParallelBatchV1Control
	}
	return receipt.Selection, after, nil
}

// RuntimeHostParallelBatchV1ClaimGate 是原 Host 私有控制的窄借用；任务归属须另在批 CAS/实例锁内实际核验。
type RuntimeHostParallelBatchV1ClaimGate struct {
	scope                                                  RuntimeHostControlScope
	root                                                   *os.Root
	hostID                                                 string
	selection                                              RuntimeHostParallelBatchSelectionV1
	baseInfo, rootInfo, selectionInfo, batchInfo, lockInfo os.FileInfo
}

// OpenRuntimeHostParallelBatchV1ClaimGate 不创建任何文件、Task、Workflow 或 Run。
func OpenRuntimeHostParallelBatchV1ClaimGate(ctx context.Context, workspace, state, hostID string, selection RuntimeHostParallelBatchSelectionV1, root *os.Root) (*RuntimeHostParallelBatchV1ClaimGate, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if root == nil || !ValidRuntimeHostControlID(hostID) || !validRuntimeHostParallelBatchSelectionV1(selection) {
		return nil, ErrRuntimeHostParallelBatchV1Control
	}
	scope, err := ResolveRuntimeHostControlScope(workspace, state)
	if err != nil || filepath.Clean(root.Name()) != hostctrl.ControlPath(scope, hostID) {
		return nil, errors.Join(ErrRuntimeHostParallelBatchV1Control, err)
	}
	base, err := scope.OpenRuntimeHostControlBase(false)
	if err != nil {
		return nil, err
	}
	defer base.Close()
	bi, err := base.Stat(".")
	if err != nil {
		return nil, err
	}
	ri, err := root.Stat(".")
	if err != nil || !ri.IsDir() || ri.Mode().Perm() != 0700 {
		return nil, ErrRuntimeHostParallelBatchV1Control
	}
	si, err := root.Lstat(hostctrl.SelectionFile)
	if err != nil || !validRuntimeHostV2EvidenceFile(si) {
		return nil, ErrRuntimeHostParallelBatchV1Control
	}
	recorded, ti, err := readRuntimeHostParallelBatchSelectionV1(root, hostID)
	if err != nil || recorded != selection {
		return nil, ErrRuntimeHostParallelBatchV1Control
	}
	li, err := root.Lstat(HostControlDispatchLock)
	if err != nil || !validRuntimeHostV2EvidenceFile(li) || li.Size() != 0 {
		return nil, ErrRuntimeHostParallelBatchV1Control
	}
	gate := &RuntimeHostParallelBatchV1ClaimGate{scope: scope, root: root, hostID: hostID, selection: selection, baseInfo: bi, rootInfo: ri, selectionInfo: si, batchInfo: ti, lockInfo: li}
	if err := gate.check(ctx); err != nil {
		return nil, err
	}
	return gate, nil
}

func (gate *RuntimeHostParallelBatchV1ClaimGate) LaunchRecord() workflow.HostLaunchRecordV1 {
	if gate == nil || gate.root == nil {
		return workflow.HostLaunchRecordV1{}
	}
	return workflow.HostLaunchRecordV1{LaunchSHA256: taskParallelEvidenceDigestV2([]byte("cairn-host-launch-v1:" + gate.hostID)), PreparedRevision: gate.selection.Task.Revision}
}

func (gate *RuntimeHostParallelBatchV1ClaimGate) sameControlFiles() bool {
	same := func(n string, original os.FileInfo) bool {
		v, err := gate.root.Lstat(n)
		return err == nil && validRuntimeHostV2EvidenceFile(v) && os.SameFile(original, v) && original.Size() == v.Size() && original.ModTime().Equal(v.ModTime())
	}
	return same(hostctrl.SelectionFile, gate.selectionInfo) && same(runtimeHostParallelBatchSelectionFileV1, gate.batchInfo) && same(HostControlDispatchLock, gate.lockInfo)
}

func (gate *RuntimeHostParallelBatchV1ClaimGate) check(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if gate == nil || gate.root == nil || !gate.scope.RuntimeHostWorkspaceUnchanged() {
		return ErrRuntimeHostParallelBatchV1Control
	}
	base, err := gate.scope.OpenRuntimeHostControlBase(false)
	if err != nil {
		return ErrRuntimeHostParallelBatchV1Control
	}
	defer base.Close()
	bi, err := base.Stat(".")
	if err != nil || !os.SameFile(bi, gate.baseInfo) {
		return ErrRuntimeHostParallelBatchV1Control
	}
	ri, err := base.Lstat(gate.hostID)
	if err != nil || !ri.IsDir() || ri.Mode().Perm() != 0700 || !os.SameFile(ri, gate.rootInfo) {
		return ErrRuntimeHostParallelBatchV1Control
	}
	opened, err := gate.root.Stat(".")
	if err != nil || !opened.IsDir() || opened.Mode().Perm() != 0700 || !os.SameFile(opened, ri) {
		return ErrRuntimeHostParallelBatchV1Control
	}
	pathInfo, err := os.Lstat(gate.root.Name())
	if err != nil || !pathInfo.IsDir() || !os.SameFile(pathInfo, ri) || !gate.sameControlFiles() {
		return ErrRuntimeHostParallelBatchV1Control
	}
	old, err := hostctrl.ReadObservation(gate.root, gate.hostID)
	if err != nil || old.ScopeRecorded || old.SelectedTask == nil || *old.SelectedTask != gate.selection.Task || old.CloseRecorded {
		return ErrRuntimeHostParallelBatchV1Control
	}
	selected, _, err := readRuntimeHostParallelBatchSelectionV1(gate.root, gate.hostID)
	if err != nil || selected != gate.selection || !gate.sameControlFiles() {
		return ErrRuntimeHostParallelBatchV1Control
	}
	if old.StopRequestRecorded {
		return context.Canceled
	}
	return ctx.Err()
}

// checkBatchBinding 比较原已验证计划、新批绑定、两配置和实际 Host 控制；不代替实际 Task/Store CAS。
func (gate *RuntimeHostParallelBatchV1ClaimGate) checkBatchBinding(ctx context.Context, input GoalParallelBatchScopeV1, current task.Task, plan GoalParallelBatchPlanV1, attached bool) error {
	if err := gate.check(ctx); err != nil {
		return err
	}
	selected := gate.selection
	if err := validateGoalParallelBatchFrozenPlanV1(plan); err != nil {
		return err
	}
	digest, err := canonicaljson.Fingerprint(goalParallelBatchDigestDomainV1, plan)
	if err != nil || digest != selected.BatchDigest || plan.GoalTaskID != selected.GoalTaskID || plan.GoalRevision != selected.GoalRevision || len(plan.Items) != 2 {
		return ErrTaskConflict
	}
	for i, cfg := range input.Configs {
		scope, hash, err := taskParallelExecutionScopeV2(TaskScope{Workspace: input.Workspace, StateDir: input.StateDir, Config: cfg})
		if err != nil || scope.Workspace != gate.scope.Workspace || scope.StateDir != gate.scope.StateDir || hash != plan.WorkspaceHash ||
			cfg.Fingerprint() != selected.ConfigFingerprints[i] || cfg.Fingerprint() != plan.Items[i].ConfigFingerprint {
			return ErrTaskConflict
		}
		pin, err := validateGoalParallelBatchConfigV1(i+1, cfg)
		if err != nil || pin != plan.Items[i].Target {
			return ErrTaskConflict
		}
		// B 目标始终未动；A 首启挂接前必须不存在，之后实际阶段各自核工作区结果证据。
		if i == 1 || !attached {
			if err := checkGoalParallelBatchTargetAbsentV1(scope, pin); err != nil {
				return err
			}
		}
	}
	a := plan.Items[0]
	b := current.WorkflowBinding
	wantRev := selected.Task.Revision
	wantGoal := ""
	if attached {
		if wantRev == ^uint64(0) {
			return ErrTaskConflict
		}
		wantRev++
		wantGoal = selected.BatchDigest
	}
	if current.ID != selected.Task.Task || current.ID != a.TaskID || current.Revision != wantRev || current.WorkspaceHash != plan.WorkspaceHash || current.State != task.Active ||
		current.Definition.IssueSource != nil || current.Completion != nil || current.Definition.AcceptanceDigest != a.AcceptanceDigest || b == nil || b.GoalParallelBatch == nil ||
		b.PlanMode != selected.PlanMode || b.WorkflowID != selected.Task.Workflow || b.DefinitionRevision != selected.Task.DefinitionRevision ||
		taskWorkflowDefinitionRef(*b) != a.Definition || b.ReviewedPlanDigest != a.Plan.Digest || b.ConfigFingerprint != a.ConfigFingerprint ||
		b.AuthorizedRevision != a.Plan.TaskRevision || b.AuthorizedRevision+1 != selected.Task.Revision || b.Attached != attached ||
		b.PreparedGoalSequenceDigest != selected.BatchDigest || b.GoalSequenceDigest != wantGoal || b.MaxModelRequests != 9 || b.MaxModelRequests != a.MaxModelRequests ||
		b.ReworkAttempts != 0 || b.RecurringSeriesID != "" || b.RecurringSlotIndex != 0 {
		return ErrTaskConflict
	}
	typed := b.GoalParallelBatch
	if typed.Version != 1 || typed.Ordinal != 1 || typed.BatchPlanRef != selected.BatchPlanRef || typed.BatchPlanDomainDigest != selected.BatchDigest ||
		typed.TargetPinDigest != selected.TargetPinDigest || typed.TargetPinDigest != a.TargetPinDigest || a.PredecessorRule != nil {
		return ErrTaskConflict
	}
	return gate.check(ctx)
}

// WithHostClaimGate 仅序列化调用方真实 schema3 的一次有界领取 CAS；任何未知回执立即停止，不重试。
func (gate *RuntimeHostParallelBatchV1ClaimGate) WithHostClaimGate(ctx context.Context, appendClaim func() error) error {
	if appendClaim == nil {
		return ErrRuntimeHostParallelBatchV1Control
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
		return fmt.Errorf("parallel batch first claim may be committed; inspect exact original history: %w", err)
	}
	return nil
}
