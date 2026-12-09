// [INPUT]: 用户选择有限前台合成时隙，并分别输入每次确认的摘要。
// [OUTPUT]: 每个时隙的确认清单和结果为 NDJSON；提示写 stderr。
// [POS]: 只接离线合成周期，不接用户仓库或外部模型。
// Author: fxbin
package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/fxbin/cairn/internal/app"
)

// isolatedRehearsalSlotApproval 把本次冻结清单与前台时隙一同展示。
type isolatedRehearsalSlotApproval struct {
	SeriesID string                        `json:"series_id"`
	Slot     app.IsolatedRehearsalWindow   `json:"slot"`
	Approval app.IsolatedRehearsalApproval `json:"approval"`
}

// workflowIsolatedSeries 分派隔离前台周期；每一个输入仅在它自己的窗口生效。
func (command Command) workflowIsolatedSeries(ctx context.Context, args []string) int {
	flags := flag.NewFlagSet("workflow isolated-series", flag.ContinueOnError)
	flags.SetOutput(command.Stderr)
	id := flags.String("id", "", "unique one-time series ID")
	start := flags.String("first-at", "", "first slot time (RFC3339)")
	interval := flags.Duration("interval", time.Minute, "interval between slots")
	window := flags.Duration("window", 30*time.Second, "approval and rehearsal window")
	count := flags.Int("count", 2, "total number of slots: 2 or 3")
	if err := flags.Parse(args); err != nil {
		return ExitUsage
	}
	first, err := time.Parse(time.RFC3339, *start)
	if err != nil || flags.NArg() != 0 || *id == "" {
		fmt.Fprintln(command.Stderr, "isolated-series requires --id and --first-at (RFC3339); no positional arguments")
		return ExitUsage
	}
	opts := app.IsolatedRehearsalSeriesOptions{ID: *id, FirstAt: first, Interval: *interval, Window: *window, Count: *count}
	out := json.NewEncoder(command.Stdout)
	// 同一输入读取器保留完整行；一次过期即退出，不会把迟到输入传给下一时隙。
	input := bufio.NewReaderSize(os.Stdin, 128)
	err = app.RunIsolatedRehearsalSeries(ctx, opts, func(ctx context.Context, slot app.IsolatedRehearsalWindow, p app.IsolatedRehearsalApproval) (string, error) {
		if err := out.Encode(isolatedRehearsalSlotApproval{SeriesID: *id, Slot: slot, Approval: p}); err != nil {
			return "", err
		}
		fmt.Fprintln(command.Stderr, "Enter the exact synthetic rehearsal approval digest for this slot:")
		return readIsolatedApprovalLine(ctx, input)
	}, func(item app.IsolatedRehearsalSeriesSlot) error { return out.Encode(item) })
	if err != nil {
		fmt.Fprintln(command.Stderr, "isolated rehearsal series:", err)
		return ExitFailed
	}
	return 0
}

// workflowIsolatedSeriesStatus 按精确批次 ID 输出一条 NDJSON，只读取持久结果。
func (command Command) workflowIsolatedSeriesStatus(ctx context.Context, args []string) int {
	flags := flag.NewFlagSet("workflow isolated-series-status", flag.ContinueOnError)
	flags.SetOutput(command.Stderr)
	if err := flags.Parse(args); err != nil {
		return ExitUsage
	}
	if flags.NArg() != 1 || flags.Arg(0) == "" {
		fmt.Fprintln(command.Stderr, "isolated-series-status requires one series ID")
		return ExitUsage
	}
	out, err := app.ReadIsolatedRehearsalSeries(ctx, flags.Arg(0))
	if err == nil {
		err = json.NewEncoder(command.Stdout).Encode(out)
	}
	if err != nil {
		fmt.Fprintln(command.Stderr, "isolated rehearsal series status:", err)
		return ExitFailed
	}
	return 0
}
