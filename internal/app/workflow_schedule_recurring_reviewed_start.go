// [INPUT]: 明确确认的周期摘要与独立的首启审阅摘要。
// [OUTPUT]: 已在原前台执行器运行的事实，或启动前拒绝。
// [POS]: 不改既有 CLI 合同，不扩权限，不安装或自动启动。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"fmt"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/config"
)

// ReviewedRecurringStartOptions 固定周期归属和两种独立的摘要。
type ReviewedRecurringStartOptions struct {
	SeriesID      string
	TaskID        TaskID
	ConsentDigest string
	ReviewDigest  string
}

// ValidateReviewedRecurringStart 重新审核明确确认，并拒绝未被首启界面覆盖的额外能力。
func (service Service) ValidateReviewedRecurringStart(ctx context.Context, scope TaskScope, options ReviewedRecurringStartOptions) error {
	_, err := service.reviewReviewedRecurringStart(ctx, scope, options)
	return err
}

// reviewReviewedRecurringStart 返回实际已复核的未来窗口，供启动路径缩小范围。
func (service Service) reviewReviewedRecurringStart(ctx context.Context, scope TaskScope, options ReviewedRecurringStartOptions) (RecurringStartReview, error) {
	if options.ReviewDigest == "" {
		return RecurringStartReview{}, fmt.Errorf("%w: exact foreground start review required", workflow.ErrConflict)
	}
	live, err := service.ReviewRecurringForegroundStart(ctx, scope, options.SeriesID, options.TaskID, options.ConsentDigest)
	if err != nil {
		return RecurringStartReview{}, err
	}
	if live.Digest != options.ReviewDigest {
		return RecurringStartReview{}, fmt.Errorf("%w: foreground start review changed", workflow.ErrConflict)
	}
	if len(live.StartBlockers) != 0 {
		return RecurringStartReview{}, fmt.Errorf("%w: %s", workflow.ErrConflict, live.StartBlockers[0])
	}
	return live, nil
}

// recurringStartBlockers 只允许已明确审阅的模型阶段与窄能力边界。
func recurringStartBlockers(cfg config.Config, targets []RecurringStartProvider) []string {
	var blockers []string
	if cfg.Provider.Admission != config.ProviderAdmissionRequired {
		blockers = append(blockers, "required_admission_disabled")
	}
	tools := cfg.Tools
	if tools.Web || tools.Browser || tools.ExecSession || tools.DelegateAsync ||
		cfg.MCP != nil || cfg.Skills != nil || len(cfg.Hooks) != 0 || cfg.Telemetry.Enabled {
		blockers = append(blockers, "additional_capabilities")
	}
	if len(targets) != 2 || !targets[0].Admitted || !targets[1].Admitted {
		blockers = append(blockers, "model_admission_unverified")
	}
	return blockers
}

// RunReviewedRecurringForeground 仅在两种精确范围都通过后进入既有前台路径。
// 后续重新装载配置只接受同一工作区、状态目录与指纹；不把启动摘要当接管令牌。
func (service Service) RunReviewedRecurringForeground(ctx context.Context, load func() (TaskScope, error), options ReviewedRecurringStartOptions, sink EventSink) (RecurringForegroundResult, error) {
	if load == nil {
		return RecurringForegroundResult{}, workflow.ErrConflict
	}
	initial, err := load()
	if err != nil {
		return RecurringForegroundResult{}, err
	}
	initial, hash, err := initial.resolve()
	if err != nil {
		return RecurringForegroundResult{}, err
	}
	review, err := service.reviewReviewedRecurringStart(ctx, initial, options)
	if err != nil {
		return RecurringForegroundResult{}, err
	}
	fingerprint := initial.Config.Fingerprint()
	current := func() (TaskScope, error) {
		raw, err := load()
		if err != nil {
			return TaskScope{}, err
		}
		scope, observed, err := raw.resolve()
		if err != nil {
			return TaskScope{}, err
		}
		if observed != hash || scope.StateDir != initial.StateDir || scope.Config.Fingerprint() != fingerprint {
			return TaskScope{}, ErrConfigDrift
		}
		return scope, nil
	}
	allowed := make(map[int]bool, len(review.Slots))
	for _, slot := range review.Slots {
		allowed[slot.Index] = true
	}
	return service.runRecurringForeground(ctx, current, options.SeriesID, options.ConsentDigest, allowed, 0, sink)
}
