// [INPUT]: 用户显式调用离线合成排练，不接受真实工作区或配置。
// [OUTPUT]: 排练及候选冷核验的人读摘要或 NDJSON。
// [POS]: App 隔离排练的 CLI 入口。
// Author: fxbin
package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/fxbin/cairn/internal/app"
)

// workflowIsolatedRehearsal 只接收离线排练选项，拒绝任何工作区或 Provider 参数。
func (command Command) workflowIsolatedRehearsal(ctx context.Context, arguments []string) int {
	flags := flag.NewFlagSet("workflow isolated-rehearse", flag.ContinueOnError)
	flags.SetOutput(command.Stderr)
	output := flags.Bool("json", false, "write the synthetic rehearsal result as NDJSON")
	retain := flags.Bool("retain", false, "retain the local synthetic bundle for separate status and acceptance")
	candidate := flags.Bool("candidate", false, "create an independent synthetic Git candidate in this new retained rehearsal (requires --retain)")
	if err := flags.Parse(arguments); err != nil {
		return ExitUsage
	}
	if flags.NArg() != 0 {
		fmt.Fprintln(command.Stderr, "workflow isolated-rehearse does not take a workspace or arguments")
		return ExitUsage
	}
	rehearse := app.RehearseIsolatedWorkflow
	if *candidate {
		if !*retain {
			fmt.Fprintln(command.Stderr, "workflow isolated-rehearse --candidate requires --retain")
			return ExitUsage
		}
		rehearse = app.RetainIsolatedWorkflowCandidate
	} else if *retain {
		rehearse = app.RetainIsolatedWorkflowRehearsal
	}
	result, err := rehearse(ctx, func(ctx context.Context, permit app.IsolatedRehearsalApproval) (string, error) {
		if err := json.NewEncoder(command.Stdout).Encode(permit); err != nil {
			return "", err
		}
		if permit.CreateCandidate {
			fmt.Fprintln(command.Stderr, "This will retain an independent synthetic Git commit for inspection, not accept or publish it.")
		}
		fmt.Fprintln(command.Stderr, "To run this one synthetic change, enter the exact approval digest:")
		return readIsolatedRehearsalApproval(ctx)
	})
	if err != nil {
		fmt.Fprintln(command.Stderr, "isolated rehearsal:", err)
		return ExitFailed
	}
	if *output {
		if err := json.NewEncoder(command.Stdout).Encode(result); err != nil {
			fmt.Fprintln(command.Stderr, err)
			return ExitFailed
		}
	} else if *retain {
		if result.Candidate != nil {
			fmt.Fprintf(command.Stdout, "Synthetic candidate %s (tree %s, parent %s); no human acceptance or publication.\n", result.Candidate.Commit, result.Candidate.Tree, result.Candidate.ParentCommit)
			fmt.Fprintf(command.Stdout, "To recheck this candidate: cairn workflow isolated-candidate-status %s\n", result.LaunchID)
		}
		fmt.Fprintf(command.Stdout, "Offline rehearsal %s reached %s. To inspect it, run: cairn workflow isolated-status %s\n", result.LaunchID, result.Phase, result.LaunchID)
	} else {
		fmt.Fprintf(command.Stdout, "Offline synthetic workflow %s reached %s; no human acceptance was recorded. Temporary workspace removed.\n", result.WorkflowID, result.Phase)
	}
	return 0
}

// readIsolatedRehearsalApproval 只读取一行有界的确认；取消或输入结束不会运行工作流。
func readIsolatedRehearsalApproval(ctx context.Context) (string, error) {
	return readIsolatedApprovalLine(ctx, bufio.NewReaderSize(os.Stdin, 128))
}

// readIsolatedApprovalLine 读取一个有界确认行；调用取消后不得继续本次排练。
func readIsolatedApprovalLine(ctx context.Context, input *bufio.Reader) (string, error) {
	line := make(chan string, 1)
	go func() {
		data, err := input.ReadSlice('\n')
		if err != nil {
			line <- ""
			return
		}
		line <- strings.TrimSuffix(strings.TrimSuffix(string(data), "\n"), "\r")
	}()
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case answer := <-line:
		if answer == "" {
			return "", errors.New("no explicit isolated rehearsal approval")
		}
		return answer, nil
	}
}

// workflowIsolatedCandidateStatus 只按内部排练标识复核已冻结候选，未验证时不返回候选。
func (command Command) workflowIsolatedCandidateStatus(ctx context.Context, args []string) int {
	if len(args) != 1 || strings.HasPrefix(args[0], "-") {
		fmt.Fprintln(command.Stderr, "workflow isolated-candidate-status requires one launch ID")
		return ExitUsage
	}
	result, err := app.ReadIsolatedWorkflowCandidate(ctx, args[0])
	if err != nil {
		fmt.Fprintln(command.Stderr, "isolated candidate:", err)
		return ExitFailed
	}
	if err := json.NewEncoder(command.Stdout).Encode(result); err != nil {
		fmt.Fprintln(command.Stderr, err)
		return ExitFailed
	}
	return ExitOK
}

// workflowIsolatedReceipt 只提供合成包冷查、精确人审与有界收尾，不接受工作区选项。
func (command Command) workflowIsolatedReceipt(ctx context.Context, action string, args []string) int {
	flags := flag.NewFlagSet("workflow isolated-"+action, flag.ContinueOnError)
	flags.SetOutput(command.Stderr)
	var sequence uint64
	var digest string
	mutation := action == "accept" || action == "settle"
	if mutation {
		flags.Uint64Var(&sequence, "expect-seq", 0, "the sequence displayed by isolated-status")
		flags.StringVar(&digest, "evidence", "", "the verification digest displayed by isolated-status")
	}
	if err := flags.Parse(args); err != nil {
		return ExitUsage
	}
	if flags.NArg() != 1 || (mutation && (sequence == 0 || digest == "")) {
		fmt.Fprintln(command.Stderr, "one launch ID is required; accept and settle also require --expect-seq and --evidence before the launch ID")
		return ExitUsage
	}
	var status app.IsolatedRehearsalStatus
	var err error
	switch action {
	case "accept":
		status, err = app.AcceptIsolatedWorkflowRehearsal(ctx, flags.Arg(0), sequence, digest)
	case "settle":
		status, err = app.SettleIsolatedWorkflowRehearsal(ctx, flags.Arg(0), sequence, digest)
	default:
		status, err = app.ReadIsolatedWorkflowRehearsal(ctx, flags.Arg(0))
	}
	if err != nil {
		fmt.Fprintln(command.Stderr, "isolated rehearsal:", err)
		return ExitFailed
	}
	if err := json.NewEncoder(command.Stdout).Encode(status); err != nil {
		fmt.Fprintln(command.Stderr, err)
		return ExitFailed
	}
	return 0
}
