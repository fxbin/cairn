// [INPUT]: 明确的居民宿主原控制坐标及选择、版本化启动摘要。
// [OUTPUT]: 原进程出生身份与物理租约观察；接管观察永远非派发授权。
// [POS]: 只连接本机窄租约与冷查，不读取配置、凭据或运行效果。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package app

import (
	"errors"
	"github.com/fxbin/cairn/internal/runtime/processowner"
)

// ErrResidentHostOwnerUnknown 表示不能证实本机所有者记录或物理租约。
var ErrResidentHostOwnerUnknown = errors.New("resident host owner evidence unknown")

// ErrResidentHostRecoveryBlocked 表示当前事实不允许获得仅观察的新租约。
var ErrResidentHostRecoveryBlocked = errors.New("resident host recovery observation blocked")

// ResidentHostLeaseObservation 是租约元数据与真实竞争观察的独立状态。
type ResidentHostLeaseObservation string

const (
	ResidentLeaseHeld    ResidentHostLeaseObservation = "held"
	ResidentLeaseFree    ResidentHostLeaseObservation = "free"
	ResidentLeaseUnknown ResidentHostLeaseObservation = "unknown"
)

// ResidentHostOwnerReceipt 是不可覆盖的原宿主记录；Epoch 是本次唯一 HostID 而非可复用世代授权。
type ResidentHostOwnerReceipt struct {
	Version           int                        `json:"version"`
	Epoch             string                     `json:"epoch"`
	HostID            string                     `json:"host_id"`
	Selection         RuntimeHostSelectedTask    `json:"selection"`
	AttemptDigest     string                     `json:"attempt_digest"`
	Owner             processowner.BirthIdentity `json:"owner"`
	WorkspaceIdentity string                     `json:"workspace_identity"`
	StateIdentity     string                     `json:"state_identity"`
	LeaseIdentity     string                     `json:"lease_identity"`
}

// ResidentHostOwnerObservation 不判定 Run 已执行或结算，禁止将失联或锁闲置解释为可派发。
type ResidentHostOwnerObservation struct {
	Receipt                       ResidentHostOwnerReceipt      `json:"receipt"`
	OwnerState                    processowner.BirthObservation `json:"owner_state"`
	LeaseState                    ResidentHostLeaseObservation  `json:"lease_state"`
	RecoveryOnlyEligible          bool                          `json:"recovery_only_eligible"`
	DispatchAuthorized            bool                          `json:"dispatch_authorized"`
	RequiresOriginalJournalReview bool                          `json:"requires_original_journal_review"`
}
