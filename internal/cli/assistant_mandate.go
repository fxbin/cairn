// [INPUT]: 命令行指定的只读来源、任务、委托期限和检查限额。
// [OUTPUT]: 带来源的简报、委托控制与前台变化流和独立宿主回执。
// [POS]: 不读取模型配置。工作区只用于定位明确选择的持久任务。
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
	"time"

	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/config"
)

const mandateUsage = `工作接续与长期委托（离线）
  cairn assistant brief [--allow todo,calendar,reminder] [--workspace <目录> --goal <任务编号>]
  cairn assistant mandate create --title <职责> --allow <类别> --every 24h --for 168h --checks 7
  cairn assistant mandate list
  cairn assistant mandate status|tick --id <委托编号>
  cairn assistant mandate pause|resume|revoke --id <委托编号> --revision <当前修订>
  cairn assistant mandate start --id <委托编号> --revision <当前修订>
  cairn assistant mandate host --id <委托编号>
  cairn assistant mandate watch --id <委托编号> --duration 1h

create 也可用 --goal <任务编号> --workspace <目录> 绑定任务。tick、watch、start 需再次指定原工作区。
start 在 macOS 或 Linux 独立值守到原期限或额度用完。pause / revoke 停止值守，恢复后需重新 start。
每次到期只检查一次，额度用完、暂停、撤销或过期后停止。watch 限时前台运行，仅在观察发生变化时输出。
所有命令支持 --state-dir <目录> 和 --json。
`

// assistantMandate 严格按动作解析选项，避免把授权范围误用于另一个动作。
func (command Command) assistantMandate(ctx context.Context, args []string) int {
	action := args[0]
	args = args[1:]
	if action == "mandate" {
		if len(args) == 0 {
			fmt.Fprint(command.Stderr, mandateUsage)
			return ExitUsage
		}
		action, args = args[0], args[1:]
	}
	if action == "--help" || action == "help" || action == "-h" {
		fmt.Fprint(command.Stdout, mandateUsage)
		return ExitOK
	}
	flags := flag.NewFlagSet("assistant "+action, flag.ContinueOnError)
	flags.SetOutput(command.Stderr)
	flags.Usage = func() { fmt.Fprint(command.Stderr, mandateUsage) }
	cmd := app.MandateCommand{Action: action}
	var spec app.AssistantMandateSpec
	var raw string
	var duration time.Duration
	flags.StringVar(&cmd.StateDir, "state-dir", "", "状态根")
	jsonOut := flags.Bool("json", false, "逐行输出 JSON")
	switch action {
	case "brief", "create":
		flags.StringVar(&raw, "allow", "", "要核对的本地资料")
		flags.StringVar(&cmd.Workspace, "workspace", "", "目标工作区")
		flags.StringVar(&spec.GoalID, "goal", "", "持久任务编号")
		if action == "create" {
			flags.StringVar(&spec.Title, "title", "", "委托标题")
			flags.DurationVar(&spec.Every, "every", 0, "检查间隔")
			flags.DurationVar(&duration, "for", 0, "有效期")
			flags.IntVar(&spec.Checks, "checks", 0, "最多检查次数")
		}
	case "list":
	case "host", "start", "serve", "status", "pause", "resume", "revoke", "watch", "tick":
		flags.StringVar(&cmd.ID, "id", "", "委托编号")
		switch action {
		case "start", "serve":
			flags.StringVar(&cmd.Workspace, "workspace", "", "原目标工作区")
			flags.Uint64Var(&cmd.Revision, "revision", 0, "所见修订")
		case "pause", "resume", "revoke":
			flags.Uint64Var(&cmd.Revision, "revision", 0, "所见修订")
		case "watch", "tick":
			flags.StringVar(&cmd.Workspace, "workspace", "", "原目标工作区")
			if action == "watch" {
				flags.DurationVar(&duration, "duration", 0, "前台值守时长")
			}
		}
	default:
		flags.Usage()
		return ExitUsage
	}
	if err := flags.Parse(args); err != nil {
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
	if invalid || flags.Lookup("id") != nil && cmd.ID == "" || flags.Lookup("revision") != nil && cmd.Revision == 0 {
		flags.Usage()
		return ExitUsage
	}
	if !*jsonOut {
		command.Stdout = hostAttendPlainWriter{output: command.Stdout}
	}
	emit := func(v app.MandateView) error {
		if *jsonOut {
			return writeJSONChecked(command.Stdout, v)
		}
		return writeMandate(command.Stdout, v)
	}
	var result app.MandateView
	var err error
	switch action {
	case "brief", "create":
		d, e := app.SelectAssistant("organizer", "")
		if e != nil {
			return command.assistantError(e)
		}
		if action == "brief" && raw == "" && spec.GoalID == "" {
			raw = "calendar,todo,reminder"
		}
		spec.Sources, err = config.ParseAssistantAccess(d, raw)
		if err != nil {
			fmt.Fprintln(command.Stderr, err)
			return ExitUsage
		}
		if action == "brief" {
			b, e := command.Service.Brief(ctx, app.BriefScope{StateDir: cmd.StateDir, Sources: spec.Sources, Workspace: cmd.Workspace, GoalID: spec.GoalID})
			if e != nil {
				return command.assistantError(e)
			}
			if *jsonOut {
				return command.writeJSONOutput("brief", b)
			}
			if e = writeBrief(command.Stdout, b); e != nil {
				return command.assistantError(e)
			}
			return ExitOK
		}
		spec.Until = time.Now().Add(duration)
		result, err = command.Service.CreateMandate(ctx, cmd.StateDir, cmd.Workspace, spec)
	case "list":
		views, e := command.Service.ListMandates(ctx, cmd.StateDir)
		if e != nil {
			return command.assistantError(e)
		}
		if *jsonOut {
			return command.writeJSONOutput("mandates", views)
		}
		if len(views) == 0 {
			fmt.Fprintln(command.Stdout, "暂无本地委托。")
		}
		for _, v := range views {
			if e = emit(v); e != nil {
				return command.assistantError(e)
			}
		}
		return ExitOK
	case "host", "start", "serve":
		emitHost := func(host app.MandateHost) error {
			if *jsonOut {
				return writeJSONChecked(command.Stdout, host)
			}
			_, e := fmt.Fprintf(command.Stdout, "%s  宿主 %s  %s  启动修订 %d\n", host.ID, host.State, host.Session, host.Revision)
			return e
		}
		if action == "serve" {
			err = command.Service.ServeMandate(ctx, cmd, emitHost)
		} else {
			cmd.Action = "status"
			var v app.MandateView
			v, err = command.Service.RunMandate(ctx, cmd)
			var host app.MandateHost
			if err == nil {
				if action == "host" {
					host, err = command.Service.HostStatus(ctx, cmd.StateDir, cmd.ID)
				} else if v.Revision != cmd.Revision || (v.Phase != "due" && v.Phase != "waiting") {
					err = errors.New("请核对委托修订、状态和检查额度")
				} else {
					host, err = startMandateHost(ctx, cmd)
				}
				if err == nil {
					err = emitHost(host)
				}
			}
		}
		if err != nil {
			return command.assistantError(err)
		}
		return ExitOK
	case "watch":
		if err = command.Service.WatchMandate(ctx, cmd, duration, emit); err != nil {
			return command.assistantError(err)
		}
		return ExitOK
	default:
		result, err = command.Service.RunMandate(ctx, cmd)
	}
	if err == nil {
		err = emit(result)
	}
	if err != nil {
		return command.assistantError(err)
	}
	return ExitOK
}

// writeBrief 标记实际覆盖范围和冲突编号，不以缺失资料推断正常。
func writeBrief(w io.Writer, b app.AssistantBrief) error {
	var out strings.Builder
	fmt.Fprintf(&out, "%s  %s  共 %d 项\n", b.At.Local().Format(time.DateTime), b.Status, len(b.Items))
	for _, c := range b.Coverage {
		fmt.Fprintf(&out, "%s=%s  ", c.Category, c.Status)
	}
	out.WriteByte('\n')
	if b.NextAction != "" {
		fmt.Fprintf(&out, "优先处理  %s  %s\n", b.NextAction, b.FocusID)
	}
	if g := b.Goal; g != nil {
		fmt.Fprintf(&out, "任务 %s  修订 %d  %s  剩余 %d 项  待对账 %d\n", g.ID, g.Revision, g.State, g.Remaining, g.Reconcile)
	}
	for _, item := range b.Items {
		fmt.Fprintf(&out, "- %s  %s  %s", item.Status, item.Category, item.Text)
		if item.At != nil {
			fmt.Fprintf(&out, "  %s", item.At.Local().Format(time.DateTime))
		}
		if item.Until != nil {
			fmt.Fprintf(&out, " 至 %s", item.Until.Local().Format(time.DateTime))
		}
		fmt.Fprintf(&out, "  [%s]", item.ID)
		if len(item.Conflicts) > 0 {
			fmt.Fprintf(&out, "  冲突 %s", strings.Join(item.Conflicts, ", "))
		}
		out.WriteByte('\n')
	}
	_, err := io.WriteString(w, out.String())
	return err
}

// writeMandate 同时展示检查次数和状态，避免把未触发误报为已检查。
func writeMandate(w io.Writer, v app.MandateView) error {
	if _, err := fmt.Fprintf(w, "%s  %s  修订 %d  %s  检查 %d/%d  范围 %v %s\n", v.ID, v.Spec.Title, v.Revision, v.Phase, len(v.History), v.Spec.Checks, v.Spec.Sources, v.Spec.GoalID); err != nil {
		return err
	}
	if len(v.History) > 0 {
		last := v.History[len(v.History)-1]
		if _, err := fmt.Fprintf(w, "最近检查 %s  %s  %d 项\n", last.At.Local().Format(time.DateTime), last.Status, last.Count); err != nil {
			return err
		}
	}
	if v.Phase == "waiting" || v.Phase == "due" {
		if _, err := fmt.Fprintf(w, "下次 %s  有效至 %s  当前判断 %s\n", v.Next.Local().Format(time.DateTime), v.Spec.Until.Local().Format(time.DateTime), v.Assessment); err != nil {
			return err
		}
	}
	if v.Change != nil {
		return writeBrief(w, *v.Change)
	}
	if v.Checked {
		_, err := fmt.Fprintln(w, "本次已检查，结果无变化。")
		return err
	}
	return nil
}
