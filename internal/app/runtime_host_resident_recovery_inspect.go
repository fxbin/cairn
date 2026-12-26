// [INPUT]: 显式原宿主、原运行和命令启动锚点。
// [OUTPUT]: 原实体宿主与历史 Journal 的联合只读观察，不返回命令正文。
// [POS]: 不配置 Provider、不改变权限、不恢复或派发。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package app

import (
	"errors"
	"github.com/fxbin/cairn/internal/domain"
	"github.com/fxbin/cairn/internal/runtime/processowner"
)

// ErrResidentRecoveryBinding 表示原任务、宿主与运行证据未建立同一绑定。
var ErrResidentRecoveryBinding = errors.New("resident original task and run binding unavailable")

// ResidentRecoveryInspectOptions 是明确原宿主和命令坐标，不是授权。
type ResidentRecoveryInspectOptions struct {
	Workspace, StateDir, HostID string
	RunID                       domain.RunID
	OperationID                 domain.OperationID
	StartedHash                 string
	LocateStart                 bool
}

// ResidentRecoveryInspectView 只显示在同一观察窗口核验的原锚点和历史事实。
type ResidentRecoveryInspectView struct {
	HostID              string                        `json:"host_id"`
	Selection           RuntimeHostSelectedTask       `json:"selection"`
	AttemptDigest       string                        `json:"attempt_digest"`
	OwnerState          processowner.BirthObservation `json:"owner_state"`
	LeaseBeforeAcquire  ResidentHostLeaseObservation  `json:"lease_before_acquire"`
	TaskRevision        uint64                        `json:"task_revision"`
	TaskState           string                        `json:"task_state"`
	WorkflowSequence    uint64                        `json:"workflow_sequence"`
	WorkflowHeadHash    string                        `json:"workflow_head_hash"`
	Journal             RuntimeHostRecoveryStatus     `json:"journal"`
	DispatchAuthorized  bool                          `json:"dispatch_authorized"`
	CurrentVerification string                        `json:"current_verification"`
}
