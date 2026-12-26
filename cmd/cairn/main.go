// [INPUT]: 进程参数和系统信号。
// [OUTPUT]: CLI 退出码和取消上下文。
// [POS]: 个人助手跳过工作区凭据预加载。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Package main 提供 Cairn CLI 进程入口：建立可取消根上下文，并将两次中断
// 分别映射为优雅取消和强制退出；只读观察、离线核对及居留握手入口不预加载本地凭据。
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
	// 公开观察、本机冷查与居留握手前不加载凭据，其余保持原顺序。
	if !credentialFreeCommand(os.Args[1:]) {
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

// credentialFreeCommand 保持精确只读命令与不需要凭据的入口绑定。
func credentialFreeCommand(args []string) bool {
	if len(args) > 0 && args[0] == "assistant" {
		return true
	}
	if len(args) >= 2 && (args[0] == "package" || args[0] == "packages") && args[1] == "inspect" {
		return true
	}
	if len(args) >= 2 && (args[0] == "skills" || args[0] == "skill") && args[1] == "inspect-source" {
		return true
	}
	if len(args) >= 2 && args[0] == "workflow" {
		switch args[1] {
		case "builder-agent-root-pair", "builder-agent-join-target-preview", "builder-agent-role-inspect", "project-verify":
			return true
		}
	}
	if len(args) >= 3 && args[0] == "runtime-host" && args[1] == "service" && (args[2] == "start" || args[2] == "resident-child-v1" || args[2] == "minimax-probe-review" || args[2] == "minimax-probe" || args[2] == "minimax-review" || args[2] == "minimax-reserve" || args[2] == "minimax-start") {
		return true
	}
	if len(args) >= 3 && args[0] == "runtime-host" && (args[1] == "service" || args[1] == "recovery") && args[2] == "status" {
		return true
	}
	return len(args) >= 2 && args[0] == "task" &&
		(args[1] == "issue-observe" || args[1] == "pr-checkout-inspect" || args[1] == "pr-ci-observe" || args[1] == "draft-goal-next-batch" || args[1] == "review-prepared-goal-worker-memory")
}
