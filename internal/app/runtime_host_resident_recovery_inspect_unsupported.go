//go:build !darwin

// [INPUT]: 明确原宿主与命令坐标。
// [OUTPUT]: 不支持的实体所有者观察失败关闭。
// [POS]: 不加载配置、不派发。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package app

import "context"

// InspectResidentRuntimeRecovery 在不支持实体出生身份的平台失败关闭。
func (Service) InspectResidentRuntimeRecovery(context.Context, ResidentRecoveryInspectOptions) (ResidentRecoveryInspectView, error) {
	return ResidentRecoveryInspectView{}, ErrResidentHostRecoveryBlocked
}
