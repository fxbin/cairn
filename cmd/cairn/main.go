// Package main 提供 Cairn CLI 进程入口：建立可取消根上下文，并将两次中断
// 分别映射为优雅取消和强制退出；只读公开观察与离线检出核对不加载本地凭据。
//
// Author: fxbin
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/cli"
)

// main 建立可取消根上下文，并将两次中断分别映射为优雅取消和强制退出。
func main() {
	if handled, code := app.LaunchTrustedEvaluationChild(os.Args[1:]); handled {
		os.Exit(code)
	}
	// 公开观察与离线检出核对不加载本机凭据，其余保持原顺序。
	if len(os.Args) < 3 || os.Args[1] != "task" ||
		(os.Args[2] != "issue-observe" && os.Args[2] != "pr-checkout-inspect" && os.Args[2] != "pr-ci-observe") {
		app.LoadLocalCredentials()
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	signals := make(chan os.Signal, 2)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(signals)
	go func() {
		<-signals
		cancel()
		// 第一次信号由 Loop 持久化为取消；第二次表示不再等待优雅清理。
		<-signals
		os.Exit(130)
	}()
	os.Exit(cli.Run(ctx, os.Args[1:], os.Stdout, os.Stderr))
}
