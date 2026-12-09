// [INPUT]: 用户显式调用离线合成排练，不接受真实工作区或配置。
// [OUTPUT]: 人读摘要或一行 NDJSON。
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

// workflowIsolatedRehearsal 只接收输出选项，拒绝任何工作区或 Provider 参数。
func (command Command) workflowIsolatedRehearsal(ctx context.Context, arguments []string) int {
	flags := flag.NewFlagSet("workflow isolated-rehearse", flag.ContinueOnError)
	flags.SetOutput(command.Stderr)
	output := flags.Bool("json", false, "write the synthetic rehearsal result as NDJSON")
	if err := flags.Parse(arguments); err != nil {
		return ExitUsage
	}
	if flags.NArg() != 0 {
		fmt.Fprintln(command.Stderr, "workflow isolated-rehearse does not take a workspace or arguments")
		return ExitUsage
	}
	result, err := app.RehearseIsolatedWorkflow(ctx, func(ctx context.Context, permit app.IsolatedRehearsalApproval) (string, error) {
		if err := json.NewEncoder(command.Stdout).Encode(permit); err != nil {
			return "", err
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
	} else {
		fmt.Fprintf(command.Stdout, "Offline synthetic workflow %s reached %s; no human acceptance was recorded. Temporary workspace removed.\n", result.WorkflowID, result.Phase)
	}
	return 0
}

// readIsolatedRehearsalApproval 只读取一行有界的确认；取消或输入结束不会运行工作流。
func readIsolatedRehearsalApproval(ctx context.Context) (string, error) {
	line := make(chan string, 1)
	go func() {
		data, err := bufio.NewReaderSize(os.Stdin, 128).ReadSlice('\n')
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
