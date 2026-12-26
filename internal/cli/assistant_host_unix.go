//go:build darwin || linux

// [INPUT]: 委托身份、已见修订、状态目录和可选工作区。
// [OUTPUT]: 从独立会话收到的单条就绪回执。
// [POS]: 仅启动当前 CLI。隔离标准流与凭据，不注册系统服务。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"time"

	"github.com/fxbin/cairn/internal/app"
)

// startMandateHost 子进程独占原委托值守锁后才回传。确认超时不得自动重派。
func startMandateHost(ctx context.Context, cmd app.MandateCommand) (app.MandateHost, error) {
	const readyTimeout = 10 * time.Second
	const receiptLimit = 4096
	var host app.MandateHost
	exe, err := os.Executable()
	if err != nil {
		return host, err
	}
	args := []string{"assistant", "mandate", "serve", "--id", cmd.ID, "--revision", strconv.FormatUint(cmd.Revision, 10), "--json"}
	if cmd.Workspace != "" {
		args = append(args, "--workspace", cmd.Workspace)
	}
	if cmd.StateDir != "" {
		args = append(args, "--state-dir", cmd.StateDir)
	}
	child := exec.Command(exe, args...)
	child.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	child.Env = []string{}
	for _, name := range []string{"HOME", "XDG_STATE_HOME", "TZ"} {
		if value, ok := os.LookupEnv(name); ok {
			child.Env = append(child.Env, name+"="+value)
		}
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		return host, err
	}
	defer reader.Close()
	child.Stdout = writer
	if err = ctx.Err(); err == nil {
		err = child.Start()
	}
	writer.Close()
	if err != nil {
		return host, err
	}
	defer child.Process.Release()
	stop := context.AfterFunc(ctx, func() { reader.Close() })
	defer stop()
	if err = reader.SetReadDeadline(time.Now().Add(readyTimeout)); err != nil {
		return host, err
	}
	if err = json.NewDecoder(io.LimitReader(reader, receiptLimit)).Decode(&host); err != nil || host.ID != cmd.ID || host.Revision != cmd.Revision || host.Session == "" || host.State != "leased" {
		return app.MandateHost{}, errors.New("未确认启动。请用 mandate host 和 status 核对既有值守、原工作区和当前修订")
	}
	return host, nil
}
