// [INPUT]: 本地模板与目标、显式本案分工，或已确认的预设来源摘要。
// [OUTPUT]: 可审核的发送范围或可交给既有保存入口的候选。
// [POS]: 仅生成草案，不保存、排期和启动。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package cli

import (
	"context"
	"flag"
	"fmt"
	"strings"

	"github.com/fxbin/cairn/internal/app"
)

// workflowBuilderAgentTemplate 离线组装预设或显式本案角色，仅输出能经独立确认保存的草案记录。
func (command Command) workflowBuilderAgentTemplate(ctx context.Context, args []string) int {
	const label = "workflow builder-agent-template"
	flags := command.appFlags(label, "dual-review --intent <text> --json | case-assignment --roles <file> --intent <text> --workspace <path> --state-dir <path> --json")
	intent := flags.String("intent", "", "single objective for a local Agent draft")
	roles := flags.String("roles", "", "explicit two-role JSON file for one case")
	if !flags.parse(args, 1) || !flags.jsonOutput || strings.TrimSpace(*intent) == "" {
		flags.Usage()
		return ExitUsage
	}
	template := flags.Arg(0)
	rolesProvided := false
	flags.Visit(func(option *flag.Flag) {
		if option.Name == "roles" {
			rolesProvided = true
		}
	})
	var assignment []byte
	if template == "case-assignment" {
		if *roles == "" || strings.TrimSpace(flags.workspace) == "" || strings.TrimSpace(flags.stateDir) == "" {
			flags.Usage()
			return ExitUsage
		}
		var err error
		assignment, err = readBoundedCandidate(*roles, app.BuilderAgentCaseAssignmentInputLimit)
		if err != nil {
			fmt.Fprintln(command.Stderr, label+":", err)
			return ExitUsage
		}
	} else if rolesProvided {
		flags.Usage()
		return ExitUsage
	}
	scope, err := command.workflowScope(flags)
	if err != nil {
		return ExitUsage
	}
	var candidate app.BuilderAgentDraftCandidate
	if template == "case-assignment" {
		candidate, err = command.Service.AssignBuilderAgentDraftCandidate(ctx, scope, *intent, assignment)
	} else {
		candidate, err = command.Service.TemplateBuilderAgentDraftCandidate(ctx, scope, template, *intent)
	}
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	return command.writeJSONOutput(label, candidate)
}

// workflowBuilderAgentDraft 预览模型发送范围或经确认后生成受限候选。
func (command Command) workflowBuilderAgentDraft(ctx context.Context, action string, args []string) int {
	label := "workflow " + action
	generate := action == "builder-agent-draft-generate"
	usage := "--preset <name> --intent <text>"
	if generate {
		usage += " --confirm-digest <sha256:...> --json"
	}
	flags := command.appFlags(label, usage)
	preset := flags.String("preset", "", "admitted current named preset")
	intent := flags.String("intent", "", "bounded request to send only after review")
	var digest string
	if generate {
		flags.StringVar(&digest, "confirm-digest", "", "exact preview seal")
	}
	if !flags.parse(args, 0) || *preset == "" || strings.TrimSpace(*intent) == "" || generate && (!flags.jsonOutput || digest == "") {
		flags.Usage()
		return ExitUsage
	}
	scope, err := command.workflowScope(flags)
	if err != nil {
		return ExitUsage
	}
	if generate {
		v, err := command.Service.GenerateBuilderAgentDraftCandidate(ctx, scope, *preset, *intent, digest)
		if err != nil {
			fmt.Fprintln(command.Stderr, label+" failed:", err)
			return exitFor(err)
		}
		return command.writeJSONOutput(label, v)
	}
	v, err := command.Service.PreviewBuilderAgentDraftSource(ctx, scope, *preset, *intent)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	if flags.jsonOutput {
		return command.writeJSONOutput(label, v)
	}
	fmt.Fprintf(command.Stdout, "Workspace: %s\nPreset: %s\nProvider: %s (%s)\n%s\nIntent: %q\nConfirmation digest: %s\n", v.Workspace, v.Preset, v.Model, v.Destination, v.DataScope, v.Intent, v.Digest)
	return ExitOK
}
