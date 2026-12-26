// [INPUT]: 原本机宿主和原 Run/命令启动锚点。
// [OUTPUT]: 已绑定原 Journal 的历史观察，不回显外部命令正文。
// [POS]: CLI 只读投影、不转移权限或自动重派。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package cli

import (
	"context"
	"fmt"
	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/domain"
)

const runtimeHostRecoveryInspectUsage = "<host-id> --workspace <path> --state-dir <path> --run <id> --operation <id> (--started-hash <sha256> | --locate-start)"

// runtimeHostRecoveryInspect 只读绑定原实体宿主和原命令；不加载配置。
func (command Command) runtimeHostRecoveryInspect(ctx context.Context, args []string) int {
	const label = "runtime-host recovery inspect"
	flags := command.appFlags(label, runtimeHostRecoveryInspectUsage)
	run := flags.String("run", "", "exact original Worker run")
	operation := flags.String("operation", "", "exact original operation")
	started := flags.String("started-hash", "", "exact original started event hash")
	locate := flags.Bool("locate-start", false, "locate the unique original command start")
	if !flags.parse(args, 1) {
		return ExitUsage
	}
	if flags.workspace == "" || flags.stateDir == "" || flags.configPath != "" || *run == "" || *operation == "" || (*started == "") != *locate {
		flags.Usage()
		return ExitUsage
	}
	view, err := command.Service.InspectResidentRuntimeRecovery(ctx, app.ResidentRecoveryInspectOptions{Workspace: flags.workspace, StateDir: flags.stateDir, HostID: flags.Arg(0),
		RunID: domain.RunID(*run), OperationID: domain.OperationID(*operation), StartedHash: *started, LocateStart: *locate})
	if err != nil {
		fmt.Fprintf(command.Stderr, "%s: %q; no takeover or retry authorized\n", label, err)
		return exitFor(err)
	}
	if flags.jsonOutput {
		return command.writeJSONOutput(label, view)
	}
	fmt.Fprintf(command.Stdout, "original host: %s; owner: %s; lease before observation: %s\n", view.HostID, view.OwnerState, view.LeaseBeforeAcquire)
	fmt.Fprintf(command.Stdout, "task: %q (%s, revision %d); workflow: %q (sequence %d)\n", view.Selection.Task, view.TaskState, view.TaskRevision, view.Selection.Workflow, view.WorkflowSequence)
	fmt.Fprintf(command.Stdout, "run: %q; operation: %q; start: %s; journal head: %s; phase: %s\n", view.Journal.RunID, view.Journal.OperationID, view.Journal.StartedEventHash, view.Journal.JournalHeadHash, view.Journal.RunPhase)
	if view.Journal.OriginalUnsettled {
		fmt.Fprintln(command.Stdout, "Original command outcome unknown; preserve evidence and review manually.")
	}
	if view.Journal.SettlementEventHash != "" {
		fmt.Fprintf(command.Stdout, "Historical settlement: %s; event: %s (current verification not examined).\n", view.Journal.SettlementType, view.Journal.SettlementEventHash)
	}
	fmt.Fprintln(command.Stdout, "Read-only observation; no takeover, resume or retry authorized.")
	return ExitOK
}
