// [INPUT]: 私有宿主控制目录与已选任务。
// [OUTPUT]: 保留宿主控制的应用入口及原回执类型。
// [POS]: 本门面仅转发。目录身份、停止互斥与双读都由 host 核验。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"os"

	"github.com/fxbin/cairn/internal/app/internal/host"
)

const (
	RuntimeHostControlIDBytes        = host.RuntimeHostControlIDBytes
	RuntimeHostCancelMarker          = host.RuntimeHostCancelMarker
	RuntimeHostClosedMarker          = host.RuntimeHostClosedMarker
	RuntimeHostSupervisedSlotMax     = host.RuntimeHostSupervisedSlotMax
	RuntimeHostSupervisorScopeFile   = host.RuntimeHostSupervisorScopeFile
	RuntimeHostSupervisorOutcomeFile = host.RuntimeHostSupervisorOutcomeFile
	HostControlDispatchLock          = host.HostControlDispatchLock
	RuntimeHostSlotStopMarker        = host.RuntimeHostSlotStopMarker
)

// RuntimeHostControlScope 锚定已有本机目录并派生该工作区唯一的私有控制目录。
type RuntimeHostControlScope = host.RuntimeHostControlScope

// ValidRuntimeHostControlID 只接生成的单一小写十六进制标识，拒绝路径词元。
func ValidRuntimeHostControlID(id string) bool {
	return host.ValidRuntimeHostControlID(id)
}

// ResolveRuntimeHostControlScope 只接本机支持的系统和独立状态目录，不创建用户工作区。
func ResolveRuntimeHostControlScope(workspace, state string) (RuntimeHostControlScope, error) {
	return host.ResolveRuntimeHostControlScope(workspace, state)
}

// OpenRuntimeHostPrivateDirectory 校验私有普通目录及打开对象的身份，禁止跟随末级链接。
func OpenRuntimeHostPrivateDirectory(parent *os.Root, name string) (*os.Root, os.FileInfo, error) {
	return host.OpenRuntimeHostPrivateDirectory(parent, name)
}

// WriteRuntimeHostMarker 以独占创建写空标记，不覆盖文件、软链接或既有请求。
func WriteRuntimeHostMarker(root *os.Root, name string) error {
	return host.WriteRuntimeHostMarker(root, name)
}

// ReadRuntimeHostMarker 仅识别私有普通空文件；控制目录只有原宿主和同账号操作者使用。
func ReadRuntimeHostMarker(root *os.Root, name string) (bool, error) {
	return host.ReadRuntimeHostMarker(root, name)
}

// AcquireHostControlDispatchGate 只在监督器事务内协调停止与入场，不在工作期间持锁。
func AcquireHostControlDispatchGate(ctx context.Context, root *os.Root, required bool) (func(), error) {
	return host.AcquireHostControlDispatchGate(ctx, root, required)
}

// RuntimeHostSelectedTask 是原命令选择的两个坐标，不是存活、尝试或验收依据。
type RuntimeHostSelectedTask = host.RuntimeHostSelectedTask

// WriteRuntimeHostSelection 在原私有目录内独占登记已选择坐标；写入完成后调用方才能公布控制标识。
func WriteRuntimeHostSelection(root *os.Root, hostID string, selection RuntimeHostSelectedTask) error {
	return host.WriteRuntimeHostSelection(root, hostID, selection)
}

// RuntimeHostStopObservation 是现时回执给出的条件停止提示；不签发停止权或证明进程活性。
type RuntimeHostStopObservation = host.RuntimeHostStopObservation

// RuntimeHostSupervisedAnchor 只保存操作者列出的任务坐标，不代替原 Task/Workflow。
type RuntimeHostSupervisedAnchor = host.RuntimeHostSupervisedAnchor

// RuntimeHostServiceSlot 表示监督器是否留下调用意图和窄结果，未记录不作运行推断。
type RuntimeHostServiceSlot = host.RuntimeHostServiceSlot

// InspectRuntimeHostService 只核对一个既有控制身份的两次有界读取，不打开任务库或加载 Provider。
func (Service) InspectRuntimeHostService(ctx context.Context, workspace, state, id string, expectedSlot int) (RuntimeHostServiceStatus, error) {
	return host.InspectRuntimeHostService(ctx, workspace, state, id, expectedSlot)
}

// RequestRuntimeHostStop 记录一个窄请求；给定槽号时仅针对仍待结果的原监督槽。
func RequestRuntimeHostStop(ctx context.Context, root *os.Root, expectedSlot int) error {
	return host.RequestRuntimeHostStop(ctx, root, expectedSlot)
}

// RuntimeHostServiceStatus 表达原回执的瞬时状态，不推断进程活性。
type RuntimeHostServiceStatus = host.RuntimeHostServiceStatus
