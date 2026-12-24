// [INPUT]: 显式冻结计划及其固定摘要，可选单臂、分离的操作者映射或固定的虚构材料。
// [OUTPUT]: 导出复核表、查看普通、单臂或固定映射的匿名表缺项或还原人工声明；显式空参数失败关闭；不证明执行，不推断因果。
// [POS]: 离线制表命令，不读取或更改任务 state，不执行。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package cli

import (
	"context"
	"encoding/json"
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
		fmt.Fprintln(command.Stderr, "Usage: cairn "+label+" --plan <plan.json> --expect-plan-sha256 <sha256:hex> [--progress <review-sheet.json> | --arm baseline|variant --progress <arm.json> | --arm baseline|variant | --mask-key-out <new-private.json> | --mask-key <private.json> --expect-mask-key-sha256 <sha256:hex> [--progress <masked.json> | --filled-masked-sheet <filled.json> | --fictional-materials <operator.json> --expect-materials-sha256 <sha256:hex>]] [--json]")
		flags.PrintDefaults()
	}
	plan := flags.String("plan", "", "frozen comparison plan")
	digest := flags.String("expect-plan-sha256", "", "exact previously pinned plan byte digest")
	progress := flags.String("progress", "", "inspect pending decisions in a paired review sheet, or in one manifest with --arm, without scoring or revealing answers")
	arm := flags.String("arm", "", "export or inspect just the named arm: baseline or variant")
	keyOut := flags.String("mask-key-out", "", "create an exclusive private operator mapping, then emit randomized blank tickets; keep mapping and its SHA256 away from reviewer")
	key := flags.String("mask-key", "", "private operator mapping: recreate its blank ticket sheet, or restore a filled one")
	keyDigest := flags.String("expect-mask-key-sha256", "", "previously pinned private operator key byte digest (sha256:hex)")
	filled := flags.String("filled-masked-sheet", "", "restore caller-declared decisions; send only masked materials to reviewers; not proof of blinding or execution")
	material := flags.String("fictional-materials", "", "project operator-supplied de-identified fictional text under randomized tickets, without sending it or verifying independence")
	materialDigest := flags.String("expect-materials-sha256", "", "previously pinned fictional materials file byte digest (sha256:hex)")
	flags.Bool("json", false, "output is always JSON")
	if err := flags.Parse(arguments); err != nil {
		return ExitUsage
	}
	emptyArgument := false
	flags.Visit(func(f *flag.Flag) {
		if f.Value.String() == "" {
			emptyArgument = true
		}
	})
	if emptyArgument || flags.NArg() != 0 || *plan == "" || *digest == "" ||
		(*progress != "" && (*keyOut != "" || *material != "" || *filled != "")) ||
		(*arm != "" && *arm != "baseline" && *arm != "variant") ||
		((*keyOut != "" || *key != "") && *arm != "") || (*keyOut != "" && *key != "") ||
		((*key != "") != (*keyDigest != "")) || (*filled != "" && *key == "") ||
		((*material != "") != (*materialDigest != "")) || (*material != "" && (*key == "" || *filled != "")) {
		flags.Usage()
		return ExitUsage
	}
	if err := ctx.Err(); err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return ExitFailed
	}
	if *progress != "" && *key == "" {
		result, err := benchmark.InspectProjectExperienceReviewSheet(*plan, *digest, *progress, *arm)
		if err != nil {
			fmt.Fprintln(command.Stderr, label+" failed:", err)
			return ExitFailed
		}
		if err := ctx.Err(); err != nil {
			fmt.Fprintln(command.Stderr, label+" failed:", err)
			return ExitFailed
		}
		return command.writeJSONOutput(label, result)
	}
	var sheet json.RawMessage
	var err error
	switch {
	case *progress != "":
		var progressResult benchmark.MaskedReviewProgress
		progressResult, err = benchmark.InspectMaskedReviewProgress(*plan, *digest, *key, *keyDigest, *progress)
		if err == nil {
			sheet, err = json.Marshal(progressResult)
		}
	case *keyOut != "":
		sheet, err = benchmark.ExportMaskedExperienceReview(*plan, *digest, *keyOut)
	case *material != "":
		sheet, err = benchmark.BuildMaskedReviewMaterials(*plan, *digest, *key, *keyDigest, *material, *materialDigest)
	case *key != "":
		sheet, err = benchmark.UnmaskProjectExperienceReview(*plan, *digest, *key, *keyDigest, *filled)
	default:
		sheet, err = benchmark.BuildProjectExperienceReviewSheet(*plan, *digest, *arm)
	}
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return ExitFailed
	}
	return command.writeJSONOutput(label, sheet)
}
