// [INPUT]: 公开取材、导出流、探索授权、材料摘要、报告摘要和实验选择。
// [OUTPUT]: 缺口、双角色报告与持久实验任务的离线计划。
// [POS]: 只有 run 加载模型配置。adopt 只创建任务，不派发工作。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/config"
)

const discoveryUsage = `机会探索
  cairn assistant discover source --kind case|signal|counterexample (--url <公开 HTTPS 地址> | --stdin --source <出处>) [--match <起始文字>] [--confirm <摘录摘要>]
  cairn assistant discover preview [--trial <试验名>]
  cairn assistant discover run --allow memory --confirm <材料摘要> [--trial <试验名>] [--config <文件>]
  cairn assistant discover report --id <探索编号>
  cairn assistant discover adopt --id <探索编号> --pick 1|2 --confirm <报告摘要> --workspace <目录>

source 每次重新读取，只有确认摘录后才保存。不会访问模型。
preview 离线选取 explorer 角色最新的意愿、约束、案例、信号和反例。
run 将这份材料发给配置的模型，最多两次单轮请求，可能收费。重复试验不会自动重派。
adopt 只创建一项用户选定、审查标为 test 的任务，不执行。所有命令支持 --state-dir 和 --json。
`

// assistantDiscovery 将离线预览、显式双角色调用和最终人工决定分开。
func (command Command) assistantDiscovery(ctx context.Context, args []string, in io.Reader) int {
	if len(args) == 0 {
		fmt.Fprint(command.Stderr, discoveryUsage)
		return ExitUsage
	}
	action := args[0]
	flags := flag.NewFlagSet("discover "+action, flag.ContinueOnError)
	flags.SetOutput(command.Stderr)
	flags.Usage = func() { fmt.Fprint(command.Stderr, discoveryUsage) }
	state := flags.String("state-dir", "", "独立状态目录")
	jsonOut := flags.Bool("json", false, "输出 JSON")
	var trial, id, allow, confirm, path, workspace string
	var pick int
	var source app.DiscoverySource
	var stdin bool
	switch action {
	case "help", "--help", "-h":
		fmt.Fprint(command.Stdout, discoveryUsage)
		return ExitOK
	case "source":
		flags.StringVar(&source.Kind, "kind", "", "材料类型")
		flags.StringVar(&source.URL, "url", "", "公开 HTTPS 地址")
		flags.BoolVar(&stdin, "stdin", false, "从标准输入读取已获授权的导出")
		flags.StringVar(&source.Label, "source", "", "导出出处")
		flags.StringVar(&source.Match, "match", "", "从匹配文字开始取材")
		flags.StringVar(&confirm, "confirm", "", "确认摘录并写入")
	case "preview", "run":
		flags.StringVar(&trial, "trial", "first", "试验名")
		if action == "run" {
			flags.StringVar(&allow, "allow", "", "允许发送本次记忆材料")
			flags.StringVar(&confirm, "confirm", "", "已核对的材料摘要")
			flags.StringVar(&path, "config", "", "模型配置")
		}
	case "report", "adopt":
		flags.StringVar(&id, "id", "", "探索编号")
		if action == "adopt" {
			flags.IntVar(&pick, "pick", 0, "选择一项方案")
			flags.StringVar(&confirm, "confirm", "", "已核对的报告摘要")
			flags.StringVar(&workspace, "workspace", "", "任务工作区")
		}
	default:
		flags.Usage()
		return ExitUsage
	}
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return ExitOK
		}
		return ExitUsage
	}
	invalid := flags.NArg() != 0
	flags.Visit(func(f *flag.Flag) {
		if strings.TrimSpace(f.Value.String()) == "" {
			invalid = true
		}
	})
	if invalid || action == "run" && (allow != "memory" || confirm == "") || action == "adopt" && (pick < 1 || pick > 2 || workspace == "" || confirm == "") || flags.Lookup("id") != nil && id == "" {
		flags.Usage()
		return ExitUsage
	}
	command.Stderr = hostAttendPlainWriter{output: command.Stderr}
	if !*jsonOut {
		command.Stdout = hostAttendPlainWriter{output: command.Stdout}
	}
	var report app.DiscoveryReport
	var err error
	switch action {
	case "source":
		if stdin && source.URL != "" {
			flags.Usage()
			return ExitUsage
		}
		if stdin {
			source.Export = in
		}
		item, e := command.Service.ReadDiscoverySource(ctx, *state, source, confirm)
		if e != nil {
			return command.assistantError(e)
		}
		if *jsonOut {
			return command.writeJSONOutput("source", item)
		}
		fmt.Fprintf(command.Stdout, "%s  %s\n%s\n摘录摘要 %s\n", item.Entry.Kind, item.Entry.Source, item.Entry.Text, item.Digest)
		if item.RecordID == "" {
			fmt.Fprintln(command.Stdout, "尚未保存。核对后用相同输入和 --confirm 确认。")
		} else {
			fmt.Fprintln(command.Stdout, "已保存", item.RecordID)
		}
		return ExitOK
	case "preview":
		p, e := command.Service.PreviewDiscovery(*state, trial)
		if e != nil {
			return command.assistantError(e)
		}
		if *jsonOut {
			return command.writeJSONOutput("discover", p)
		}
		for _, source := range p.Input.Evidence {
			fmt.Fprintf(command.Stdout, "%s  %s  %s  %s\n", source.Kind, source.ID, source.Text, source.Source)
		}
		if len(p.Missing) > 0 {
			fmt.Fprintln(command.Stdout, "尚缺", strings.Join(p.Missing, ", "), "。请用 memory add --agent explorer 补充。")
		} else {
			fmt.Fprintf(command.Stdout, "探索编号 %s\n材料摘要 %s\n", p.ID, p.Digest)
		}
		return ExitOK
	case "run":
		base, e := config.LoadAssistantBase(path)
		if e != nil {
			fmt.Fprintln(command.Stderr, "请检查助手的模型配置")
			return ExitUsage
		}
		report, err = command.Service.RunDiscovery(ctx, app.DiscoveryRequest{Config: base, StateDir: *state, Trial: trial, Confirm: confirm, AllowMemory: allow == "memory"})
	case "report":
		report, err = command.Service.DiscoveryHistory(ctx, *state, id)
	case "adopt":
		result, e := command.Service.AdoptDiscovery(ctx, app.Adoption{StateDir: *state, Workspace: workspace, ID: id, Pick: pick, Confirm: confirm})
		if e != nil {
			return command.assistantError(e)
		}
		if *jsonOut {
			return command.writeJSONOutput("experiment", result)
		}
		fmt.Fprintf(command.Stdout, "已创建实验任务 %s  修订 %d\n%s\n待审计划 %s，尚未执行。\n", result.Task.ID, result.Task.Revision, result.Task.Definition.Goal, result.Plan.Digest)
		return ExitOK
	}
	if err != nil {
		return command.assistantError(err)
	}
	if *jsonOut {
		return command.writeJSONOutput("discovery", report)
	}
	fmt.Fprintln(command.Stdout, report.ID, report.Phase)
	if report.TaskID != "" {
		fmt.Fprintln(command.Stdout, "已立项", report.TaskID)
	}
	if report.Digest == "" {
		fmt.Fprintln(command.Stdout, "未形成完整报告。请核对既有运行，不会重发。")
		return ExitOK
	}
	for _, e := range report.Input.Evidence {
		fmt.Fprintf(command.Stdout, "[%s] %s  %s  %s\n", e.Kind, e.Text, e.Source, e.ID)
	}
	for i, h := range report.Options {
		c := report.Reviews[i]
		fmt.Fprintf(command.Stdout, "\n%d. %s [%s]\n客户 %s\n假设 %s\n实验 %s\n成功 %s\n停止 %s\n反驳 %s\n缺口 %s\n", i+1, h.Title, c.Verdict, h.Customer, h.Claim, h.Experiment, h.Success, h.Stop, c.Objection, c.Gap)
	}
	fmt.Fprintln(command.Stdout, "报告摘要", report.Digest)
	return ExitOK
}
