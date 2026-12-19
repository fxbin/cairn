// [INPUT]: 显式工作区、状态目录、已验收任务版本及标准或导出的来源 JSON，以及本地对照输入路径。
// [OUTPUT]: stdout 为冻结计划，stderr 为 stdout 原字节摘要；不给出对照结论。
// [POS]: benchmark 的离线准备入口，不落盘状态、不执行任务或模型。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package cli

import (
	"context"
	"flag"
	"fmt"
	"io"

	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/benchmark"
)

// benchmarkPrepareExperience 仅输出准备好的计划及摘要，保留 stdout 给计划文件。
func (command Command) benchmarkPrepareExperience(ctx context.Context, arguments []string) int {
	const label = "benchmark prepare-experience"
	flags := command.appFlags(label, "(<task-id> --criterion-id <id> --task-revision <n> | <source.json> --from-source) --cases <manifest.json> --evaluator <file> (--advice <file> | --advice-from-criterion) --workspace <path> --state-dir <path> [--config <path>] [--json]")
	fromSource := flags.Bool("from-source", false, "read the positional file as an experience-source export and recheck it in this scope")
	criterion := flags.String("criterion-id", "", "exact ID of the passed review criterion")
	revision := flags.Uint64("task-revision", 0, "exact accepted task revision")
	cases := flags.String("cases", "", "local case manifest with paths relative to its directory")
	evaluator := flags.String("evaluator", "", "local evaluator bytes to hash, never executed")
	advice := flags.String("advice", "", "local advice bytes to hash, never executed")
	fromCriterion := flags.Bool("advice-from-criterion", false, "freeze the selected passed criterion statement's exact UTF-8 bytes as the variant input; no added newline or execution")
	if !flags.parse(arguments, 1) {
		return ExitUsage
	}
	var taskID app.TaskID
	var sourcePath string
	if *fromSource {
		var coordinates bool
		flags.Visit(func(f *flag.Flag) {
			if f.Name == "criterion-id" || f.Name == "task-revision" {
				coordinates = true
			}
		})
		if coordinates {
			flags.Usage()
			return ExitUsage
		}
		sourcePath = flags.Arg(0)
	} else {
		if *criterion == "" || *revision == 0 {
			flags.Usage()
			return ExitUsage
		}
		taskID = app.TaskID(flags.Arg(0))
	}
	if *cases == "" || *evaluator == "" || (*advice != "") == *fromCriterion ||
		flags.workspace == "" || flags.stateDir == "" {
		flags.Usage()
		return ExitUsage
	}
	scope, err := command.taskScope(flags)
	if err != nil {
		fmt.Fprintln(command.Stderr, "configuration error:", err)
		return ExitUsage
	}
	result, err := benchmark.PrepareProjectExperience(ctx, command.Service, scope, benchmark.ProjectExperiencePreparation{
		SourcePath: sourcePath, TaskID: taskID, TaskRevision: *revision, CriterionID: *criterion,
		CaseManifestPath: *cases, EvaluatorPath: *evaluator, AdvicePath: *advice, AdviceFromCriterion: *fromCriterion,
	})
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return ExitFailed
	}
	count, err := command.Stdout.Write(result.PlanJSON)
	if err == nil && count != len(result.PlanJSON) {
		err = io.ErrShortWrite
	}
	if err != nil {
		markOutputErrorReported(command.Stdout)
		fmt.Fprintln(command.Stderr, label+" output failed:", err)
		return ExitFailed
	}
	if _, err := fmt.Fprintln(command.Stderr, result.PlanSHA256); err != nil {
		return ExitFailed
	}
	return ExitOK
}
