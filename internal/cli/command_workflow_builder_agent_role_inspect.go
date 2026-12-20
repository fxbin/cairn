// [INPUT]: 明示工作区、状态目录、冻结草案 ID/修订/摘要及一个角色槽。
// [OUTPUT]: 单角色只读能力卡；不返回可确认摘要或运行时能力。
// [POS]: 直接调用既有只读草案路径，不加载配置或模型。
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

// workflowBuilderAgentRoleInspect 只检查被冻结的双角色分工，不作为审阅保存或启动入口。
func (command Command) workflowBuilderAgentRoleInspect(ctx context.Context, args []string) int {
	const label = "workflow builder-agent-role-inspect"
	flags := command.appFlags(label, "<draft-id> --revision <n> --draft-digest <sha256:...> --role <role-a|role-b> --workspace <path> --state-dir <path>")
	flags.Lookup("config").Usage = "not supported; this command does not load configuration"
	revision := flags.Uint64("revision", 0, "exact saved draft revision (no latest fallback)")
	digest := flags.String("draft-digest", "", "exact saved draft digest; matching does not authorize anything")
	role := flags.String("role", "", "one case role slot: role-a or role-b")
	if !flags.parse(args, 1) {
		return ExitUsage
	}
	hasConfig := false
	flags.Visit(func(given *flag.Flag) { hasConfig = hasConfig || given.Name == "config" })
	if *revision == 0 || *digest == "" || (*role != "role-a" && *role != "role-b") || hasConfig ||
		strings.TrimSpace(flags.workspace) == "" || strings.TrimSpace(flags.stateDir) == "" {
		flags.Usage()
		return ExitUsage
	}
	scope := app.WorkflowScope{Workspace: flags.workspace, StateDir: flags.stateDir}
	view, err := command.Service.InspectBuilderCaseRole(ctx, scope, flags.Arg(0), *revision, *digest, *role)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+":", err)
		return exitFor(err)
	}
	if flags.jsonOutput {
		return command.writeJSONOutput(label, view)
	}
	depends := strings.Join(view.DependsOn, ", ")
	if depends == "" {
		depends = "none"
	}
	fmt.Fprintf(command.Stdout, "%s revision %d · %s (%q)\nObjective: %q\nResponsibility: %q\nDeliverable: %q\nDepends on: %s\n",
		view.DraftID, view.Revision, view.RoleID, view.Name, view.Objective, view.Responsibility, view.Deliverable, depends)
	fmt.Fprintf(command.Stdout, "Standard read-only Agent template only: %s; up to %d workflow attempt per node; no delegation.\n",
		strings.Join(view.StaticReadOnlyTools, ", "), view.MaxWorkflowAttempts)
	fmt.Fprintln(command.Stdout, "Origin is unverified. Runtime tool availability is not inspected; model, token and spend budgets are unbound. No execution or approval.")
	return ExitOK
}
