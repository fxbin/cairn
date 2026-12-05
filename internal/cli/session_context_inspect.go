// [INPUT]: 主 Run 标识、工作区和输出格式。
// [OUTPUT]: 带事件来源的用量观察、检查点覆盖和 Pin 数量。
// [POS]: 只读入口，不装配模型或输出历史正文。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 上下文检查命令。
// Author: fxbin
package cli

import (
	"context"
	"flag"
	"fmt"

	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/domain"
)

// sessionContextInspect 区分历史回报、历史估算和下一次请求未知状态。
func (command Command) sessionContextInspect(ctx context.Context, args []string) int {
	const label = "session context-inspect"
	flags := flag.NewFlagSet(label, flag.ContinueOnError)
	flags.SetOutput(command.Stderr)
	workspace := flags.String("workspace", "", "workspace path")
	stateDir := flags.String("state-dir", "", "state directory")
	configPath := flags.String("config", "", "optional explicit configuration path (default: read journal without loading config)")
	jsonOutput := flags.Bool("json", false, "write NDJSON to stdout")
	if err := flags.Parse(normalizeFlagsThenPositionals(args, map[string]struct{}{
		"--workspace": {}, "--state-dir": {}, "--config": {},
	})); err != nil {
		return ExitUsage
	}
	if flags.NArg() != 1 {
		fmt.Fprintln(command.Stderr, label+" requires a run ID")
		return ExitUsage
	}
	var cfg config.Config
	if *configPath != "" {
		explicit, err := command.loadConfig(*workspace, *configPath, config.Overrides{})
		if err != nil {
			fmt.Fprintln(command.Stderr, "configuration error:", err)
			return ExitUsage
		}
		cfg = explicit
	}
	view, err := command.Service.InspectContext(ctx, app.ManualCompactionOptions{
		RunID: domain.RunID(flags.Arg(0)),
		Scope: app.SideSessionScope{Workspace: *workspace, StateDir: *stateDir, Config: cfg},
	})
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	if *jsonOutput {
		return command.writeJSONOutput(label, view)
	}
	fmt.Fprintf(command.Stdout, "Run %s · 观察截至事件 %d · %s\n", view.RunID, view.ObservedAt.Seq, view.ObservedAt.Hash)
	command.writeContextMeasurement("最近 Provider 实际回报", view.LastProvider)
	command.writeContextMeasurement("最近运行时估算", view.LastEstimated)
	command.writeContextCheckpoint("前缀", view.Prefix)
	command.writeContextCheckpoint("区间", view.Range)
	fmt.Fprintf(command.Stdout, "活动 Pin %d · 待压缩事件 %d（0 表示无）\n", view.ActivePins, view.PendingCompactionSeq)
	for _, source := range view.PinSources {
		fmt.Fprintf(command.Stdout, "Pin 来源：事件 %d · %s（不表示已进入模型上下文）\n", source.Seq, source.Hash)
	}
	if source := view.PendingCompaction; source != nil {
		fmt.Fprintf(command.Stdout, "待压缩请求：%s · 事件 %d · %s（尚未执行）\n", source.Kind, source.Seq, source.Hash)
	}
	fmt.Fprintln(command.Stdout, "上述为已记录证据，不是下一次模型请求预测")
	return ExitOK
}

// writeContextMeasurement 输出测量来源；未知不伪装成零。
func (command Command) writeContextMeasurement(label string, measurement *app.ContextPromptMeasurement) {
	if measurement == nil {
		fmt.Fprintf(command.Stdout, "%s：未记录\n", label)
		return
	}
	fmt.Fprintf(command.Stdout, "%s：%d 输入 token · 事件 %d · %s\n", label, measurement.Tokens, measurement.Seq, measurement.Hash)
}

// writeContextCheckpoint 区分估算和日志事件范围。
func (command Command) writeContextCheckpoint(label string, checkpoint *app.ContextCheckpointInspection) {
	if checkpoint == nil {
		fmt.Fprintf(command.Stdout, "%s检查点：无\n", label)
		return
	}
	fmt.Fprintf(command.Stdout, "%s检查点：覆盖事件 %d–%d · 输入估算 %d → %d · 回执 %d · %s\n",
		label, checkpoint.FirstSeq, checkpoint.LastSeq, checkpoint.EstimatedBefore, checkpoint.EstimatedAfter, checkpoint.Seq, checkpoint.Hash)
}
