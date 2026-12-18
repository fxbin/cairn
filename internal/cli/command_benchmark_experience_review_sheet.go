// [INPUT]: 显式冻结计划及其固定摘要，可选单臂。
// [OUTPUT]: 只写空白复核表 JSON，不能作为已观测输入使用。
// [POS]: 离线制表命令，不读取或更改任务 state，不执行。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package cli

import (
	"context"
	"flag"
	"fmt"

	"github.com/fxbin/cairn/internal/benchmark"
)

// benchmarkExperienceReviewSheet 保持空白、填写与评分三个阶段分离。
func (command Command) benchmarkExperienceReviewSheet(ctx context.Context, arguments []string) int {
	const label = "benchmark experience-review-sheet"
	flags := flag.NewFlagSet(label, flag.ContinueOnError)
	flags.SetOutput(command.Stderr)
	flags.Usage = func() {
		fmt.Fprintln(command.Stderr, "Usage: cairn "+label+" --plan <plan.json> --expect-plan-sha256 <sha256:hex> [--arm baseline|variant] [--json]")
		flags.PrintDefaults()
	}
	plan := flags.String("plan", "", "frozen comparison plan")
	digest := flags.String("expect-plan-sha256", "", "exact previously pinned plan byte digest")
	arm := flags.String("arm", "", "emit only one editable blank manifest: baseline or variant")
	flags.Bool("json", false, "output is always JSON")
	if err := flags.Parse(arguments); err != nil {
		return ExitUsage
	}
	if flags.NArg() != 0 || *plan == "" || *digest == "" ||
		(*arm != "" && *arm != "baseline" && *arm != "variant") {
		flags.Usage()
		return ExitUsage
	}
	if err := ctx.Err(); err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return ExitFailed
	}
	sheet, err := benchmark.BuildProjectExperienceReviewSheet(*plan, *digest, *arm)
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return ExitFailed
	}
	return command.writeJSONOutput(label, sheet)
}
