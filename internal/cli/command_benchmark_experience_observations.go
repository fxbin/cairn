// [INPUT]: 显式冻结计划及摘要与两份本地臂声明或一张完整回填表；拒绝显式空来源，声明旗标与直接比较入口共用。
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
	input := bindExperienceDecisionFlags(flags)
	flags.Bool("json", false, "output is always JSON")
	if err := flags.Parse(arguments); err != nil {
		return ExitUsage
	}
	if flags.NArg() != 0 || input.PlanPath == "" || input.ExpectedPlanSHA256 == "" || !validExperienceDecisionFlags(flags, "", input) {
		flags.Usage()
		return ExitUsage
	}
	if err := ctx.Err(); err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return ExitFailed
	}
	result, err := benchmark.PrepareProjectExperienceObservations(*input)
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

// bindExperienceDecisionFlags 注册冻结计划和本地声明的共用入口，避免装配与直接比较使用不同旗标。
func bindExperienceDecisionFlags(flags *flag.FlagSet) *benchmark.ProjectExperienceObservationsPreparation {
	input := &benchmark.ProjectExperienceObservationsPreparation{}
	flags.StringVar(&input.PlanPath, "plan", "", "frozen comparison plan")
	flags.StringVar(&input.ExpectedPlanSHA256, "expect-plan-sha256", "", "exact previously pinned plan byte digest")
	flags.StringVar(&input.BaselinePath, "baseline", "", "caller-declared baseline decisions")
	flags.StringVar(&input.VariantPath, "variant", "", "caller-declared variant decisions")
	flags.StringVar(&input.ReviewSheetPath, "review-sheet", "", "completed paired review sheet; use instead of --baseline and --variant")
	return input
}

// validExperienceDecisionFlags 限定一种完整来源：既有观测、普通或匿名回填表、或成对的臂声明。
func validExperienceDecisionFlags(flags *flag.FlagSet, observations string, input *benchmark.ProjectExperienceObservationsPreparation) bool {
	emptySource := false
	flags.Visit(func(option *flag.Flag) {
		switch option.Name {
		case "observations", "review-sheet", "baseline", "variant", "filled-masked-sheet", "mask-key", "expect-mask-key-sha256":
			if option.Value.String() == "" {
				emptySource = true
			}
		}
	})
	if emptySource {
		return false
	}
	if input.MaskedSheetPath != "" || input.MaskKeyPath != "" || input.ExpectedMaskKeySHA256 != "" {
		return input.MaskedSheetPath != "" && input.MaskKeyPath != "" && input.ExpectedMaskKeySHA256 != "" &&
			observations == "" && input.ReviewSheetPath == "" && input.BaselinePath == "" && input.VariantPath == ""
	}
	if observations != "" {
		return input.ReviewSheetPath == "" && input.BaselinePath == "" && input.VariantPath == ""
	}
	if input.ReviewSheetPath != "" {
		return input.BaselinePath == "" && input.VariantPath == ""
	}
	return input.BaselinePath != "" && input.VariantPath != ""
}
