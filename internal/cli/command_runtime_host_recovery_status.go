// [INPUT]: recovery status 的显式本机路径、Run ID 与原命令启动锚点。
// [OUTPUT]: 文字或 JSON 的持久证据，不回显人工备注与证据正文。
// [POS]: 不加载运行配置，不触发执行、持久写入或恢复。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
package cli

import (
	"context"
	"fmt"

	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/domain"
)

const runtimeHostRecoveryStatusUsage = "<run-id> --operation <id> (--started-hash <sha256> | --locate-start) --workspace <path> --state-dir <path>"

// runtimeHostRecovery 只读校验已知摘要，或按指定 Run 和操作编号找回唯一启动摘要。
func (command Command) runtimeHostRecovery(ctx context.Context, args []string) int {
	if len(args) > 0 && args[0] == "inspect" {
		return command.runtimeHostRecoveryInspect(ctx, args[1:])
	}
	const label = "runtime-host recovery status"
	if len(args) == 0 || args[0] != "status" {
		fmt.Fprintf(command.Stderr, "Usage: cairn %s %s [--json]\n", label, runtimeHostRecoveryStatusUsage)
		return ExitUsage
	}
	flags := command.appFlags(label, runtimeHostRecoveryStatusUsage)
	operation := flags.String("operation", "", "exact original operation id")
	started := flags.String("started-hash", "", "exact original started event hash")
	locateStart := flags.Bool("locate-start", false, "locate the unique original command start in the selected run")
	if !flags.parse(args[1:], 1) {
		return ExitUsage
	}
	if flags.workspace == "" || flags.stateDir == "" || flags.configPath != "" || *operation == "" || (*started == "") != *locateStart {
		flags.Usage()
		return ExitUsage
	}
	view, err := command.Service.InspectRuntimeHostRecoveryStatus(ctx, flags.workspace, flags.stateDir,
		domain.RunID(flags.Arg(0)), domain.OperationID(*operation), *started, *locateStart)
	if err != nil {
		fmt.Fprintf(command.Stderr, "%s: %q\n", label, err)
		return exitFor(err)
	}
	if flags.jsonOutput {
		return command.writeJSONOutput(label, view)
	}
	fmt.Fprintf(command.Stdout, "run: %q; original operation: %q\n", view.RunID, view.OperationID)
	if *locateStart {
		fmt.Fprintf(command.Stdout, "original start event: %s\n", view.StartedEventHash)
	}
	fmt.Fprintf(command.Stdout, "journal head: %s; phase: %s; original operation unsettled: %t\n",
		view.JournalHeadHash, view.RunPhase, view.OriginalUnsettled)
	if view.SettlementEventHash != "" {
		fmt.Fprintf(command.Stdout, "journal settlement: %s; event: %s (record only; external effects not verified)\n", view.SettlementType, view.SettlementEventHash)
	}
	if view.AbortTerminalPending {
		fmt.Fprintln(command.Stdout, "Abort decision recorded; Run terminal receipt is not recorded in this snapshot.")
	}
	if view.FenceGeneration == 0 {
		fmt.Fprintln(command.Stdout, "recovery fence: not recorded")
	} else {
		fmt.Fprintf(command.Stdout, "recorded fence generation: %d\n", view.FenceGeneration)
	}
	if view.ReconciledEventHash != "" {
		fmt.Fprintf(command.Stdout, "recorded reconciliation event: %s\n", view.ReconciledEventHash)
	}
	switch view.OriginalOperationLiveness {
	case app.OperationInFlight:
		fmt.Fprintln(command.Stdout, "original command liveness: matching local executor handle")
	case app.OperationOwnerLost:
		fmt.Fprintln(command.Stdout, "original command liveness: recorded owner absent in same scope; outcome unknown")
	case app.OperationLivenessUnknown:
		fmt.Fprintln(command.Stdout, "original command liveness: unknown")
	default:
		fmt.Fprintln(command.Stdout, "original command liveness: not examined; original command is not pending in this snapshot")
	}
	fmt.Fprintln(command.Stdout, "Independent host liveness is not inferred. Does not authorize takeover or retry.")
	return ExitOK
}
