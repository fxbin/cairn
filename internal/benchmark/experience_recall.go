// [INPUT]: 明确选择的来源文件、固定工作区与状态目录、查询短语。
// [OUTPUT]: 已验收标准的匹配证据锚和建议摘要；仅在请求时返回标准原文。
// [POS]: 本地只读经验检索；不扫描其他任务、不改变记忆或上下文。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package benchmark

import (
	"context"
	"fmt"
	"strings"

	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/capabilities/task"
	"github.com/fxbin/cairn/internal/contract"
)

// MaxExperienceRecallSources 限制单次主动选择与重核的来源文件数，不执行全库搜索。
const MaxExperienceRecallSources = 16

// ExperienceRecallHit 仅表示已通过标准中含有查询短语，不证明对新任务适用。
type ExperienceRecallHit struct {
	Source          ProjectExperienceSource `json:"source"`
	StatementSHA256 string                  `json:"statement_sha256"`
	Statement       string                  `json:"statement,omitempty"`
}

// readAcceptedSourceExport 把导出文件当作定位符，重新读取同作用域的验收证据，逐字段确认。
func readAcceptedSourceExport(ctx context.Context, service app.Service, scope app.TaskScope, path string) (ProjectExperienceSource, task.Definition, error) {
	var exported ProjectExperienceSource
	if _, err := readProjectExperienceJSON(path, &exported); err != nil {
		return ProjectExperienceSource{}, task.Definition{}, fmt.Errorf("exported experience source: %w", err)
	}
	current, definition, err := readAcceptedExperienceSource(ctx, service, scope, exported.TaskID, exported.TaskRevision, exported.CriterionID)
	if err != nil {
		return ProjectExperienceSource{}, task.Definition{}, err
	}
	if current != exported {
		return ProjectExperienceSource{}, task.Definition{}, fmt.Errorf("exported experience source does not match the current accepted task")
	}
	return current, definition, nil
}

// RecallProjectExperience 逐项重核后按来源选择顺序检索标准原文。证据失效时不返回部分结果。
func RecallProjectExperience(ctx context.Context, service app.Service, scope app.TaskScope, paths []string, query string, showStatement bool) ([]ExperienceRecallHit, error) {
	query = strings.TrimSpace(query)
	if query == "" || len(query) > contract.MaxAcceptanceStatementBytes || len(paths) == 0 || len(paths) > MaxExperienceRecallSources {
		return nil, fmt.Errorf("experience recall requires a nonblank query up to %d bytes and 1–%d explicit source files", contract.MaxAcceptanceStatementBytes, MaxExperienceRecallSources)
	}
	needle := strings.ToLower(query)
	hits := make([]ExperienceRecallHit, 0)
	seen := make(map[ProjectExperienceSource]bool, len(paths))
	for i, path := range paths {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		source, definition, err := readAcceptedSourceExport(ctx, service, scope, path)
		if err != nil {
			return nil, fmt.Errorf("experience source %d: %w", i+1, err)
		}
		if seen[source] {
			continue
		}
		seen[source] = true
		statement, err := acceptedCriterionStatement(source, definition)
		if err != nil {
			return nil, fmt.Errorf("experience source %d: %w", i+1, err)
		}
		if strings.Contains(strings.ToLower(statement), needle) {
			hit := ExperienceRecallHit{Source: source, StatementSHA256: criterionStatementDigest(statement)}
			if showStatement {
				hit.Statement = statement
			}
			hits = append(hits, hit)
		}
	}
	return hits, nil
}
