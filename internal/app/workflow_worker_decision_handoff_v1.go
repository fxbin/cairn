//go:build darwin || linux

// [INPUT]: 原显式 V2 交接、成功只读源、稳定待 Writer、精确有界提案审阅。
// [OUTPUT]: 独立持久问题/D1/D2、冷查与确切未知提交事实。
// [POS]: 不改变 V2 执行协议；不接模型、不消费、不启动、不推进 Task/Goal 或人门。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package app

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/capabilities/task"
	tasksqlite "github.com/fxbin/cairn/internal/capabilities/task/sqlite"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/cairn/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/cairn/internal/domain"
	"github.com/fxbin/cairn/internal/runtime/lock"
)

const workerDecisionHandoffModeV1 = "worker-decision-handoff-proposal-v1"
const workerDecisionHandoffReviewDomainV1 = "cairn.app.worker-decision-handoff.review.v1"
const workerDecisionHandoffScopeDomainV1 = "cairn.app.worker-decision-handoff.state.v1"

// WorkerDecisionHandoffSelectionV1 固定原 Task/Workflow/Goal 及当前六事件研究头。
type WorkerDecisionHandoffSelectionV1 struct {
	TaskID             TaskID                               `json:"task_id"`
	TaskRevision       uint64                               `json:"task_revision"`
	WorkflowID         workflow.ID                          `json:"workflow_id"`
	GoalSequenceDigest string                               `json:"goal_sequence_digest"`
	SourceHead         workflow.WorkerDecisionHandoffHeadV1 `json:"source_head"`
}

// WorkerDecisionHandoffIntentV1 只接受明确问题录入、D1 提案或 D2 替代，非模型/人工确认。
type WorkerDecisionHandoffIntentV1 struct {
	Kind       string                                    `json:"kind"`
	Proposal   *workflow.WorkerDecisionHandoffProposalV1 `json:"proposal,omitempty"`
	Supersedes string                                    `json:"supersedes,omitempty"`
}

// WorkerDecisionHandoffAuthorityV1 所有权限均明确为否；局部历史不表示实际送达或验收。
type WorkerDecisionHandoffAuthorityV1 struct {
	ProposalOnly             bool `json:"proposal_only"`
	CoordinatorModelObserved bool `json:"coordinator_model_observed"`
	HumanApprovalObserved    bool `json:"human_approval_observed"`
	ConsumptionObserved      bool `json:"consumption_observed"`
	DispatchAuthorized       bool `json:"dispatch_authorized"`
	AcceptanceGranted        bool `json:"acceptance_granted"`
	TaskCompletionAuthorized bool `json:"task_completion_authorized"`
	MemoryWriteAuthorized    bool `json:"memory_write_authorized"`
}

type WorkerDecisionHandoffReviewV1 struct {
	Version       int                                    `json:"version"`
	Mode          string                                 `json:"mode"`
	Selection     WorkerDecisionHandoffSelectionV1       `json:"selection"`
	Source        workflow.WorkerDecisionHandoffSourceV1 `json:"source"`
	SourceDigest  string                                 `json:"source_digest"`
	Question      string                                 `json:"question"`
	Head          workflow.WorkerDecisionHandoffHeadV1   `json:"head"`
	IndexObserved bool                                   `json:"index_observed"`
	Intent        WorkerDecisionHandoffIntentV1          `json:"intent"`
	ReviewDigest  string                                 `json:"review_digest"`
	ReviewOnly    bool                                   `json:"review_only"`
	WorkerDecisionHandoffAuthorityV1
}

type WorkerDecisionHandoffRecordV1 struct {
	Version      int                                    `json:"version"`
	Mode         string                                 `json:"mode"`
	Attempted    *workflow.WorkerDecisionHandoffEventV1 `json:"attempted,omitempty"`
	Confirmed    bool                                   `json:"confirmed"`
	ReadbackHead workflow.WorkerDecisionHandoffHeadV1   `json:"readback_head"`
	WorkerDecisionHandoffAuthorityV1
}

type WorkerDecisionHandoffInspectionV1 struct {
	Version       int                                      `json:"version"`
	Mode          string                                   `json:"mode"`
	SourceDigest  string                                   `json:"source_digest"`
	IndexObserved bool                                     `json:"index_observed"`
	Status        string                                   `json:"status"`
	History       workflow.WorkerDecisionHandoffSnapshotV1 `json:"history"`
	ReviewOnly    bool                                     `json:"review_only"`
	WorkerDecisionHandoffAuthorityV1
}

func workerDecisionHandoffProposalOnlyV1() WorkerDecisionHandoffAuthorityV1 {
	return WorkerDecisionHandoffAuthorityV1{ProposalOnly: true}
}
func workerDecisionHandoffSelectionValidV1(s WorkerDecisionHandoffSelectionV1) bool {
	wid, ok := strings.CutPrefix(string(s.WorkflowID), workflow.TaskParallelWorkflowIDPrefixV2)
	return s.TaskID != "" && strings.HasPrefix(string(s.TaskID), "task_") && s.TaskRevision > 0 && ok &&
		validIssueDigest("sha256:"+wid) && validIssueDigest(s.GoalSequenceDigest) &&
		s.SourceHead.Sequence == 6 && validIssueDigest("sha256:"+s.SourceHead.Hash)
}

// workerDecisionHandoffScopeV1 preserves the existing explicit isolated V2 scope; no real-project
// or ambient provider path is admitted by this first proposal-only slice.
func workerDecisionHandoffScopeV1(input TaskScope) (TaskScope, string, string, error) {
	scope, hash, err := taskParallelExecutionScopeV2(input)
	if err != nil {
		return TaskScope{}, "", "", err
	}
	info, err := projectVerificationPairPrivateDir(scope.StateDir)
	if err != nil {
		return TaskScope{}, "", "", err
	}
	identity, ok := info.Sys().(*syscall.Stat_t)
	if !ok || identity.Ino == 0 {
		return TaskScope{}, "", "", ErrTaskConflict
	}
	for _, p := range []string{filepath.Join(scope.StateDir, "workspaces"), filepath.Dir(workflowDBPath(scope.StateDir, hash))} {
		if _, err := projectVerificationPairPrivateDir(p); err != nil {
			return TaskScope{}, "", "", err
		}
	}
	stateHash, err := canonicaljson.Fingerprint(workerDecisionHandoffScopeDomainV1, struct {
		Path   string `json:"path"`
		Device uint64 `json:"device"`
		Inode  uint64 `json:"inode"`
	}{scope.StateDir, uint64(identity.Dev), uint64(identity.Ino)})
	return scope, hash, stateHash, err
}

// recheckWorkerDecisionHandoffScopeV1 compares the actual canonical directory identity,
// never a cached digest alone. Call under the existing two source locks around reads.
func recheckWorkerDecisionHandoffScopeV1(scope TaskScope, hash, stateHash string) error {
	actual, actualHash, actualStateHash, err := workerDecisionHandoffScopeV1(scope)
	if err != nil || actual.Workspace != scope.Workspace || actual.StateDir != scope.StateDir ||
		actualHash != hash || actualStateHash != stateHash {
		return errors.Join(ErrTaskConflict, err)
	}
	return nil
}

// workerDecisionHandoffLocksV1 只借既有实例→工作区排他锁顺序，观察不会新建锁文件。
func workerDecisionHandoffLocksV1(scope TaskScope, hash string, id workflow.ID) (func() error, error) {
	digest := sha256.Sum256([]byte(id))
	directory := filepath.Join(filepath.Dir(workflowDBPath(scope.StateDir, hash)), "workflow-locks")
	if _, err := projectVerificationPairPrivateDir(directory); err != nil {
		return nil, err
	}
	instance, err := lock.AcquireExisting(filepath.Join(directory, fmt.Sprintf("%x.lock", digest)))
	if err != nil {
		return nil, err
	}
	lease, err := lock.AcquireExisting(workspaceLockPath(scope.StateDir, hash))
	if err != nil {
		return nil, errors.Join(err, instance.Release())
	}
	return func() error { return errors.Join(lease.Release(), instance.Release()) }, nil
}

// deriveWorkerDecisionHandoffSourceV1 requires the actual original six-event V2 join-ready
// chain, both stable successful research journals and source output, not supplied evidence.
func (service Service) deriveWorkerDecisionHandoffSourceV1(ctx context.Context, scope TaskScope, hash, stateHash string, sel WorkerDecisionHandoffSelectionV1, handoff []byte) (workflow.WorkerDecisionHandoffSourceV1, string, error) {
	var empty workflow.WorkerDecisionHandoffSourceV1
	if !workerDecisionHandoffSelectionValidV1(sel) {
		return empty, "", ErrTaskConflict
	}
	if err := recheckWorkerDecisionHandoffScopeV1(scope, hash, stateHash); err != nil {
		return empty, "", err
	}
	current, assignments, err := tasksqlite.ReadColdTask(ctx, scope.databasePath(hash), sel.TaskID)
	if err != nil {
		return empty, "", err
	}
	b := current.WorkflowBinding
	if current.ID != sel.TaskID || current.Revision != sel.TaskRevision || current.State != task.Active ||
		current.WorkspaceHash != hash || current.Definition.IssueSource != nil || current.Completion != nil || len(assignments) != 0 ||
		b == nil || !b.Attached || b.PlanMode != workflow.TaskParallelPlanMode || b.WorkflowID != string(sel.WorkflowID) ||
		b.GoalSequenceDigest != sel.GoalSequenceDigest || b.ConfigFingerprint != scope.Config.Fingerprint() {
		return empty, "", ErrTaskConflict
	}
	def, definitionJSON, read, err := taskParallelOwnedReadV2(ctx, scope.StateDir, hash, current)
	if err != nil {
		return empty, "", err
	}
	s := read.Snapshot
	if s == nil || s.WorkflowID != sel.WorkflowID || s.HeadSeq != sel.SourceHead.Sequence || s.HeadHash != sel.SourceHead.Hash ||
		len(read.Events) != 6 || s.Finished || s.HumanReview || !slices.Equal(s.ReadyNodes, []string{"worker"}) ||
		len(s.Nodes) != 6 || s.Nodes[2].ID != "worker" || s.Nodes[2].State != workflow.TaskParallelPendingV2 ||
		s.Nodes[2].Claim != nil || s.Nodes[2].CreationAnchor != nil || s.Nodes[2].RunHead != nil {
		return empty, "", ErrTaskConflict
	}
	// The typed ledger alone is not global reverse ownership. Require both actual root Run
	// identities and creation reservations to resolve to precisely this same cold chain.
	if err := verifyWorkerDecisionHandoffOwnersV1(ctx, scope.StateDir, hash, definitionJSON, s); err != nil {
		return empty, "", err
	}
	scan, err := service.scanGoalParallelHandoffV2(ctx, scope, handoff)
	if err != nil || scan.preview.Status != goalNextBlocked || scan.preview.TaskID != sel.TaskID ||
		scan.preview.SequenceDigest != sel.GoalSequenceDigest || string(scan.preview.GoalTaskID) != s.Created.GoalID ||
		scan.preview.GoalRevision != s.Created.GoalRevision {
		return empty, "", errors.Join(ErrTaskConflict, err)
	}
	ws, h, err := workspaceFor(scope.Workspace, scope.Config)
	if err != nil || h != hash {
		return empty, "", errors.Join(ErrTaskConflict, err)
	}
	observation, err := ws.ObservationView(scope.Config.Verification.VolatilePaths).Observation()
	if err != nil || observation != s.RootObservation {
		return empty, "", errors.Join(ErrVerifierTarget, err)
	}
	state := taskParallelExecutionStateFromV2(s)
	_, research, err := taskParallelExecutionResearchInputV1(ctx, scope.StateDir, state)
	if err != nil || research == nil || len(research.Roots) != 2 {
		return empty, "", errors.Join(ErrTaskUnverified, err)
	}
	node, run, events, err := taskParallelExecutionCompletedNodeV1(ctx, scope.StateDir, state, "research-a")
	if err != nil || node.Claim == nil || node.CreationAnchor == nil || node.RunHead == nil || node.Output == nil ||
		run.State != domain.RunCompleted || run.LastMutationSeq != 0 {
		return empty, "", errors.Join(ErrTaskUnverified, err)
	}
	output, err := verifyTaskParallelRootOutputV2(scope.StateDir, hash, run, events, *node.Output)
	if err != nil || output.Truncated || output.Verification != nil || output.Response != run.LastAssistantMessage {
		return empty, "", errors.Join(ErrTaskUnverified, err)
	}
	question, err := workflow.DecodeWorkerDecisionHandoffQuestionV1([]byte(output.Response))
	if err != nil {
		return empty, "", err
	}
	actual := research.Roots[0]
	if actual.StepID != "research-a" || actual.RunID != run.ID || actual.Attempt != 1 || actual.ClaimEventHash != node.ClaimEventHash ||
		actual.CreationAnchor != *node.CreationAnchor || actual.TerminalAnchor != *node.RunHead || actual.Output != *node.Output {
		return empty, "", ErrTaskUnverified
	}
	source := workflow.WorkerDecisionHandoffSourceV1{
		WorkspaceHash: hash, StateScopeHash: stateHash, TaskID: string(current.ID), TaskRevision: current.Revision,
		WorkflowID: s.WorkflowID, GoalID: s.Created.GoalID, GoalRevision: s.Created.GoalRevision,
		GoalSequenceDigest: s.Created.GoalSequenceDigest, ReviewedPlanDigest: s.Created.ReviewedPlanDigest,
		AcceptanceDigest: s.Created.AcceptanceDigest, BaseConfigFingerprint: s.Created.BaseConfigFingerprint,
		Definition: s.Created.Definition, HostLaunch: s.Created.HostLaunch, AuthorizedRevision: s.Created.AuthorizedRevision,
		TotalModelRequests: def.MaxModelRequests, SourceHead: sel.SourceHead, RootObservation: s.RootObservation,
		StepID: actual.StepID, Attempt: actual.Attempt, RunID: actual.RunID, CreationEventID: actual.CreationEventID,
		SessionID: actual.SessionID, ConfigFingerprint: actual.ConfigFingerprint, ClaimEventHash: actual.ClaimEventHash,
		CreationAnchor: actual.CreationAnchor, TerminalAnchor: actual.TerminalAnchor, Output: actual.Output,
		RecipientStepID: "worker", RecipientAttempt: 1, QuestionSHA256: fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(question))), QuestionBytes: int64(len(question)),
	}
	if err := source.Validate(); err != nil {
		return empty, "", err
	}
	if err := recheckWorkerDecisionHandoffScopeV1(scope, hash, stateHash); err != nil {
		return empty, "", err
	}
	return source, question, nil
}

// verifyWorkerDecisionHandoffOwnersV1 checks the existing global reverse owner index, including
// other schema reservations, without opening a writable original workflow store.
func verifyWorkerDecisionHandoffOwnersV1(ctx context.Context, stateDir, hash string, definitionJSON []byte, s *workflow.TaskParallelSnapshotV2) (err error) {
	if s == nil || s.WorkspaceHash != hash {
		return ErrTaskConflict
	}
	store, err := openWorkflowStoreReadOnly(stateDir, hash)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, store.Close()) }()
	for _, step := range []string{"research-a", "research-b"} {
		node, err := taskParallelNodeV2From(s, step)
		if err != nil || node.Claim == nil || node.State != workflow.TaskParallelSucceededV2 {
			return errors.Join(ErrTaskUnverified, err)
		}
		owner, err := store.ReadTaskParallelRunOwnerV2(ctx, hash, node.Claim.RunID, definitionJSON)
		if err != nil || owner.WorkflowID != s.WorkflowID || owner.WorkspaceHash != hash ||
			owner.Head != taskParallelHeadV2(s) || !reflect.DeepEqual(owner.Created, s.Created) ||
			!reflect.DeepEqual(owner.Node, node) {
			return errors.Join(ErrTaskUnverified, err)
		}
	}
	return nil
}

func workerDecisionHandoffPathV1(scope TaskScope, hash string, id workflow.ID) string {
	return filepath.Join(filepath.Dir(workflowDBPath(scope.StateDir, hash)), "worker-decision-handoff-v1-"+string(id)+".db")
}

func readWorkerDecisionHandoffV1(ctx context.Context, scope TaskScope, hash string, source workflow.WorkerDecisionHandoffSourceV1) (value workflowsqlite.WorkerDecisionHandoffReadV1, exists bool, err error) {
	p := workerDecisionHandoffPathV1(scope, hash, source.WorkflowID)
	if _, err := os.Lstat(p); errors.Is(err, os.ErrNotExist) {
		for _, suffix := range []string{"-wal", "-shm", "-journal"} {
			if _, err := os.Lstat(p + suffix); !errors.Is(err, os.ErrNotExist) {
				return value, false, ErrStateCorrupt
			}
		}
		if _, err := os.Lstat(p); !errors.Is(err, os.ErrNotExist) {
			return value, false, ErrStateCorrupt
		}
		v, err := workflow.ProjectWorkerDecisionHandoffV1(source, nil)
		return workflowsqlite.WorkerDecisionHandoffReadV1{Snapshot: v}, false, err
	} else if err != nil {
		return value, false, err
	}
	store, err := workflowsqlite.OpenWorkerDecisionHandoffStoreV1(ctx, p, true)
	if err != nil {
		return value, false, err
	}
	defer func() { err = errors.Join(err, store.Close()) }()
	value, err = store.ReadWorkerDecisionHandoffV1(ctx, source)
	return value, true, err
}

// workerDecisionHandoffDraftV1 only builds the explicit stage selected for review.
func workerDecisionHandoffDraftV1(source workflow.WorkerDecisionHandoffSourceV1, question string, intent WorkerDecisionHandoffIntentV1, history workflow.WorkerDecisionHandoffSnapshotV1, at time.Time) (workflow.WorkerDecisionHandoffDraftV1, error) {
	var empty workflow.WorkerDecisionHandoffDraftV1
	d := workflow.WorkerDecisionHandoffDraftV1{Source: source, Kind: intent.Kind, Proposal: intent.Proposal, Supersedes: intent.Supersedes, OccurredAt: at}
	if intent.Kind == workflow.WorkerDecisionHandoffQuestionKindV1 {
		d.Question = question
	}
	if intent.Proposal != nil {
		proposal := *intent.Proposal
		d.Proposal = &proposal
	}
	if intent.Kind == workflow.WorkerDecisionHandoffSupersessionKindV1 && (history.Proposal == nil || history.Proposal.Draft.Proposal == nil || d.Proposal == nil || *history.Proposal.Draft.Proposal == *d.Proposal) {
		return empty, workflow.ErrWorkerDecisionHandoffV1
	}
	if _, err := workflow.NewWorkerDecisionHandoffEventV1(history.Head, d); err != nil {
		return empty, err
	}
	return d, nil
}

func workerDecisionHandoffReviewDigestV1(v WorkerDecisionHandoffReviewV1) (string, error) {
	v.ReviewDigest = ""
	return canonicaljson.Fingerprint(workerDecisionHandoffReviewDomainV1, v)
}

func (service Service) previewWorkerDecisionHandoffLockedV1(ctx context.Context, scope TaskScope, hash, stateHash string, sel WorkerDecisionHandoffSelectionV1, handoff []byte, intent WorkerDecisionHandoffIntentV1) (WorkerDecisionHandoffReviewV1, error) {
	var empty WorkerDecisionHandoffReviewV1
	source, question, err := service.deriveWorkerDecisionHandoffSourceV1(ctx, scope, hash, stateHash, sel, handoff)
	if err != nil {
		return empty, err
	}
	read, exists, err := readWorkerDecisionHandoffV1(ctx, scope, hash, source)
	if err != nil {
		return empty, err
	}
	// A previously created empty store cannot grant a second first-record attempt.
	if exists && read.Snapshot.Head.Sequence == 0 {
		return empty, ErrTaskUnverified
	}
	// Time is not part of the reviewed choice. A candidate is validated without being appended.
	if _, err := workerDecisionHandoffDraftV1(source, question, intent, read.Snapshot, time.Now().UTC()); err != nil {
		return empty, err
	}
	if intent.Proposal != nil {
		p := *intent.Proposal
		intent.Proposal = &p
	}
	digest, err := source.Digest()
	if err != nil {
		return empty, err
	}
	v := WorkerDecisionHandoffReviewV1{Version: 1, Mode: workerDecisionHandoffModeV1, Selection: sel, Source: source, SourceDigest: digest, Question: question,
		Head: read.Snapshot.Head, IndexObserved: exists, Intent: intent, ReviewOnly: true, WorkerDecisionHandoffAuthorityV1: workerDecisionHandoffProposalOnlyV1()}
	v.ReviewDigest, err = workerDecisionHandoffReviewDigestV1(v)
	if err != nil {
		return empty, err
	}
	if err := recheckWorkerDecisionHandoffScopeV1(scope, hash, stateHash); err != nil {
		return empty, err
	}
	return v, nil
}

// PreviewWorkerDecisionHandoffV1 只审阅本次显式追加；不创建索引或写入原 Task。
func (service Service) PreviewWorkerDecisionHandoffV1(ctx context.Context, input TaskScope, sel WorkerDecisionHandoffSelectionV1, handoff []byte, intent WorkerDecisionHandoffIntentV1) (view WorkerDecisionHandoffReviewV1, err error) {
	if !workerDecisionHandoffSelectionValidV1(sel) {
		return view, ErrTaskConflict
	}
	scope, hash, stateHash, err := workerDecisionHandoffScopeV1(input)
	if err != nil {
		return view, err
	}
	release, err := workerDecisionHandoffLocksV1(scope, hash, sel.WorkflowID)
	if err != nil {
		return view, err
	}
	defer func() {
		if e := release(); e != nil {
			view = WorkerDecisionHandoffReviewV1{}
			err = errors.Join(err, e)
		}
	}()
	first, err := service.previewWorkerDecisionHandoffLockedV1(ctx, scope, hash, stateHash, sel, handoff, intent)
	if err != nil {
		return view, err
	}
	last, err := service.previewWorkerDecisionHandoffLockedV1(ctx, scope, hash, stateHash, sel, handoff, intent)
	if err != nil || !reflect.DeepEqual(first, last) {
		return view, errors.Join(ErrTaskConflict, err)
	}
	return last, nil
}

// RecordWorkerDecisionHandoffV1 仅明确保存同一次审阅的非授权事实。错误/未知从不重派或补写。
func (service Service) RecordWorkerDecisionHandoffV1(ctx context.Context, input TaskScope, handoff []byte, choice WorkerDecisionHandoffReviewV1) (record WorkerDecisionHandoffRecordV1, err error) {
	record = WorkerDecisionHandoffRecordV1{Version: 1, Mode: workerDecisionHandoffModeV1, WorkerDecisionHandoffAuthorityV1: workerDecisionHandoffProposalOnlyV1()}
	if !workerDecisionHandoffSelectionValidV1(choice.Selection) || !choice.ReviewOnly || choice.Mode != workerDecisionHandoffModeV1 ||
		choice.Version != 1 || choice.WorkerDecisionHandoffAuthorityV1 != workerDecisionHandoffProposalOnlyV1() {
		return record, ErrTaskConflict
	}
	scope, hash, stateHash, err := workerDecisionHandoffScopeV1(input)
	if err != nil {
		return record, err
	}
	release, err := workerDecisionHandoffLocksV1(scope, hash, choice.Selection.WorkflowID)
	if err != nil {
		return record, err
	}
	defer func() {
		if e := release(); e != nil {
			if record.Attempted != nil {
				record.Confirmed = false
				err = errors.Join(err, workflowsqlite.ErrWorkerDecisionHandoffCommitUnconfirmedV1, e)
			} else {
				err = errors.Join(err, e)
			}
		}
	}()
	first, err := service.previewWorkerDecisionHandoffLockedV1(ctx, scope, hash, stateHash, choice.Selection, handoff, choice.Intent)
	if err != nil || !reflect.DeepEqual(first, choice) {
		return record, errors.Join(ErrTaskConflict, err)
	}
	// Recheck source and reviewed choice immediately before any dedicated store modification.
	last, err := service.previewWorkerDecisionHandoffLockedV1(ctx, scope, hash, stateHash, choice.Selection, handoff, choice.Intent)
	if err != nil || !reflect.DeepEqual(last, choice) {
		return record, errors.Join(ErrTaskConflict, err)
	}
	if err := recheckWorkerDecisionHandoffScopeV1(scope, hash, stateHash); err != nil {
		return record, err
	}
	p := workerDecisionHandoffPathV1(scope, hash, last.Source.WorkflowID)
	var store *workflowsqlite.WorkerDecisionHandoffStoreV1
	if !last.IndexObserved {
		store, err = workflowsqlite.CreateWorkerDecisionHandoffStoreV1(ctx, p, last.Source)
	} else {
		store, err = workflowsqlite.OpenWorkerDecisionHandoffStoreV1(ctx, p, false)
	}
	if err != nil {
		return record, err
	}
	result, appendErr := func() (workflowsqlite.WorkerDecisionHandoffAppendReceiptV1, error) {
		var zero workflowsqlite.WorkerDecisionHandoffAppendReceiptV1
		before, err := store.ReadWorkerDecisionHandoffV1(ctx, last.Source)
		if err != nil || before.Snapshot.Head != last.Head {
			return zero, errors.Join(ErrTaskConflict, err)
		}
		draft, err := workerDecisionHandoffDraftV1(last.Source, last.Question, last.Intent, before.Snapshot, time.Now().UTC())
		if err != nil {
			return zero, err
		}
		return store.AppendWorkerDecisionHandoffV1(ctx, last.Head, draft)
	}()
	closeErr := store.Close()
	if result.Attempted.Sequence != 0 {
		attempt := result.Attempted
		record.Attempted = &attempt
	}
	record.ReadbackHead = result.ReadbackHead
	if appendErr != nil || closeErr != nil {
		if record.Attempted != nil {
			return record, errors.Join(appendErr, closeErr, workflowsqlite.ErrWorkerDecisionHandoffCommitUnconfirmedV1)
		}
		return record, errors.Join(appendErr, closeErr)
	}
	if !result.Confirmed || record.Attempted == nil {
		return record, workflowsqlite.ErrWorkerDecisionHandoffCommitUnconfirmedV1
	}
	// Caller gets success only after the same actual source and independently reopened index agree.
	source, question, err := service.deriveWorkerDecisionHandoffSourceV1(ctx, scope, hash, stateHash, choice.Selection, handoff)
	if err != nil || source != last.Source || question != last.Question {
		return record, errors.Join(workflowsqlite.ErrWorkerDecisionHandoffCommitUnconfirmedV1, err)
	}
	cold, exists, err := readWorkerDecisionHandoffV1(ctx, scope, hash, source)
	if err != nil || !exists || cold.Snapshot.Head != result.ReadbackHead || len(cold.Events) == 0 ||
		!reflect.DeepEqual(cold.Events[len(cold.Events)-1], result.Attempted) {
		return record, errors.Join(workflowsqlite.ErrWorkerDecisionHandoffCommitUnconfirmedV1, err)
	}
	if err := recheckWorkerDecisionHandoffScopeV1(scope, hash, stateHash); err != nil {
		return record, errors.Join(workflowsqlite.ErrWorkerDecisionHandoffCommitUnconfirmedV1, err)
	}
	record.Confirmed = true
	return record, nil
}

// InspectWorkerDecisionHandoffV1 双读原事实链；源已变化则失败关闭，保留原历史，绝不默许新交接。
func (service Service) InspectWorkerDecisionHandoffV1(ctx context.Context, input TaskScope, sel WorkerDecisionHandoffSelectionV1, handoff []byte) (view WorkerDecisionHandoffInspectionV1, err error) {
	if !workerDecisionHandoffSelectionValidV1(sel) {
		return view, ErrTaskConflict
	}
	scope, hash, stateHash, err := workerDecisionHandoffScopeV1(input)
	if err != nil {
		return view, err
	}
	release, err := workerDecisionHandoffLocksV1(scope, hash, sel.WorkflowID)
	if err != nil {
		return view, err
	}
	defer func() {
		if e := release(); e != nil {
			view = WorkerDecisionHandoffInspectionV1{}
			err = errors.Join(err, e)
		}
	}()
	source, q, err := service.deriveWorkerDecisionHandoffSourceV1(ctx, scope, hash, stateHash, sel, handoff)
	if err != nil {
		return view, err
	}
	first, exists, err := readWorkerDecisionHandoffV1(ctx, scope, hash, source)
	if err != nil {
		return view, err
	}
	lastSource, lastQ, err := service.deriveWorkerDecisionHandoffSourceV1(ctx, scope, hash, stateHash, sel, handoff)
	if err != nil || source != lastSource || q != lastQ {
		return view, errors.Join(ErrTaskConflict, err)
	}
	last, lastExists, err := readWorkerDecisionHandoffV1(ctx, scope, hash, lastSource)
	if err != nil || lastExists != exists || !reflect.DeepEqual(first, last) {
		return view, errors.Join(ErrTaskConflict, err)
	}
	digest, err := source.Digest()
	if err != nil {
		return view, err
	}
	status := "not_recorded"
	if exists {
		switch last.Snapshot.Head.Sequence {
		case 0:
			status = "empty_index_unconfirmed"
		case 1:
			status = "question_recorded"
		case 2:
			status = "proposal_recorded"
		case 3:
			status = "supersession_recorded"
		default:
			return view, ErrStateCorrupt
		}
	}
	if err := recheckWorkerDecisionHandoffScopeV1(scope, hash, stateHash); err != nil {
		return view, err
	}
	return WorkerDecisionHandoffInspectionV1{Version: 1, Mode: workerDecisionHandoffModeV1, SourceDigest: digest, IndexObserved: exists, Status: status,
		History: last.Snapshot, ReviewOnly: true, WorkerDecisionHandoffAuthorityV1: workerDecisionHandoffProposalOnlyV1()}, nil
}
