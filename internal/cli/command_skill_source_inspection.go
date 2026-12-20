// [INPUT]: 单个显式技能源目录，可选同目录内容包覆盖对照及结构化输出。
// [OUTPUT]: 源包声明与规模，或精确路径及摘要覆盖的总数；不返回文件名称、路径或正文。
// [POS]: 离线作者预检，不授予安装或激活权限，不接收审计或配置参数。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"strings"
)

// inspectSkillSource 只向 App 传递操作者显式选择的技能源路径。
func (command Command) inspectSkillSource(ctx context.Context, args []string) int {
	const label = "skills inspect-source"
	flags := flag.NewFlagSet(label, flag.ContinueOnError)
	flags.SetOutput(command.Stderr)
	flags.Usage = func() {
		fmt.Fprintln(command.Stderr, "Usage: cairn skills inspect-source <local-directory> [--compare-content-package] [--json]")
		flags.PrintDefaults()
	}
	asJSON := flags.Bool("json", false, "write NDJSON to stdout")
	compare := flags.Bool("compare-content-package", false, "compare the validated package.yaml payload in this same source directory")
	if err := flags.Parse(scopedArguments(args, nil)); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return ExitOK
		}
		return ExitUsage
	}
	if flags.NArg() != 1 || strings.TrimSpace(flags.Arg(0)) == "" {
		flags.Usage()
		return ExitUsage
	}
	if *compare {
		report, err := command.Service.CompareSkillSourceContentPackage(ctx, flags.Arg(0))
		if err != nil {
			fmt.Fprintln(command.Stderr, label+" failed:", err)
			return exitFor(err)
		}
		if *asJSON {
			return command.writeJSONOutput(label, report)
		}
		fmt.Fprintf(command.Stdout, "Payload files matched: %d; additional source files not declared: %d\n",
			report.PayloadFilesMatched, report.SourceFilesNotInPayload)
		fmt.Fprintf(command.Stdout, "Package name matches skill: %t; SKILL.md exact match: %t\n",
			report.PackageNameMatchesSkill, report.SkillDocumentExactMatch)
		fmt.Fprintln(command.Stdout, "Separate inspectors reopened the source path; observations are non-atomic. The root package.yaml envelope is excluded. No installation, activation, or runtime compatibility checked.")
		return ExitOK
	}
	report, err := command.Service.InspectSkillSource(ctx, flags.Arg(0))
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	if *asJSON {
		return command.writeJSONOutput(label, report)
	}
	fmt.Fprintf(command.Stdout, "Source checks passed: %s (%d files, %d bytes)\n", report.Name, report.PackageFiles, report.PackageBytes)
	invocableDeclaration := "no explicit boolean"
	if report.DeclaredUserInvocable != nil {
		invocableDeclaration = fmt.Sprint(*report.DeclaredUserInvocable)
	}
	fmt.Fprintf(command.Stdout, "User-invocable declaration: %s; native parser hint: %t (default true); manual-only hint: %t; compatibility text present: %t\n",
		invocableDeclaration, report.UserInvocableHint, report.ManualOnlyHint, report.CompatibilityDeclared)
	fmt.Fprintln(command.Stdout, "Source files checked individually, not as an atomic snapshot. No installation or activation authorized; runtime compatibility not checked.")
	return ExitOK
}
