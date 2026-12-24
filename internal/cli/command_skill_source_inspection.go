// [INPUT]: 单个显式技能源目录，可选内容包覆盖对照、观察覆盖门或有界文本资源合同。
// [OUTPUT]: 源包声明与规模，或覆盖和文本核验聚合；不返回文件名称、路径或正文。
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

	"github.com/fxbin/cairn/internal/app"
)

// inspectSkillSource 只向 App 传递操作者显式选择的技能源路径和可选资源键。
func (command Command) inspectSkillSource(ctx context.Context, args []string) int {
	const label = "skills inspect-source"
	flags := flag.NewFlagSet(label, flag.ContinueOnError)
	flags.SetOutput(command.Stderr)
	flags.Usage = func() {
		fmt.Fprintln(command.Stderr, "Usage: cairn skills inspect-source <local-directory> [--compare-content-package [--require-exact-content-package] | --require-text-resource <path> ...] [--json]")
		flags.PrintDefaults()
	}
	asJSON := flags.Bool("json", false, "write NDJSON to stdout")
	compare := flags.Bool("compare-content-package", false, "compare the validated package.yaml payload in this same source directory")
	exact := flags.Bool("require-exact-content-package", false, "require matching package name, exact SKILL.md and no uncovered observed files (non-atomic); requires comparison")
	const textRequirement = "require-text-resource"
	var required []string
	var tooMany bool
	flags.Func(textRequirement, "check an exact relative path as text (repeat up to 32 times; separate from package comparison)", func(path string) error {
		if len(required) < app.SkillMaxRequiredTextResources {
			required = append(required, path)
		} else {
			tooMany = true
		}
		// 延后统一校验，避免 flag 回显无效参数的原值。
		return nil
	})
	if err := flags.Parse(scopedArguments(args, map[string]struct{}{"--" + textRequirement: {}, "-" + textRequirement: {}})); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return ExitOK
		}
		return ExitUsage
	}
	if flags.NArg() != 1 || strings.TrimSpace(flags.Arg(0)) == "" {
		flags.Usage()
		return ExitUsage
	}
	if *exact && !*compare {
		fmt.Fprintln(command.Stderr, label+" failed: --require-exact-content-package requires --compare-content-package")
		return ExitUsage
	}
	if tooMany || *compare && len(required) != 0 {
		fmt.Fprintln(command.Stderr, label+" failed: require 1 to 32 unique text resource paths, separately from package comparison")
		return ExitUsage
	}
	if len(required) != 0 {
		report, err := command.Service.CheckSkillSourceTextResources(ctx, flags.Arg(0), required)
		if err != nil {
			fmt.Fprintln(command.Stderr, label+" failed:", err)
			if errors.Is(err, app.ErrSkillTextRequirementsInvalid) {
				return ExitUsage
			}
			return exitFor(err)
		}
		if *asJSON {
			if code := command.writeJSONOutput(label, report); code != ExitOK {
				return code
			}
		} else {
			fmt.Fprintf(command.Stdout, "Required text resources: %d; matched: %d; missing: %d; not text: %d\n",
				report.Required, report.Matched, report.Missing, report.NonText)
			fmt.Fprintln(command.Stdout, "Exact spelling and UTF-8 without NUL checked per file, not as an atomic snapshot. This does not authorize installation or activation.")
		}
		if report.Missing != 0 || report.NonText != 0 {
			return ExitFailed
		}
		return ExitOK
	}
	if *compare {
		report, err := command.Service.CompareSkillSourceContentPackage(ctx, flags.Arg(0))
		if err != nil {
			fmt.Fprintln(command.Stderr, label+" failed:", err)
			return exitFor(err)
		}
		if *asJSON {
			if code := command.writeJSONOutput(label, report); code != ExitOK {
				return code
			}
		} else {
			fmt.Fprintf(command.Stdout, "Payload files matched: %d; additional source files not declared: %d\n",
				report.PayloadFilesMatched, report.SourceFilesNotInPayload)
			fmt.Fprintf(command.Stdout, "Package name matches skill: %t; SKILL.md exact match: %t\n",
				report.PackageNameMatchesSkill, report.SkillDocumentExactMatch)
			fmt.Fprintln(command.Stdout, "Separate inspectors reopened the source path; observations are non-atomic. The root package.yaml envelope is excluded. No installation, activation, or runtime compatibility checked.")
		}
		if *exact && (!report.PackageNameMatchesSkill || !report.SkillDocumentExactMatch || report.SourceFilesNotInPayload != 0) {
			fmt.Fprintln(command.Stderr, label+" failed: exact content package coverage requirements not met")
			return ExitFailed
		}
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
