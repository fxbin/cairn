// [INPUT]: 显式工作区、状态根、一个调度登记和有界观察时长。
// [OUTPUT]: 第一个不再等待的只读观察，或正常取消、超时与读取错误。
// [POS]: 与前台派发分离，不接执行器，不保存定时器或启动宿主服务。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"errors"
	"time"
)

// scheduleWatchLimit 限制一次前台诊断的占用时长，不表示授权时限。
const scheduleWatchLimit = time.Hour

// WatchWorkflowScheduleWake 在当前进程有界观察单条登记。每次到钟重新读取，不携带执行凭证。
func (service Service) WatchWorkflowScheduleWake(ctx context.Context, loadScope func() (TaskScope, error), id string, timeout time.Duration) (WorkflowScheduleWakeStatus, error) {
	if loadScope == nil || timeout <= 0 || timeout > scheduleWatchLimit {
		return WorkflowScheduleWakeStatus{}, errors.New("schedule watch requires a scope and a timeout greater than zero and no more than one hour")
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var workspace, stateDir string
	for {
		if err := ctx.Err(); err != nil {
			return WorkflowScheduleWakeStatus{}, err
		}
		scope, err := loadScope()
		if err != nil {
			return WorkflowScheduleWakeStatus{}, err
		}
		if scope.Workspace == "" || scope.StateDir == "" {
			return WorkflowScheduleWakeStatus{}, errors.New("schedule watch requires an explicit workspace and state directory")
		}
		scope, _, err = scope.resolve()
		if err != nil {
			return WorkflowScheduleWakeStatus{}, err
		}
		if workspace == "" {
			workspace, stateDir = scope.Workspace, scope.StateDir
		} else if workspace != scope.Workspace || stateDir != scope.StateDir {
			return WorkflowScheduleWakeStatus{}, ErrConfigDrift
		}
		view, err := service.InspectWorkflowScheduleWake(ctx, scope, id, time.Now())
		if err != nil {
			return WorkflowScheduleWakeStatus{}, err
		}
		if err := ctx.Err(); err != nil {
			return WorkflowScheduleWakeStatus{}, err
		}
		if view.State != "waiting_for_slot" {
			return view, nil
		}
		// 下次独立读取；采用短间隔以重新检查撤销、领取、配置和时钟。
		if err := waitScheduleWake(ctx, min(view.Slot.Sub(view.ObservedAt), scheduleAuthorizationPollInterval)); err != nil {
			return WorkflowScheduleWakeStatus{}, err
		}
	}
}
