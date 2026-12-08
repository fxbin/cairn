// [INPUT]: 前台进程、唯一已确认登记摘要及可重载的工作区配置。
// [OUTPUT]: 到授权时隙尝试一次专用派发，取消、撤销或过期时停止。
// [POS]: App 只在显式命令生命周期等待；有限周期按墙钟确认时刻，不注册宿主服务。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 前台等待本身不写入领取、授权或 Run。
// Author: fxbin
package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

// scheduleAuthorizationPollInterval 限制等待时对撤销的复查频率。
const scheduleAuthorizationPollInterval = 2 * time.Second

// AwaitWorkflowSchedule 为明确确认的登记等待首个时隙，复验当前配置后只尝试一次派发。
func (service Service) AwaitWorkflowSchedule(ctx context.Context, loadScope func() (TaskScope, error), id, expected string, sink EventSink) (WorkflowOutcome, error) {
	return service.awaitWorkflowSchedule(ctx, loadScope, id, expected, nil, sink)
}

// awaitWorkflowSchedule 将附加收紧条件带到等待复查及实际派发，绝不重试。
func (service Service) awaitWorkflowSchedule(ctx context.Context, loadScope func() (TaskScope, error), id, expected string, guard scheduleTailDispatchGuard, sink EventSink) (WorkflowOutcome, error) {
	if loadScope == nil || expected == "" {
		return WorkflowOutcome{}, errors.New("foreground schedule requires an explicit confirmation digest and scope")
	}
	if err := ctx.Err(); err != nil {
		return WorkflowOutcome{}, err
	}
	scope, err := loadScope()
	if err != nil {
		return WorkflowOutcome{}, err
	}
	scope, hash, err := scope.resolve()
	if err != nil {
		return WorkflowOutcome{}, err
	}
	consent, err := service.readForegroundScheduleConsent(ctx, scope, id, expected)
	if err != nil {
		return WorkflowOutcome{}, err
	}
	if guard != nil {
		if err := guard(ctx, scope); err != nil {
			return WorkflowOutcome{}, err
		}
	}
	if _, err := service.ReadWorkflowScheduleDispatch(ctx, scope, id); err == nil {
		return WorkflowOutcome{}, fmt.Errorf("%w: schedule was already claimed; do not retry", workflow.ErrConflict)
	} else if !errors.Is(err, ErrWorkflowNotFound) {
		return WorkflowOutcome{}, err
	}
	for {
		if err := ctx.Err(); err != nil {
			return WorkflowOutcome{}, err
		}
		delay := time.Until(consent.Terms.Slot)
		if delay <= 0 {
			break
		}
		if err := waitScheduleWake(ctx, min(delay, scheduleAuthorizationPollInterval)); err != nil {
			return WorkflowOutcome{}, err
		}
		current, err := service.readForegroundScheduleConsent(ctx, scope, id, expected)
		if err != nil {
			return WorkflowOutcome{}, err
		}
		if current.Terms != consent.Terms {
			return WorkflowOutcome{}, fmt.Errorf("%w: schedule scope changed during wait", workflow.ErrConflict)
		}
		if guard != nil {
			if err := guard(ctx, scope); err != nil {
				return WorkflowOutcome{}, err
			}
		}
	}
	latest, err := loadScope()
	if err != nil {
		return WorkflowOutcome{}, err
	}
	latest, latestHash, err := latest.resolve()
	if err != nil {
		return WorkflowOutcome{}, err
	}
	if hash != latestHash || latest.StateDir != scope.StateDir ||
		latest.Config.Fingerprint() != consent.Terms.Registration.ConfigFingerprint {
		return WorkflowOutcome{}, ErrConfigDrift
	}
	current, err := service.readForegroundScheduleConsent(ctx, latest, id, expected)
	if err != nil {
		return WorkflowOutcome{}, err
	}
	if current.Terms != consent.Terms {
		return WorkflowOutcome{}, fmt.Errorf("%w: schedule scope changed before dispatch", workflow.ErrConflict)
	}
	// 专用派发再次在锁内核对范围、时隙及授权；这里不加外层锁，也不重试。
	return service.dispatchWorkflowSchedule(ctx, latest, id, consent.Terms.Slot, guard, sink)
}

// readForegroundScheduleConsent 仅验证可等待的历史确认，不承诺之后仍满足授权。
func (service Service) readForegroundScheduleConsent(ctx context.Context, scope TaskScope, id, expected string) (WorkflowScheduleConsentView, error) {
	view, err := service.ReadWorkflowScheduleAuthorization(ctx, scope, id)
	if err != nil {
		return WorkflowScheduleConsentView{}, err
	}
	if view.ProposalDigest != expected || view.State != "confirmed" {
		return WorkflowScheduleConsentView{}, fmt.Errorf("%w: foreground schedule requires the exact live confirmation", workflow.ErrConflict)
	}
	if scope.Config.Fingerprint() != view.Terms.Registration.ConfigFingerprint {
		return WorkflowScheduleConsentView{}, ErrConfigDrift
	}
	return view, nil
}

// waitScheduleUntil 按墙钟确认目标时刻；相对计时器提前唤醒时只等待剩余时间，不推进时隙。
func waitScheduleUntil(ctx context.Context, at time.Time) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		delay := at.Sub(time.Now().UTC())
		if delay <= 0 {
			return nil
		}
		if err := waitScheduleWake(ctx, delay); err != nil {
			return err
		}
	}
}

// waitScheduleWake 响应前台取消，不建立后台定时任务。
func waitScheduleWake(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
