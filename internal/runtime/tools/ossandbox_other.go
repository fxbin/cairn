//go:build !darwin && !linux

// ossandbox_other.go 非 macOS/Linux 无 OS 级 host 约束。
// Author: fxbin
package tools

// OSSandboxAvailable 非桌面 Unix 目标恒为 false。
func OSSandboxAvailable() bool { return false }

// OSSandboxConfinementReason 在没有原生沙箱的平台上恒为不可用。
func OSSandboxConfinementReason(SeatbeltOptions) SandboxConfinementReason {
	return SandboxConfinementUnavailable
}

// HostConfinementName 返回 unsupported。
func HostConfinementName() string { return "host-unconfined" }

// ConfineArgv 无法约束。
func ConfineArgv(options SeatbeltOptions, argv []string) (wrapped []string, cleanup func() error, err error) {
	return nil, nil, errOSSandboxUnavailable
}

// sandboxTempLayout 在没有原生沙箱的平台上没有固定临时根，也不提供受控 HOME 的位置。
func sandboxTempLayout() (fixed, provided []string) { return nil, nil }

// newSandboxTermination 表示非桌面 Unix 目标没有包装层取消投递。
func newSandboxTermination() (*sandboxTermination, error) { return nil, nil }
