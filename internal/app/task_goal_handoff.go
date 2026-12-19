// [INPUT]: 一份有序目标清单，或同工作区重新打开的版本化交接文件。
// [OUTPUT]: 进度可显示已验收前缀及本次限额配置冲突。导出或刷新只含精确引用和已重核检查点的交接，或重核后的下一项状态与当前可审项准入信息，以及显式开启时的前驱记忆评估、选定标准的差异与经确认的复验清单。
// [POS]: 复用顺序及验收证据核查；不写文件或数据库，不运行、批准或承诺任一任务。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"unicode/utf8"

	"github.com/fxbin/cairn/internal/canonicaljson"
)

const (
	goalHandoffVersion = 1
	// GoalHandoffMaxBytes 为既有清单额外留出检查点和封套空间，并限制单文件读取。
	GoalHandoffMaxBytes = 2 * TaskPlannerCandidateMaxBytes
)

// GoalHandoff 将完整有序清单与一次实时重核的只读检查点组合，便于原工作区跨进程续查。
type GoalHandoff struct {
	Version    int                  `json:"version"`
	Sequence   GoalSequenceManifest `json:"sequence"`
	Checkpoint GoalNextTaskPreview  `json:"checkpoint"`
}

// ExportGoalHandoff 读取清单及实际状态生成检查点，不接受调用者声明的验收进度。
func (service Service) ExportGoalHandoff(ctx context.Context, scope TaskScope, goalID TaskID, revision uint64, sequence []byte) (GoalHandoff, error) {
	scan, err := service.scanGoalSequence(ctx, scope, goalID, revision, sequence, nil)
	if err != nil {
		return GoalHandoff{}, err
	}
	return packGoalHandoff(scan)
}

// RefreshGoalHandoff 用本次重核的进度提升下一次冷读的已验收前缀下限，保留同一清单，不覆写文件。
func (service Service) RefreshGoalHandoff(ctx context.Context, scope TaskScope, raw []byte) (GoalHandoff, error) {
	scan, err := service.scanGoalHandoff(ctx, scope, raw)
	if err != nil {
		return GoalHandoff{}, err
	}
	return packGoalHandoff(scan)
}

// packGoalHandoff 统一首份与后续交接的封套和大小限制，只接收实际扫描结果。
func packGoalHandoff(scan goalSequenceScan) (GoalHandoff, error) {
	handoff := GoalHandoff{
		Version:    goalHandoffVersion,
		Sequence:   GoalSequenceManifest{Candidates: scan.candidates},
		Checkpoint: scan.preview,
	}
	canonical, err := canonicaljson.Marshal(handoff.Sequence)
	if err != nil {
		return GoalHandoff{}, err
	}
	encoded, err := json.Marshal(handoff)
	if err != nil {
		return GoalHandoff{}, err
	}
	// 校验实际输出（含 CLI 换行）与嵌套清单都能在恢复入口的相同上限内重读。
	if len(canonical) > TaskPlannerCandidateMaxBytes || len(encoded)+1 > GoalHandoffMaxBytes {
		return GoalHandoff{}, fmt.Errorf("%w: exported goal handoff exceeds its size limit", ErrTaskConflict)
	}
	return handoff, nil
}

// ResumeGoalHandoff 只在原工作区和目标版本上重新计算验收及下一项；交接内容本身不能授权或跳步。
func (service Service) ResumeGoalHandoff(ctx context.Context, scope TaskScope, raw []byte) (GoalNextTaskPreview, error) {
	scan, err := service.scanGoalHandoff(ctx, scope, raw)
	return scan.preview, err
}

// ReadGoalHandoffProgress 从单个交接文件重核并展示完整进度；不授予执行或验收权限。
func (service Service) ReadGoalHandoffProgress(ctx context.Context, scope TaskScope, raw []byte) (GoalProgressView, error) {
	scan, err := service.scanGoalHandoff(ctx, scope, raw)
	if err != nil && !errors.Is(err, errTaskBudgetAsyncDelegation) {
		return GoalProgressView{}, err
	}
	return projectGoalProgress(scan), nil
}

// GoalNextAdmission 汇集同一次核验的目标位置和只读运行条件，不是准备凭证。
type GoalNextAdmission struct {
	Preview          GoalNextTaskPreview            `json:"preview"`
	Admission        ReviewedTaskExecutionAdmission `json:"admission"`
	MemoryEvaluation *GoalMemoryEvaluation          `json:"memory_evaluation,omitempty"`
	MemoryGuidance   []GoalMemoryGuidance           `json:"memory_guidance,omitempty"`
	MemoryCriterion  *GoalMemoryCriterionReview     `json:"memory_criterion,omitempty"`
}

// ReviewGoalNextAdmission 只读当前可审项，不接受调用者自选后续项，不重复运行准入检查。
func (service Service) ReviewGoalNextAdmission(ctx context.Context, scope TaskScope, raw []byte) (GoalNextAdmission, error) {
	scan, err := service.scanGoalHandoff(ctx, scope, raw)
	if err != nil {
		return GoalNextAdmission{}, err
	}
	return goalNextAdmission(scan)
}

// goalNextAdmission 按共用的已读进度核验下一项仍处于人工审阅阶段。
func goalNextAdmission(scan goalSequenceScan) (GoalNextAdmission, error) {
	if scan.preview.Status != goalNextReview || scan.admission == nil {
		return GoalNextAdmission{}, fmt.Errorf("%w: no reviewable goal item (status: %s)", ErrTaskConflict, scan.preview.Status)
	}
	return GoalNextAdmission{Preview: scan.preview, Admission: *scan.admission}, nil
}

// scanGoalHandoff 严格解码后重新读取同一工作区的进度，同时保留已验证的候选行。
func (service Service) scanGoalHandoff(ctx context.Context, scope TaskScope, raw []byte) (goalSequenceScan, error) {
	invalid := fmt.Errorf("%w: expected a complete versioned goal handoff", ErrTaskConflict)
	if len(raw) == 0 || len(raw) > GoalHandoffMaxBytes || !utf8.Valid(raw) {
		return goalSequenceScan{}, invalid
	}
	canonical, err := canonicaljson.Marshal(json.RawMessage(raw))
	if err != nil {
		return goalSequenceScan{}, invalid
	}
	var envelope struct {
		Version    int             `json:"version"`
		Sequence   json.RawMessage `json:"sequence"`
		Checkpoint json.RawMessage `json:"checkpoint"`
	}
	if err := json.Unmarshal(canonical, &envelope); err != nil || envelope.Version != goalHandoffVersion {
		return goalSequenceScan{}, invalid
	}
	typed, err := canonicaljson.Marshal(envelope)
	if err != nil || !bytes.Equal(canonical, typed) {
		return goalSequenceScan{}, invalid
	}
	var checkpoint GoalNextTaskPreview
	if err := decodeGoalPreviewCheckpoint(envelope.Checkpoint, &checkpoint); err != nil {
		return goalSequenceScan{}, err
	}
	return service.scanGoalSequence(ctx, scope, checkpoint.GoalTaskID, checkpoint.GoalRevision, envelope.Sequence, &checkpoint)
}
