// [INPUT]: 原 V2 成功研究来源、确切待交接 Writer 及明确非授权提案。
// [OUTPUT]: 有界规范问题、提案与追加替代事件及独立纯重放。
// [POS]: 不改变 V2/schema3/schema4；形状不证明 Journal，不消费、派发、验收或授权。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package workflow

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
)

const (
	WorkerDecisionHandoffVersionV1          = 1
	WorkerDecisionHandoffMaxEventsV1        = 3
	WorkerDecisionHandoffMaxEventBytesV1    = 8192
	WorkerDecisionHandoffMaxQuestionBytesV1 = 512
	WorkerDecisionHandoffMaxProposalBytesV1 = 1024
	WorkerDecisionHandoffQuestionKindV1     = "question"
	WorkerDecisionHandoffProposalKindV1     = "proposal"
	WorkerDecisionHandoffSupersessionKindV1 = "supersession"
	workerDecisionHandoffSourceDomainV1     = "cairn.workflow.worker-decision-handoff.source.v1"
	workerDecisionHandoffEventDomainV1      = "cairn.workflow.worker-decision-handoff.event.v1"
)

// ErrWorkerDecisionHandoffV1 表示明确合同不匹配，而非恢复或重试机会。
var ErrWorkerDecisionHandoffV1 = errors.New("worker decision handoff v1 contract mismatch")

// WorkerDecisionHandoffHeadV1 固定原追加链的完整序号及小写事件哈希。
type WorkerDecisionHandoffHeadV1 struct {
	Sequence uint64 `json:"sequence"`
	Hash     string `json:"hash"`
}

// WorkerDecisionHandoffSourceV1 仅声明必须由 App 核实的真实原 V2 研究输出及原 epoch。
// Receiver 始终为尚未领取的唯一 Writer；无消费、RunCreated 或人工授权声明。
type WorkerDecisionHandoffSourceV1 struct {
	WorkspaceHash         string                      `json:"workspace_hash"`
	StateScopeHash        string                      `json:"state_scope_hash"`
	TaskID                string                      `json:"task_id"`
	TaskRevision          uint64                      `json:"task_revision"`
	WorkflowID            ID                          `json:"workflow_id"`
	GoalID                string                      `json:"goal_id"`
	GoalRevision          uint64                      `json:"goal_revision"`
	GoalSequenceDigest    string                      `json:"goal_sequence_digest"`
	ReviewedPlanDigest    string                      `json:"reviewed_plan_digest"`
	AcceptanceDigest      string                      `json:"acceptance_digest"`
	BaseConfigFingerprint string                      `json:"base_config_fingerprint"`
	Definition            DefinitionRef               `json:"definition"`
	HostLaunch            HostLaunchRecordV1          `json:"host_launch"`
	AuthorizedRevision    uint64                      `json:"authorized_revision"`
	TotalModelRequests    uint64                      `json:"total_model_requests"`
	SourceHead            WorkerDecisionHandoffHeadV1 `json:"source_head"`
	RootObservation       string                      `json:"root_observation"`
	StepID                string                      `json:"step_id"`
	Attempt               int                         `json:"attempt"`
	RunID                 domain.RunID                `json:"run_id"`
	CreationEventID       string                      `json:"creation_event_id"`
	SessionID             string                      `json:"session_id"`
	ConfigFingerprint     string                      `json:"config_fingerprint"`
	ClaimEventHash        string                      `json:"claim_event_hash"`
	CreationAnchor        RunAnchor                   `json:"creation_anchor"`
	TerminalAnchor        RunAnchor                   `json:"terminal_anchor"`
	Output                contract.Ref                `json:"output"`
	RecipientStepID       string                      `json:"recipient_step_id"`
	RecipientAttempt      int                         `json:"recipient_attempt"`
	QuestionSHA256        string                      `json:"question_sha256"`
	QuestionBytes         int64                       `json:"question_bytes"`
}

// Validate 只核原六阶段 V2 的严格身份形状，不认证实际工作流或 Run。
func (s WorkerDecisionHandoffSourceV1) Validate() error {
	for _, digest := range []string{s.WorkspaceHash, s.StateScopeHash, s.GoalSequenceDigest, s.ReviewedPlanDigest, s.AcceptanceDigest, s.BaseConfigFingerprint,
		s.HostLaunch.LaunchSHA256, s.RootObservation, s.ConfigFingerprint, s.QuestionSHA256, s.Definition.Artifact.SHA256} {
		if !parallelDigest(digest) {
			return ErrWorkerDecisionHandoffV1
		}
	}
	if !validDefinitionID(s.TaskID) || !strings.HasPrefix(s.TaskID, "task_") || len(s.TaskID) <= 5 ||
		!validDefinitionID(s.GoalID) || !strings.HasPrefix(s.GoalID, "task_") || len(s.GoalID) <= 5 || s.TaskID == s.GoalID ||
		s.AuthorizedRevision == 0 || s.AuthorizedRevision > math.MaxInt64-2 || s.HostLaunch.PreparedRevision != s.AuthorizedRevision+1 ||
		s.TaskRevision != s.HostLaunch.PreparedRevision+1 || s.GoalRevision == 0 || s.GoalRevision > math.MaxInt64 ||
		s.Definition.Validate() != nil || s.Definition.ID != DefinitionID(TaskParallelPlanDefinitionPrefix+s.TaskID) ||
		s.SourceHead.Sequence != 6 || !parallelBareHash(s.SourceHead.Hash) || s.SourceHead.Hash == GenesisHash ||
		s.StepID != "research-a" || s.Attempt != 1 || !validDefinitionID(string(s.RunID)) ||
		!validDefinitionID(s.CreationEventID) || !validDefinitionID(s.SessionID) ||
		!parallelBareHash(s.ClaimEventHash) || s.ClaimEventHash == GenesisHash ||
		!parallelAnchor(s.CreationAnchor) || s.CreationAnchor.Sequence != 1 || !parallelAnchor(s.TerminalAnchor) || s.TerminalAnchor.Sequence <= 1 ||
		s.CreationAnchor.EventHash == s.TerminalAnchor.EventHash || !parallelOutput(&s.Output) ||
		s.RecipientStepID != "worker" || s.RecipientAttempt != 1 ||
		s.QuestionBytes <= 0 || s.QuestionBytes > WorkerDecisionHandoffMaxQuestionBytesV1 {
		return ErrWorkerDecisionHandoffV1
	}
	id, err := TaskParallelWorkflowIDV2(s.ReviewedPlanDigest, s.Definition.Artifact.SHA256, s.BaseConfigFingerprint, s.TotalModelRequests)
	if err != nil || s.TotalModelRequests < 4 || id != s.WorkflowID {
		return ErrWorkerDecisionHandoffV1
	}
	return nil
}
func (s WorkerDecisionHandoffSourceV1) Digest() (string, error) {
	if err := s.Validate(); err != nil {
		return "", err
	}
	return canonicaljson.Fingerprint(workerDecisionHandoffSourceDomainV1, s)
}

// workerDecisionHandoffTextV1 不改变原字节，不接受隐式脱敏或裁剪后的文本。
func workerDecisionHandoffTextV1(s string, limit int) bool {
	return s != "" && len(s) <= limit && utf8.ValidString(s) && strings.TrimSpace(s) == s &&
		!strings.ContainsFunc(s, unicode.IsControl) && string(contract.Redact([]byte(s))) == s
}

// DecodeWorkerDecisionHandoffQuestionV1 只接受实际源输出的完整规范问句对象，不从自由文本猜测。
func DecodeWorkerDecisionHandoffQuestionV1(raw []byte) (string, error) {
	var q struct {
		Question string `json:"question"`
	}
	if len(raw) == 0 || len(raw) > 4*WorkerDecisionHandoffMaxQuestionBytesV1 || !utf8.Valid(raw) || json.Unmarshal(raw, &q) != nil ||
		!workerDecisionHandoffTextV1(q.Question, WorkerDecisionHandoffMaxQuestionBytesV1) {
		return "", ErrWorkerDecisionHandoffV1
	}
	exact, err := canonicaljson.Marshal(q)
	if err != nil || !bytes.Equal(exact, raw) {
		return "", ErrWorkerDecisionHandoffV1
	}
	return q.Question, nil
}

// WorkerDecisionHandoffProposalV1 是明确本地提案声明，不是模型证明或人工批准。
type WorkerDecisionHandoffProposalV1 struct {
	Text      string `json:"text"`
	Rationale string `json:"rationale"`
}

func (p WorkerDecisionHandoffProposalV1) Validate() error {
	if !workerDecisionHandoffTextV1(p.Text, WorkerDecisionHandoffMaxProposalBytesV1) ||
		!workerDecisionHandoffTextV1(p.Rationale, WorkerDecisionHandoffMaxProposalBytesV1) {
		return ErrWorkerDecisionHandoffV1
	}
	return nil
}

type WorkerDecisionHandoffDraftV1 struct {
	Source     WorkerDecisionHandoffSourceV1    `json:"source"`
	Kind       string                           `json:"kind"`
	Question   string                           `json:"question,omitempty"`
	Proposal   *WorkerDecisionHandoffProposalV1 `json:"proposal,omitempty"`
	Supersedes string                           `json:"supersedes,omitempty"`
	OccurredAt time.Time                        `json:"occurred_at"`
}

type WorkerDecisionHandoffEventV1 struct {
	Version      int                          `json:"version"`
	Sequence     uint64                       `json:"sequence"`
	PreviousHash string                       `json:"previous_hash"`
	EventHash    string                       `json:"event_hash"`
	Draft        WorkerDecisionHandoffDraftV1 `json:"draft"`
}

type WorkerDecisionHandoffSnapshotV1 struct {
	Source       WorkerDecisionHandoffSourceV1 `json:"source"`
	Head         WorkerDecisionHandoffHeadV1   `json:"head"`
	Question     *WorkerDecisionHandoffEventV1 `json:"question,omitempty"`
	Proposal     *WorkerDecisionHandoffEventV1 `json:"proposal,omitempty"`
	Supersession *WorkerDecisionHandoffEventV1 `json:"supersession,omitempty"`
}

func workerDecisionHandoffHeadValidV1(h WorkerDecisionHandoffHeadV1) bool {
	return h.Sequence <= WorkerDecisionHandoffMaxEventsV1 && parallelBareHash(h.Hash) && ((h.Sequence == 0) == (h.Hash == GenesisHash))
}

func workerDecisionHandoffEventDigestV1(e WorkerDecisionHandoffEventV1) (string, error) {
	e.EventHash = ""
	v, err := canonicaljson.Fingerprint(workerDecisionHandoffEventDomainV1, e)
	return strings.TrimPrefix(v, "sha256:"), err
}

// NewWorkerDecisionHandoffEventV1 构造一个确切待追加事件，仍需 Store 完整前缀 CAS 与冷重放。
func NewWorkerDecisionHandoffEventV1(head WorkerDecisionHandoffHeadV1, draft WorkerDecisionHandoffDraftV1) (WorkerDecisionHandoffEventV1, error) {
	var empty WorkerDecisionHandoffEventV1
	if !workerDecisionHandoffHeadValidV1(head) || head.Sequence >= WorkerDecisionHandoffMaxEventsV1 ||
		draft.Source.Validate() != nil || draft.OccurredAt.IsZero() {
		return empty, ErrWorkerDecisionHandoffV1
	}
	draft.OccurredAt = draft.OccurredAt.UTC()
	if draft.Proposal != nil {
		copy := *draft.Proposal
		draft.Proposal = &copy
	}
	switch head.Sequence {
	case 0:
		if draft.Kind != WorkerDecisionHandoffQuestionKindV1 || draft.Proposal != nil || draft.Supersedes != "" ||
			!workerDecisionHandoffTextV1(draft.Question, WorkerDecisionHandoffMaxQuestionBytesV1) ||
			int64(len(draft.Question)) != draft.Source.QuestionBytes ||
			fmtWorkerDecisionHandoffSHA(draft.Question) != draft.Source.QuestionSHA256 {
			return empty, ErrWorkerDecisionHandoffV1
		}
	case 1:
		if draft.Kind != WorkerDecisionHandoffProposalKindV1 || draft.Question != "" || draft.Proposal == nil || draft.Proposal.Validate() != nil || draft.Supersedes != "" {
			return empty, ErrWorkerDecisionHandoffV1
		}
	case 2:
		if draft.Kind != WorkerDecisionHandoffSupersessionKindV1 || draft.Question != "" || draft.Proposal == nil || draft.Proposal.Validate() != nil || draft.Supersedes != head.Hash {
			return empty, ErrWorkerDecisionHandoffV1
		}
	}
	event := WorkerDecisionHandoffEventV1{Version: WorkerDecisionHandoffVersionV1, Sequence: head.Sequence + 1, PreviousHash: head.Hash, Draft: draft}
	hash, err := workerDecisionHandoffEventDigestV1(event)
	if err != nil || !parallelBareHash(hash) || hash == GenesisHash {
		return empty, ErrWorkerDecisionHandoffV1
	}
	event.EventHash = hash
	raw, err := canonicaljson.Marshal(event)
	if err != nil || len(raw) > WorkerDecisionHandoffMaxEventBytesV1 {
		return empty, ErrWorkerDecisionHandoffV1
	}
	return event, nil
}

func fmtWorkerDecisionHandoffSHA(s string) string {
	sum := sha256.Sum256([]byte(s))
	const alphabet = "0123456789abcdef"
	var b [64]byte
	for i, v := range sum {
		b[i*2] = alphabet[v>>4]
		b[i*2+1] = alphabet[v&15]
	}
	return "sha256:" + string(b[:])
}

func EncodeWorkerDecisionHandoffEventV1(e WorkerDecisionHandoffEventV1) ([]byte, error) {
	if e.Sequence == 0 {
		return nil, ErrWorkerDecisionHandoffV1
	}
	want, err := NewWorkerDecisionHandoffEventV1(WorkerDecisionHandoffHeadV1{Sequence: e.Sequence - 1, Hash: e.PreviousHash}, e.Draft)
	if err != nil || !reflect.DeepEqual(want, e) {
		return nil, ErrWorkerDecisionHandoffV1
	}
	raw, err := canonicaljson.Marshal(e)
	if err != nil || len(raw) > WorkerDecisionHandoffMaxEventBytesV1 {
		return nil, ErrWorkerDecisionHandoffV1
	}
	return raw, nil
}

func DecodeWorkerDecisionHandoffEventV1(raw []byte) (WorkerDecisionHandoffEventV1, error) {
	var e WorkerDecisionHandoffEventV1
	if len(raw) == 0 || len(raw) > WorkerDecisionHandoffMaxEventBytesV1 || !utf8.Valid(raw) || json.Unmarshal(raw, &e) != nil {
		return WorkerDecisionHandoffEventV1{}, ErrWorkerDecisionHandoffV1
	}
	want, err := EncodeWorkerDecisionHandoffEventV1(e)
	if err != nil || !bytes.Equal(want, raw) {
		return WorkerDecisionHandoffEventV1{}, ErrWorkerDecisionHandoffV1
	}
	return e, nil
}

// ProjectWorkerDecisionHandoffV1 严格重放原三事实链，永不改写 D1 或产生消费/验收。
func ProjectWorkerDecisionHandoffV1(source WorkerDecisionHandoffSourceV1, events []WorkerDecisionHandoffEventV1) (WorkerDecisionHandoffSnapshotV1, error) {
	var empty WorkerDecisionHandoffSnapshotV1
	if source.Validate() != nil || len(events) > WorkerDecisionHandoffMaxEventsV1 {
		return empty, ErrWorkerDecisionHandoffV1
	}
	v := WorkerDecisionHandoffSnapshotV1{Source: source, Head: WorkerDecisionHandoffHeadV1{Hash: GenesisHash}}
	var last time.Time
	for _, e := range events {
		if e.Draft.Source != source || e.Sequence != v.Head.Sequence+1 || e.PreviousHash != v.Head.Hash || !e.Draft.OccurredAt.After(last) {
			return empty, ErrWorkerDecisionHandoffV1
		}
		raw, err := EncodeWorkerDecisionHandoffEventV1(e)
		if err != nil {
			return empty, err
		}
		verified, err := DecodeWorkerDecisionHandoffEventV1(raw)
		if err != nil {
			return empty, err
		}
		switch verified.Draft.Kind {
		case WorkerDecisionHandoffQuestionKindV1:
			v.Question = &verified
		case WorkerDecisionHandoffProposalKindV1:
			v.Proposal = &verified
		case WorkerDecisionHandoffSupersessionKindV1:
			if v.Proposal == nil || verified.Draft.Supersedes != v.Proposal.EventHash || *verified.Draft.Proposal == *v.Proposal.Draft.Proposal {
				return empty, ErrWorkerDecisionHandoffV1
			}
			v.Supersession = &verified
		default:
			return empty, ErrWorkerDecisionHandoffV1
		}
		v.Head = WorkerDecisionHandoffHeadV1{Sequence: e.Sequence, Hash: e.EventHash}
		last = e.Draft.OccurredAt
	}
	return v, nil
}
