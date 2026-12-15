// [INPUT]: 调用者已核对的冻结身份、步骤锚与六份独立观测。
// [OUTPUT]: 仅为离线自洽的投影证据链生成版本化摘要。
// [POS]: 不读取引用、不验证签名或来源、不执行、不恢复、不授予审批。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

const (
	projectedReceiptVersion  = "projected-phase-receipts-v1"
	projectedReceiptViewKind = "protected-absent-v1"
	projectedReceiptMaxBytes = 16 << 10
)

// projectedReceiptScope pins the frozen identity known before any samples.
type projectedReceiptScope struct {
	TaskID, WorkflowID, DefinitionID                          string
	AuthorizedRevision, DefinitionRevision                    uint64
	WorkspaceSHA, ConfigSHA, IssueSHA, PlanSHA, DefinitionSHA string
	BaselineSHA, BaselineObservation, ViewKind                string
}

// projectedReceiptGate is the caller's exact gate read, not part of earlier
// receipts (its revision and workflow sequence may not yet have existed).
type projectedReceiptGate struct {
	TaskRevision, WorkflowSeq uint64
}

// projectedReceiptAttempt is the caller-verified successful first attempt in
// both journals. Workflow and run sequences are separate coordinate spaces.
type projectedReceiptAttempt struct {
	Role, RunID, CreationEventID, TerminalSHA, VerificationObservation string
	Attempt                                                            int
	StartSeq, FinishSeq, TerminalSeq                                   uint64
}

type projectedReceiptRef struct {
	SHA   string
	Bytes int
}

// projectedPhaseReceipt describes an independently persisted pre/post sample.
// Entry points must obtain it from the exact authenticated journal position,
// not a wire assertion, current filesystem sample, or replay fallback.
type projectedPhaseReceipt struct {
	Scope                              projectedReceiptScope
	Role, Edge, RunID, CreationEventID string
	Attempt                            int
	WorkflowStartSeq, RunSeq           uint64
	Observation, PreviousSHA           string
	Ref                                projectedReceiptRef
	Acquisition                        string
}

type projectedReceiptPair struct {
	Pre, Post *projectedPhaseReceipt
}

var errProjectedPhaseReceipts = errors.New("projected phase receipts are not consistent")

// projectedReceiptsDigest validates exactly Worker -> Program -> Reviewer. All
// inputs, including ref integrity, success, journal anchors, lock-held independent
// samples and the gate, must be verified by the caller. This function only compares
// their supplied metadata; it confers neither trust nor authority.
func projectedReceiptsDigest(scope projectedReceiptScope, gate projectedReceiptGate, steps [3]projectedReceiptAttempt, pairs [3]projectedReceiptPair) (string, error) {
	if !validProjectedReceiptScope(scope) || gate.TaskRevision <= scope.AuthorizedRevision || gate.WorkflowSeq == 0 {
		return "", fmt.Errorf("%w: frozen scope", errProjectedPhaseReceipts)
	}
	roles := [3]string{"worker", "program", "reviewer"}
	refs := make(map[string]bool, 6)
	runs := make(map[string]bool, 3)
	creates := make(map[string]bool, 3)
	terminals := make(map[string]bool, 3)
	lastSeq := uint64(1) // Workflow sequence 1 is the creation event.
	previous, visible := scope.BaselineSHA, scope.BaselineObservation
	for i, step := range steps {
		role := roles[i]
		if step.Role != role || step.Attempt != 1 || !validProjectedReceiptID(step.RunID) ||
			!validProjectedReceiptID(step.CreationEventID) || !validProjectedJournalHash(step.TerminalSHA) ||
			runs[step.RunID] || creates[step.CreationEventID] || terminals[step.TerminalSHA] ||
			step.StartSeq <= lastSeq || step.FinishSeq <= step.StartSeq ||
			step.FinishSeq > gate.WorkflowSeq || step.TerminalSeq <= 1 ||
			!validProjectedReceiptSHA(step.VerificationObservation) {
			return "", fmt.Errorf("%w: %s attempt", errProjectedPhaseReceipts, role)
		}
		runs[step.RunID], creates[step.CreationEventID], terminals[step.TerminalSHA] = true, true, true
		for j, sample := range [2]*projectedPhaseReceipt{pairs[i].Pre, pairs[i].Post} {
			edge, runSeq := "pre", uint64(1)
			if j == 1 {
				edge, runSeq = "post", step.TerminalSeq
			}
			if sample == nil || sample.Acquisition != "live_capture" || sample.Scope != scope ||
				sample.Role != role || sample.Edge != edge || sample.RunID != step.RunID ||
				sample.CreationEventID != step.CreationEventID || sample.Attempt != step.Attempt ||
				sample.WorkflowStartSeq != step.StartSeq || sample.RunSeq != runSeq ||
				!validProjectedReceiptSHA(sample.Observation) || sample.PreviousSHA != previous ||
				!validProjectedReceiptSHA(sample.Ref.SHA) || sample.Ref.SHA == scope.BaselineSHA ||
				sample.Ref.Bytes < 1 || sample.Ref.Bytes > projectedReceiptMaxBytes || refs[sample.Ref.SHA] {
				return "", fmt.Errorf("%w: %s %s receipt", errProjectedPhaseReceipts, role, edge)
			}
			if i == 0 && j == 1 {
				visible = sample.Observation
			}
			if sample.Observation != visible || (j == 1 && sample.Observation != step.VerificationObservation) {
				return "", fmt.Errorf("%w: %s %s observation", errProjectedPhaseReceipts, role, edge)
			}
			refs[sample.Ref.SHA], previous = true, sample.Ref.SHA
		}
		lastSeq = step.FinishSeq
	}
	encoded, err := json.Marshal(struct {
		Version string
		Scope   projectedReceiptScope
		Gate    projectedReceiptGate
		Steps   [3]projectedReceiptAttempt
		Pairs   [3]projectedReceiptPair
	}{projectedReceiptVersion, scope, gate, steps, pairs})
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("sha256:%x", sha256.Sum256(encoded)), nil
}

func validProjectedReceiptScope(scope projectedReceiptScope) bool {
	if !validProjectedReceiptID(scope.TaskID) || !validProjectedReceiptID(scope.WorkflowID) || !validProjectedReceiptID(scope.DefinitionID) ||
		scope.AuthorizedRevision == 0 || scope.DefinitionRevision == 0 || scope.ViewKind != projectedReceiptViewKind {
		return false
	}
	for _, digest := range [...]string{scope.WorkspaceSHA, scope.ConfigSHA, scope.IssueSHA, scope.PlanSHA,
		scope.DefinitionSHA, scope.BaselineSHA, scope.BaselineObservation} {
		if !validProjectedReceiptSHA(digest) {
			return false
		}
	}
	return true
}

func validProjectedReceiptSHA(value string) bool {
	hash, ok := strings.CutPrefix(value, "sha256:")
	return ok && validProjectedJournalHash(hash)
}

func validProjectedJournalHash(value string) bool {
	if len(value) != 64 || value != strings.ToLower(value) || strings.Trim(value, "0") == "" {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func validProjectedReceiptID(value string) bool {
	if len(value) == 0 || len(value) > 128 {
		return false
	}
	for _, ch := range value {
		if !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' ||
			ch == '-' || ch == '_' || ch == '.') {
			return false
		}
	}
	return true
}
