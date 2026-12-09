// [INPUT]: 仅接受内部生成的排练标识与冻结合成审批。
// [OUTPUT]: 私有留存和只读工作流状态。
// [POS]: 合成排练 App 入口，不执行恢复、模型或命令。
// Author: fxbin
package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/ports"
	"github.com/fxbin/cairn/internal/runtime/sandboxeval"
	"github.com/fxbin/cairn/internal/runtime/userdir"
	"runtime"
	"unicode"
)

// isolatedRehearsalReceiptName 是成功到达人工门后最后写入的索引。
const isolatedRehearsalReceiptName = "receipt.json"

// isolatedRehearsalReceipt 将排练标识映射到固定包内的一条工作流。
type isolatedRehearsalReceipt struct {
	Permit     IsolatedRehearsalApproval `json:"permit"`
	WorkflowID string                    `json:"workflow_id"`
}

// newIsolatedRehearsalFixture 保持默认的临时目录；只有显式选择才持久化。
func newIsolatedRehearsalFixture(ctx context.Context, retain bool, launch string) (*sandboxeval.WorkflowFixture, error) {
	if !retain {
		return sandboxeval.NewWorkflowFixture(ctx)
	}
	parent, err := retainedIsolatedRehearsalParent()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(parent, 0700); err != nil {
		return nil, err
	}
	if err := checkIsolatedRehearsalDir(parent, true); err != nil {
		return nil, err
	}
	return sandboxeval.NewPrivateWorkflowFixture(ctx, parent, launch)
}

// retainedIsolatedRehearsalParent 从 Cairn 私有用户根派生，不接受工作区参数。
func retainedIsolatedRehearsalParent() (string, error) {
	p, err := userdir.Path("isolated-rehearsals")
	if err != nil {
		return "", err
	}
	if runtime.GOOS == "darwin" && strings.IndexFunc(p, func(r rune) bool { return unicode.IsSpace(r) || r == 34 || r == 39 }) >= 0 {
		return "", errors.New("retained rehearsal path is incompatible with the macOS command sandbox")
	}
	return p, nil
}

// checkIsolatedRehearsalDir 在重新打开之前拒绝符号链接和非私有根。
func checkIsolatedRehearsalDir(path string, private bool) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	if !info.IsDir() || real != path || (private && info.Mode().Perm() != 0700) {
		return errors.New("retained rehearsal directory is not a canonical private bundle")
	}
	return nil
}

// writeIsolatedRehearsalReceipt 原子公开已完成的留存索引，索引没有权限效力。
func writeIsolatedRehearsalReceipt(root string, permit IsolatedRehearsalApproval, workflowID string) error {
	data, err := json.Marshal(isolatedRehearsalReceipt{Permit: permit, WorkflowID: workflowID})
	if err != nil {
		return err
	}
	temp := filepath.Join(root, "receipt.pending")
	if err := os.WriteFile(temp, data, 0600); err != nil {
		return err
	}
	return os.Rename(temp, filepath.Join(root, isolatedRehearsalReceiptName))
}

// IsolatedRehearsalStatus 包含只读事实和等待人工决定时的证据摘要。
type IsolatedRehearsalStatus struct {
	LaunchID       string             `json:"launch_id"`
	EvidenceDigest string             `json:"evidence_digest,omitempty"`
	Workflow       WorkflowStatusView `json:"workflow"`
}

// ReadIsolatedWorkflowRehearsal 仅打开现有状态并核对当前身份，不调度工作。
func ReadIsolatedWorkflowRehearsal(ctx context.Context, launch string) (IsolatedRehearsalStatus, error) {
	scope, receipt, err := loadIsolatedRehearsal(launch)
	if err != nil {
		return IsolatedRehearsalStatus{}, err
	}
	return readIsolatedRehearsal(ctx, scope, receipt)
}

// readIsolatedRehearsal 由冷查和验收共用，不写入任何持久事实。
func readIsolatedRehearsal(ctx context.Context, scope WorkflowScope, receipt isolatedRehearsalReceipt) (IsolatedRehearsalStatus, error) {
	view, err := (Service{}).WorkflowStatus(ctx, scope.Workspace, scope.StateDir, scope.Config, workflow.ID(receipt.WorkflowID))
	if err != nil {
		return IsolatedRehearsalStatus{}, err
	}
	if view.WorkspaceHash != receipt.Permit.WorkspaceHash || view.Definition == nil ||
		string(view.Definition.ID) != isolatedRehearsalDefinition || view.Definition.Revision != isolatedRehearsalRevision {
		return IsolatedRehearsalStatus{}, errors.New("retained rehearsal workflow identity differs from its receipt")
	}
	status := IsolatedRehearsalStatus{LaunchID: receipt.Permit.LaunchID, Workflow: view}
	if view.Phase == "waiting_human" {
		status.EvidenceDigest, err = workflowVerificationDigest(view.Verification)
	}
	return status, err
}

// AcceptIsolatedWorkflowRehearsal 只接受当前固定人审门，不恢复 Worker 或程序。
func AcceptIsolatedWorkflowRehearsal(ctx context.Context, launch string, sequence uint64, digest string) (IsolatedRehearsalStatus, error) {
	scope, receipt, err := loadIsolatedRehearsal(launch)
	if err != nil {
		return IsolatedRehearsalStatus{}, err
	}
	status, err := readIsolatedRehearsal(ctx, scope, receipt)
	if err != nil {
		return IsolatedRehearsalStatus{}, err
	}
	view := status.Workflow
	if view.Phase != "waiting_human" || view.Sequence != sequence || digest == "" || digest != status.EvidenceDigest ||
		view.PendingReconcile != nil || len(view.RequiresReconcile) > 0 || view.ResumeIndex < 0 || view.ResumeIndex >= len(view.Steps) ||
		view.Steps[view.ResumeIndex].ID != "human" || view.ResumeIndex != len(view.Steps)-1 {
		return IsolatedRehearsalStatus{}, errors.New("retained rehearsal is not waiting for this verification decision")
	}
	blockedProvider := func(config.Config) (ports.Provider, error) {
		return nil, errors.New("retained rehearsal acceptance cannot start a model")
	}
	service := Service{isolatedRehearsal: true, NewProvider: blockedProvider}
	out, err := service.ApproveStep(ctx, WorkflowDecisionOptions{Scope: scope, WorkflowID: workflow.ID(view.WorkflowID),
		StepID: "human", Sequence: sequence, EvidenceDigest: digest, Reason: "explicit local synthetic rehearsal acceptance"})
	if err != nil {
		return IsolatedRehearsalStatus{}, err
	}
	return IsolatedRehearsalStatus{LaunchID: launch, Workflow: out.View}, nil
}

// loadIsolatedRehearsal 只读取有界私有索引，拒绝未完成包、前缀逃逸与符号链接。
func loadIsolatedRehearsal(launch string) (WorkflowScope, isolatedRehearsalReceipt, error) {
	var scope WorkflowScope
	var receipt isolatedRehearsalReceipt
	if len(launch) != 32 || strings.Trim(launch, "0123456789abcdef") != "" {
		return scope, receipt, errors.New("invalid isolated rehearsal launch ID")
	}
	parent, err := retainedIsolatedRehearsalParent()
	if err != nil {
		return scope, receipt, err
	}
	root := filepath.Join(parent, launch)
	scope = WorkflowScope{Workspace: filepath.Join(root, "worktree"), StateDir: filepath.Join(root, "state"), Config: isolatedRehearsalConfig()}
	for _, p := range []string{parent, root, scope.Workspace, scope.StateDir} {
		if err := checkIsolatedRehearsalDir(p, p == parent || p == root); err != nil {
			return scope, receipt, err
		}
	}
	for _, p := range []string{scope.Workspace, scope.StateDir} {
		if err := filepath.WalkDir(p, func(_ string, e os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if e.Type()&os.ModeSymlink != 0 || (!e.IsDir() && !e.Type().IsRegular()) {
				return errors.New("retained rehearsal contains a linked or special file")
			}
			return nil
		}); err != nil {
			return scope, receipt, err
		}
	}
	receiptPath := filepath.Join(root, isolatedRehearsalReceiptName)
	info, err := os.Lstat(receiptPath)
	if err != nil {
		return scope, receipt, err
	}
	const maxReceipt = 4096
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() > maxReceipt {
		return scope, receipt, errors.New("invalid retained rehearsal receipt file")
	}
	file, err := os.Open(receiptPath)
	if err != nil {
		return scope, receipt, err
	}
	defer file.Close()
	reader := json.NewDecoder(io.LimitReader(file, maxReceipt+1))
	reader.DisallowUnknownFields()
	if err := reader.Decode(&receipt); err != nil {
		return scope, receipt, fmt.Errorf("invalid retained rehearsal receipt: %w", err)
	}
	var extra json.RawMessage
	if err := reader.Decode(&extra); err != io.EOF || receipt.Permit.LaunchID != launch || receipt.WorkflowID == "" {
		return scope, receipt, errors.New("invalid retained rehearsal receipt identity")
	}
	permit := receipt.Permit
	permit.Digest = ""
	raw, err := json.Marshal(permit)
	if err != nil || receipt.Permit.Digest != fmt.Sprintf("sha256:%x", sha256.Sum256(raw)) {
		return scope, receipt, errors.New("invalid frozen rehearsal receipt digest")
	}
	return scope, receipt, nil
}
