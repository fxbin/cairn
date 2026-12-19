// [INPUT]: 本地查询和操作者逐个选择的已验收来源，显式工作区与状态目录。
// [OUTPUT]: 已复核的匹配来源；默认不打印标准原文。
// [POS]: 经验召回的人机命令边界，不构造模型提示或执行建议。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/fxbin/cairn/internal/benchmark"
)

// benchmarkRecallExperience 仅搜索指定来源；列表中有任何坏来源则不展示命中结果。
func (command Command) benchmarkRecallExperience(ctx context.Context, arguments []string) int {
	const label = "benchmark recall-experience"
	flags := command.appFlags(label, "<query> --source <source.json> [--source <source2.json> ...] --workspace <path> --state-dir <path> [--config <path>] [--show-statement] [--json]")
	var sources []string
	flags.Func("source", "select a local experience-source export; repeat for other candidates", func(path string) error {
		if strings.TrimSpace(path) == "" || len(sources) >= benchmark.MaxExperienceRecallSources {
			return fmt.Errorf("choose 1–%d nonblank sources", benchmark.MaxExperienceRecallSources)
		}
		sources = append(sources, path)
		return nil
	})
	showStatement := flags.Bool("show-statement", false, "include matching historical criterion text for local human review")
	if !flags.parse(arguments, 1) {
		return ExitUsage
	}
	if len(sources) == 0 || flags.workspace == "" || flags.stateDir == "" {
		flags.Usage()
		return ExitUsage
	}
	scope, err := command.taskScope(flags)
	if err != nil {
		fmt.Fprintln(command.Stderr, "configuration error:", err)
		return ExitUsage
	}
	hits, err := benchmark.RecallProjectExperience(ctx, command.Service, scope, sources, flags.Arg(0), *showStatement)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return ExitFailed
	}
	if flags.jsonOutput {
		return command.writeJSONOutput(label, struct {
			Matches []benchmark.ExperienceRecallHit `json:"matches"`
		}{hits})
	}
	fmt.Fprintf(command.Stdout, "%d matching accepted criteria (historical only; not recommendations)\n", len(hits))
	for _, hit := range hits {
		fmt.Fprintf(command.Stdout, "task=%q revision=%d criterion=%q review_run=%q review_seq=%d statement_sha256=%s\n", hit.Source.TaskID, hit.Source.TaskRevision, hit.Source.CriterionID, hit.Source.ReviewRunID, hit.Source.ReviewSequence, hit.StatementSHA256)
		if *showStatement {
			fmt.Fprintf(command.Stdout, "  historical statement: %q\n", hit.Statement)
		}
	}
	return ExitOK
}
