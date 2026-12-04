// [INPUT]: 同工作区冻结草案锚点和已有独立审阅的周期配方。
// [OUTPUT]: 固定线性阶段的兼容检查，不解释或执行草案文字。
// [POS]: 周期范围预览、确认、领取与启动前共用；没有独立授权或执行入口。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

// RecurringDraftAnchor 固定周期所引用的不变草案。全空仅代表原有无草案模式。
type RecurringDraftAnchor struct {
	DraftID  string
	Revision uint64
	Digest   string
}

// validateRecurringDraftAnchor 拒绝不完整锚点、非法 ID 或非规范摘要。
func validateRecurringDraftAnchor(anchor RecurringDraftAnchor) error {
	if anchor == (RecurringDraftAnchor{}) {
		return nil
	}
	sum, ok := strings.CutPrefix(anchor.Digest, "sha256:")
	decoded, err := hex.DecodeString(sum)
	if !workflow.DefinitionID(anchor.DraftID).Valid() || anchor.Revision == 0 ||
		!ok || err != nil || len(decoded) != 32 || strings.ToLower(sum) != sum {
		return fmt.Errorf("%w: exact draft ID, revision and digest are required together", workflow.ErrConflict)
	}
	return nil
}

// recurringDraftAnchor 由历史确认中的可选字段恢复精确草案锚点。
func (terms RecurringScheduleTerms) recurringDraftAnchor() RecurringDraftAnchor {
	return RecurringDraftAnchor{DraftID: terms.DraftID, Revision: terms.DraftRevision, Digest: terms.DraftDigest}
}

// checkRecurringDraft 只允许可对照既有四段配方的单链。它不判断自然语言等价，不把任何草案数据传给执行器。
func (service Service) checkRecurringDraft(ctx context.Context, scope TaskScope, anchor RecurringDraftAnchor) error {
	if err := validateRecurringDraftAnchor(anchor); err != nil {
		return err
	}
	if anchor == (RecurringDraftAnchor{}) {
		return nil
	}
	version, err := service.ReadWorkflowBuilderVersion(ctx, WorkflowScope(scope), anchor.DraftID, anchor.Revision)
	if err != nil {
		return err
	}
	if version.Revision != anchor.Revision || version.Review.Digest != anchor.Digest {
		return fmt.Errorf("%w: recurring draft anchor changed", workflow.ErrConflict)
	}
	kinds := [...]string{"analyse", "verify", "analyse", "human"}
	if len(version.Review.Waves) != len(kinds) || len(version.Review.Draft.Nodes) != len(kinds) {
		return fmt.Errorf("%w: recurring draft must be a linear worker, validation, review and human chain", workflow.ErrConflict)
	}
	nodes := make(map[string]workflow.BuilderNode, len(kinds))
	for _, node := range version.Review.Draft.Nodes {
		nodes[node.ID] = node
	}
	var predecessor string
	for index, wave := range version.Review.Waves {
		if len(wave) != 1 {
			return fmt.Errorf("%w: recurring draft cannot include parallel or alternate nodes", workflow.ErrConflict)
		}
		node := nodes[wave[0]]
		if node.Kind != kinds[index] ||
			(index == 0 && len(node.DependsOn) != 0) ||
			(index > 0 && (len(node.DependsOn) != 1 || node.DependsOn[0] != predecessor)) {
			return fmt.Errorf("%w: recurring draft stages or dependencies do not match the fixed recipe shape", workflow.ErrConflict)
		}
		predecessor = node.ID
	}
	return nil
}
