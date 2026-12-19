// [INPUT]: 本机终端、固定工作区和状态目录、逐次输入的现时提示码与已准备任务身份。
// [OUTPUT]: 每次首启的既有结果，或停止并交回原有人工审批和对账入口。
// [POS]: 同一进程同步执行，一次一个任务；无后台启动、远程入口、排队、重试或接管。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 本文件提供终端值守的本机宿主。
// Author: fxbin
package cli

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"

	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/config"
	"github.com/mattn/go-isatty"
)

const (
	// hostAttendLineMax 限制每次手动输入，不缓存任务清单。
	hostAttendLineMax = 512
	// hostAttendTicketBytes 仅防过时输入，不是任务授权令牌。
	hostAttendTicketBytes = 8
)

// runtimeHostAttend 仅接受本机交互终端的逐条首启；已有审批和对账仍到原入口处理。
func (command Command) runtimeHostAttend(ctx context.Context, args []string) int {
	const label = "runtime-host attend"
	const usage = "--workspace <path> --state-dir <path> [--config <path>]"
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h" || args[0] == "help") {
		fmt.Fprintf(command.Stdout, "Usage: cairn %s %s\n", label, usage)
		return ExitOK
	}
	flags := command.appFlags(label, usage)
	if !flags.parse(args, 0) {
		return ExitUsage
	}
	if flags.workspace == "" || flags.stateDir == "" || flags.jsonOutput ||
		!sameRuntimeHostTerminal() {
		fmt.Fprintln(command.Stderr, label+": explicit workspace, state directory and interactive terminal required")
		return ExitUsage
	}
	load, err := pinRuntimeHostAttendScope(flags)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" configuration error:", err)
		return ExitUsage
	}
	plainOut := &outputTracker{writer: hostAttendPlainWriter{output: command.Stdout}}
	plainErr := &outputTracker{writer: hostAttendPlainWriter{output: command.Stderr}}
	command.Stdout, command.Stderr = plainOut, plainErr
	reader := bufio.NewReaderSize(os.Stdin, hostAttendLineMax)
	for ctx.Err() == nil {
		if plainOut.err != nil || plainErr.err != nil {
			return ExitFailed
		}
		var nonce [hostAttendTicketBytes]byte
		if _, err := rand.Read(nonce[:]); err != nil {
			return ExitFailed
		}
		ticket := hex.EncodeToString(nonce[:])
		if _, err := fmt.Fprintf(command.Stdout, "start %s <task-id> <prepared-revision> <workflow-id> <definition-revision>; or quit\n", ticket); err != nil {
			return ExitFailed
		}
		line, err := readHostAttendLine(ctx, reader)
		if ctx.Err() != nil {
			return ExitCancelled
		}
		if err != nil {
			if err == io.EOF {
				return ExitOK
			}
			fmt.Fprintln(command.Stderr, label+": terminal input ended or exceeded the size limit")
			return ExitUsage
		}
		if line == "quit" {
			return ExitOK
		}
		id, options, ok := parseHostAttendStart(line, ticket)
		if !ok {
			fmt.Fprintln(command.Stderr, label+": enter the exact start form with the current ticket")
			continue
		}
		scope, err := load()
		if err != nil {
			fmt.Fprintln(command.Stderr, label+" scope changed or unavailable:", err)
			return exitFor(err)
		}
		view, err := command.Service.StartManualHostPreparedTask(ctx, scope, id, options)
		if code := command.reportTaskExecution(label, false, view, err); code != ExitOK {
			return code
		}
		if !hostAttendMayPrompt(view) {
			fmt.Fprintln(command.Stderr, label+": stopped; inspect the original workflow and runs before any further action")
			return ExitFailed
		}
	}
	return ExitCancelled
}

// readHostAttendLine 等待操作者输入时仍响应信号；没有任何异步派发者。
func readHostAttendLine(ctx context.Context, reader *bufio.Reader) (string, error) {
	// 只有当前终端提示读取一行。取消后命令直接退回进程入口，退出关闭标准输入。
	// result 传回单次终端读取，不携带执行请求。
	type result struct {
		line string
		err  error
	}
	ready := make(chan result, 1)
	go func() {
		line, err := reader.ReadSlice('\n')
		ready <- result{line: strings.TrimRight(string(line), "\r\n"), err: err}
	}()
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case result := <-ready:
		return result.line, result.err
	}
}

// parseHostAttendStart 解析有限的首启字段，不执行 shell，不接受复用前条提示码的预输入。
func parseHostAttendStart(line, ticket string) (app.TaskID, app.PreparedTaskFirstStartOptions, bool) {
	fields := strings.Fields(line)
	if len(fields) != 6 || fields[0] != "start" || fields[1] != ticket {
		return "", app.PreparedTaskFirstStartOptions{}, false
	}
	revision, err := strconv.ParseUint(fields[3], 10, 64)
	definitionRevision, definitionErr := strconv.ParseUint(fields[5], 10, 64)
	if err != nil || definitionErr != nil || revision == 0 || definitionRevision == 0 {
		return "", app.PreparedTaskFirstStartOptions{}, false
	}
	return app.TaskID(fields[2]), app.PreparedTaskFirstStartOptions{
		Revision: revision, WorkflowID: app.WorkflowID(fields[4]), DefinitionRevision: definitionRevision,
	}, true
}

// hostAttendMayPrompt 排除审批、暂停及任何未结算的工作；人审保留给既有控制入口。
func hostAttendMayPrompt(view app.TaskView) bool {
	wf := view.Workflow
	return wf != nil && !wf.Paused && wf.PendingApproval == nil && wf.PendingReconcile == nil &&
		len(wf.RequiresReconcile) == 0 && (wf.Finished || wf.Phase == "waiting_human" && wf.Verification != nil)
}

// sameRuntimeHostTerminal 只允许同一终端同时显示提示并接受手工输入，不把 PTY 当成身份验证。
func sameRuntimeHostTerminal() bool {
	if !isatty.IsTerminal(os.Stdin.Fd()) || !isatty.IsTerminal(os.Stdout.Fd()) {
		return false
	}
	in, inErr := os.Stdin.Stat()
	out, outErr := os.Stdout.Stat()
	return inErr == nil && outErr == nil && os.SameFile(in, out)
}

// runtimeHostAttendPath 保存规范位置与底层对象身份，不替代应用的工作区校验。
type runtimeHostAttendPath struct {
	path string
	info os.FileInfo
}

// hostAttendResolvedPath 只接受确切存在的期望对象，文件配置须为普通文件。
func hostAttendResolvedPath(path string, directory bool) (runtimeHostAttendPath, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return runtimeHostAttendPath{}, err
	}
	path, err = filepath.EvalSymlinks(path)
	if err != nil {
		return runtimeHostAttendPath{}, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return runtimeHostAttendPath{}, err
	}
	if directory && !info.IsDir() || !directory && !info.Mode().IsRegular() {
		return runtimeHostAttendPath{}, fmt.Errorf("workspace and state must be directories; configuration must be a regular file")
	}
	return runtimeHostAttendPath{path: path, info: info}, nil
}

// matches 检查规范路径和底层身份；同路径替换并不等于原范围。
func (original runtimeHostAttendPath) matches(current runtimeHostAttendPath) bool {
	return original.path == current.path && os.SameFile(original.info, current.info)
}

// runtimeHostAttendScope 重新读取只供比较的当前状态；执行只使用初始冻结值。
func runtimeHostAttendScope(flags *appCommandFlags) (app.TaskScope, [3]runtimeHostAttendPath, error) {
	paths := [3]runtimeHostAttendPath{}
	var err error
	if paths[0], err = hostAttendResolvedPath(flags.workspace, true); err != nil {
		return app.TaskScope{}, paths, err
	}
	if paths[1], err = hostAttendResolvedPath(flags.stateDir, true); err != nil {
		return app.TaskScope{}, paths, err
	}
	configPath := flags.configPath
	if configPath == "" {
		configPath = config.ResolveDefaultPath(paths[0].path)
	}
	if paths[2], err = hostAttendResolvedPath(configPath, false); err != nil {
		return app.TaskScope{}, paths, err
	}
	effective, err := config.Load(paths[2].path, config.Overrides{})
	if err != nil {
		return app.TaskScope{}, paths, err
	}
	if effective.Provider.Admission != config.ProviderAdmissionRequired {
		return app.TaskScope{}, paths, fmt.Errorf("manual host requires provider admission")
	}
	return app.TaskScope{Workspace: paths[0].path, StateDir: paths[1].path, Config: effective}, paths, nil
}

// pinRuntimeHostAttendScope 不以新配置替换原范围，每条任务前重核路径、身份及完整有效配置。
func pinRuntimeHostAttendScope(flags *appCommandFlags) (func() (app.TaskScope, error), error) {
	initial, paths, err := runtimeHostAttendScope(flags)
	if err != nil {
		return nil, err
	}
	return func() (app.TaskScope, error) {
		current, observed, err := runtimeHostAttendScope(flags)
		if err != nil {
			return app.TaskScope{}, err
		}
		for i, path := range observed {
			if !paths[i].matches(path) {
				return app.TaskScope{}, app.ErrConfigDrift
			}
		}
		if !reflect.DeepEqual(current.Config, initial.Config) {
			return app.TaskScope{}, app.ErrConfigDrift
		}
		return initial, nil
	}, nil
}

// hostAttendPlainWriter 让任务和模型文字只能作为终端文本展示，保留正常换行与制表。
type hostAttendPlainWriter struct {
	output io.Writer
}

// Write 仅在交互宿主移除终端控制字符，保留底层错误从而不在输出失败后继续发票。
func (w hostAttendPlainWriter) Write(p []byte) (int, error) {
	clean := strings.Map(func(r rune) rune {
		if (r < 0x20 && r != '\n' && r != '\t') || (r >= 0x7f && r <= 0x9f) {
			return -1
		}
		return r
	}, string(p))
	n, err := io.WriteString(w.output, clean)
	if err != nil {
		return 0, err
	}
	if n != len(clean) {
		return 0, io.ErrShortWrite
	}
	return len(p), nil
}
