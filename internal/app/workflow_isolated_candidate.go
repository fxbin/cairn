// [INPUT]: 内建排练标识、首轮冻结的候选锚点、现存工作流和独立合成对象。
// [OUTPUT]: 只在当前仍停原人审门且所有证据相同时返回原候选；不授予权限。
// [POS]: 复用 Workflow 和 Run 的只读重放，不补写旧快照或触发任何执行。
// Author: fxbin
package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/fxbin/cairn/internal/runtime/sandboxeval"
)

const (
	isolatedCandidateName  = "candidate.json"
	isolatedCandidateKind  = "isolated_candidate_v1"
	isolatedCandidateLimit = 4096
)

// isolatedCandidateAnchor 记录首次出具的确切候选，摘要只检测损坏，不替代授权或运行日志。
type isolatedCandidateAnchor struct {
	Kind           string                     `json:"kind"`
	LaunchID       string                     `json:"launch_id"`
	ApprovalDigest string                     `json:"approval_digest"`
	WorkflowID     string                     `json:"workflow_id"`
	Sequence       uint64                     `json:"sequence"`
	WorkerRunID    string                     `json:"worker_run_id"`
	ProgramRunID   string                     `json:"program_run_id"`
	ReviewRunID    string                     `json:"review_run_id"`
	Candidate      IsolatedRehearsalCandidate `json:"candidate"`
	Digest         string                     `json:"digest,omitempty"`
}

// isolatedCandidateBinding 将启动批准、实例序号和核验报告绑定到候选提交正文。
func isolatedCandidateBinding(approval, workflowID string, sequence uint64, digest string) [32]byte {
	return sha256.Sum256([]byte(fmt.Sprintf("%s\n%s\n%d\n%s\n", approval, workflowID, sequence, digest)))
}

// encodeIsolatedCandidate 使用唯一规范编码，避免重复字段或遗漏字段被静默接受。
func encodeIsolatedCandidate(anchor isolatedCandidateAnchor) ([]byte, error) {
	anchor.Digest = ""
	payload, err := json.Marshal(anchor)
	if err != nil {
		return nil, err
	}
	anchor.Digest = fmt.Sprintf("sha256:%x", sha256.Sum256(payload))
	return json.Marshal(anchor)
}

// writeIsolatedCandidate 在原有锁内先原子保存候选；外层 receipt 仍是整包最后的公开点。
func writeIsolatedCandidate(root string, permit IsolatedRehearsalApproval, view WorkflowStatusView, candidate IsolatedRehearsalCandidate) error {
	report := view.Verification
	data, err := encodeIsolatedCandidate(isolatedCandidateAnchor{
		Kind: isolatedCandidateKind, LaunchID: permit.LaunchID, ApprovalDigest: permit.Digest,
		WorkflowID: view.WorkflowID, Sequence: view.Sequence, Candidate: candidate,
		WorkerRunID: string(report.WorkerRunID), ProgramRunID: string(report.ProgramRunID), ReviewRunID: string(report.ReviewRunID),
	})
	if err != nil || len(data) > isolatedCandidateLimit {
		return errors.New("cannot encode isolated candidate anchor")
	}
	temp := filepath.Join(root, "candidate.pending")
	f, err := os.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(temp, filepath.Join(root, isolatedCandidateName))
}

// loadIsolatedCandidate 仅接收本次首轮留下的私有快照，拒绝缺失、损坏和旧包。
func loadIsolatedCandidate(bundle string) (isolatedCandidateAnchor, error) {
	var empty, anchor isolatedCandidateAnchor
	invalid := errors.New("missing or invalid isolated candidate anchor")
	root, err := os.OpenRoot(bundle)
	if err != nil {
		return empty, invalid
	}
	defer root.Close()
	st, err := root.Lstat(isolatedCandidateName)
	if err != nil || st.Mode() != 0600 || st.Size() > isolatedCandidateLimit {
		return empty, invalid
	}
	f, err := root.Open(isolatedCandidateName)
	if err != nil {
		return empty, invalid
	}
	defer f.Close()
	current, err := f.Stat()
	if err != nil || !os.SameFile(st, current) || current.Mode() != 0600 {
		return empty, invalid
	}
	data, err := io.ReadAll(io.LimitReader(f, isolatedCandidateLimit+1))
	if err != nil || int64(len(data)) != st.Size() || json.Unmarshal(data, &anchor) != nil || anchor.Kind != isolatedCandidateKind {
		return empty, invalid
	}
	raw, err := encodeIsolatedCandidate(anchor)
	if err != nil || !bytes.Equal(raw, data) {
		return empty, invalid
	}
	return anchor, nil
}

// readIsolatedCandidateWitness 交叉核对两份首轮记录和实际工作区，不接受任意路径。
func readIsolatedCandidateWitness(launch string) (isolatedCandidateAnchor, WorkflowScope, isolatedRehearsalReceipt, error) {
	var empty isolatedCandidateAnchor
	scope, r, err := loadIsolatedRehearsal(launch)
	if err != nil {
		return empty, scope, r, err
	}
	a, err := loadIsolatedCandidate(filepath.Dir(scope.StateDir))
	if err != nil {
		return empty, scope, r, err
	}
	c := a.Candidate
	if !r.Permit.CreateCandidate || a.LaunchID != launch || a.WorkflowID != r.WorkflowID || a.Sequence == 0 ||
		a.ApprovalDigest != r.Permit.Digest || c.ParentCommit != r.Permit.BaseCommit {
		return empty, scope, r, errors.New("isolated candidate approval mismatch")
	}
	_, hash, err := scope.resolve()
	if err != nil || hash != r.Permit.WorkspaceHash {
		return empty, scope, r, errors.New("isolated candidate workspace changed")
	}
	return a, scope, r, nil
}

// requireIsolatedCandidateEvidence 复核批准在定义中的原文及同一次三段核验证据。
func requireIsolatedCandidateEvidence(a isolatedCandidateAnchor, scope WorkflowScope, r isolatedRehearsalReceipt, status IsolatedRehearsalStatus) error {
	c := a.Candidate
	view := status.Workflow
	if view.WorkflowID != a.WorkflowID || view.Sequence != a.Sequence || view.Phase != "waiting_human" || view.Finished ||
		view.PendingReconcile != nil || len(view.RequiresReconcile) != 0 || view.PendingApproval != nil ||
		view.ResumeIndex != 3 || len(view.Steps) != 4 || view.Steps[3].ID != "human" || view.Verification == nil || c.EvidenceDigest != status.EvidenceDigest {
		return errors.New("isolated candidate workflow evidence changed")
	}
	definition, err := readWorkflowDefinitionArtifact(scope.StateDir, view.WorkspaceHash, *view.Definition)
	if err != nil {
		return err
	}
	approval, err := json.Marshal(r.Permit)
	if err != nil || len(definition.Nodes) != len(view.Steps) || definition.Nodes[0].Prompt != isolatedRehearsalWorkerPrompt+string(approval) {
		return errors.New("isolated candidate approval differs from the frozen definition")
	}
	report := view.Verification
	program, checked := report.Scope.Object(workflowProgramCoverageID)
	review, reviewed := report.Scope.Object(workflowReviewCoverageID)
	binding := isolatedCandidateBinding(a.ApprovalDigest, a.WorkflowID, a.Sequence, status.EvidenceDigest)
	if !checked || !reviewed || c.Observation == "" || program.Version != c.Observation || review.Version != c.Observation ||
		c.Binding != fmt.Sprintf("sha256:%x", binding) || view.Steps[0].RunID != report.WorkerRunID ||
		view.Steps[1].RunID != report.ProgramRunID || view.Steps[2].RunID != report.ReviewRunID ||
		a.WorkerRunID != string(report.WorkerRunID) || a.ProgramRunID != string(report.ProgramRunID) || a.ReviewRunID != string(report.ReviewRunID) {
		return errors.New("isolated candidate run or observation mismatch")
	}
	if err := requireCurrentWorkflowVerification(scope.Workspace, scope.Config, report); err != nil {
		return err
	}
	return nil
}

// ReadIsolatedWorkflowCandidate 在合成状态前后两次取样之间核验原候选。
// 不获取可能新建文件的执行锁；只证明本次观察的对应关系，不签发后续操作许可。
func ReadIsolatedWorkflowCandidate(ctx context.Context, launch string) (IsolatedWorkflowRehearsal, error) {
	var empty IsolatedWorkflowRehearsal
	anchor, scope, receipt, err := readIsolatedCandidateWitness(launch)
	if err != nil {
		return empty, err
	}
	files, err := captureCandidateState(scope, receipt.Permit.WorkspaceHash)
	if err != nil {
		return empty, err
	}
	status, err := replayCandidateState(ctx, scope, receipt, files)
	if err != nil {
		return empty, err
	}
	if err := requireIsolatedCandidateEvidence(anchor, scope, receipt, status); err != nil {
		return empty, err
	}
	c := anchor.Candidate
	binding := isolatedCandidateBinding(anchor.ApprovalDigest, anchor.WorkflowID, anchor.Sequence, c.EvidenceDigest)
	dir, err := sandboxeval.VerifyFixtureCandidate(filepath.Dir(scope.StateDir), sandboxeval.FixtureCandidate{
		Parent: c.ParentCommit, Tree: c.Tree, Commit: c.Commit, FileMode: c.FileMode,
	}, binding)
	if err != nil {
		return empty, err
	}
	if err := requireObservedWorkflowVersion(dir, scope.Config, c.Observation); err != nil {
		return empty, err
	}
	again, _, _, err := readIsolatedCandidateWitness(launch)
	if err != nil {
		return empty, err
	}
	if anchor != again {
		return empty, errors.New("isolated candidate changed during verification")
	}
	if err := requireUnchangedCandidateState(scope, receipt.Permit.WorkspaceHash, files); err != nil {
		return empty, err
	}
	return IsolatedWorkflowRehearsal{
		LaunchID: anchor.LaunchID, ApprovalDigest: anchor.ApprovalDigest, BaseCommit: c.ParentCommit,
		Phase: "waiting_human", Sequence: anchor.Sequence, WorkflowID: anchor.WorkflowID,
		WorkerRunID: anchor.WorkerRunID, ProgramRunID: anchor.ProgramRunID, ReviewRunID: anchor.ReviewRunID, Candidate: &c,
	}, nil
}
