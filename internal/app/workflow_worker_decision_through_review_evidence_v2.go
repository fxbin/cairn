// [INPUT]: schema6 原真实 Writer/Program/Reviewer Journal、内容寻址制品及当前受租约工作区。
// [OUTPUT]: 唯一实际写入、独立固定程序、全文件读取及最终待审查报告证据，沿用原完整审阅预算及严格原引用。
// [POS]: 只读验证与已验证证据组装；不执行工具，不授予任何验收或恢复权。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"slices"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
	"github.com/fxbin/cairn/internal/ports"
	"github.com/fxbin/cairn/internal/runtime/artifact"
)

// 只验证原 JSON 对象的语法和递归键唯一性，不重写 Core 实际 wire。
func decisionThroughReviewJSONV2(raw []byte) error {
	if _, e := canonicaljson.NormalizeObjectMembers(raw); e != nil {
		return ErrStateCorrupt
	}
	return nil
}

// 专属新模式的有界制品读取，同时核对原声明字节数。不改变通用 Store 或历史读者。
func decisionThroughReviewReadArtifactV2(store *artifact.Store, ref contract.Ref, limit int64) ([]byte, error) {
	if ref.Bytes <= 0 || (ref.MediaType != "application/json" && ref.MediaType != taskParallelDecisionThroughReviewRunMediaTypeV2 && ref.MediaType != taskParallelDecisionThroughReviewProgramMediaTypeV2) {
		return nil, ErrStateCorrupt
	}
	raw, e := store.OpenBounded(ref, limit)
	if e != nil || int64(len(raw)) != ref.Bytes || decisionThroughReviewJSONV2(raw) != nil {
		return nil, ErrStateCorrupt
	}
	return raw, nil
}

// 当前唯一目标必须仍是原实际受控内容；整个观察固定到 Writer 后版本。
// 本函数不写任何文件，适用于 Program/Reviewer 领取及第二程发送前的漂移拒绝。
func requireDecisionThroughReviewCurrentMarkerV2(scope TaskScope, wantObservation string) error {
	ws, _, e := workspaceFor(scope.Workspace, scope.Config)
	if e != nil || ws.Root != scope.Workspace {
		return errors.Join(ErrVerifierTarget, e)
	}
	entries, e := os.ReadDir(ws.Root)
	if e != nil || len(entries) != 1 || entries[0].Name() != "answer.txt" || !entries[0].Type().IsRegular() {
		return errors.Join(ErrVerifierTarget, e)
	}
	hash, n := workflow.TaskParallelDecisionDeliveryExpectedMarkerV2()
	if e = requireTaskParallelWriterMarkerV2(ws, taskParallelWriterEvidenceV2{Digest: hash, Bytes: n}); e != nil {
		return e
	}
	obs, e := ws.ObservationView(nil).Observation()
	if e != nil || wantObservation != "" && obs != wantObservation {
		return errors.Join(ErrVerifierTarget, e)
	}
	return nil
}

// 当前观察只从真实工作区获得；调用方另核相应前/后目标及原租约。
func decisionThroughReviewObservationV2(scope TaskScope) (string, error) {
	ws, _, e := workspaceFor(scope.Workspace, scope.Config)
	if e != nil || ws.Root != scope.Workspace {
		return "", errors.Join(ErrVerifierTarget, e)
	}
	return ws.ObservationView(nil).Observation()
}

// 原实际指向的制品内容，不采信模型文字、输出摘要或同内容旁路引用。
type decisionThroughReviewToolProofV2 struct {
	Proposed, Policy, Granted, Started, Succeeded, Appended workflow.RunAnchor
	OperationID                                             domain.OperationID
	Ref                                                     contract.Ref
	Result                                                  contract.ToolResult
	VersionedWire, ImmediateWire                            string
}

// 精确实际操作结果及内容寻址制品核对。原结果 ref 的预览不进入新事件。
func decisionThroughReviewOperationResultV2(stateDir, hash, tool string, event domain.Event) (contract.Ref, contract.ToolResult, error) {
	var out contract.ToolResult
	var p struct {
		ToolName string          `json:"tool_name"`
		Result   json.RawMessage `json:"result"`
		Ref      *contract.Ref   `json:"result_ref"`
	}
	if event.Type != domain.EventOperationSucceeded || decisionThroughReviewJSONV2(event.Payload) != nil || json.Unmarshal(event.Payload, &p) != nil || p.ToolName != tool || p.Ref == nil || p.Ref.MediaType != "application/json" || p.Ref.Bytes <= 0 {
		return contract.Ref{}, out, ErrTaskUnverified
	}
	ab := artifact.Store{Root: manifestArtifactRoot(stateDir, hash)}
	raw, e := decisionThroughReviewReadArtifactV2(&ab, *p.Ref, 16<<10)
	if e != nil || !bytes.Equal(raw, contract.RedactJSON(p.Result)) || json.Unmarshal(raw, &out) != nil || !out.OK || out.Code != "ok" || out.Truncated {
		return contract.Ref{}, out, errors.Join(ErrTaskUnverified, e)
	}
	ref := *p.Ref
	ref.TruncatedPreview = ""
	return ref, out, nil
}

// 原 ToolResultAppended 有 payload_version:1 封套；只去除该字段后精确比对制品。
// Resume 的 ordinary tool 重放使用原 versioned raw；同一次 Loop 的继续用实际 ToolResult JSON。
func decisionThroughReviewToolWireV2(stateDir, hash string, event domain.Event, ref contract.Ref, result contract.ToolResult) (string, string, error) {
	if event.Type != domain.EventToolResultAppended || decisionThroughReviewJSONV2(event.Payload) != nil {
		return "", "", ErrStateCorrupt
	}
	var versioned map[string]json.RawMessage
	if json.Unmarshal(event.Payload, &versioned) != nil || string(versioned["payload_version"]) != "1" {
		return "", "", ErrStateCorrupt
	}
	delete(versioned, "payload_version")
	unversioned, e := canonicaljson.Marshal(versioned)
	ab := artifact.Store{Root: manifestArtifactRoot(stateDir, hash)}
	raw, e2 := decisionThroughReviewReadArtifactV2(&ab, ref, 16<<10)
	if e != nil || e2 != nil || !bytes.Equal(unversioned, raw) {
		return "", "", errors.Join(ErrStateCorrupt, e, e2)
	}
	var actual contract.ToolResult
	if json.Unmarshal(event.Payload, &actual) != nil || !reflect.DeepEqual(actual, result) {
		return "", "", ErrStateCorrupt
	}
	marshaled, e := json.Marshal(actual)
	if e != nil {
		return "", "", e
	}
	return string(event.Payload), string(marshaled), nil
}

// 原真实 Writer Ask 后的明确用户授权、approved_once 与唯一结果。第二程前必核；
// 终态另复用旧完整成功写入核验，未终态不伪造 RunCompleted。
func decisionThroughReviewWriterPatchV2(stateDir, hash string, s *workflow.TaskParallelDecisionDeliverySnapshotV2, run domain.RunProjection, events []domain.Event) (decisionThroughReviewToolProofV2, error) {
	var out decisionThroughReviewToolProofV2
	ask := s.WriterAsk
	if ask == nil || s.WriterApproval == nil || run.ID != ask.RunID || run.PendingApproval != nil || run.PendingOperation != nil || run.LastMutationSeq == 0 {
		return out, ErrTaskUnverified
	}
	out.OperationID = ask.OperationID
	markerSha, markerBytes := workflow.TaskParallelDecisionDeliveryExpectedMarkerV2()
	stage := 0
	for _, ev := range events {
		if ev.Type == domain.EventToolCallProposed && (ev.OperationID == nil || *ev.OperationID != ask.OperationID) {
			return out, ErrTaskUnverified
		}
		if ev.Type == domain.EventOperationStarted && (ev.OperationID == nil || *ev.OperationID != ask.OperationID) {
			return out, ErrTaskUnverified
		}
		if ev.OperationID == nil || *ev.OperationID != ask.OperationID {
			continue
		}
		switch ev.Type {
		case domain.EventToolCallProposed:
			var p struct {
				CallID    string          `json:"call_id"`
				ToolName  string          `json:"tool_name"`
				Arguments json.RawMessage `json:"arguments"`
			}
			if stage != 0 || json.Unmarshal(ev.Payload, &p) != nil || decisionDeliveryAnchorV1(ev) != ask.Proposed {
				return out, ErrTaskUnverified
			}
			d, n, e := decisionDeliveryPatchV1(ports.ToolCall{ID: p.CallID, Name: p.ToolName, Arguments: p.Arguments}, "fixture-result")
			if e != nil || d != ask.ArgumentsSHA256 || n != ask.ArgumentsBytes {
				return out, ErrTaskUnverified
			}
			out.Proposed = decisionDeliveryAnchorV1(ev)
			stage = 1
		case domain.EventPolicyDecided, domain.EventApprovalRequested, domain.EventApprovalGranted:
			var p struct{ Effect, Rule, Fingerprint, Actor string }
			if json.Unmarshal(ev.Payload, &p) != nil || p.Fingerprint != ask.Fingerprint {
				return out, ErrTaskUnverified
			}
			switch {
			case stage == 1 && ev.Type == domain.EventPolicyDecided && p.Effect == "ask" && p.Rule == "workspace_write" && decisionDeliveryAnchorV1(ev) == ask.PolicyDecided:
				out.Policy = decisionDeliveryAnchorV1(ev)
				stage = 2
			case stage == 2 && ev.Type == domain.EventApprovalRequested && decisionDeliveryAnchorV1(ev) == ask.ApprovalRequested:
				stage = 3
			case stage == 3 && ev.Type == domain.EventApprovalGranted && p.Actor == "user":
				out.Granted = decisionDeliveryAnchorV1(ev)
				stage = 4
			case stage == 4 && ev.Type == domain.EventPolicyDecided && p.Effect == "allow" && p.Rule == "approved_once":
				stage = 5
			default:
				return out, ErrTaskUnverified
			}
		case domain.EventOperationStarted:
			var p struct {
				ToolName string `json:"tool_name"`
				Effect   string `json:"side_effect_class"`
				Barrier  bool   `json:"mutation_barrier"`
				Path     string `json:"planned_path"`
				Before   string `json:"planned_before"`
				After    string `json:"planned_after"`
			}
			if stage != 5 || json.Unmarshal(ev.Payload, &p) != nil || p.ToolName != "apply_patch" || p.Effect != string(contract.SideEffectWorkspace) || p.Barrier || p.Path != "answer.txt" || p.Before != "absent" || p.After != markerSha {
				return out, ErrTaskUnverified
			}
			out.Started = decisionDeliveryAnchorV1(ev)
			stage = 6
		case domain.EventOperationSucceeded:
			if stage != 6 {
				return out, ErrTaskUnverified
			}
			ref, r, e := decisionThroughReviewOperationResultV2(stateDir, hash, "apply_patch", ev)
			var data struct {
				Path   string `json:"path"`
				Before string `json:"before_hash"`
				After  string `json:"after_hash"`
			}
			if e != nil || contract.DecodeToolArguments(r.Data, &data) != nil || data.Path != "answer.txt" || data.Before != "absent" || data.After != markerSha || r.Bytes != markerBytes || r.SHA256 != markerSha {
				return out, errors.Join(ErrTaskUnverified, e)
			}
			out.Ref, out.Result, out.Succeeded = ref, r, decisionDeliveryAnchorV1(ev)
			stage = 7
		case domain.EventToolResultAppended:
			if stage != 7 {
				return out, ErrTaskUnverified
			}
			raw, immediate, e := decisionThroughReviewToolWireV2(stateDir, hash, ev, out.Ref, out.Result)
			if e != nil {
				return out, e
			}
			out.VersionedWire, out.ImmediateWire, out.Appended = raw, immediate, decisionDeliveryAnchorV1(ev)
			stage = 8
		default:
			return out, ErrTaskUnverified
		}
	}
	if stage != 8 || out.Started.Sequence != run.LastMutationSeq {
		return out, ErrTaskUnverified
	}
	if run.State == domain.RunCompleted {
		p, e := verifyTaskParallelWriterExecutionV2(stateDir, hash, run, events)
		if e != nil || p.Digest != markerSha || p.Bytes != markerBytes {
			return out, errors.Join(ErrTaskUnverified, e)
		}
	}
	return out, nil
}

// Reviewer 唯一完整实际 read_file 的原 Policy/operation/result，全量核对写入同一目标。
func decisionThroughReviewReadProofV2(stateDir, hash string, run domain.RunProjection, events []domain.Event) (decisionThroughReviewToolProofV2, error) {
	var out decisionThroughReviewToolProofV2
	if run.LastMutationSeq != 0 || run.SessionID != "" || run.PendingApproval != nil || run.PendingOperation != nil {
		return out, ErrTaskUnverified
	}
	markerSha, markerBytes := workflow.TaskParallelDecisionDeliveryExpectedMarkerV2()
	stage := 0
	for _, ev := range events {
		switch ev.Type {
		case domain.EventApprovalRequested, domain.EventApprovalGranted, domain.EventApprovalDenied:
			return out, ErrTaskUnverified
		case domain.EventToolCallProposed:
			var p struct {
				ToolName  string          `json:"tool_name"`
				Arguments json.RawMessage `json:"arguments"`
			}
			if stage != 0 || ev.OperationID == nil || json.Unmarshal(ev.Payload, &p) != nil || p.ToolName != "read_file" {
				return out, ErrTaskUnverified
			}
			if _, _, e := decisionThroughReviewReadArgumentsV2(p.Arguments); e != nil {
				return out, e
			}
			out.OperationID, out.Proposed = *ev.OperationID, decisionDeliveryAnchorV1(ev)
			stage = 1
		case domain.EventPolicyDecided:
			if ev.OperationID == nil || *ev.OperationID != out.OperationID || stage != 1 {
				return out, ErrTaskUnverified
			}
			var p struct{ Effect, Fingerprint string }
			if json.Unmarshal(ev.Payload, &p) != nil || p.Effect != "allow" || p.Fingerprint == "" {
				return out, ErrTaskUnverified
			}
			out.Policy = decisionDeliveryAnchorV1(ev)
			stage = 2
		case domain.EventOperationStarted:
			var p struct {
				ToolName string `json:"tool_name"`
				Effect   string `json:"side_effect_class"`
				Barrier  bool   `json:"mutation_barrier"`
			}
			if stage != 2 || ev.OperationID == nil || *ev.OperationID != out.OperationID || json.Unmarshal(ev.Payload, &p) != nil || p.ToolName != "read_file" || p.Effect != string(contract.SideEffectNone) || p.Barrier {
				return out, ErrTaskUnverified
			}
			out.Started = decisionDeliveryAnchorV1(ev)
			stage = 3
		case domain.EventOperationSucceeded:
			if stage != 3 || ev.OperationID == nil || *ev.OperationID != out.OperationID {
				return out, ErrTaskUnverified
			}
			ref, r, e := decisionThroughReviewOperationResultV2(stateDir, hash, "read_file", ev)
			var data struct {
				Path    string `json:"path"`
				Content string `json:"content"`
				Total   int64  `json:"total_bytes"`
				Offset  int64  `json:"offset"`
				Limit   int64  `json:"limit"`
			}
			if e != nil || contract.DecodeToolArguments(r.Data, &data) != nil || data.Path != "answer.txt" || data.Content != "fixture-result\n" || data.Total != markerBytes || data.Offset != 0 || data.Limit < markerBytes || r.Bytes != markerBytes || r.SHA256 != markerSha {
				return out, errors.Join(ErrTaskUnverified, e)
			}
			out.Ref, out.Result, out.Succeeded = ref, r, decisionDeliveryAnchorV1(ev)
			stage = 4
		case domain.EventToolResultAppended:
			if stage != 4 || ev.OperationID == nil || *ev.OperationID != out.OperationID {
				return out, ErrTaskUnverified
			}
			raw, immediate, e := decisionThroughReviewToolWireV2(stateDir, hash, ev, out.Ref, out.Result)
			if e != nil {
				return out, e
			}
			out.VersionedWire, out.ImmediateWire, out.Appended = raw, immediate, decisionDeliveryAnchorV1(ev)
			stage = 5
		case domain.EventOperationFailed, domain.EventOperationReconciled:
			return out, ErrTaskUnverified
		}
	}
	if stage != 5 {
		return out, ErrTaskUnverified
	}
	return out, nil
}

// 从原真实 PlanRef 解引用、验证实际动态 verification ID 及已冻结唯一 check；
// 只在新 ledger 中使用清除预览的副本，不更改原 Journal 或制品。
func validateDecisionThroughReviewProgramPlanV2(stateDir, hash string, s *workflow.TaskParallelDecisionDeliverySnapshotV2, ask workflow.TaskParallelDecisionDeliveryAskPayloadV2, events []domain.Event) error {
	if ask.StepID != "program" || ask.PlanRef == nil || ask.PlanRef.MediaType != "application/json" || ask.VerificationID == "" {
		return ErrTaskUnverified
	}
	ab := artifact.Store{Root: manifestArtifactRoot(stateDir, hash)}
	raw, e := decisionThroughReviewReadArtifactV2(&ab, *ask.PlanRef, 64<<10)
	var plan contract.VerificationPlanSpec
	want, e2 := workflow.WorkerDecisionDeliveryProgramArgumentsV2()
	if e != nil || e2 != nil || contract.DecodeToolArguments(raw, &plan) != nil || plan.Version != contract.VerificationPlanVersion ||
		plan.VerificationID != ask.VerificationID || plan.ConfigFingerprint != ask.ConfigFingerprint || plan.LastMutationSeq != 0 ||
		plan.Acceptance == nil || plan.Acceptance.Digest != s.Created.AcceptanceDigest || len(plan.Commands) != 1 || plan.Commands[0].ID != "check" ||
		!bytes.Equal(contract.RedactJSON(plan.Commands[0].Arguments), want) {
		return errors.Join(ErrTaskUnverified, e, e2)
	}
	fp, e := contract.FingerprintVerificationCommands(plan.Commands)
	if e != nil || fp != plan.CommandsFingerprint {
		return errors.Join(ErrTaskUnverified, e)
	}
	count := 0
	for _, ev := range events {
		if ev.Type != domain.EventVerificationStarted {
			continue
		}
		var p struct {
			ID          string        `json:"verification_id"`
			Ref         *contract.Ref `json:"plan_ref"`
			Fingerprint string        `json:"commands_fingerprint"`
			Observation string        `json:"workspace_observation"`
		}
		if json.Unmarshal(ev.Payload, &p) != nil || p.Ref == nil || p.ID != ask.VerificationID || p.Fingerprint != fp || p.Observation != ask.ClaimObservation {
			return ErrTaskUnverified
		}
		ref := *p.Ref
		ref.TruncatedPreview = ""
		if ref != *ask.PlanRef {
			return ErrTaskUnverified
		}
		count++
	}
	if count != 1 {
		return ErrTaskUnverified
	}
	return nil
}

// 固定实际检查结果；原覆盖核验与独立 Host+Seatbelt、精确 stdout 同时成立才允许 Review。
func decisionThroughReviewProgramProofV2(stateDir, hash string, s *workflow.TaskParallelDecisionDeliverySnapshotV2, run domain.RunProjection, events []domain.Event) (workflow.TaskParallelDecisionDeliveryProgramObservedPayloadV2, error) {
	var out workflow.TaskParallelDecisionDeliveryProgramObservedPayloadV2
	a := s.ProgramAsk
	if a == nil || s.ProgramApproval == nil || run.ID != a.RunID || verifyTaskParallelProgramExecutionV2(stateDir, hash, run, events) != nil || validateDecisionThroughReviewProgramPlanV2(stateDir, hash, s, *a, events) != nil {
		return out, ErrTaskUnverified
	}
	markerSha, markerBytes := workflow.TaskParallelDecisionDeliveryExpectedMarkerV2()
	for _, ev := range events {
		switch ev.Type {
		case domain.EventApprovalGranted:
			var p struct{ Fingerprint string }
			if ev.OperationID == nil || *ev.OperationID != a.OperationID || json.Unmarshal(ev.Payload, &p) != nil || p.Fingerprint != a.Fingerprint || out.ApprovalGranted.Sequence != 0 {
				return out, ErrTaskUnverified
			}
			out.ApprovalGranted = decisionDeliveryAnchorV1(ev)
		case domain.EventOperationStarted:
			if ev.OperationID == nil || *ev.OperationID != a.OperationID || out.ApprovalGranted.Sequence == 0 || out.OperationStarted.Sequence != 0 {
				return out, ErrTaskUnverified
			}
			out.OperationStarted = decisionDeliveryAnchorV1(ev)
		case domain.EventOperationSucceeded:
			if ev.OperationID == nil || *ev.OperationID != a.OperationID || out.OperationStarted.Sequence == 0 || out.OperationSucceeded.Sequence != 0 {
				return out, ErrTaskUnverified
			}
			_, r, e := decisionThroughReviewOperationResultV2(stateDir, hash, "exec_command", ev)
			var d struct {
				Argv         []string `json:"argv"`
				Backend      string   `json:"backend"`
				CWD          string   `json:"cwd"`
				ExitCode     int      `json:"exit_code"`
				Signal       string   `json:"signal"`
				Stdout       string   `json:"stdout"`
				Stderr       string   `json:"stderr"`
				OutputCapped bool     `json:"output_capped"`
			}
			if e != nil || json.Unmarshal(r.Data, &d) != nil || !slices.Equal(d.Argv, []string{"/usr/bin/grep", "-x", "fixture-result", "answer.txt"}) || d.Backend != "host+seatbelt" || d.CWD != "." || d.ExitCode != 0 || d.Signal != "" || d.Stdout != "fixture-result\n" || d.Stderr != "" || d.OutputCapped || r.Bytes != markerBytes {
				return out, errors.Join(ErrTaskUnverified, e)
			}
			out.Backend, out.ExitCode, out.StdoutSHA256, out.StdoutBytes = d.Backend, d.ExitCode, taskParallelEvidenceDigestV2([]byte(d.Stdout)), int64(len(d.Stdout))
			out.OperationSucceeded = decisionDeliveryAnchorV1(ev)
		case domain.EventVerificationFinished:
			var p domain.VerificationFinishedPayload
			if out.OperationSucceeded.Sequence == 0 || out.VerificationFinished.Sequence != 0 || json.Unmarshal(ev.Payload, &p) != nil || p.VerificationID != a.VerificationID || !p.OK || p.WorkspaceObservation != a.ClaimObservation || json.Unmarshal(p.EvidenceRef, &out.EvidenceRef) != nil {
				return out, ErrTaskUnverified
			}
			ab := artifact.Store{Root: manifestArtifactRoot(stateDir, hash)}
			raw, e := decisionThroughReviewReadArtifactV2(&ab, out.EvidenceRef, 64<<10)
			var proof contract.AcceptanceEvidence
			if e != nil || out.EvidenceRef.MediaType != "application/json" || contract.DecodeToolArguments(raw, &proof) != nil || proof.Source.PlanRef == nil || a.PlanRef == nil {
				return out, ErrTaskUnverified
			}
			plan := *proof.Source.PlanRef
			plan.TruncatedPreview = ""
			if plan != *a.PlanRef {
				return out, ErrTaskUnverified
			}
			out.VerificationFinished = decisionDeliveryAnchorV1(ev)
			out.EvidenceRef.TruncatedPreview = ""
		}
	}
	if out.VerificationFinished.Sequence == 0 || out.StdoutSHA256 != markerSha || out.StdoutBytes != markerBytes {
		return out, ErrTaskUnverified
	}
	out.ExecutionDigest, out.ApprovalEventHash, out.MarkerSHA256, out.MarkerBytes = s.Created.ExecutionDigest, s.ProgramApprovalEventHash, markerSha, markerBytes
	return out, nil
}

// 专属报告信封不修改原 WorkflowVerificationReport 或旧 Gate codec。
type DecisionThroughReviewReportV2 struct {
	Version                  int                                  `json:"version"`
	ExecutionDigest          string                               `json:"execution_digest"`
	Delivery                 workflow.WorkerDecisionDeliveryPinV2 `json:"delivery"`
	WriterApprovalEventHash  string                               `json:"writer_approval_event_hash"`
	ProgramApprovalEventHash string                               `json:"program_approval_event_hash"`
	ReviewReadEventHash      string                               `json:"review_read_event_hash"`
	Report                   WorkflowVerificationReport           `json:"report"`
}

// 真实 Writer/Program 的原终态、报告覆盖和独立 Review 输入；不伪装旧模式投影。
func decisionThroughReviewSourcesV2(ctx context.Context, stateDir string, s *workflow.TaskParallelDecisionDeliverySnapshotV2, def WorkflowDefinition, ledger []workflow.Event, body []byte, review TaskParallelModelPilotProviderReviewV1) (taskParallelReviewSourcesV2, error) {
	var zero taskParallelReviewSourcesV2
	if _, e := decisionThroughReviewPinnedProviderV2(s, review); e != nil {
		return zero, e
	}
	if s.WriterObserved == nil || s.ProgramObserved == nil || s.Delivery == nil {
		return zero, ErrTaskUnverified
	}
	wn, w, we, e := decisionThroughReviewCompletedV2(ctx, stateDir, s, def, "worker", ledger, body, review)
	if e != nil {
		return zero, e
	}
	pn, p, pe, e := decisionThroughReviewCompletedV2(ctx, stateDir, s, def, "program", ledger, body, review)
	if e != nil {
		return zero, e
	}
	wp, e := decisionThroughReviewWriterPatchV2(stateDir, s.WorkspaceHash, s, w, we)
	if e != nil || wp.Ref != s.WriterObserved.ToolResultRef || wp.Appended != s.WriterObserved.ToolResult || wp.Started != s.WriterObserved.OperationStarted || wp.Granted != s.WriterObserved.ApprovalGranted || wp.Succeeded != s.WriterObserved.OperationSucceeded {
		return zero, errors.Join(ErrTaskUnverified, e)
	}
	pp, e := decisionThroughReviewProgramProofV2(stateDir, s.WorkspaceHash, s, p, pe)
	if e != nil || pp.EvidenceRef != s.ProgramObserved.EvidenceRef || pp.OperationSucceeded != s.ProgramObserved.OperationSucceeded || pp.VerificationFinished != s.ProgramObserved.VerificationFinished || pp.ApprovalGranted != s.ProgramObserved.ApprovalGranted || pp.OperationStarted != s.ProgramObserved.OperationStarted || pp.StdoutSHA256 != s.ProgramObserved.StdoutSHA256 || pn.ClaimObservation != wn.WorkspaceObservation || pn.WorkspaceObservation != wn.WorkspaceObservation {
		return zero, errors.Join(ErrTaskUnverified, e)
	}
	version := wn.WorkspaceObservation
	criteria, e := verifierProgramContext(pe, p, version, VerifierRequest{TargetRunID: p.ID, StateDir: stateDir, Acceptance: *def.Verification}, s.WorkspaceHash)
	if e != nil || len(criteria) == 0 {
		return zero, errors.Join(ErrVerifierTarget, e)
	}
	return taskParallelReviewSourcesV2{def: def, worker: w, workerEvents: we, program: p, programEvents: pe, version: version, programCriteria: criteria}, nil
}

// 复用原独立审核任务构造，精确以此次 Writer 和 Program 实际版本为输入。
func decisionThroughReviewReviewerPromptV2(stateDir, hash string, src taskParallelReviewSourcesV2) (string, error) {
	artifacts, limited, e := verifierTargetArtifacts(src.workerEvents, manifestArtifactRoot(stateDir, hash))
	if e != nil {
		return "", e
	}
	terminal := src.workerEvents[len(src.workerEvents)-1]
	prompt, e := verifierTaskPrompt(verifierContext{TargetRunID: src.worker.ID, TerminalSequence: terminal.Seq, TargetVersion: terminal.EventHash, WorkspaceObservation: src.version, AcceptanceDigest: src.def.Verification.Digest, Criteria: src.def.Verification.Criteria, ProgramCriteria: src.programCriteria, Artifacts: artifacts, ArtifactsLimited: limited})
	if e != nil {
		return "", e
	}
	return prompt + "\n本次隔离审查先且只提出 read_file，精确参数 {\"path\":\"answer.txt\",\"offset\":0,\"limit\":1024}。取得实际完整工具结果后，第二次模型请求仅按原证据输出结构化 findings；不再调用工具，不作接受决定。", nil
}

// 原独立核验判定仍为唯一报告构造来源；实际 read 与两个物理序号另在 schema6 冷核。
func decisionThroughReviewBuildReportV2(ctx context.Context, stateDir string, s *workflow.TaskParallelDecisionDeliverySnapshotV2, def WorkflowDefinition, ledger []workflow.Event, body []byte, run domain.RunProjection, events []domain.Event, review TaskParallelModelPilotProviderReviewV1) (DecisionThroughReviewReportV2, []byte, error) {
	var zero DecisionThroughReviewReportV2
	src, e := decisionThroughReviewSourcesV2(ctx, stateDir, s, def, ledger, body, review)
	if e != nil || s.ReviewRead == nil {
		return zero, nil, errors.Join(ErrTaskUnverified, e)
	}
	proof, e := decisionThroughReviewReadProofV2(stateDir, s.WorkspaceHash, run, events)
	if e != nil || proof.Ref != s.ReviewRead.ToolResultRef || proof.Appended != s.ReviewRead.ToolResult || proof.Proposed != s.ReviewRead.Proposed || proof.Policy != s.ReviewRead.PolicyDecided || proof.Started != s.ReviewRead.OperationStarted || proof.Succeeded != s.ReviewRead.OperationSucceeded {
		return zero, nil, errors.Join(ErrTaskUnverified, e)
	}
	input := workflowVerificationInputs{Acceptance: *def.Verification, WorkerRunID: src.worker.ID, ProgramRunID: src.program.ID, ReviewRunID: run.ID, WorkspaceVersion: src.version}
	execution := workflowExecution{stateDir: stateDir, workspaceHash: s.WorkspaceHash}
	input.ProgramEvidence, input.ProgramRef, e = execution.workflowProgramEvidence(src.program, src.programEvents, input)
	if e != nil || input.ProgramEvidence == nil || input.ProgramRef == nil || input.ProgramRef.SHA256 != s.ProgramObserved.EvidenceRef.SHA256 {
		return zero, nil, errors.Join(ErrTaskUnverified, e)
	}
	verdict, e := verifiedWorkflowReview(run, events, src.workerEvents, input)
	if e != nil || verdict == nil {
		return zero, nil, errors.Join(ErrTaskUnverified, e)
	}
	receipt := contract.RedactJSON(contract.MustEncodeRedactedJSON(workflowReviewReceipt{RunID: run.ID, Terminal: decisionDeliveryAnchorV1(events[len(events)-1]), SubjectVersion: src.version, Findings: *verdict}))
	ref := contract.Ref{SHA256: taskParallelEvidenceDigestV2(receipt), Bytes: int64(len(receipt)), MediaType: "application/json"}
	input.ReviewRef, input.Findings = &ref, *verdict
	report, e := buildWorkflowVerificationReport(input)
	if e != nil || report.Evaluation.Verdict != contract.VerdictPassed {
		return zero, nil, errors.Join(ErrTaskUnverified, e)
	}
	return DecisionThroughReviewReportV2{Version: 2, ExecutionDigest: s.Created.ExecutionDigest, Delivery: *s.Delivery, WriterApprovalEventHash: s.WriterApprovalEventHash, ProgramApprovalEventHash: s.ProgramApprovalEventHash, ReviewReadEventHash: s.ReviewReadEventHash, Report: report}, receipt, nil
}
