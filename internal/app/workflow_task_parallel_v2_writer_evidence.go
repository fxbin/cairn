// [INPUT]: 已核真实 V2 Writer 的原 Journal、内容寻址结果及结算工作区视图。
// [OUTPUT]: 仅原固定唯一成功 ApplyPatch 的不可替代证据；失败或错关联不允许 Program。
// [POS]: V2 固定响应专用只读核验，不执行任何写入、不签发审批、不修改旧 V1。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
	"github.com/fxbin/cairn/internal/runtime/artifact"
	"github.com/fxbin/cairn/internal/runtime/tools"
)

type taskParallelWriterEvidenceV2 struct {
	Digest string
	Bytes  int64
}

// verifyTaskParallelWriterExecutionV2 建立唯一实际成功写入证据，而非仅依赖 LastMutationSeq（启动即更新）。
// 调用者已核原 Run 归属和完整 Journal；此核验仅使用这些事实及原内容寻址制品。
func verifyTaskParallelWriterExecutionV2(stateDir, hash string, run domain.RunProjection, events []domain.Event) (taskParallelWriterEvidenceV2, error) {
	return verifyTaskParallelWriterExecutionForTargetV2(stateDir, hash, run, events, nil, false)
}

// verifyTaskParallelWriterExecutionForTargetV2 共享真实唯一写操作核验；B 只允许其固定目标。
func verifyTaskParallelWriterExecutionForTargetV2(stateDir, hash string, run domain.RunProjection, events []domain.Event, target *workflow.TaskParallelBatchTargetPinV1, live bool) (taskParallelWriterEvidenceV2, error) {
	path := "answer.txt"
	allowed := taskParallelFixturePatchV2
	if target != nil {
		if !taskParallelBatchSecondTargetV2(*target) {
			return taskParallelWriterEvidenceV2{}, ErrVerifierTarget
		}
		path = target.Path
		allowed = func(raw json.RawMessage) bool { return taskParallelBatchSecondPatchV2(raw, *target) }
	} else if live {
		return taskParallelWriterEvidenceV2{}, ErrTaskConflict
	}

	bad := func() (taskParallelWriterEvidenceV2, error) {
		return taskParallelWriterEvidenceV2{}, fmt.Errorf("%w: task parallel V2 writer lacks its single confirmed patch", ErrVerifierTarget)
	}
	corrupt := func(err error) (taskParallelWriterEvidenceV2, error) {
		return taskParallelWriterEvidenceV2{}, errors.Join(ErrStateCorrupt, err)
	}
	if (!live && run.State != domain.RunCompleted || live && run.PendingOperation != nil) || run.LastMutationSeq == 0 || run.WorkspaceHash != hash || len(events) == 0 {
		return bad()
	}
	var evidence taskParallelWriterEvidenceV2
	var operation domain.OperationID
	var turn domain.TurnID
	var fingerprint, summary string
	var result contract.ToolResult
	var started uint64
	stage := 0
	for _, event := range events {
		if event.RunID != run.ID || event.WorkspaceHash != hash {
			return corrupt(nil)
		}
		if event.Type == domain.EventToolCallProposed {
			var p struct {
				ToolName  string          `json:"tool_name"`
				Arguments json.RawMessage `json:"arguments"`
			}
			if err := json.Unmarshal(event.Payload, &p); err != nil {
				return corrupt(err)
			}
			if p.ToolName == "apply_patch" {
				if stage != 0 || event.OperationID == nil || event.TurnID == nil || !allowed(p.Arguments) {
					return bad()
				}
				var patch tools.PatchArguments
				if err := contract.DecodeToolArguments(p.Arguments, &patch); err != nil {
					return corrupt(err)
				}
				evidence = taskParallelWriterEvidenceV2{Digest: taskParallelEvidenceDigestV2([]byte(*patch.Content)), Bytes: int64(len(*patch.Content))}
				operation, turn, stage = *event.OperationID, *event.TurnID, 1
				continue
			}
		}
		if event.Type == domain.EventOperationStarted {
			var p struct {
				ToolName        string `json:"tool_name"`
				SideEffectClass string `json:"side_effect_class"`
				MutationBarrier bool   `json:"mutation_barrier"`
				Path            string `json:"planned_path"`
				Before          string `json:"planned_before"`
				After           string `json:"planned_after"`
			}
			if err := json.Unmarshal(event.Payload, &p); err != nil {
				return corrupt(err)
			}
			if p.SideEffectClass != string(contract.SideEffectNone) || p.MutationBarrier || p.ToolName == "apply_patch" {
				if stage != 5 || event.OperationID == nil || *event.OperationID != operation || event.TurnID == nil || *event.TurnID != turn ||
					p.ToolName != "apply_patch" || p.SideEffectClass != string(contract.SideEffectWorkspace) || p.MutationBarrier ||
					p.Path != path || p.Before != "absent" || p.After != evidence.Digest {
					return bad()
				}
				started, stage = event.Seq, 6
				continue
			}
		}
		if operation == "" || event.OperationID == nil || *event.OperationID != operation {
			continue
		}
		if event.TurnID == nil || *event.TurnID != turn {
			return bad()
		}
		switch event.Type {
		case domain.EventPolicyDecided, domain.EventApprovalRequested, domain.EventApprovalGranted:
			var p struct {
				Effect      string `json:"effect"`
				Rule        string `json:"rule"`
				Fingerprint string `json:"fingerprint"`
				Summary     string `json:"summary"`
				Actor       string `json:"actor"`
			}
			if err := json.Unmarshal(event.Payload, &p); err != nil {
				return corrupt(err)
			}
			switch {
			case stage == 1 && event.Type == domain.EventPolicyDecided && p.Effect == "ask" && p.Rule == "workspace_write" && p.Fingerprint != "" && p.Summary != "":
				fingerprint, summary, stage = p.Fingerprint, p.Summary, 2
			case stage == 2 && event.Type == domain.EventApprovalRequested && p.Rule == "workspace_write" && p.Fingerprint == fingerprint && p.Summary == summary:
				stage = 3
			case stage == 3 && event.Type == domain.EventApprovalGranted && p.Fingerprint == fingerprint && p.Actor == "user":
				stage = 4
			case stage == 4 && event.Type == domain.EventPolicyDecided && p.Effect == "allow" && p.Rule == "approved_once" && p.Fingerprint == fingerprint:
				stage = 5
			default:
				return bad()
			}
		case domain.EventOperationSucceeded:
			var p struct {
				ToolName string          `json:"tool_name"`
				Result   json.RawMessage `json:"result"`
				Ref      *contract.Ref   `json:"result_ref"`
			}
			if err := json.Unmarshal(event.Payload, &p); err != nil {
				return corrupt(err)
			}
			if stage != 6 || p.ToolName != "apply_patch" || p.Ref == nil || p.Ref.MediaType != "application/json" || p.Ref.Bytes <= 0 {
				return bad()
			}
			store := artifact.Store{Root: manifestArtifactRoot(stateDir, hash)}
			raw, err := store.OpenBounded(*p.Ref, 16*1024)
			if err != nil || int64(len(raw)) != p.Ref.Bytes || !bytes.Equal(raw, contract.RedactJSON(p.Result)) {
				return corrupt(err)
			}
			if err := json.Unmarshal(raw, &result); err != nil {
				return corrupt(err)
			}
			var data struct {
				Path   string `json:"path"`
				Before string `json:"before_hash"`
				After  string `json:"after_hash"`
			}
			if err := contract.DecodeToolArguments(result.Data, &data); err != nil {
				return corrupt(err)
			}
			if !result.OK || result.Code != "ok" || result.Truncated || result.Bytes != evidence.Bytes || result.SHA256 != evidence.Digest ||
				data.Path != path || data.Before != "absent" || data.After != evidence.Digest {
				return bad()
			}
			stage = 7
		case domain.EventToolResultAppended:
			var appended contract.ToolResult
			if err := json.Unmarshal(event.Payload, &appended); err != nil {
				return corrupt(err)
			}
			if stage != 7 || !reflect.DeepEqual(appended, result) {
				return bad()
			}
			stage = 8
		default:
			return bad()
		}
	}
	if stage != 8 || started != run.LastMutationSeq {
		return bad()
	}
	return evidence, nil
}

// requireTaskParallelWriterMarkerV2 在原工作区租约内核对实际写文件字节；冷历史读取只核上面的原事件和制品。
func requireTaskParallelWriterMarkerV2(workspace tools.Workspace, evidence taskParallelWriterEvidenceV2) error {
	path, relative, err := workspace.Resolve("answer.txt")
	if err != nil || relative != "answer.txt" {
		return errors.Join(ErrVerifierTarget, err)
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() != evidence.Bytes || evidence.Bytes <= 0 || evidence.Bytes > 4096 {
		return errors.Join(ErrVerifierTarget, err)
	}
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	body, err := io.ReadAll(io.LimitReader(file, evidence.Bytes+1))
	if err != nil || int64(len(body)) != evidence.Bytes || taskParallelEvidenceDigestV2(body) != evidence.Digest {
		return errors.Join(ErrVerifierTarget, err)
	}
	return nil
}
