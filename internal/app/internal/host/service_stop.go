// [INPUT]: 已核对的私有本机宿主控制根，可选的准确监督槽位。
// [OUTPUT]: 单次取消请求；不证明进程存活、任务终态或成功取消。
// [POS]: 共享下一步入场锁；不交接、补跑、接受其它任务或调用 Provider。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package host

import (
	"context"
	"errors"
	"fmt"
	"os"
)

// RuntimeHostSlotStopMarker 说明原监督器用同一把锁记录槽结果和停止请求。
const RuntimeHostSlotStopMarker = "slot-stop-v1"

// RequestRuntimeHostStop 记录一个窄请求；给定槽号时仅针对仍待结果的原监督槽。
func RequestRuntimeHostStop(ctx context.Context, root *os.Root, expectedSlot int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if expectedSlot < 0 || expectedSlot > RuntimeHostSupervisedSlotMax {
		return errors.New("invalid expected supervisor slot")
	}
	release, err := AcquireHostControlDispatchGate(ctx, root, expectedSlot != 0)
	if err != nil {
		return fmt.Errorf("host control is unavailable: %w", err)
	}
	defer release()
	closed, err := ReadRuntimeHostMarker(root, RuntimeHostClosedMarker)
	if err != nil || closed {
		return errors.New("host control closed or unavailable")
	}
	if expectedSlot != 0 {
		view, err := readHostServiceStatus(root, "")
		if err != nil {
			return err
		}
		if !view.SlotStopSupported {
			return errors.New("this host does not support conditional slot stop")
		}
		if !hostServiceSlotAwaitingOutcome(view, expectedSlot) {
			return errors.New("expected supervisor slot is not awaiting an outcome")
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := WriteRuntimeHostMarker(root, RuntimeHostCancelMarker); err != nil {
		requested, checkErr := ReadRuntimeHostMarker(root, RuntimeHostCancelMarker)
		if !errors.Is(err, os.ErrExist) || checkErr != nil || !requested {
			return errors.New("cancellation request could not be recorded")
		}
	}
	return nil
}

// hostServiceSlotAwaitingOutcome 校对已落盘的槽状态；未报告结果不等同于仍在运行。
func hostServiceSlotAwaitingOutcome(view RuntimeHostServiceStatus, expected int) bool {
	if view.CloseRecorded || view.SupervisorExitCode != nil || expected > len(view.Slots) {
		return false
	}
	slot := view.Slots[expected-1]
	return slot.Index == expected && slot.AttemptRecorded && slot.Outcome == ""
}
