// [INPUT]: 宿主控制用例提供本机身份核验。明确第二项声明、原始冻结制品与本次独立私有 Host 控制根。
// [OUTPUT]: 专属 B 选择回执及与停止互斥的短领取 CAS 门，不签发执行或恢复权限。
// [POS]: 仅未来显式 B 入口借用；不复用 A/V2/正常关闭证据，真实 Task/Goal/原来源和租约另在调用方锁内核验。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	hostctrl "github.com/fxbin/cairn/internal/app/internal/host"
	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/capabilities/task"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/contract"
)

const runtimeHostParallelBatchSecondSelectionFileV2 = "selected-parallel-batch-second-v2.json"
const runtimeHostParallelBatchSecondSelectionMaxV2 = 8192

// ErrRuntimeHostParallelBatchSecondV2Control 只表示本次 B 控制身份不可用；不允许据此接管或重新领取。
var ErrRuntimeHostParallelBatchSecondV2Control = errors.New("parallel batch second V2 host control unavailable or changed")

// RuntimeHostParallelBatchSecondSelectionV2 只绑定本次原第二项声明，不证明历史验收、真实准备、进程活性或首启授权。
// 第一项配置只核原身份；不装配、探测或使用其 Provider。原 selected-task 仍用于停止通道。
type RuntimeHostParallelBatchSecondSelectionV2 struct {
	Version            int                                         `json:"version"`
	PlanMode           string                                      `json:"plan_mode"`
	Ordinal            int                                         `json:"ordinal"`
	AcceptedPrefix     int                                         `json:"accepted_prefix"`
	Total              int                                         `json:"total"`
	Task               RuntimeHostSelectedTask                     `json:"task"`
	GoalTaskID         TaskID                                      `json:"goal_task_id"`
	GoalRevision       uint64                                      `json:"goal_revision"`
	WorkspaceHash      string                                      `json:"workspace_hash"`
	BatchDigest        string                                      `json:"batch_digest"`
	BatchPlanRef       contract.Ref                                `json:"batch_plan_ref"`
	ReviewedPlanDigest string                                      `json:"reviewed_plan_digest"`
	Definition         WorkflowDefinitionRef                       `json:"definition"`
	TargetPinDigest    string                                      `json:"target_pin_digest"`
	ConfigFingerprints [2]string                                   `json:"config_fingerprints"`
	RowCap             uint64                                      `json:"row_cap"`
	TotalCap           uint64                                      `json:"total_cap"`
	SecondSource       task.GoalParallelBatchSecondSourceBindingV1 `json:"second_source"`
}

type runtimeHostParallelBatchSecondSelectionReceiptV2 struct {
	HostID    string                                    `json:"host_id"`
	Selection RuntimeHostParallelBatchSecondSelectionV2 `json:"selection"`
}

func (s RuntimeHostParallelBatchSecondSelectionV2) admissionPins() RuntimeHostParallelBatchSecondV2AdmissionPins {
	source := s.SecondSource
	return RuntimeHostParallelBatchSecondV2AdmissionPins{TaskID: s.Task.Task, PreparedRevision: s.Task.Revision,
		WorkflowID: workflow.ID(s.Task.Workflow), DefinitionRevision: s.Task.DefinitionRevision, BatchPlanDomainDigest: s.BatchDigest,
		BatchPlanSHA256: s.BatchPlanRef.SHA256, TargetPinDigest: s.TargetPinDigest, SourceReceiptSHA256: source.SourceReceiptRef.SHA256,
		SourceReviewDomainDigest: source.SourceReviewDomainDigest, MaterialSHA256: source.MaterialRef.SHA256,
		MaterialDomainDigest: source.MaterialDomainDigest, AcceptedProofDigest: source.AcceptedProofDigest}
}

func (s RuntimeHostParallelBatchSecondSelectionV2) identity() workflow.TaskParallelBatchSecondIdentityV2 {
	source := s.SecondSource
	return workflow.TaskParallelBatchSecondIdentityV2{WorkspaceHash: s.WorkspaceHash, TaskID: string(s.Task.Task),
		AuthorizedRevision: s.Task.Revision - 1, BatchPlanRef: s.BatchPlanRef, BatchPlanDomainDigest: s.BatchDigest, Ordinal: s.Ordinal,
		ReviewedPlanDigest: s.ReviewedPlanDigest, Definition: s.Definition, ConfigFingerprint: s.ConfigFingerprints[1],
		TargetPinDigest: s.TargetPinDigest, RowCap: s.RowCap, TotalCap: s.TotalCap,
		Source: workflow.TaskParallelBatchSecondSourceBindingV1{Version: source.Version, GoalTaskID: string(source.GoalTaskID),
			GoalRevision: source.GoalRevision, SourceTaskID: string(source.SourceTaskID), SourceTaskRevision: source.SourceTaskRevision,
			SourceWorkflowID: workflow.ID(source.SourceWorkflowID), SourceReceiptRef: source.SourceReceiptRef,
			SourceReviewDomainDigest: source.SourceReviewDomainDigest, AcceptedProofDigest: source.AcceptedProofDigest,
			MaterialRef: source.MaterialRef, MaterialDomainDigest: source.MaterialDomainDigest, Recipient: source.Recipient,
			RecipientPromptSHA256: source.RecipientPromptSHA256}}
}

// CheckRuntimeHostParallelBatchSecondSelectionV2 只核声明形状与唯一派生 WID；不读文件、状态或真实准备。
func CheckRuntimeHostParallelBatchSecondSelectionV2(s RuntimeHostParallelBatchSecondSelectionV2) error {
	if s.Version != 2 || s.PlanMode != task.GoalParallelBatchSecondBindingModeV2 || s.Ordinal != 2 ||
		s.AcceptedPrefix != 1 || s.Total != 2 || !hostctrl.ValidSelection(s.Task) ||
		s.GoalTaskID != s.SecondSource.GoalTaskID || s.GoalRevision != s.SecondSource.GoalRevision ||
		s.Definition.Revision != s.Task.DefinitionRevision || s.RowCap != 9 || s.TotalCap != 18 ||
		!runtimeHostParallelBatchDigestV1(s.ConfigFingerprints[0]) || s.ConfigFingerprints[0] == s.ConfigFingerprints[1] ||
		s.SecondSource.SourceReviewDomainDigest == s.SecondSource.MaterialDomainDigest ||
		CheckRuntimeHostParallelBatchSecondV2Pins(s.admissionPins()) != nil {
		return ErrRuntimeHostParallelBatchSecondV2Control
	}
	wid, err := workflow.TaskParallelBatchSecondWorkflowIDV2(s.identity())
	if err != nil || string(wid) != s.Task.Workflow {
		return ErrRuntimeHostParallelBatchSecondV2Control
	}
	return nil
}

// ReviewRuntimeHostParallelBatchSecondSelectionV2 复用同一严格原字节核验得到纯选择坐标；不核实际 App/Host 或授予权限。
func ReviewRuntimeHostParallelBatchSecondSelectionV2(pins RuntimeHostParallelBatchSecondV2AdmissionPins, original RuntimeHostParallelBatchSecondV2OriginalBytes) (RuntimeHostParallelBatchSecondSelectionV2, error) {
	var empty RuntimeHostParallelBatchSecondSelectionV2
	review, err := ReviewRuntimeHostParallelBatchSecondV2Admission(pins, original)
	if err != nil || !review.ReviewOnly || review.ExecutionAvailable || review.PreparedBindingVerified || review.WorkflowIdentityVerified {
		return empty, errors.Join(ErrRuntimeHostParallelBatchSecondV2Control, err)
	}
	var plan GoalParallelBatchPlanV1
	var receipt GoalParallelBatchPredecessorSourceReceiptV1
	if decodeGoalParallelBatchJSONV1(original.BatchPlan, &plan) != nil || len(plan.Items) != 2 ||
		decodeGoalParallelBatchJSONV1(original.SourceReceipt, &receipt) != nil {
		return empty, ErrRuntimeHostParallelBatchSecondV2Control
	}
	row := plan.Items[1]
	source := receipt.AcceptedA.Anchor
	selected := RuntimeHostParallelBatchSecondSelectionV2{Version: 2, PlanMode: task.GoalParallelBatchSecondBindingModeV2,
		Ordinal: 2, AcceptedPrefix: 1, Total: 2, Task: RuntimeHostSelectedTask{Task: pins.TaskID, Revision: pins.PreparedRevision,
			Workflow: string(pins.WorkflowID), DefinitionRevision: pins.DefinitionRevision}, GoalTaskID: plan.GoalTaskID,
		GoalRevision: plan.GoalRevision, WorkspaceHash: plan.WorkspaceHash, BatchDigest: pins.BatchPlanDomainDigest,
		BatchPlanRef: runtimeHostBatchSecondV2Ref(original.BatchPlan), ReviewedPlanDigest: row.Plan.Digest,
		Definition: row.Definition, TargetPinDigest: pins.TargetPinDigest, ConfigFingerprints: review.ConfigFingerprints,
		RowCap: row.MaxModelRequests, TotalCap: plan.MaxModelRequests,
		SecondSource: task.GoalParallelBatchSecondSourceBindingV1{Version: receipt.Version, GoalTaskID: receipt.GoalTaskID,
			GoalRevision: receipt.GoalRevision, SourceTaskID: source.TaskID, SourceTaskRevision: source.TaskRevision,
			SourceWorkflowID: string(source.WorkflowID), SourceReceiptRef: review.SourceReceiptRef,
			SourceReviewDomainDigest: pins.SourceReviewDomainDigest, AcceptedProofDigest: review.AcceptedProofDigest,
			MaterialRef: review.MaterialRef, MaterialDomainDigest: pins.MaterialDomainDigest, Recipient: receipt.Recipient,
			RecipientPromptSHA256: receipt.RecipientPromptSHA256}}
	if selected.admissionPins() != pins || CheckRuntimeHostParallelBatchSecondSelectionV2(selected) != nil {
		return empty, ErrRuntimeHostParallelBatchSecondV2Control
	}
	return selected, nil
}

// runtimeHostBatchSecondScopesV2 拒绝默认、别名、真实项目或宽配置，不读取凭据或装配模型。
func runtimeHostBatchSecondScopesV2(input GoalParallelBatchScopeV1, selection RuntimeHostParallelBatchSecondSelectionV2) (scopes [2]TaskScope, targets [2]GoalParallelBatchTargetPinV1, err error) {
	if err = CheckRuntimeHostParallelBatchSecondSelectionV2(selection); err != nil {
		return
	}
	for i, cfg := range input.Configs {
		var hash string
		scopes[i], hash, err = taskParallelExecutionScopeV2(TaskScope{Workspace: input.Workspace, StateDir: input.StateDir, Config: cfg})
		if err != nil || hash != selection.WorkspaceHash || scopes[i].Workspace != input.Workspace ||
			scopes[i].StateDir != input.StateDir || cfg.Fingerprint() != selection.ConfigFingerprints[i] {
			err = ErrRuntimeHostParallelBatchSecondV2Control
			return
		}
		targets[i], err = validateGoalParallelBatchConfigV1(i+1, cfg)
		if err != nil {
			return
		}
	}
	digest, e := canonicaljson.Fingerprint(goalParallelBatchTargetDomainV1, targets[1])
	if e != nil || digest != selection.TargetPinDigest {
		err = ErrRuntimeHostParallelBatchSecondV2Control
	}
	return
}

// 对已经存在的精确根和原新 Host 目录核物理身份；没有任何创建路径。
func runtimeHostBatchSecondRootV2(input GoalParallelBatchScopeV1, hostID string, selection RuntimeHostParallelBatchSecondSelectionV2, root *os.Root) (RuntimeHostControlScope, os.FileInfo, os.FileInfo, error) {
	var empty RuntimeHostControlScope
	if root == nil || !ValidRuntimeHostControlID(hostID) || strings.Trim(hostID, "0") == "" {
		return empty, nil, nil, ErrRuntimeHostParallelBatchSecondV2Control
	}
	if _, _, err := runtimeHostBatchSecondScopesV2(input, selection); err != nil {
		return empty, nil, nil, err
	}
	scope, err := ResolveRuntimeHostControlScope(input.Workspace, input.StateDir)
	if err != nil || root.Name() != hostctrl.ControlPath(scope, hostID) ||
		scope.Workspace != input.Workspace || scope.StateDir != input.StateDir {
		return empty, nil, nil, ErrRuntimeHostParallelBatchSecondV2Control
	}
	base, err := scope.OpenRuntimeHostControlBase(false)
	if err != nil {
		return empty, nil, nil, ErrRuntimeHostParallelBatchSecondV2Control
	}
	defer base.Close()
	bi, err := base.Stat(".")
	if err != nil || !bi.IsDir() || bi.Mode().Perm() != 0700 {
		return empty, nil, nil, ErrRuntimeHostParallelBatchSecondV2Control
	}
	ri, err := base.Lstat(hostID)
	if err != nil || !ri.IsDir() || ri.Mode().Perm() != 0700 {
		return empty, nil, nil, ErrRuntimeHostParallelBatchSecondV2Control
	}
	opened, err := root.Stat(".")
	pathInfo, pe := os.Lstat(root.Name())
	if err != nil || pe != nil || !opened.IsDir() || !pathInfo.IsDir() || opened.Mode().Perm() != 0700 ||
		pathInfo.Mode().Perm() != 0700 || !os.SameFile(ri, opened) || !os.SameFile(ri, pathInfo) {
		return empty, nil, nil, ErrRuntimeHostParallelBatchSecondV2Control
	}
	return scope, bi, ri, nil
}

// B 不得与旧 A 或旧 V2 关闭/代次证据共用一个控制身份。只查已知文件名，不扫描或重建旧控制。
func noRuntimeHostBatchSecondForeignReceiptsV2(root *os.Root) bool {
	for _, name := range []string{runtimeHostParallelBatchSelectionFileV1, runtimeHostV2QuiescenceFile, runtimeHostV2NormalCloseFile} {
		if _, err := root.Lstat(name); !errors.Is(err, os.ErrNotExist) {
			return false
		}
	}
	return true
}

func sameRuntimeHostBatchSecondFileV2(a, b os.FileInfo) bool {
	return a != nil && b != nil && os.SameFile(a, b) && a.Mode() == b.Mode() &&
		a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

// readRuntimeHostBatchSecondMarkerV2 只发现本次真实 A 固定叶的现时身份和内容；不能证明历史 inode 连续性或原 A 验收。
func readRuntimeHostBatchSecondMarkerV2(scope RuntimeHostControlScope) (os.FileInfo, error) {
	name, line, ok := goalParallelBatchTargetV1(1)
	if !ok || !scope.RuntimeHostWorkspaceUnchanged() {
		return nil, ErrRuntimeHostParallelBatchSecondV2Control
	}
	root, err := os.OpenRoot(scope.Workspace)
	if err != nil {
		return nil, ErrRuntimeHostParallelBatchSecondV2Control
	}
	defer root.Close()
	ri, err := root.Stat(".")
	if err != nil || !os.SameFile(hostctrl.WorkspaceIdentity(scope), ri) || ri.Mode().Perm() != 0700 {
		return nil, ErrRuntimeHostParallelBatchSecondV2Control
	}
	want := []byte(line + "\n")
	before, err := root.Lstat(name)
	if err != nil || !before.Mode().IsRegular() || before.Size() != int64(len(want)) {
		return nil, ErrRuntimeHostParallelBatchSecondV2Control
	}
	file, err := root.Open(name)
	if err != nil {
		return nil, ErrRuntimeHostParallelBatchSecondV2Control
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !sameRuntimeHostBatchSecondFileV2(before, opened) {
		return nil, ErrRuntimeHostParallelBatchSecondV2Control
	}
	body, err := io.ReadAll(io.LimitReader(file, int64(len(want)+1)))
	after, ae := file.Stat()
	last, le := root.Lstat(name)
	if err != nil || ae != nil || le != nil || !bytes.Equal(body, want) ||
		!sameRuntimeHostBatchSecondFileV2(before, after) || !sameRuntimeHostBatchSecondFileV2(before, last) ||
		!scope.RuntimeHostWorkspaceUnchanged() {
		return nil, ErrRuntimeHostParallelBatchSecondV2Control
	}
	return last, nil
}

func readRuntimeHostParallelBatchSecondSelectionV2(root *os.Root, hostID string) (RuntimeHostParallelBatchSecondSelectionV2, os.FileInfo, error) {
	var empty RuntimeHostParallelBatchSecondSelectionV2
	if root == nil || !ValidRuntimeHostControlID(hostID) {
		return empty, nil, ErrRuntimeHostParallelBatchSecondV2Control
	}
	before, err := root.Lstat(runtimeHostParallelBatchSecondSelectionFileV2)
	if err != nil || !validRuntimeHostV2EvidenceFile(before) {
		return empty, nil, ErrRuntimeHostParallelBatchSecondV2Control
	}
	body, err := hostctrl.ReadReceipt(root, runtimeHostParallelBatchSecondSelectionFileV2, runtimeHostParallelBatchSecondSelectionMaxV2)
	after, ae := root.Lstat(runtimeHostParallelBatchSecondSelectionFileV2)
	if err != nil || ae != nil || !validRuntimeHostV2EvidenceFile(after) || !sameRuntimeHostBatchSecondFileV2(before, after) {
		return empty, nil, ErrRuntimeHostParallelBatchSecondV2Control
	}
	var receipt runtimeHostParallelBatchSecondSelectionReceiptV2
	if json.Unmarshal(body, &receipt) != nil || receipt.HostID != hostID || CheckRuntimeHostParallelBatchSecondSelectionV2(receipt.Selection) != nil {
		return empty, nil, ErrRuntimeHostParallelBatchSecondV2Control
	}
	exact, err := canonicaljson.Marshal(receipt)
	if err != nil || !bytes.Equal(body, exact) {
		return empty, nil, ErrRuntimeHostParallelBatchSecondV2Control
	}
	return receipt.Selection, after, nil
}

// WriteRuntimeHostParallelBatchSecondSelectionV2 只供未来明确新 Host 的独占登记；不创建根、普通选择或锁，不启动任何任务。
// 调用方必须先从真实未附着 B 与已验收 A 校验来源，只有本次新 Host 的原选择可以写此专属回执。
func WriteRuntimeHostParallelBatchSecondSelectionV2(ctx context.Context, input GoalParallelBatchScopeV1, root *os.Root, hostID string, selection RuntimeHostParallelBatchSecondSelectionV2) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	scope, _, ri, err := runtimeHostBatchSecondRootV2(input, hostID, selection, root)
	if err != nil || !noRuntimeHostBatchSecondForeignReceiptsV2(root) {
		return ErrRuntimeHostParallelBatchSecondV2Control
	}
	observed, err := hostctrl.ReadObservation(root, hostID)
	if err != nil || observed.ScopeRecorded || observed.CloseRecorded || observed.SelectedTask == nil || *observed.SelectedTask != selection.Task {
		return ErrRuntimeHostParallelBatchSecondV2Control
	}
	if observed.StopRequestRecorded {
		return context.Canceled
	}
	if _, err := readRuntimeHostBatchSecondMarkerV2(scope); err != nil {
		return err
	}
	scopes, targets, err := runtimeHostBatchSecondScopesV2(input, selection)
	if err != nil {
		return err
	}
	if err := checkGoalParallelBatchTargetAbsentV1(scopes[1], targets[1]); err != nil {
		return err
	}
	oldInfo, err := root.Lstat(hostctrl.SelectionFile)
	if err != nil || !validRuntimeHostV2EvidenceFile(oldInfo) {
		return ErrRuntimeHostParallelBatchSecondV2Control
	}
	body, err := canonicaljson.Marshal(runtimeHostParallelBatchSecondSelectionReceiptV2{HostID: hostID, Selection: selection})
	if err != nil || len(body) == 0 || len(body) > runtimeHostParallelBatchSecondSelectionMaxV2 {
		return ErrRuntimeHostParallelBatchSecondV2Control
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	file, err := root.OpenFile(runtimeHostParallelBatchSecondSelectionFileV2, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	n, we := file.Write(body)
	se := file.Sync()
	fi, ie := file.Stat()
	ce := file.Close()
	if n != len(body) || we != nil || se != nil || ie != nil || ce != nil || !validRuntimeHostV2EvidenceFile(fi) {
		return errors.Join(ErrRuntimeHostParallelBatchSecondV2Control, we, se, ie, ce)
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
	_, _, afterRoot, err := runtimeHostBatchSecondRootV2(input, hostID, selection, root)
	got, afterFile, re := readRuntimeHostParallelBatchSecondSelectionV2(root, hostID)
	afterOld, oe := root.Lstat(hostctrl.SelectionFile)
	obs, obErr := hostctrl.ReadObservation(root, hostID)
	if err != nil || re != nil || oe != nil || obErr != nil || !os.SameFile(ri, afterRoot) ||
		!sameRuntimeHostBatchSecondFileV2(fi, afterFile) || !sameRuntimeHostBatchSecondFileV2(oldInfo, afterOld) ||
		!validRuntimeHostV2EvidenceFile(afterOld) || got != selection || obs.ScopeRecorded || obs.CloseRecorded ||
		obs.StopRequestRecorded || obs.SelectedTask == nil || *obs.SelectedTask != selection.Task ||
		!noRuntimeHostBatchSecondForeignReceiptsV2(root) {
		return ErrRuntimeHostParallelBatchSecondV2Control
	}
	return ctx.Err()
}

// RuntimeHostParallelBatchSecondV2ClaimGate 借用同一真实新 Host 的控制根；不拥有根或创建资源。
// 原 workspace/instance 租约、实际 Task/Goal/原 A 来源及唯一 schema4 ledger CAS 由调用方持有并核对。
// 空 marker、目录、纯选择或本句柄都不证明其他进程存活、授权接管或新一代执行。
type RuntimeHostParallelBatchSecondV2ClaimGate struct {
	scope                                                              RuntimeHostControlScope
	root                                                               *os.Root
	hostID                                                             string
	selection                                                          RuntimeHostParallelBatchSecondSelectionV2
	baseInfo, rootInfo, selectionInfo, batchInfo, lockInfo, markerInfo os.FileInfo
}

// OpenRuntimeHostParallelBatchSecondV2ClaimGate 只读既有本次真实新控制根，先核 B 缺失和 A 现时物理标记。
// 不可用于重新打开已领取或曾运行的 Task；真实未开始证据及历史 source 必须由上层锁内严格核验。
func OpenRuntimeHostParallelBatchSecondV2ClaimGate(ctx context.Context, input GoalParallelBatchScopeV1, hostID string, selection RuntimeHostParallelBatchSecondSelectionV2, root *os.Root) (*RuntimeHostParallelBatchSecondV2ClaimGate, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	scope, bi, ri, err := runtimeHostBatchSecondRootV2(input, hostID, selection, root)
	if err != nil || !noRuntimeHostBatchSecondForeignReceiptsV2(root) {
		return nil, ErrRuntimeHostParallelBatchSecondV2Control
	}
	si, err := root.Lstat(hostctrl.SelectionFile)
	if err != nil || !validRuntimeHostV2EvidenceFile(si) {
		return nil, ErrRuntimeHostParallelBatchSecondV2Control
	}
	got, ti, err := readRuntimeHostParallelBatchSecondSelectionV2(root, hostID)
	if err != nil || got != selection {
		return nil, ErrRuntimeHostParallelBatchSecondV2Control
	}
	li, err := root.Lstat(HostControlDispatchLock)
	if err != nil || !validRuntimeHostV2EvidenceFile(li) || li.Size() != 0 {
		return nil, ErrRuntimeHostParallelBatchSecondV2Control
	}
	mi, err := readRuntimeHostBatchSecondMarkerV2(scope)
	if err != nil {
		return nil, err
	}
	scopes, targets, err := runtimeHostBatchSecondScopesV2(input, selection)
	if err != nil {
		return nil, err
	}
	if err := checkGoalParallelBatchTargetAbsentV1(scopes[1], targets[1]); err != nil {
		return nil, err
	}
	gate := &RuntimeHostParallelBatchSecondV2ClaimGate{scope: scope, root: root, hostID: hostID, selection: selection,
		baseInfo: bi, rootInfo: ri, selectionInfo: si, batchInfo: ti, lockInfo: li, markerInfo: mi}
	if err := gate.check(ctx); err != nil {
		return nil, err
	}
	return gate, nil
}

func (gate *RuntimeHostParallelBatchSecondV2ClaimGate) LaunchRecord() workflow.HostLaunchRecordV1 {
	if gate == nil || gate.root == nil {
		return workflow.HostLaunchRecordV1{}
	}
	return workflow.HostLaunchRecordV1{LaunchSHA256: taskParallelEvidenceDigestV2([]byte("cairn-host-launch-v1:" + gate.hostID)), PreparedRevision: gate.selection.Task.Revision}
}

func (gate *RuntimeHostParallelBatchSecondV2ClaimGate) sameControlFiles() bool {
	same := func(name string, original os.FileInfo) bool {
		info, err := gate.root.Lstat(name)
		return err == nil && validRuntimeHostV2EvidenceFile(info) && sameRuntimeHostBatchSecondFileV2(original, info)
	}
	return same(hostctrl.SelectionFile, gate.selectionInfo) && same(runtimeHostParallelBatchSecondSelectionFileV2, gate.batchInfo) &&
		same(HostControlDispatchLock, gate.lockInfo)
}

// check 只核本次控制与 A 标记；不能替代真实持有的工作区/实例租约或在任何旧领用上补领。
func (gate *RuntimeHostParallelBatchSecondV2ClaimGate) check(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if gate == nil || gate.root == nil || !gate.scope.RuntimeHostWorkspaceUnchanged() ||
		CheckRuntimeHostParallelBatchSecondSelectionV2(gate.selection) != nil {
		return ErrRuntimeHostParallelBatchSecondV2Control
	}
	base, err := gate.scope.OpenRuntimeHostControlBase(false)
	if err != nil {
		return ErrRuntimeHostParallelBatchSecondV2Control
	}
	defer base.Close()
	bi, err := base.Stat(".")
	if err != nil || !bi.IsDir() || bi.Mode().Perm() != 0700 || !os.SameFile(bi, gate.baseInfo) {
		return ErrRuntimeHostParallelBatchSecondV2Control
	}
	ri, err := base.Lstat(gate.hostID)
	if err != nil || !ri.IsDir() || ri.Mode().Perm() != 0700 || !os.SameFile(ri, gate.rootInfo) {
		return ErrRuntimeHostParallelBatchSecondV2Control
	}
	opened, err := gate.root.Stat(".")
	path, pe := os.Lstat(gate.root.Name())
	if err != nil || pe != nil || !opened.IsDir() || !path.IsDir() || opened.Mode().Perm() != 0700 || path.Mode().Perm() != 0700 ||
		!os.SameFile(ri, opened) || !os.SameFile(ri, path) || !gate.sameControlFiles() || !noRuntimeHostBatchSecondForeignReceiptsV2(gate.root) {
		return ErrRuntimeHostParallelBatchSecondV2Control
	}
	old, err := hostctrl.ReadObservation(gate.root, gate.hostID)
	if err != nil || old.ScopeRecorded || old.SelectedTask == nil || *old.SelectedTask != gate.selection.Task || old.CloseRecorded {
		return ErrRuntimeHostParallelBatchSecondV2Control
	}
	if old.StopRequestRecorded {
		return context.Canceled
	}
	selected, _, err := readRuntimeHostParallelBatchSecondSelectionV2(gate.root, gate.hostID)
	if err != nil || selected != gate.selection || !gate.sameControlFiles() {
		return ErrRuntimeHostParallelBatchSecondV2Control
	}
	marker, err := readRuntimeHostBatchSecondMarkerV2(gate.scope)
	if err != nil || !sameRuntimeHostBatchSecondFileV2(gate.markerInfo, marker) {
		return ErrRuntimeHostParallelBatchSecondV2Control
	}
	return ctx.Err()
}

// checkPlanScopes 只比对调用方已经核验的原计划/配置和本次 scoped 控制。不会读取 Task、数据库或来源正文。
func (gate *RuntimeHostParallelBatchSecondV2ClaimGate) checkPlanScopes(ctx context.Context, input GoalParallelBatchScopeV1, plan GoalParallelBatchPlanV1) ([2]TaskScope, error) {
	var empty [2]TaskScope
	if err := gate.check(ctx); err != nil {
		return empty, err
	}
	selected := gate.selection
	if err := validateGoalParallelBatchFrozenPlanV1(plan); err != nil {
		return empty, err
	}
	digest, err := canonicaljson.Fingerprint(goalParallelBatchDigestDomainV1, plan)
	if err != nil || digest != selected.BatchDigest || plan.WorkspaceHash != selected.WorkspaceHash ||
		plan.GoalTaskID != selected.GoalTaskID || plan.GoalRevision != selected.GoalRevision ||
		len(plan.Items) != 2 || plan.MaxModelRequests != selected.TotalCap {
		return empty, ErrTaskConflict
	}
	a, b := plan.Items[0], plan.Items[1]
	if a.TaskID != selected.SecondSource.SourceTaskID || b.TaskID != selected.Task.Task ||
		b.Definition != selected.Definition || b.Plan.Digest != selected.ReviewedPlanDigest || b.Plan.TaskRevision != 1 ||
		b.MaxModelRequests != selected.RowCap || a.MaxModelRequests != 9 || b.TargetPinDigest != selected.TargetPinDigest ||
		a.PredecessorRule != nil || b.PredecessorRule == nil || b.PredecessorRule.SourceOrdinal != 1 ||
		b.PredecessorRule.Recipient != selected.SecondSource.Recipient {
		return empty, ErrTaskConflict
	}
	scopes, targets, err := runtimeHostBatchSecondScopesV2(input, selected)
	if err != nil {
		return empty, err
	}
	for i, scope := range scopes {
		if scope.Workspace != gate.scope.Workspace || scope.StateDir != gate.scope.StateDir ||
			targets[i] != plan.Items[i].Target || scope.Config.Fingerprint() != plan.Items[i].ConfigFingerprint {
			return empty, ErrTaskConflict
		}
	}
	return scopes, ctx.Err()
}

// checkBatchSecondFirstTarget 明确供新 B 首次挂接/研究及 writer 领取前使用。之后只允许由独立执行证据核 B 自己新标记。
func (gate *RuntimeHostParallelBatchSecondV2ClaimGate) checkBatchSecondFirstTarget(ctx context.Context, input GoalParallelBatchScopeV1, plan GoalParallelBatchPlanV1) error {
	scopes, err := gate.checkPlanScopes(ctx, input, plan)
	if err != nil {
		return err
	}
	if err := checkGoalParallelBatchTargetAbsentV1(scopes[1], plan.Items[1].Target); err != nil {
		return err
	}
	return gate.check(ctx)
}

// checkBatchSecondBinding 比较真实 Task 的准备 rev2 或挂接 rev3 及冻结来源；不承担跨库 CAS 或原 A 完整验收验证。
func (gate *RuntimeHostParallelBatchSecondV2ClaimGate) checkBatchSecondBinding(ctx context.Context, input GoalParallelBatchScopeV1, current task.Task, plan GoalParallelBatchPlanV1, attached bool) error {
	scopes, err := gate.checkPlanScopes(ctx, input, plan)
	if err != nil {
		return err
	}
	selected := gate.selection
	row := plan.Items[1]
	b := current.WorkflowBinding
	wantRev := uint64(2)
	if attached {
		wantRev = 3
	}
	if current.ValidateSchema() != nil || current.ID != selected.Task.Task || current.Revision != wantRev ||
		current.State != task.Active || current.WorkspaceHash != plan.WorkspaceHash || current.Completion != nil ||
		current.Definition.IssueSource != nil || current.Definition.AcceptanceDigest != row.AcceptanceDigest ||
		b == nil || b.GoalParallelBatch == nil || b.GoalParallelBatch.SecondSource == nil ||
		b.WorkflowID != selected.Task.Workflow || b.Attached != attached || *b.GoalParallelBatch.SecondSource != selected.SecondSource {
		return ErrTaskConflict
	}
	if attached {
		if b.ValidateGoalParallelBatchSecondAttachedV2() != nil {
			return ErrTaskConflict
		}
	} else if b.ValidateGoalParallelBatchSecondV2() != nil {
		return ErrTaskConflict
	}
	identity, err := goalParallelBatchSecondIdentityPinsV2(current, *b)
	if err != nil || identity != selected.identity() {
		return ErrTaskConflict
	}
	wid, err := workflow.TaskParallelBatchSecondWorkflowIDV2(identity)
	if err != nil || string(wid) != b.WorkflowID {
		return ErrTaskConflict
	}
	if !attached {
		if err := checkGoalParallelBatchTargetAbsentV1(scopes[1], row.Target); err != nil {
			return err
		}
	}
	return gate.check(ctx)
}

// WithHostClaimGate 只把调用方在真实租约中已核对的一次 schema4 typed CAS 与原 stop 序列化。
// 原入场锁获取有界，不在回调中装配/运行模型、等待 Run 或跨库补领。回调错误/回执不明皆不重试。
func (gate *RuntimeHostParallelBatchSecondV2ClaimGate) WithHostClaimGate(ctx context.Context, appendClaim func() error) error {
	if appendClaim == nil {
		return ErrRuntimeHostParallelBatchSecondV2Control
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
		return fmt.Errorf("parallel batch second claim may be committed; inspect exact original history: %w", err)
	}
	return nil
}
