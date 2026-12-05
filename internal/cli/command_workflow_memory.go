// [INPUT]: 明确工作流节点、保留时长与单独的记忆捕获确认。
// [OUTPUT]: 只读出处审阅或一个本地记忆候选。
// [POS]: 不调用模型、不保存正文，也不注入或晋升。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package cli

import (
	"context"
	"fmt"
	"time"

	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

func (command Command) workflowMemory(ctx context.Context, action string, args []string) int {
	label := "workflow " + action
	capture := action == "memory-capture"
	signature := "<workflow-id> --step <id> [--ttl <duration>]"
	if capture {
		signature += " --confirm-digest <sha256:...>"
	}
	flags := command.appFlags(label, signature)
	step := flags.String("step", "", "explicit completed Agent step")
	ttl := flags.Duration("ttl", 0, "candidate retention duration (default 30 days)")
	var digest string
	if capture {
		flags.StringVar(&digest, "confirm-digest", "", "exact capture review digest")
	}
	if !flags.parse(args, 1) || *step == "" || capture && digest == "" || flags.configPath != "" {
		flags.Usage()
		return ExitUsage
	}
	scope := app.WorkflowScope{Workspace: flags.workspace, StateDir: flags.stateDir}
	id := workflow.ID(flags.Arg(0))
	if capture {
		result, err := command.Service.CaptureWorkflowMemory(ctx, scope, id, *step, *ttl, digest)
		if err != nil {
			fmt.Fprintln(command.Stderr, label+" failed:", err)
			return exitFor(err)
		}
		if flags.jsonOutput {
			return command.writeJSONOutput(label, result)
		}
		fmt.Fprintf(command.Stdout, "Captured local memory candidate %s from Run %s. No automatic injection or promotion.\n", result.ID, result.RunID)
		return ExitOK
	}
	view, err := command.Service.PreviewWorkflowMemoryCapture(ctx, scope, id, *step, *ttl)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	if flags.jsonOutput {
		return command.writeJSONOutput(label, view)
	}
	fmt.Fprintf(command.Stdout, "Workflow %s · step %s · Run %s\nTerminal evidence: %s\nTrusted verification: %t\nRetention from Run completion: %s\nOnly metadata and evidence references.\nConfirmation digest: %s\n", view.WorkflowID, view.StepID, view.RunID, view.TerminalEventHash, view.TrustedVerification, time.Duration(view.TTL), view.Digest)
	return ExitOK
}
