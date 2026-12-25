/*
 * [INPUT]: 已冻结 Task V2 定义原字节、Goal/Host/Task 归属声明及逐次 Run 锚点。
 * [OUTPUT]: 严格六类事件、原始哈希链和逐节点领取/绑定/收束投影。
 * [POS]: 纯领域合同，只验证声明；actual Task/Host、Journal、Artifact 和派发由 App 核验。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 */
// 本文件定义真实 Task 并行执行实例的独立事件世代，不替换旧线性链。
// Author: fxbin
package workflow

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
)

const (
	// TaskParallelEventSchemaV2 是不与旧事件混读的 Task 并行实例世代。
	TaskParallelEventSchemaV2     uint32    = 2
	TaskParallelCreatedV2         EventType = "task_parallel_created_v2"
	TaskParallelWaveClaimedV2     EventType = "task_parallel_wave_claimed_v2"
	TaskParallelRunBoundV2        EventType = "task_parallel_run_bound_v2"
	TaskParallelAttemptObservedV2 EventType = "task_parallel_attempt_observed_v2"
	TaskParallelGateDecidedV2     EventType = "task_parallel_gate_decided_v2"
	TaskParallelFinishedV2        EventType = "task_parallel_finished_v2"

	// TaskParallelPendingV2 表示尚无领取事实。
	TaskParallelPendingV2   = "pending"
	TaskParallelClaimedV2   = "claimed"
	TaskParallelBoundV2     = "bound"
	TaskParallelUncertainV2 = "uncertain"
	TaskParallelSucceededV2 = "succeeded"
	TaskParallelFailedV2    = "failed"
	TaskParallelCancelledV2 = "cancelled"

	taskParallelMaxEventsV2  = 22
	taskParallelMaxPayloadV2 = 64 * 1024
	taskParallelMaxReasonV2  = 1024
)

var taskParallelIDsV2 = [...]string{"research-a", "research-b", "worker", "program", "review", "accept"}

// TaskParallelConfigFingerprintsV2 冻结各真实 Run 的有效配置；人工门不装配运行。
type TaskParallelConfigFingerprintsV2 struct {
	ResearchA string `json:"research_a"`
	ResearchB string `json:"research_b"`
	Worker    string `json:"worker"`
	Program   string `json:"program"`
	Review    string `json:"review"`
}

// TaskParallelCreatedPayloadV2 锚定原 Task/Goal/Host 声明及真正保存的定义，不签发执行权。
type TaskParallelCreatedPayloadV2 struct {
	PlanMode              string                           `json:"plan_mode"`
	TaskID                string                           `json:"task_id"`
	AuthorizedRevision    uint64                           `json:"authorized_revision"`
	PreparedRevision      uint64                           `json:"prepared_revision"`
	ReviewedPlanDigest    string                           `json:"reviewed_plan_digest"`
	GoalID                string                           `json:"goal_id"`
	GoalRevision          uint64                           `json:"goal_revision"`
	GoalSequenceDigest    string                           `json:"goal_sequence_digest"`
	HostLaunch            HostLaunchRecordV1               `json:"host_launch_v1"`
	Definition            DefinitionRef                    `json:"definition"`
	AcceptanceDigest      string                           `json:"acceptance_digest"`
	BaseConfigFingerprint string                           `json:"base_config_fingerprint"`
	EffectiveConfigs      TaskParallelConfigFingerprintsV2 `json:"effective_configs"`
	AuthorizationSource   string                           `json:"authorization_source"`
}

// TaskParallelDependencyV2 固定前序真实 Run 的创建、终态及完整输出制品引用。
type TaskParallelDependencyV2 struct {
	StepID         string       `json:"step_id"`
	Attempt        int          `json:"attempt"`
	RunID          domain.RunID `json:"run_id"`
	CreationAnchor RunAnchor    `json:"creation_anchor"`
	TerminalAnchor RunAnchor    `json:"terminal_anchor"`
	Output         contract.Ref `json:"output"`
}

// TaskParallelClaimV2 预分配单次 Run 身份、冻结额度及完整来源；领取不证明 Run 已存在。
type TaskParallelClaimV2 struct {
	StepID            string                     `json:"step_id"`
	Attempt           int                        `json:"attempt"`
	RunID             domain.RunID               `json:"run_id"`
	CreationEventID   string                     `json:"creation_event_id"`
	SessionID         string                     `json:"session_id"`
	ConfigFingerprint string                     `json:"config_fingerprint"`
	Allowance         uint64                     `json:"allowance"`
	Dependencies      []TaskParallelDependencyV2 `json:"dependencies"`
}

// TaskParallelWavePayloadV2 原子领取当前完整波次；ClaimDigest 不是额外的用户审批。
type TaskParallelWavePayloadV2 struct {
	AttachedRevision     uint64                `json:"attached_revision"`
	WorkspaceObservation string                `json:"workspace_observation"`
	ClaimDigest          string                `json:"claim_digest"`
	Claims               []TaskParallelClaimV2 `json:"claims"`
}

// TaskParallelBoundPayloadV2 绑定已领取 Run 的真实创建锚点声明，App 须另外验证 Journal。
type TaskParallelBoundPayloadV2 struct {
	ClaimEventHash    string       `json:"claim_event_hash"`
	StepID            string       `json:"step_id"`
	Attempt           int          `json:"attempt"`
	RunID             domain.RunID `json:"run_id"`
	CreationEventID   string       `json:"creation_event_id"`
	SessionID         string       `json:"session_id"`
	WorkspaceHash     string       `json:"workspace_hash"`
	ConfigFingerprint string       `json:"config_fingerprint"`
	CreationAnchor    RunAnchor    `json:"creation_anchor"`
}

// TaskParallelObservedPayloadV2 收束已绑定的同一 Run；未决不携带输出或验收证据。
type TaskParallelObservedPayloadV2 struct {
	ClaimEventHash           string        `json:"claim_event_hash"`
	StepID                   string        `json:"step_id"`
	Attempt                  int           `json:"attempt"`
	RunID                    domain.RunID  `json:"run_id"`
	State                    StepState     `json:"state"`
	RunHead                  RunAnchor     `json:"run_head"`
	ModelRequests            uint64        `json:"model_requests"`
	Output                   *contract.Ref `json:"output,omitempty"`
	WorkspaceObservation     string        `json:"workspace_observation,omitempty"`
	VerificationDigest       string        `json:"verification_digest,omitempty"`
	ResearchProvenanceDigest string        `json:"research_provenance_digest,omitempty"`
	ErrorClass               string        `json:"error_class,omitempty"`
}

// TaskParallelGatePayloadV2 绑定当前精确链头及已声明的独立审查证据，不代替真实操作者。
type TaskParallelGatePayloadV2 struct {
	StepID                   string                     `json:"step_id"`
	Attempt                  int                        `json:"attempt"`
	Decision                 string                     `json:"decision"`
	Reason                   string                     `json:"reason"`
	Dependencies             []TaskParallelDependencyV2 `json:"dependencies"`
	WorkspaceObservation     string                     `json:"workspace_observation"`
	VerificationDigest       string                     `json:"verification_digest"`
	ResearchProvenanceDigest string                     `json:"research_provenance_digest"`
	ReviewDigest             string                     `json:"review_digest"`
}

// TaskParallelFinishedPayloadV2 只记录已有结算事实所允许的整链终态。
type TaskParallelFinishedPayloadV2 struct {
	State  string `json:"state"`
	Reason string `json:"reason"`
}

// TaskParallelNodeV2 保存一次领取及独立创建和结算观察；不表示进程活性。
type TaskParallelNodeV2 struct {
	ID                       string
	Kind                     string
	State                    string
	ClaimEventHash           string
	Claim                    *TaskParallelClaimV2
	ClaimObservation         string
	CreationAnchor           *RunAnchor
	RunHead                  *RunAnchor
	ModelRequests            uint64
	Output                   *contract.Ref
	WorkspaceObservation     string
	VerificationDigest       string
	ResearchProvenanceDigest string
	ErrorClass               string
	GateDecision             string
	GateEvidenceDigest       string
	Reason                   string
}

// TaskParallelSnapshotV2 是从指定原始定义及持久事件重放的领域声明，不是实际 Run 或权限证明。
type TaskParallelSnapshotV2 struct {
	WorkflowID      ID
	WorkspaceHash   string
	Created         TaskParallelCreatedPayloadV2
	HeadSeq         uint64
	HeadHash        string
	Nodes           []TaskParallelNodeV2
	ReadyNodes      []string
	HumanReview     bool
	RootObservation string
	Finished        bool
	FinishState     string
	FinishReason    string
	definition      Definition
	runAnchors      map[string]bool
}

// EncodeTaskParallelPayloadV2 生成规范 JSON；不得借脱敏或宽松解码改变已经审阅的身份。
func EncodeTaskParallelPayloadV2(payload any) (json.RawMessage, error) {
	raw, err := canonicaljson.Marshal(payload)
	if err != nil {
		return nil, err
	}
	if len(raw) == 0 || len(raw) > taskParallelMaxPayloadV2 {
		return nil, errors.New("task parallel v2 payload size invalid")
	}
	return json.RawMessage(raw), nil
}

// taskParallelDecodeV2 只接受精确类型字段和整数，事件必须是规范原字节；已保存定义保留原编码。
func taskParallelDecodeV2(raw []byte, out any, event bool) error {
	if len(raw) == 0 || len(raw) > MaxDefinitionArtifactBytes || !utf8.Valid(raw) {
		return errors.New("task parallel v2 invalid JSON size or encoding")
	}
	normalized, err := canonicaljson.NormalizeObjectMembers(raw)
	if err != nil || json.Unmarshal(normalized, out) != nil {
		return errors.New("task parallel v2 invalid exact JSON")
	}
	typed, err := canonicaljson.Marshal(out)
	if err != nil || !bytes.Equal(normalized, typed) || event && !bytes.Equal(raw, typed) {
		return errors.New("task parallel v2 requires exact typed fields and canonical event bytes")
	}
	return nil
}

// taskParallelEventPayloadV2 限定本世代六种负载，拒绝混入旧事件。
func taskParallelEventPayloadV2(e Event) (any, error) {
	var p any
	switch e.Type {
	case TaskParallelCreatedV2:
		p = &TaskParallelCreatedPayloadV2{}
	case TaskParallelWaveClaimedV2:
		p = &TaskParallelWavePayloadV2{}
	case TaskParallelRunBoundV2:
		p = &TaskParallelBoundPayloadV2{}
	case TaskParallelAttemptObservedV2:
		p = &TaskParallelObservedPayloadV2{}
	case TaskParallelGateDecidedV2:
		p = &TaskParallelGatePayloadV2{}
	case TaskParallelFinishedV2:
		p = &TaskParallelFinishedPayloadV2{}
	default:
		return nil, errors.New("unrecognized task parallel v2 event")
	}
	return p, taskParallelDecodeV2(e.Payload, p, true)
}

// taskParallelEventShapeV2 验证事件共用形状和专属实例命名空间。
func taskParallelEventShapeV2(e Event) error {
	id, prefixed := strings.CutPrefix(string(e.WorkflowID), TaskParallelWorkflowIDPrefixV2)
	if e.SchemaVersion != TaskParallelEventSchemaV2 || !prefixed || !parallelBareHash(id) ||
		!validDefinitionID(e.EventID) || !parallelDigest(e.WorkspaceHash) || e.Seq == 0 || e.Seq > taskParallelMaxEventsV2 ||
		e.OccurredAt.IsZero() || !parallelBareHash(e.PrevHash) || (e.Seq == 1) != (e.Type == TaskParallelCreatedV2) ||
		(e.Seq == 1) != (e.PrevHash == GenesisHash) || len(e.Payload) == 0 || len(e.Payload) > taskParallelMaxPayloadV2 {
		return errors.New("invalid task parallel v2 event shape")
	}
	return nil
}

// NewTaskParallelEventV2 构造一次明确身份与时刻的事件；完整因果由 ProjectTaskParallelV2 校验。
func NewTaskParallelEventV2(draft EventDraft, eventID string, seq uint64, prevHash string) (Event, error) {
	event := Event{SchemaVersion: TaskParallelEventSchemaV2, EventID: eventID, WorkflowID: draft.WorkflowID, WorkspaceHash: draft.WorkspaceHash, Seq: seq, OccurredAt: draft.OccurredAt.UTC(),
		Type: draft.Type, Payload: slices.Clone(draft.Payload), PrevHash: prevHash}
	if err := taskParallelEventShapeV2(event); err != nil {
		return Event{}, err
	}
	if _, err := taskParallelEventPayloadV2(event); err != nil {
		return Event{}, err
	}
	hash, err := ComputeEventHash(event)
	if err != nil {
		return Event{}, err
	}
	event.EventHash = hash
	return event, nil
}

// taskParallelDefinitionV2 从真实冻结制品正文重建模式并核对实际创建声明。
func taskParallelDefinitionV2(e Event, p TaskParallelCreatedPayloadV2, raw []byte) (Definition, error) {
	if p.PlanMode != TaskParallelPlanMode {
		return Definition{}, errors.New("task parallel v2 creation identity or definition artifact mismatch")
	}
	d, err := taskParallelDefinitionFactsV2(e, p, raw)
	if err != nil {
		return Definition{}, err
	}
	expectedID, err := TaskParallelWorkflowIDV2(p.ReviewedPlanDigest, p.Definition.Artifact.SHA256, p.BaseConfigFingerprint, d.MaxModelRequests)
	if err != nil {
		return Definition{}, err
	}
	if e.WorkflowID != expectedID {
		return Definition{}, errors.New("task parallel v2 frozen task, scope, acceptance or workflow identity mismatch")
	}
	return d, nil
}

// taskParallelDefinitionFactsV2 共享原始定义和任务归属声明的核验；每个世代另核模式与实例身份。
func taskParallelDefinitionFactsV2(e Event, p TaskParallelCreatedPayloadV2, raw []byte) (Definition, error) {
	if p.AuthorizationSource != TaskWorkflowAuthorization ||
		!validDefinitionID(p.TaskID) || !validDefinitionID(p.GoalID) || p.TaskID == p.GoalID ||
		p.AuthorizedRevision == 0 || p.AuthorizedRevision > math.MaxInt64-2 || p.PreparedRevision != p.AuthorizedRevision+1 ||
		p.GoalRevision == 0 || p.GoalRevision > math.MaxInt64 || p.HostLaunch.PreparedRevision != p.PreparedRevision ||
		!parallelDigest(p.ReviewedPlanDigest) || !parallelDigest(p.GoalSequenceDigest) || !parallelDigest(p.HostLaunch.LaunchSHA256) ||
		!parallelDigest(p.AcceptanceDigest) || !parallelDigest(p.BaseConfigFingerprint) || p.Definition.Validate() != nil ||
		!parallelDigest(p.Definition.Artifact.SHA256) || int64(len(raw)) != p.Definition.Artifact.Bytes ||
		fmt.Sprintf("sha256:%x", sha256.Sum256(raw)) != p.Definition.Artifact.SHA256 {
		return Definition{}, errors.New("task parallel v2 creation identity or definition artifact mismatch")
	}
	for _, cfg := range []string{p.EffectiveConfigs.ResearchA, p.EffectiveConfigs.ResearchB, p.EffectiveConfigs.Worker, p.EffectiveConfigs.Program, p.EffectiveConfigs.Review} {
		if !parallelDigest(cfg) {
			return Definition{}, errors.New("task parallel v2 requires frozen effective configurations")
		}
	}
	var d Definition
	if err := taskParallelDecodeV2(raw, &d, false); err != nil {
		return Definition{}, err
	}
	if err := d.ValidateTaskParallelV2(); err != nil {
		return Definition{}, err
	}
	if d.ID != p.Definition.ID || d.ID != DefinitionID(TaskParallelPlanDefinitionPrefix+p.TaskID) ||
		d.Revision != p.Definition.Revision || d.WorkspaceHash != e.WorkspaceHash || d.Verification == nil ||
		d.Verification.Digest != p.AcceptanceDigest {
		return Definition{}, errors.New("task parallel v2 frozen task, scope, acceptance or workflow identity mismatch")
	}
	return d, nil
}

// ProjectTaskParallelV2 重放同一任务真实定义及完整独立哈希链，不读 Journal 或签发执行权限。
func ProjectTaskParallelV2(events []Event, definitionJSON []byte) (*TaskParallelSnapshotV2, error) {
	if len(events) == 0 || len(events) > taskParallelMaxEventsV2 || events[0].Type != TaskParallelCreatedV2 {
		return nil, errors.New("task parallel v2 requires its own bounded creation chain")
	}
	s := &TaskParallelSnapshotV2{WorkflowID: events[0].WorkflowID, WorkspaceHash: events[0].WorkspaceHash, HeadHash: GenesisHash, runAnchors: make(map[string]bool)}
	seen := make(map[string]bool, len(events))
	for i, e := range events {
		if err := taskParallelEventShapeV2(e); err != nil {
			return nil, err
		}
		if e.WorkflowID != s.WorkflowID || e.WorkspaceHash != s.WorkspaceHash || e.Seq != uint64(i+1) ||
			e.PrevHash != s.HeadHash || seen[e.EventID] || s.Finished || !parallelBareHash(e.EventHash) {
			return nil, errors.New("task parallel v2 chain identity, order or terminal mismatch")
		}
		hash, err := ComputeEventHash(e)
		if err != nil || e.EventHash != hash {
			return nil, errors.New("task parallel v2 event hash mismatch")
		}
		p, err := taskParallelEventPayloadV2(e)
		if err != nil {
			return nil, err
		}
		if i == 0 {
			created := p.(*TaskParallelCreatedPayloadV2)
			s.definition, err = taskParallelDefinitionV2(e, *created, definitionJSON)
			if err != nil {
				return nil, err
			}
			s.Created = *created
			for _, n := range s.definition.Nodes {
				s.Nodes = append(s.Nodes, TaskParallelNodeV2{ID: n.ID, Kind: n.Kind, State: TaskParallelPendingV2})
			}
		} else if err = s.applyV2(e, p); err != nil {
			return nil, fmt.Errorf("task parallel v2 event %d: %w", e.Seq, err)
		}
		seen[e.EventID] = true
		s.HeadSeq, s.HeadHash = e.Seq, e.EventHash
		s.refreshReadyV2()
	}
	return s, nil
}

// nodeV2 只选择真实冻结定义对应的节点。
func (s *TaskParallelSnapshotV2) nodeV2(id string) *TaskParallelNodeV2 {
	for i := range s.Nodes {
		if s.Nodes[i].ID == id {
			return &s.Nodes[i]
		}
	}
	return nil
}

// refreshReadyV2 独立显示双根；前一波任何未结算、失败或中止都阻止新波。
func (s *TaskParallelSnapshotV2) refreshReadyV2() {
	s.ReadyNodes = []string{}
	s.HumanReview = false
	if s.Finished {
		return
	}
	for _, n := range s.Nodes {
		if n.State != TaskParallelPendingV2 && n.State != TaskParallelSucceededV2 {
			return
		}
	}
	if s.Nodes[0].State == TaskParallelPendingV2 && s.Nodes[1].State == TaskParallelPendingV2 {
		s.ReadyNodes = append(s.ReadyNodes, taskParallelIDsV2[0], taskParallelIDsV2[1])
		return
	}
	if s.Nodes[0].State != TaskParallelSucceededV2 || s.Nodes[1].State != TaskParallelSucceededV2 {
		return
	}
	for i := 2; i < len(s.Nodes); i++ {
		if s.Nodes[i].State == TaskParallelPendingV2 {
			if i == len(s.Nodes)-1 {
				s.HumanReview = true
			} else {
				s.ReadyNodes = append(s.ReadyNodes, s.Nodes[i].ID)
			}
			return
		}
	}
}

// Dependencies 返回唯一有序的前序成功 Run 锚点；独立审查的 Worker/Program 来源由宿主绑定。
func (s *TaskParallelSnapshotV2) Dependencies(stepID string) ([]TaskParallelDependencyV2, error) {
	var ids []string
	switch stepID {
	case "research-a", "research-b":
	case "worker":
		ids = taskParallelIDsV2[:2]
	case "program":
		ids = taskParallelIDsV2[2:3]
	case "review":
		ids = taskParallelIDsV2[2:4]
	case "accept":
		ids = taskParallelIDsV2[:5]
	default:
		return nil, errors.New("unknown task parallel v2 dependency target")
	}
	result := make([]TaskParallelDependencyV2, 0, len(ids))
	for _, id := range ids {
		n := s.nodeV2(id)
		if n == nil || n.State != TaskParallelSucceededV2 || n.Claim == nil || n.CreationAnchor == nil || n.RunHead == nil || n.Output == nil {
			return nil, errors.New("task parallel v2 prerequisite is not settled successfully")
		}
		result = append(result, TaskParallelDependencyV2{StepID: id, Attempt: 1, RunID: n.Claim.RunID, CreationAnchor: *n.CreationAnchor, TerminalAnchor: *n.RunHead, Output: *n.Output})
	}
	return result, nil
}

// effectiveV2 查找冻结配置及预算，Program 只能执行零模型请求的固定验证。
func (s *TaskParallelSnapshotV2) effectiveV2(id string) (string, uint64, bool) {
	cfg, b := s.Created.EffectiveConfigs, s.definition.ParallelBudgets
	switch id {
	case "research-a":
		return cfg.ResearchA, b.ResearchA, true
	case "research-b":
		return cfg.ResearchB, b.ResearchB, true
	case "worker":
		return cfg.Worker, b.Worker, true
	case "program":
		return cfg.Program, 0, true
	case "review":
		return cfg.Review, b.Review, true
	default:
		return "", 0, false
	}
}

// validateWaveV2 核对冻结成员、逐节点额度、独立 Run 身份及前置工作区版本。
func (s *TaskParallelSnapshotV2) validateWaveV2(p TaskParallelWavePayloadV2) error {
	if s.Finished || p.AttachedRevision != s.Created.PreparedRevision+1 || !parallelDigest(p.WorkspaceObservation) ||
		len(p.Claims) == 0 || len(p.Claims) != len(s.ReadyNodes) || len(p.Claims) > 2 {
		return errors.New("task parallel v2 must claim the exact ready wave and attached revision")
	}
	if p.Claims[0].StepID == "worker" && p.WorkspaceObservation != s.RootObservation ||
		(p.Claims[0].StepID == "program" || p.Claims[0].StepID == "review") && p.WorkspaceObservation != s.Nodes[2].WorkspaceObservation {
		return errors.New("task parallel v2 wave workspace observation drifted")
	}
	runs, created, sessions := map[domain.RunID]bool{}, map[string]bool{}, map[string]bool{}
	for _, n := range s.Nodes {
		if n.Claim != nil {
			runs[n.Claim.RunID] = true
			created[n.Claim.CreationEventID] = true
			sessions[n.Claim.SessionID] = true
		}
	}
	for i, c := range p.Claims {
		cfg, cap, ok := s.effectiveV2(c.StepID)
		if !ok || c.StepID != s.ReadyNodes[i] || c.Attempt != 1 || !validDefinitionID(string(c.RunID)) || !validDefinitionID(c.CreationEventID) ||
			runs[c.RunID] || created[c.CreationEventID] || cfg != c.ConfigFingerprint || cap != c.Allowance || c.Dependencies == nil ||
			(c.StepID == "review" && c.SessionID != "") || (c.StepID != "review" && (!validDefinitionID(c.SessionID) || sessions[c.SessionID])) {
			return errors.New("task parallel v2 claim identity, order, session, effective configuration or allowance mismatch")
		}
		deps, err := s.Dependencies(c.StepID)
		if err != nil || !slices.Equal(deps, c.Dependencies) {
			return errors.New("task parallel v2 claim dependency mismatch")
		}
		runs[c.RunID], created[c.CreationEventID], sessions[c.SessionID] = true, true, true
	}
	return nil
}

// WaveDigestV2 锚定本次完整领取及当前链头；不把摘要作为独立授权或运行结果。
func (s *TaskParallelSnapshotV2) WaveDigestV2(p TaskParallelWavePayloadV2) (string, error) {
	if err := s.validateWaveV2(p); err != nil {
		return "", err
	}
	p.ClaimDigest = ""
	return canonicaljson.Fingerprint("cairn-task-parallel-wave-v2", struct {
		Workflow  ID
		Workspace string
		Seq       uint64
		Head      string
		Created   TaskParallelCreatedPayloadV2
		Wave      TaskParallelWavePayloadV2
	}{s.WorkflowID, s.WorkspaceHash, s.HeadSeq, s.HeadHash, s.Created, p})
}

// applyWaveV2 原子记录整个领取，不生产 Run。
func (s *TaskParallelSnapshotV2) applyWaveV2(e Event, p TaskParallelWavePayloadV2) error {
	digest, err := s.WaveDigestV2(p)
	if err != nil || digest != p.ClaimDigest {
		return errors.New("task parallel v2 wave claim digest mismatch")
	}
	s.commitWaveV2(e, p)
	return nil
}

// commitWaveV2 仅应用已由对应世代验证的全部领取事实。
func (s *TaskParallelSnapshotV2) commitWaveV2(e Event, p TaskParallelWavePayloadV2) {
	if len(p.Claims) == 2 {
		s.RootObservation = p.WorkspaceObservation
	}
	for _, c := range p.Claims {
		n := s.nodeV2(c.StepID)
		n.State, n.ClaimEventHash, n.ClaimObservation = TaskParallelClaimedV2, e.EventHash, p.WorkspaceObservation
		n.Claim = &c
	}
}

// applyBoundV2 只绑定已预分配身份的一次创建事实声明。
func (s *TaskParallelSnapshotV2) applyBoundV2(p TaskParallelBoundPayloadV2) error {
	n := s.nodeV2(p.StepID)
	if n == nil || n.State != TaskParallelClaimedV2 || n.Claim == nil || n.ClaimEventHash != p.ClaimEventHash ||
		n.Claim.Attempt != p.Attempt || n.Claim.RunID != p.RunID || n.Claim.CreationEventID != p.CreationEventID ||
		n.Claim.SessionID != p.SessionID || s.WorkspaceHash != p.WorkspaceHash || n.Claim.ConfigFingerprint != p.ConfigFingerprint ||
		p.CreationAnchor.Sequence != 1 || !parallelAnchor(p.CreationAnchor) || s.runAnchors[p.CreationAnchor.EventHash] {
		return errors.New("task parallel v2 Run creation does not match exact claim")
	}
	n.State, n.CreationAnchor = TaskParallelBoundV2, &p.CreationAnchor
	s.runAnchors[p.CreationAnchor.EventHash] = true
	return nil
}

// allWaveBoundV2 在报告任何已请求模型的成员前，要求同波每个成员具有创建绑定。
func (s *TaskParallelSnapshotV2) allWaveBoundV2(hash string) bool {
	for _, n := range s.Nodes {
		if n.ClaimEventHash == hash && n.CreationAnchor == nil {
			return false
		}
	}
	return true
}

// taskParallelReasonV2 只接受短、已脱敏且可回放的明确决定原因。
func taskParallelReasonV2(t string) bool {
	return strings.TrimSpace(t) != "" && validDefinitionText(t, taskParallelMaxReasonV2) && string(contract.Redact([]byte(t))) == t
}

// applyObservedV2 严格单调地记录已有 Run 的结算或未决，保持预算、来源和版本声明。
func (s *TaskParallelSnapshotV2) applyObservedV2(p TaskParallelObservedPayloadV2) error {
	n := s.nodeV2(p.StepID)
	if n == nil || (n.State != TaskParallelBoundV2 && n.State != TaskParallelUncertainV2) || n.Claim == nil ||
		n.ClaimEventHash != p.ClaimEventHash || n.Claim.Attempt != p.Attempt || n.Claim.RunID != p.RunID ||
		n.CreationAnchor == nil || !parallelAnchor(p.RunHead) || s.runAnchors[p.RunHead.EventHash] ||
		p.ModelRequests > n.Claim.Allowance || p.ModelRequests < n.ModelRequests {
		return errors.New("task parallel v2 observation identity, anchor or allowance mismatch")
	}
	prior := n.CreationAnchor
	if n.RunHead != nil {
		prior = n.RunHead
	}
	if p.RunHead.Sequence <= prior.Sequence {
		return errors.New("task parallel v2 observation must advance the exact Run head")
	}
	if (p.ModelRequests > 0 || p.State == StepSucceeded || p.State == StepUncertain) && !s.allWaveBoundV2(p.ClaimEventHash) {
		return errors.New("task parallel v2 whole-wave binding barrier not satisfied")
	}
	if p.State == StepSucceeded {
		if p.ErrorClass != "" || !parallelOutput(p.Output) || !parallelDigest(p.WorkspaceObservation) ||
			(n.Kind != StepKindVerify && p.ModelRequests == 0) || (n.ID != "worker" && p.WorkspaceObservation != n.ClaimObservation) {
			return errors.New("task parallel v2 success requires output, actual request declaration and frozen observation")
		}
		for _, other := range s.Nodes {
			if other.ID != n.ID && other.Output != nil && other.Output.SHA256 == p.Output.SHA256 {
				return errors.New("task parallel v2 output ownership collision")
			}
		}
		if n.ID == "review" {
			if !parallelDigest(p.VerificationDigest) || !parallelDigest(p.ResearchProvenanceDigest) {
				return errors.New("task parallel v2 review requires independent report and provenance digests")
			}
		} else if p.VerificationDigest != "" || p.ResearchProvenanceDigest != "" {
			return errors.New("task parallel v2 non-review may not claim final verification")
		}
	} else {
		if p.Output != nil || p.WorkspaceObservation != "" || p.VerificationDigest != "" || p.ResearchProvenanceDigest != "" {
			return errors.New("task parallel v2 unverified state cannot report successful evidence")
		}
		switch p.State {
		case StepUncertain:
			if n.State != TaskParallelBoundV2 || p.ErrorClass != "" {
				return errors.New("task parallel v2 uncertainty may not repeat or claim terminal error")
			}
		case StepFailed, StepCancelled:
			if !validDefinitionID(p.ErrorClass) || n.State == TaskParallelUncertainV2 && p.State == StepCancelled {
				return errors.New("task parallel v2 terminal failure or cancellation not proven")
			}
		default:
			return errors.New("invalid task parallel v2 observed state")
		}
	}
	n.State, n.RunHead, n.ModelRequests = string(p.State), &p.RunHead, p.ModelRequests
	n.Output, n.WorkspaceObservation, n.ErrorClass = p.Output, p.WorkspaceObservation, p.ErrorClass
	n.VerificationDigest, n.ResearchProvenanceDigest = p.VerificationDigest, p.ResearchProvenanceDigest
	s.runAnchors[p.RunHead.EventHash] = true
	return nil
}

// GateDigestV2 固定完整已结算来源、链头及实际审查报告声明，不签发人审许可。
func (s *TaskParallelSnapshotV2) GateDigestV2(p TaskParallelGatePayloadV2) (string, error) {
	if err := s.validateGateV2(p); err != nil {
		return "", err
	}
	p.ReviewDigest = ""
	return canonicaljson.Fingerprint("cairn-task-parallel-human-gate-v2", struct {
		Workflow  ID
		Workspace string
		Seq       uint64
		Head      string
		Created   TaskParallelCreatedPayloadV2
		Gate      TaskParallelGatePayloadV2
	}{s.WorkflowID, s.WorkspaceHash, s.HeadSeq, s.HeadHash, s.Created, p})
}

// validateGateV2 共享精确审查来源核验；各事件世代分别计算自身摘要。
func (s *TaskParallelSnapshotV2) validateGateV2(p TaskParallelGatePayloadV2) error {
	if s.Finished || !s.HumanReview || p.StepID != "accept" || p.Attempt != 1 ||
		(p.Decision != GateApproved && p.Decision != GateRejected) || !taskParallelReasonV2(p.Reason) || p.Dependencies == nil ||
		p.WorkspaceObservation != s.Nodes[2].WorkspaceObservation || !parallelDigest(p.WorkspaceObservation) ||
		p.VerificationDigest != s.Nodes[4].VerificationDigest || !parallelDigest(p.VerificationDigest) ||
		p.ResearchProvenanceDigest != s.Nodes[4].ResearchProvenanceDigest || !parallelDigest(p.ResearchProvenanceDigest) {
		return errors.New("task parallel v2 human gate requires exact verification and source digests")
	}
	deps, err := s.Dependencies(p.StepID)
	if err != nil || !slices.Equal(deps, p.Dependencies) {
		return errors.New("task parallel v2 gate dependencies drifted")
	}
	return nil
}

// applyGateV2 记录一次明确人工决定和对应验证证据摘要。
func (s *TaskParallelSnapshotV2) applyGateV2(p TaskParallelGatePayloadV2) error {
	digest, err := s.GateDigestV2(p)
	if err != nil || digest != p.ReviewDigest {
		return errors.New("task parallel v2 gate review digest mismatch")
	}
	s.commitGateV2(p)
	return nil
}

// commitGateV2 仅记录已由对应世代核验的决定事实，不证明真实操作者。
func (s *TaskParallelSnapshotV2) commitGateV2(p TaskParallelGatePayloadV2) {
	n := s.nodeV2("accept")
	n.GateDecision, n.Reason, n.GateEvidenceDigest = p.Decision, p.Reason, p.VerificationDigest
	if p.Decision == GateApproved {
		n.State = TaskParallelSucceededV2
	} else {
		n.State = TaskParallelFailedV2
	}
}

// applyFinishedV2 不允许整链终态隐藏任何已领取未结算的 Run。
func (s *TaskParallelSnapshotV2) applyFinishedV2(p TaskParallelFinishedPayloadV2) error {
	if !taskParallelReasonV2(p.Reason) {
		return errors.New("task parallel v2 finish requires a valid reason")
	}
	failed, cancelled, all := false, false, true
	for _, n := range s.Nodes {
		switch n.State {
		case TaskParallelClaimedV2, TaskParallelBoundV2, TaskParallelUncertainV2:
			return errors.New("task parallel v2 finish cannot abandon an unsettled claim")
		case TaskParallelFailedV2:
			failed = true
		case TaskParallelCancelledV2:
			cancelled = true
		}
		if n.State != TaskParallelSucceededV2 {
			all = false
		}
	}
	switch p.State {
	case RunStateCompleted:
		if !all || s.Nodes[5].GateDecision != GateApproved {
			return errors.New("task parallel v2 completion requires all evidence and human approval")
		}
	case RunStateFailed:
		if !failed {
			return errors.New("task parallel v2 failure requires settled failure")
		}
	case RunStateCancelled:
		if !cancelled || failed {
			return errors.New("task parallel v2 cancellation requires settled cancellation without failure")
		}
	default:
		return errors.New("invalid task parallel v2 finish state")
	}
	s.Finished, s.FinishState, s.FinishReason = true, p.State, p.Reason
	return nil
}

// applyV2 只重放本世代事件，前置身份、负载和哈希已校验。
func (s *TaskParallelSnapshotV2) applyV2(e Event, p any) error {
	switch v := p.(type) {
	case *TaskParallelWavePayloadV2:
		return s.applyWaveV2(e, *v)
	case *TaskParallelBoundPayloadV2:
		return s.applyBoundV2(*v)
	case *TaskParallelObservedPayloadV2:
		return s.applyObservedV2(*v)
	case *TaskParallelGatePayloadV2:
		return s.applyGateV2(*v)
	case *TaskParallelFinishedPayloadV2:
		return s.applyFinishedV2(*v)
	default:
		return errors.New("mixed mode or duplicate task parallel v2 creation")
	}
}
