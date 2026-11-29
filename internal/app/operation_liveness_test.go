// [INPUT]: Journal 投影、当前 OS 进程与不同启动锚点。
// [OUTPUT]: 验证缺少匹配证据时保留未知，终态优先。
// [POS]: App 只读存活投影的边界回归。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package app

import (
	"os"
	"testing"

	"github.com/fxbin/cairn/internal/domain"
	"github.com/fxbin/cairn/internal/ports"
)

// TestOperationLivenessNeedsExactEvidence 检查启动锚点、范围与持久终态的优先级。
func TestOperationLivenessNeedsExactEvidence(t *testing.T) {
	liveness := (Service{}).WithOperationLiveness(nil).liveness
	dir := t.TempDir()
	projection := domain.RunProjection{
		ID: "run", State: domain.RunRunning, WorkspaceHash: "workspace",
		PendingOperation: &domain.PendingOperation{ID: "op", ToolName: "exec_command", StartedEventHash: "start"},
	}
	state := func(stateDir string, want OperationLivenessState) {
		t.Helper()
		if got := liveness.stateFor(stateDir, projection); got != want {
			t.Fatalf("operation liveness = %q, want %q", got, want)
		}
	}

	state(dir, OperationLivenessUnknown)
	projection.PendingOperation.Owner = domain.OperationProcessOwner{PID: 1<<31 - 1, Scope: "foreign-scope"}
	state(dir, OperationLivenessUnknown)
	projection.PendingOperation.Owner = domain.OperationProcessOwner{PID: os.Getpid(), Scope: liveness.scope}
	state(dir, OperationLivenessUnknown)

	anchor, ok := ports.PendingProcessStart(projection)
	if !ok {
		t.Fatal("missing pending command anchor")
	}
	finish := liveness.begin(dir, "", anchor)
	defer finish()
	state(dir, OperationInFlight)
	state(t.TempDir(), OperationLivenessUnknown)

	projection.PendingOperation.StartedEventHash = "different-start"
	state(dir, OperationLivenessUnknown)
	projection.PendingOperation.StartedEventHash = anchor.EventHash
	projection.State = domain.RunCompleted
	state(dir, "")
}
