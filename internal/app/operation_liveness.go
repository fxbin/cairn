// [INPUT]: 已回放的命令启动锚点与执行器实际建立的进程句柄通知。
// [OUTPUT]: 操作执行中、宿主失联或未知的视图与只读刷新信号。
// [POS]: App 瞬态观测与冷读投影。Journal 结果和原对账授权保留优先级。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package app

import (
	"path/filepath"
	"sync"

	"github.com/fxbin/cairn/internal/domain"
	"github.com/fxbin/cairn/internal/ports"
	"github.com/fxbin/cairn/internal/runtime/processowner"
)

// OperationLivenessState 描述已启动命令是否有匹配的进程句柄观测。
type OperationLivenessState string

const (
	// OperationInFlight 表示同进程执行器仍持有该命令的执行句柄。
	OperationInFlight OperationLivenessState = "in_flight"
	// OperationLivenessUnknown 表示无法核对执行主体或具体操作是否存活。
	OperationLivenessUnknown OperationLivenessState = "unknown"
	// OperationOwnerLost 表示已核验该操作的负责进程缺席，命令结果尚未结算。
	OperationOwnerLost OperationLivenessState = "owner_lost"
)

// observedProcess 绑定启动锚点与 App 打开的状态目录。
type observedProcess struct {
	stateDir string
	anchor   ports.OperationStart
}

// operationLiveness 按状态目录和启动锚点维护本服务的临时正向观测。
type operationLiveness struct {
	mu       sync.RWMutex
	active   map[observedProcess]struct{}
	scope    string
	onChange func(string, domain.RunID)
}

// WithOperationLiveness 构造共享瞬态观测的服务副本供同进程读写入口使用。
func (service Service) WithOperationLiveness(onChange func(string, domain.RunID)) Service {
	service.liveness = &operationLiveness{
		active:   make(map[observedProcess]struct{}),
		scope:    processowner.Scope(),
		onChange: onChange,
	}
	return service
}

// begin 登记执行器刚建立的句柄。执行边界退出时移除观测。
func (liveness *operationLiveness) begin(stateDir, workspace string, anchor ports.OperationStart) func() {
	key := observedProcess{stateDir: filepath.Clean(stateDir), anchor: anchor}
	liveness.mu.Lock()
	if _, exists := liveness.active[key]; exists {
		liveness.mu.Unlock()
		return func() {}
	}
	liveness.active[key] = struct{}{}
	liveness.mu.Unlock()
	liveness.notify(workspace, anchor.RunID)
	return func() {
		liveness.mu.Lock()
		delete(liveness.active, key)
		liveness.mu.Unlock()
		liveness.notify(workspace, anchor.RunID)
	}
}

// notify 提示客户端重新读取视图。回调在观测锁之外运行。
func (liveness *operationLiveness) notify(workspace string, runID domain.RunID) {
	if liveness.onChange != nil {
		liveness.onChange(workspace, runID)
	}
}

// stateFor 仅覆盖仍未结算的命令。冷读没有执行器句柄时，只能确认同范围负责进程缺席，不能证明操作已结束。
func (liveness *operationLiveness) stateFor(stateDir string, projection domain.RunProjection) OperationLivenessState {
	anchor, ok := ports.PendingProcessStart(projection)
	if !ok {
		return ""
	}
	return liveness.stateForProcess(stateDir, anchor, projection.PendingOperation.Owner)
}

// stateForProcess 复用已从只读 Journal 核对的原操作锚点，不以围栏代次推定活性。
func (liveness *operationLiveness) stateForProcess(stateDir string, anchor ports.OperationStart, owner domain.OperationProcessOwner) OperationLivenessState {
	var scope string
	if liveness != nil {
		key := observedProcess{stateDir: filepath.Clean(stateDir), anchor: anchor}
		liveness.mu.RLock()
		_, active := liveness.active[key]
		liveness.mu.RUnlock()
		if active {
			return OperationInFlight
		}
		scope = liveness.scope
	} else if owner.Scope != "" {
		// 独立 CLI/App 查询没有同进程句柄；仅核对已有 Journal 中的负责进程范围。
		scope = processowner.Scope()
	}
	if owner.Scope != "" && owner.Scope == scope && processowner.Absent(owner.PID) {
		return OperationOwnerLost
	}
	return OperationLivenessUnknown
}

// observeInspectOperation 说明当前能核实的进程事实，不改写日志阶段或向未知操作建议直接对账。
func observeInspectOperation(summary *RunSummary, state OperationLivenessState) {
	summary.OperationLiveness = state
	switch state {
	case OperationInFlight:
		summary.NextAction = "wait for the original command; do not reconcile while it is in flight"
	case OperationLivenessUnknown:
		summary.NextAction = "check whether the original command is still running; obtain external evidence before reconciling"
	case OperationOwnerLost:
		summary.NextAction = "the owner is absent, but the command outcome is unknown; obtain external evidence before reconciling"
	}
}
