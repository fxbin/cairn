// [INPUT]: Journal 事件、冻结合同与内容寻址制品。
// [OUTPUT]: 验证运行及冻结任务验收引用，支持只读制品查询。
// [POS]: 正常恢复核对合并正文。只结束运行仍允许撤销审批。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 制品引用完整性检查与只读取回。
// Author: fxbin
package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/fxbin/cairn/internal/adapters/journal/sqlite"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
	"github.com/fxbin/cairn/internal/runtime/artifact"
)

// checkArtifactReferences 验证日志 payload 引用的每一个制品文件及其摘要。
func checkArtifactReferences(ctx context.Context, journal *sqlite.Journal, stateDir, workspaceHash string) error {
	return checkArtifactReferencesFrom(ctx, journal.RunIDs, journal.Load, stateDir, workspaceHash)
}

// checkArtifactReferencesFrom 对给定读取视图保留全部运行及队列引用检查。
func checkArtifactReferencesFrom(
	ctx context.Context,
	list func(context.Context) ([]domain.RunID, error),
	load func(context.Context, domain.RunID) ([]domain.Event, error),
	stateDir, workspaceHash string,
) error {
	runIDs, err := list(ctx)
	if err != nil {
		return err
	}
	for _, runID := range runIDs {
		events, err := load(ctx, runID)
		if err != nil {
			return err
		}
		if runID == domain.QueueRunID {
			// 队列命名空间只校验内容制品引用，不做 run 冻结合同校验。
			if err := checkRunArtifactReferences(events, stateDir, workspaceHash); err != nil {
				return err
			}
			continue
		}
		if err := checkRunArtifactReferences(events, stateDir, workspaceHash); err != nil {
			return err
		}
		if err := checkFrozenRunContract(events, stateDir, workspaceHash); err != nil {
			return err
		}
	}
	return nil
}

// checkRunArtifactReferences 校验单次 Run 的所有制品引用。Evidence 只能读取
// 指定 Run，不能因其他 Run 的损坏而失去可用性；诊断则复用本函数遍历全部 Run。
func checkRunArtifactReferences(events []domain.Event, stateDir, workspaceHash string) error {
	return checkRunArtifacts(events, stateDir, workspaceHash, false, true)
}

// checkRunArtifactsForControl 在终止或拒绝时不读取旁路合并正文；实际续跑单独恢复验收合同。
func checkRunArtifactsForControl(events []domain.Event, stateDir, workspaceHash string, stopOnly bool) error {
	return checkRunArtifacts(events, stateDir, workspaceHash, stopOnly, false)
}

// checkRunArtifacts 为诊断与运行控制共享基础制品核验，独立控制两类附加引用。
func checkRunArtifacts(events []domain.Event, stateDir, workspaceHash string, stopOnly, checkAssignedAcceptance bool) error {
	root := manifestArtifactRoot(stateDir, workspaceHash)
	for _, event := range events {
		// Pin 的有效正文由 Core 在启动模型请求前绑定和校验。这里不读已撤销
		// 或损坏的 Pin，避免阻断显式终止或撤销后的恢复。
		if event.Type == domain.EventContextPinAdded || event.Type == domain.EventContextPinRemoved {
			continue
		}
		if event.Type == domain.EventSteeringInputSubmitted || event.Type == domain.EventSteeringInputConsumed {
			var input domain.ContextMergeInput
			if json.Unmarshal(event.Payload, &input) == nil && input.Kind == domain.ContextMergeKind {
				if !stopOnly {
					if err := checkContextMergeArtifact(root, input.ContentRef); err != nil {
						return fmt.Errorf("run %s event %d: %w", event.RunID, event.Seq, err)
					}
				}
				continue
			}
		}
		var payload struct {
			TaskRef                *contract.Ref   `json:"task_ref"`
			ResultRef              *contract.Ref   `json:"result_ref"`
			PlanRef                *contract.Ref   `json:"plan_ref"`
			ConfigRef              *contract.Ref   `json:"config_ref"`
			EvidenceRef            *contract.Ref   `json:"evidence_ref"`
			PlannedBeforeRef       *contract.Ref   `json:"planned_before_ref"`
			PriorContextRef        json.RawMessage `json:"prior_context_ref"`
			ProjectInstructionsRef json.RawMessage `json:"project_instructions_ref"`
			ContentRef             json.RawMessage `json:"content_ref"`
			ProtocolBlocksRef      json.RawMessage `json:"protocol_blocks_ref"`
		}
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			continue
		}
		if checkAssignedAcceptance && payload.TaskRef != nil && payload.TaskRef.MediaType == assignedTaskAcceptanceMediaType {
			if _, err := readAssignedAcceptance(&artifact.Store{Root: root}, *payload.TaskRef); err != nil {
				return fmt.Errorf("run %s event %d: %w", event.RunID, event.Seq, err)
			}
		}
		if len(payload.ProjectInstructionsRef) > 0 {
			if _, err := contract.ReadProjectInstructions(&artifact.Store{Root: root}, payload.ProjectInstructionsRef); err != nil {
				return fmt.Errorf("run %s event %d: %w", event.RunID, event.Seq, err)
			}
		}
		for name, raw := range map[string]json.RawMessage{
			"prior_context_ref":   payload.PriorContextRef,
			"content_ref":         payload.ContentRef,
			"protocol_blocks_ref": payload.ProtocolBlocksRef,
		} {
			if len(raw) == 0 {
				continue
			}
			var reference contract.Ref
			if string(raw) == "null" || json.Unmarshal(raw, &reference) != nil {
				return fmt.Errorf("run %s event %d: invalid %s", event.RunID, event.Seq, name)
			}
			if err := checkArtifactReference(root, reference); err != nil {
				return fmt.Errorf("run %s event %d: %w", event.RunID, event.Seq, err)
			}
		}
		// 验证计划与冻结配置是审批绑定的信任根，与结果制品同等纳入
		// 存在性与摘要校验，防止被删除或篡改后静默通过诊断；before 快照
		// 是工作区回退的恢复源，同样必须完整在档。
		for _, reference := range []*contract.Ref{payload.ResultRef, payload.PlanRef, payload.ConfigRef, payload.EvidenceRef, payload.PlannedBeforeRef} {
			if reference == nil {
				continue
			}
			if err := checkArtifactReference(root, *reference); err != nil {
				return fmt.Errorf("run %s event %d: %w", event.RunID, event.Seq, err)
			}
		}
	}
	return nil
}

// checkContextMergeArtifact 校验正文大小及摘要，超界文件不进入无界读取。
func checkContextMergeArtifact(root string, raw json.RawMessage) error {
	var ref contract.Ref
	if err := json.Unmarshal(raw, &ref); err != nil {
		return err
	}
	store := artifact.Store{Root: root}
	content, err := store.OpenBounded(ref, domain.ContextMergeMaxBytes)
	if err != nil {
		return err
	}
	if int64(len(content)) != ref.Bytes {
		return errors.New("context merge artifact length differs from reference")
	}
	return nil
}

// checkFrozenRunContract 在恢复入口产生任何新事件或执行前，严格校验
// run_created 引用的冻结配置属于当前合同，并与运行配置指纹交叉绑定。
func checkFrozenRunContract(events []domain.Event, stateDir, workspaceHash string) error {
	frozenConfig, err := readFrozenRunConfig(events, stateDir, workspaceHash)
	if err != nil {
		return err
	}
	return contract.ValidateFrozenRunConfig(events, frozenConfig)
}

// manifestArtifactRoot 返回指定工作区制品库的根目录；与 openArtifactStore
// 使用同一路径布局，保证投影读取与写入视角一致。
func manifestArtifactRoot(stateDir, workspaceHash string) string {
	if stateDir == "" {
		stateDir = DefaultStateDir()
	}
	return filepath.Join(stateDir, "workspaces", safeWorkspaceDir(workspaceHash), "artifacts")
}

// checkArtifactReference 验证单个制品引用的格式、存在性和内容摘要。
func checkArtifactReference(root string, reference contract.Ref) error {
	_, err := readArtifactContent(root, reference)
	return err
}

// readArtifactContent 读取并校验制品内容：摘要格式合法、文件在档且内容哈
// 希与引用一致；失败关闭，供诊断校验与展示层只读解引用共用。
func readArtifactContent(root string, reference contract.Ref) ([]byte, error) {
	digest := strings.TrimPrefix(reference.SHA256, "sha256:")
	if len(digest) != sha256.Size*2 {
		return nil, fmt.Errorf("invalid artifact digest %q", reference.SHA256)
	}
	if _, err := hex.DecodeString(digest); err != nil {
		return nil, fmt.Errorf("decode artifact digest: %w", err)
	}
	content, err := os.ReadFile(filepath.Join(root, "sha256", digest[:2], digest))
	if err != nil {
		return nil, fmt.Errorf("read referenced artifact: %w", err)
	}
	actual := sha256.Sum256(content)
	if hex.EncodeToString(actual[:]) != digest {
		return nil, errors.New("referenced artifact hash mismatch")
	}
	return content, nil
}

// ReadRunArtifact 只读解引用当前工作区制品库中的一个制品：内容哈希必须与
