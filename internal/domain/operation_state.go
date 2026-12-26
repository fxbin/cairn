// [INPUT]: 运行投影中的操作记录、审批与执行身份。
// [OUTPUT]: 待决操作状态与已启动操作查询。
// [POS]: 不将进程标识视为活性证据。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package domain

import (
	"time"
)

// operationState 记录单个工具操作在投议、授权与终态之间的内部迁移。
type operationState string

const (
	operationProposed        operationState = "proposed"
	operationAwaitingApprove operationState = "awaiting_approval"
	operationApprovalGranted operationState = "approval_granted"
	operationAuthorized      operationState = "authorized"
	operationDenied          operationState = "denied"
	operationStarted         operationState = "started"
	operationTerminal        operationState = "terminal"
)

// operationRecord 记录回放时验证操作合法性所需的最小内部事实。
type operationRecord struct {
	turnID                  TurnID
	state                   operationState
	requiresToolResult      bool
	boundedProposalV1       boundedApprovalProposalV1
	boundedAskSequenceV1    uint64
	boundedAskHashV1        string
	boundedGrantedV1        bool
	boundedGrantExpiresAtV1 time.Time
	toolResultAppended      bool
	// ToolName 与 SideEffectClass 在 operation_started 时记录，供恢复器定位
	// 只读并行中断窗口；不进入公开投影。
	toolName        string
	sideEffectClass string
}

// StartedOperation 是已 started 未终结操作的公开恢复视图。
type StartedOperation struct {
	ID              OperationID
	ToolName        string
	SideEffectClass string
	TurnID          TurnID
}

// StartedOperations 返回全部已 started 未终结操作（含只读并发）。
func (projection RunProjection) StartedOperations() []StartedOperation {
	var out []StartedOperation
	for id, record := range projection.operations {
		if record == nil || record.state != operationStarted {
			continue
		}
		out = append(out, StartedOperation{ID: id, ToolName: record.toolName, SideEffectClass: record.sideEffectClass, TurnID: record.turnID})
	}
	return out
}

// hasStartedOperation 判断是否存在已 started 未终结的操作（含只读并发）。
func hasStartedOperation(projection *RunProjection) bool {
	for _, record := range projection.operations {
		if record != nil && record.state == operationStarted {
			return true
		}
	}
	return false
}

// hasInFlightOperation 判断是否存在任何未终结操作：副作用占 PendingOperation
// 槽位，只读操作以 operations 映射中的 started 状态表达。
func hasInFlightOperation(projection *RunProjection) bool {
	return projection.PendingOperation != nil || hasStartedOperation(projection)
}

// PendingApproval 描述等待人工确认的副作用操作。
type PendingApproval struct {
	OperationID OperationID
	Fingerprint string
	Summary     string
}

// OperationProcessOwner 记录该操作启动时负责持久化结果的宿主进程。
type OperationProcessOwner struct {
	PID   int
	Scope string
}

// PendingOperation 描述已启动但尚未持久化终态的外部操作。
type PendingOperation struct {
	StartedEventHash string                `json:"-"`
	Owner            OperationProcessOwner `json:"-"`
	ID               OperationID
	ToolName         string
	SideEffectClass  string
	MutationBarrier  bool
	PlannedPath      string
	PlannedBefore    string
	PlannedAfter     string
}
