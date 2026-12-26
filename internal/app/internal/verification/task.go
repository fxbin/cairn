// [INPUT]: Run 验证事件、冻结合同和限定范围的制品读取函数。
// [OUTPUT]: 精确的验证开始记录、标准证据及验收结论。
// [POS]: 不持有状态目录。证据损坏报错，合法未满足不视为已验收。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package verification

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
)

// TaskEvidence 从指定验证事件读取标准级证据并绑定到冻结合同。
// 结构性问题（引用损坏、摘要不符、来源漂移）返回错误；证据合法但不满足合同
// （覆盖不完整、标准失败）返回 nil 且不报错，使只读视图仍可展示该运行。
func TaskEvidence(events []domain.Event, verificationSeq uint64, workspaceHash string, acceptance contract.AcceptanceContract, read func(contract.Ref) ([]byte, error)) (*contract.AcceptanceEvidence, error) {
	if verificationSeq == 0 || verificationSeq > uint64(len(events)) {
		return nil, nil
	}
	finish := events[verificationSeq-1]
	if finish.Type != domain.EventVerificationFinished || finish.TurnID == nil {
		return nil, nil
	}
	var finished domain.VerificationFinishedPayload
	if err := json.Unmarshal(finish.Payload, &finished); err != nil {
		return nil, fmt.Errorf("decode verification finish: %w", err)
	}
	if len(finished.EvidenceRef) == 0 || string(finished.EvidenceRef) == "null" {
		return nil, nil
	}
	var reference contract.Ref
	if err := json.Unmarshal(finished.EvidenceRef, &reference); err != nil {
		return nil, errors.New("invalid acceptance evidence reference")
	}
	if read == nil {
		return nil, errors.New("acceptance evidence reader is required")
	}
	content, err := read(reference)
	if err != nil {
		return nil, fmt.Errorf("read acceptance evidence: %w", err)
	}
	var evidence contract.AcceptanceEvidence
	if err := json.Unmarshal(content, &evidence); err != nil {
		return nil, errors.New("decode acceptance evidence")
	}
	if err := evidence.Validate(); err != nil {
		return nil, fmt.Errorf("invalid acceptance evidence: %w", err)
	}
	started, found := FindStart(events, int(verificationSeq-1), *finish.TurnID, finished.VerificationID)
	if !found {
		return nil, errors.New("acceptance evidence has no matching verification start")
	}
	if evidence.RunID != string(finish.RunID) || evidence.Source.VerificationID != finished.VerificationID {
		return nil, errors.New("acceptance evidence source does not match its run")
	}
	if finished.WorkspaceObservation == "" || finished.WorkspaceObservation != started.WorkspaceObservation {
		return nil, errors.New("acceptance evidence workspace observation drifted")
	}
	if finished.VerifiedMutationSeq == nil || *finished.VerifiedMutationSeq != started.LastMutationSeq {
		return nil, errors.New("acceptance evidence mutation sequence does not match its plan")
	}
	if evidence.Source.CommandsFingerprint != started.CommandsFingerprint {
		return nil, errors.New("acceptance evidence command fingerprint does not match its plan")
	}
	if started.PlanRef == nil || evidence.Source.PlanRef == nil || evidence.Source.PlanRef.SHA256 != started.PlanRef.SHA256 {
		return nil, errors.New("acceptance evidence plan reference does not match its plan")
	}
	if evidence.AcceptanceDigest != acceptance.Digest {
		return nil, errors.New("acceptance evidence contract digest mismatch")
	}
	if err := evidence.Satisfies(acceptance, workspaceHash, started.WorkspaceObservation); err != nil {
		return nil, nil
	}
	return &evidence, nil
}

// EvaluateTask 从已校验证据与冻结合同计算多级验收结论。当前没有独立
// Verifier 的 Finding 源，Findings 为空；这不等于"没有问题"，只表示本 Run 尚无
// 结构化发现。Coverage 从证据自带的覆盖计数派生，不重新引入第二事实源。
func EvaluateTask(acceptance contract.AcceptanceContract, evidence *contract.AcceptanceEvidence) (contract.AcceptanceEvaluation, error) {
	if evidence == nil {
		return contract.AcceptanceEvaluation{}, errors.New("acceptance evidence is required for evaluation")
	}
	coverage := contract.CoverageSummary{
		Total:                len(acceptance.Criteria),
		Required:             evidence.Coverage.Required,
		Covered:              evidence.Coverage.Covered,
		Executed:             evidence.Coverage.Passed,
		AuthorizedExceptions: 0,
		UncoveredRequired:    []string{},
		Complete:             evidence.Coverage.Complete,
	}
	return contract.EvaluateAcceptanceVerdict(contract.EvaluationInput{
		Acceptance: acceptance,
		Coverage:   coverage,
		Evidence:   evidence,
	})
}

// StartRecord 保存验证开始事件中供证据校验的绑定字段。
type StartRecord struct {
	VerificationID       string
	CommandsFingerprint  string
	LastMutationSeq      uint64
	WorkspaceObservation string
	PlanRef              *contract.Ref
}

// FindStart 在同一轮次内定位 finish 对应的 started 事件。
func FindStart(events []domain.Event, finishIndex int, turnID domain.TurnID, verificationID string) (StartRecord, bool) {
	if finishIndex < 0 || finishIndex >= len(events) {
		return StartRecord{}, false
	}
	for index := finishIndex - 1; index >= 0; index-- {
		event := events[index]
		if event.Type != domain.EventVerificationStarted || event.TurnID == nil || *event.TurnID != turnID {
			continue
		}
		var payload struct {
			VerificationID       string        `json:"verification_id"`
			CommandsFingerprint  string        `json:"commands_fingerprint"`
			LastMutationSeq      uint64        `json:"last_mutation_seq"`
			WorkspaceObservation string        `json:"workspace_observation"`
			PlanRef              *contract.Ref `json:"plan_ref"`
		}
		if json.Unmarshal(event.Payload, &payload) != nil || payload.VerificationID != verificationID {
			return StartRecord{}, false
		}
		return StartRecord{
			VerificationID:       payload.VerificationID,
			CommandsFingerprint:  payload.CommandsFingerprint,
			LastMutationSeq:      payload.LastMutationSeq,
			WorkspaceObservation: payload.WorkspaceObservation,
			PlanRef:              payload.PlanRef,
		}, true
	}
	return StartRecord{}, false
}
