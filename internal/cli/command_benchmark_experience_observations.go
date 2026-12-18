// [INPUT]: 显式冻结计划及摘要与两份本地臂声明或一张完整回填表，不接受任务或模型执行参数。
// [OUTPUT]: stdout 为比较器观测文件，stderr 为 stdout 原字节摘要；不是运行证据。
// [POS]: benchmark 的离线装配入口，不读取工作区状态、不执行任务、不启用记忆。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package cli

import (
	"context"
	"flag"
	"fmt"
	"io"

	"github.com/fxbin/cairn/internal/benchmark"
)

// benchmarkPrepareExperienceObservations 只装配并校验调用方声明。
func (command Command) benchmarkPrepareExperienceObservations(ctx context.Context, arguments []string) int {
	const label = "benchmark prepare-experience-observations"
	flags := flag.NewFlagSet(label, flag.ContinueOnError)
	flags.SetOutput(command.Stderr)
	flags.Usage = func() {
		fmt.Fprintln(command.Stderr, "Usage: cairn "+label+" --plan <plan.json> --expect-plan-sha256 <sha256:hex> (--review-sheet <filled.json> | --baseline <baseline.json> --variant <variant.json>) [--json]")
		flags.PrintDefaults()
	}
	plan := flags.String("plan", "", "frozen comparison plan")
	digest := flags.String("expect-plan-sha256", "", "exact previously pinned plan byte digest")
	baseline := flags.String("baseline", "", "caller-declared baseline decisions")
	variant := flags.String("variant", "", "caller-declared variant decisions")
	sheet := flags.String("review-sheet", "", "completed paired review sheet; use instead of --baseline and --variant")
	flags.Bool("json", false, "output is always JSON")
	if err := flags.Parse(arguments); err != nil {
		return ExitUsage
	}
	if flags.NArg() != 0 || *plan == "" || *digest == "" ||
		(*sheet == "" && (*baseline == "" || *variant == "")) ||
		(*sheet != "" && (*baseline != "" || *variant != "")) {
		flags.Usage()
		return ExitUsage
	}
	if err := ctx.Err(); err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return ExitFailed
	}
	result, err := benchmark.PrepareProjectExperienceObservations(benchmark.ProjectExperienceObservationsPreparation{
		PlanPath: *plan, ExpectedPlanSHA256: *digest, BaselinePath: *baseline, VariantPath: *variant, ReviewSheetPath: *sheet,
	})
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return ExitFailed
	}
	count, err := command.Stdout.Write(result.ObservationsJSON)
	if err == nil && count != len(result.ObservationsJSON) {
		err = io.ErrShortWrite
	}
	if err != nil {
		markOutputErrorReported(command.Stdout)
		fmt.Fprintln(command.Stderr, label+" output failed:", err)
		return ExitFailed
	}
	if _, err := fmt.Fprintln(command.Stderr, result.ObservationsSHA256); err != nil {
		return ExitFailed
	}
	return ExitOK
}
