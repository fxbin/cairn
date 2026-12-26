// [INPUT]: 个人助手命令、导出输入、角色选择和本次显式授权。
// [OUTPUT]: 个人对话、工作接续、长期委托、机会探索、模型准入与中断收尾。
// [POS]: 对话调用 App。离线查询不加载模型或项目配置。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package cli

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/domain"
)

const assistantUsage = `个人助手 · 单独保存会话，不加载当前项目。对话没有文件、命令或联网工具。

  cairn assistant agents [--json]
  cairn assistant [chat] [--session <id>] [--agent <角色>] [--allow memory,todo,calendar,reminder]
  cairn assistant memory add|list|forget --agent <角色> [--kind intent|preference|constraint|background|case|signal|counterexample] [--text <文字>] [--source <出处>] [--ttl 720h] [--id <编号>]
  cairn assistant todo add|list|done|remove [--text <事项>] [--at <截止时间>] [--id <编号>]
  cairn assistant calendar add|list|cancel|remove [--text <事件>] [--at <开始时间>] [--until <结束时间>] [--id <编号>]
  cairn assistant reminder add|list|dismiss|remove [--text <提醒>] [--at <提醒时间>] [--id <编号>]
  cairn assistant today [--agent organizer] [--json]
  cairn assistant brief [--allow todo,calendar,reminder] [--json]
  cairn assistant mandate --help
  cairn assistant discover --help
  cairn assistant ask "帮我安排明天的行程" [--session <id>] [--json]
  cairn assistant list [--json]
  cairn assistant abort --session <id> --run <id> [--json]
  cairn assistant history --session <id> [--json]
  cairn assistant describe [--definition <yaml>] [--json]
  cairn assistant probe [--json]
  cairn assistant admit --evidence <摘要> [--supersedes <旧决定摘要>] [--json]

本地资料命令默认使用 organizer。各类别 list --all 可查已关闭或过期的记录。时间使用带时区的 RFC3339。today 按需查询，不后台推送。
chat 和 ask 仅通过 --allow 向模型开放指定资料。更换角色或授权范围请另启会话。
首次配置可运行 cairn provider configure --user --base-url <URL> --model <模型> --api-key-env <变量名>。
默认读取 ~/.cairn/config.yaml。用 --agent 按名称选择，或用 --definition 直接加载单份角色。
--state-dir 选择独立状态的上级目录。对话、历史和准入须使用同一目录。
probe 会向模型发送两程合成探测，可能产生费用。核对结果后手动 admit。
交互中每行发送一条消息。/new 开始新会话，/exit 退出。脚本请用 ask。
`

// assistantFlags 只保留用户可选择的角色、状态和证据，不暴露工作区开关。
type assistantFlags struct {
	agent, allow                                                                        string
	action, state, session, run, definition, configPath, evidence, supersedes, question string
	json                                                                                bool
}

// parseAssistant 按动作限制参数。显式空路径或空会话不能退回默认值。
func (command Command) parseAssistant(args []string) (assistantFlags, error) {
	f := assistantFlags{action: "chat"}
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		f.action, args = args[0], args[1:]
	}
	flags := flag.NewFlagSet("assistant", flag.ContinueOnError)
	flags.SetOutput(command.Stderr)
	flags.Usage = func() { fmt.Fprint(command.Stderr, assistantUsage) }
	switch f.action {
	case "help":
		return f, flag.ErrHelp
	case "chat", "ask", "list", "history", "describe", "probe", "admit", "abort":
	default:
		return f, errors.New("未知助手命令")
	}
	if f.action != "describe" {
		flags.StringVar(&f.state, "state-dir", "", "状态目录")
	}
	if f.action != "chat" {
		flags.BoolVar(&f.json, "json", false, "输出 JSON")
	}
	if f.action == "chat" || f.action == "ask" || f.action == "history" || f.action == "abort" {
		flags.StringVar(&f.session, "session", "", "会话编号")
	}
	if f.action != "list" && f.action != "history" {
		flags.StringVar(&f.agent, "agent", "", "按名称选择角色")
		flags.StringVar(&f.definition, "definition", "", "角色定义文件")
		if f.action != "describe" {
			flags.StringVar(&f.configPath, "config", "", "连接配置文件")
		}
	}
	if f.action == "ask" || f.action == "chat" || f.action == "abort" {
		flags.StringVar(&f.allow, "allow", "", "本次授权的只读资料类别")
	}
	if f.action == "abort" {
		flags.StringVar(&f.run, "run", "", "待收尾的运行编号")
	}
	if f.action == "admit" {
		flags.StringVar(&f.evidence, "evidence", "", "已核对的探测摘要")
		flags.StringVar(&f.supersedes, "supersedes", "", "被替换的准入决定摘要")
	}
	if f.action == "ask" {
		args = normalizeFlagsThenPositionals(args, map[string]struct{}{"--agent": {}, "--allow": {}, "--session": {}, "--state-dir": {}, "--definition": {}, "--config": {}})
	}
	if err := flags.Parse(args); err != nil {
		return f, err
	}
	empty := false
	flags.Visit(func(v *flag.Flag) {
		if strings.TrimSpace(v.Value.String()) == "" {
			empty = true
		}
	})
	if empty {
		return f, errors.New("参数不能为空")
	}
	if f.action == "ask" && flags.NArg() == 1 {
		f.question = flags.Arg(0)
	} else if flags.NArg() != 0 {
		return f, errors.New("多余的位置参数")
	}
	if f.action == "ask" && strings.TrimSpace(f.question) == "" {
		return f, errors.New("请输入问题")
	}
	if f.action == "history" && f.session == "" {
		return f, errors.New("history 需要 --session")
	}
	if f.action == "abort" && (f.run == "" || f.session == "") {
		return f, errors.New("abort 需要 --session 和 --run")
	}
	if f.action == "admit" && f.evidence == "" {
		return f, errors.New("admit 需要 --evidence")
	}

	return f, nil
}

// assistant 先分派只读动作。只有用户显式发问或探测才调用模型。
func (command Command) assistant(ctx context.Context, args []string, in io.Reader) int {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h" || args[0] == "help") {
		fmt.Fprint(command.Stdout, assistantUsage)
		return ExitOK
	}
	if len(args) > 0 {
		switch args[0] {
		case "discover":
			return command.assistantDiscovery(ctx, args[1:], in)
		case "brief", "mandate":
			return command.assistantMandate(ctx, args)
		case "agents", "memory", "todo", "calendar", "reminder", "today":
			return command.personalCommand(args)
		}
	}
	f, err := command.parseAssistant(args)
	if errors.Is(err, flag.ErrHelp) {
		return ExitOK
	}
	if err != nil {
		fmt.Fprintln(command.Stderr, err)
		return ExitUsage
	}
	command.Stderr = hostAttendPlainWriter{output: command.Stderr}
	if !f.json {
		command.Stdout = hostAttendPlainWriter{output: command.Stdout}
	}
	if f.action == "list" || f.action == "history" {
		return command.assistantHistory(ctx, f)
	}
	d, err := app.SelectAssistant(f.agent, f.definition)
	if err != nil {
		fmt.Fprintln(command.Stderr, err)
		return ExitUsage
	}
	if f.action == "describe" {
		if f.json {
			return command.writeJSONOutput("assistant", d)
		}
		fmt.Fprintf(command.Stdout, "%s · v%d\n%s\n能力 %v\n", d.ID, d.Version, d.Instructions, d.Capabilities)
		return ExitOK
	}
	access, err := config.ParseAssistantAccess(d, f.allow)
	if err != nil {
		fmt.Fprintln(command.Stderr, err)
		return ExitUsage
	}
	base, err := config.LoadAssistantBase(f.configPath)
	if err != nil {
		fmt.Fprintln(command.Stderr, "请检查 ~/.cairn/config.yaml 或 --config 指定的模型配置。首次配置见 cairn assistant --help。")
		return ExitUsage
	}
	cfg, err := app.AssistantConfigWithAccess(base, d, access)
	if err != nil {
		fmt.Fprintln(command.Stderr, err)
		return ExitUsage
	}
	scope := app.AssistantScope{StateDir: f.state, Config: cfg}
	switch f.action {
	case "abort":
		err := command.Service.AbortAssistant(ctx, scope, f.session, domain.RunID(f.run))
		if err != nil {
			return command.assistantError(err)
		}
		if f.json {
			return command.writeJSONOutput("assistant", struct {
				RunID string `json:"aborted_run_id"`
			}{f.run})
		}
		fmt.Fprintln(command.Stdout, "已收尾", f.run)
		return ExitOK
	case "probe":
		probe, err := command.Service.ProbeAssistant(ctx, scope)
		if err != nil {
			return command.assistantError(err)
		}
		if f.json {
			if code := command.writeJSONOutput("assistant", probe); code != ExitOK {
				return code
			}
		} else {
			command.writeProviderCheck(probe)
			if probe.Result == app.ProviderProbePass && probe.EvidenceFingerprint != "" {
				fmt.Fprintln(command.Stdout, "核对模型和探测结果后，使用相同选项确认准入。")
				fmt.Fprintln(command.Stdout, "cairn assistant admit --evidence", probe.EvidenceFingerprint)
			}
		}
		if probe.Result != app.ProviderProbePass {
			return ExitFailed
		}
		return ExitOK
	case "admit":
		decision, err := command.Service.AdmitAssistant(ctx, scope, f.evidence, f.supersedes)
		if err != nil {
			return command.assistantError(err)
		}
		if f.json {
			return command.writeJSONOutput("assistant", struct {
				Decision string `json:"decision"`
			}{decision})
		}
		fmt.Fprintln(command.Stdout, "已准入", decision)
		return ExitOK
	case "ask":
		result, err := command.Service.AskAssistant(ctx, scope, app.AssistantMessage{SessionID: f.session, Text: f.question})
		if err != nil {
			return command.assistantError(err)
		}
		if f.json {
			return command.writeJSONOutput("assistant", struct {
				SessionID string       `json:"session_id"`
				RunID     domain.RunID `json:"run_id"`
				Response  string       `json:"response"`
			}{result.SessionID, result.ID, result.Response})
		}
		fmt.Fprintln(command.Stdout, result.Response)
		fmt.Fprintln(command.Stderr, "会话", result.SessionID)
		return ExitOK
	default:
		return command.assistantChat(ctx, in, scope, f.session)
	}
}

// assistantError 保持公开退出码，不向 JSON 输出混入提示。
func (command Command) assistantError(err error) int {
	if errors.Is(err, app.ErrConfigDrift) {
		fmt.Fprintln(command.Stderr, "助手定义、授权、模型或预算已变化。请使用原配置继续，或开始新会话。")
	} else {
		fmt.Fprintln(command.Stderr, err)
	}
	return exitFor(err)
}

// assistantHistory 完整历史只在明确选中会话时展示。
func (command Command) assistantHistory(ctx context.Context, f assistantFlags) int {
	if f.action == "list" {
		sessions, err := command.Service.ListAssistantSessions(ctx, f.state)
		if err != nil {
			return command.assistantError(err)
		}
		if f.json {
			return command.writeJSONOutput("assistant", sessions)
		}
		if len(sessions) == 0 {
			fmt.Fprintln(command.Stdout, "暂无会话。运行 cairn assistant 开始对话。")
		}
		for _, s := range sessions {
			fmt.Fprintf(command.Stdout, "%s  %s  %d 轮  %s\n", s.ID, s.UpdatedAt.Local().Format(time.DateTime), s.Turns, s.State)
		}
		return ExitOK
	}
	turns, err := command.Service.AssistantHistory(ctx, f.state, f.session)
	if err != nil {
		return command.assistantError(err)
	}
	if f.json {
		return command.writeJSONOutput("assistant", turns)
	}
	for _, turn := range turns {
		fmt.Fprintln(command.Stdout, "你：", turn.Question)
		if turn.State == domain.RunCompleted {
			fmt.Fprintln(command.Stdout, "助手：", turn.Response)
		} else {
			fmt.Fprintln(command.Stdout, "运行状态", turn.State, turn.RunID)
		}
	}
	return ExitOK
}

// assistantChat 逐行发送。前一轮落盘并输出成功后，才接受下一条输入。
func (command Command) assistantChat(ctx context.Context, in io.Reader, scope app.AssistantScope, id string) int {
	message := app.AssistantMessage{SessionID: id}
	if id != "" {
		history, err := command.Service.AssistantHistory(ctx, scope.StateDir, id)
		if err != nil {
			return command.assistantError(err)
		}
		message.Previous = history[len(history)-1].RunID
	}
	reader := bufio.NewReaderSize(in, app.AssistantQuestionLimit+2)
	if _, err := fmt.Fprintf(command.Stdout, "%s · %s\n每行发送一条消息。/new 新会话  /exit 退出\n", scope.Config.Agent.ID, scope.Config.Provider.Model); err != nil {
		return ExitFailed
	}
	for {
		if _, err := fmt.Fprint(command.Stdout, "你 › "); err != nil {
			return ExitFailed
		}
		line, err := readHostAttendLine(ctx, reader)
		if errors.Is(err, io.EOF) && line == "" {
			return ExitOK
		}
		if err != nil && !errors.Is(err, io.EOF) {
			return command.assistantError(err)
		}
		switch strings.TrimSpace(line) {
		case "":
			continue
		case "/exit", "/quit":
			return ExitOK
		case "/new":
			message = app.AssistantMessage{}
			continue
		}
		message.Text = line
		result, err := command.Service.AskAssistant(ctx, scope, message)
		if err != nil {
			return command.assistantError(err)
		}
		if message.SessionID == "" {
			if _, err = fmt.Fprintln(command.Stderr, "会话", result.SessionID); err != nil {
				return ExitFailed
			}
		}
		if _, err = fmt.Fprintln(command.Stdout, "助手 ›", result.Response); err != nil {
			return ExitFailed
		}
		message.SessionID, message.Previous = result.SessionID, result.ID
	}
}
