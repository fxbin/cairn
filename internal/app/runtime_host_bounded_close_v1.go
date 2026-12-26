// [INPUT]: 已核对的原生限定工作流私有 Host 与新鲜有界关闭上下文。
// [OUTPUT]: 在原 dispatch gate 内独占关闭回执，和同一把锁的停止请求互斥。
// [POS]: 不创建或替换锁；失败不能确认关闭，不写 Task/Workflow 或授权。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package app

import (
	"context"
	"errors"
	"fmt"
	"os"
)

// CloseNativeBoundedRuntimeHostV1 仅用于已存在原调度锁的限定原生 Host。
// 与 RequestRuntimeHostStop 在同一物理锁内读取 closed 和写入标记，避免关闭后迟来的停止请求。
func CloseNativeBoundedRuntimeHostV1(ctx context.Context, root *os.Root, runCtx context.Context) error {
	if ctx == nil || root == nil {
		return errors.New("exact bounded host control required")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	release, err := AcquireHostControlDispatchGate(ctx, root, true)
	if err != nil {
		return fmt.Errorf("bounded host close unconfirmed: %w", err)
	}
	defer release()
	closed, err := ReadRuntimeHostMarker(root, RuntimeHostClosedMarker)
	if err != nil || closed {
		return errors.New("bounded host close unavailable or already recorded")
	}
	// 原停止标记的畸形/未知即便在未取消路径也必须阻断关闭。
	requested, readErr := ReadRuntimeHostMarker(root, RuntimeHostCancelMarker)
	if readErr != nil {
		return fmt.Errorf("bounded cancellation readback unconfirmed: %w", readErr)
	}
	// 应用取消必须先在同一把锁内确认停止标记，不能在停止记录未知时留下正常关闭。
	// nil runCtx 仅供尚未建立运行上下文的准备失败路径。
	if runCtx != nil && runCtx.Err() != nil {
		if !requested {
			if err = ctx.Err(); err != nil {
				return err
			}
			if err = WriteRuntimeHostMarker(root, RuntimeHostCancelMarker); err != nil {
				return fmt.Errorf("bounded cancellation unconfirmed: %w", err)
			}
		}
		requested, readErr = ReadRuntimeHostMarker(root, RuntimeHostCancelMarker)
		if readErr != nil || !requested {
			return errors.New("bounded cancellation readback unconfirmed")
		}
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = WriteRuntimeHostMarker(root, RuntimeHostClosedMarker); err != nil {
		return fmt.Errorf("bounded host close unconfirmed: %w", err)
	}
	closed, err = ReadRuntimeHostMarker(root, RuntimeHostClosedMarker)
	if err != nil || !closed {
		return errors.New("bounded host close readback unconfirmed")
	}
	return nil
}
