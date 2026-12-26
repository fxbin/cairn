//go:build !darwin

// [INPUT]: 未支持本版本实体宿主租约的平台调用。
// [OUTPUT]: 失败关闭，不建立文件、租约或运行。
// [POS]: macOS 以外不启用新居民宿主契约。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package app

// ResidentHostLease 在当前平台没有实际租约。
type ResidentHostLease struct{}

// AcquireResidentHostLease 当前平台失败关闭。
func AcquireResidentHostLease(RuntimeHostControlScope) (*ResidentHostLease, error) {
	return nil, ErrResidentHostOwnerUnknown
}

// RecordOwner 当前平台没有可用出生身份。
func (*ResidentHostLease) RecordOwner(string, RuntimeHostSelectedTask, string) error {
	return ErrResidentHostOwnerUnknown
}

// ValidateOwner 当前平台不支持本版本所有者验证。
func (*ResidentHostLease) ValidateOwner(string, RuntimeHostSelectedTask, string) error {
	return ErrResidentHostOwnerUnknown
}

// Close 当前平台无资源释放。
func (*ResidentHostLease) Close() error { return nil }

// InspectResidentHostOwner 当前平台不能形成原主体观察。
func InspectResidentHostOwner(RuntimeHostControlScope, string, RuntimeHostSelectedTask, string) (ResidentHostOwnerObservation, error) {
	return ResidentHostOwnerObservation{}, ErrResidentHostOwnerUnknown
}

// ResidentHostRecoveryObserver 在当前平台没有实际观察租约。
type ResidentHostRecoveryObserver struct{}

// AcquireResidentHostRecovery 当前平台失败关闭。
func AcquireResidentHostRecovery(RuntimeHostControlScope, string, RuntimeHostSelectedTask, string) (*ResidentHostRecoveryObserver, error) {
	return nil, ErrResidentHostRecoveryBlocked
}

// Observation 当前平台没有观察证据。
func (*ResidentHostRecoveryObserver) Observation() ResidentHostOwnerObservation {
	return ResidentHostOwnerObservation{}
}

// Close 当前平台无资源释放。
func (*ResidentHostRecoveryObserver) Close() error { return nil }
