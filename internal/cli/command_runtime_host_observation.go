// [INPUT]: inspect 的显式只读观察模式；可选同一待结算操作的两个锚点。
// [OUTPUT]: 紧凑诊断或单行 JSON，不输出运行正文与凭据。
// [POS]: CLI 仅适配 App 只读观察，不启动 Host。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 本文件格式化本机运行观察。
// Author: fxbin
package cli

import (
	"context"
	"fmt"

	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/domain"
)

// inspectRuntimeHost 读取本地运行，不启动外部服务或输出 Journal 正文。
func (command Command) inspectRuntimeHost(ctx context.Context, scope app.WorkflowScope, runID, operationID, startHash string, jsonOutput bool) int {
	var expected *app.RuntimeOperationAnchor
	if operationID != "" {
		expected = &app.RuntimeOperationAnchor{ID: domain.OperationID(operationID), StartedEventHash: startHash}
	}
	view, err := command.Service.InspectRuntimeHost(ctx, scope, domain.RunID(runID), expected)
	if err != nil {
		fmt.Fprintln(command.Stderr, "host observation failed:", err)
		return exitFor(err)
	}
	if jsonOutput {
		return command.writeJSONOutput("host observation", view)
	}
	fmt.Fprintf(command.Stdout, "run: %s\nphase: %s; terminal: %t; journal sequence: %d\n", view.RunID, view.RunPhase, view.RunTerminal, view.JournalSequence)
	fmt.Fprintf(command.Stdout, "workflow binding: %s (%s)\npending approval: %t\nindependent host: %s\n", view.WorkflowBinding, view.WorkflowBasis, view.PendingApproval, view.HostLiveness)
	if view.Operation == nil {
		fmt.Fprintln(command.Stdout, "pending operation: none")
	} else {
		fmt.Fprintf(command.Stdout, "pending operation: %s\nstart event: %s\noperation liveness: %s (%s)\n", view.Operation.ID, view.Operation.StartedEventHash, view.Operation.Liveness, view.Operation.Basis)
	}
	return ExitOK
}
