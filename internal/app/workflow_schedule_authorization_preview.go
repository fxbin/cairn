// [INPUT]: 已登记草案、当前审阅锚点及用户指定的 UTC 截止时刻。
// [OUTPUT]: 一次性调度授权的审阅内容与稳定摘要，不发放授权。
// [POS]: App 只读预览，不连接调度器、工具执行或模型。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 预览只说明本次待确认内容，不能用于执行。
// Author: fxbin
package app

import (
	"context"
	"time"

	"github.com/fxbin/cairn/internal/app/schedule"
)

// WorkflowScheduleAuthorizationTerms 保持冷读和预览使用同一组冻结字段。
type WorkflowScheduleAuthorizationTerms = schedule.AuthorizationTerms

// WorkflowScheduleAuthorizationPreview 不包含执行许可。
type WorkflowScheduleAuthorizationPreview = schedule.AuthorizationPreview

// PreviewWorkflowScheduleAuthorization 只读重验当前计划，并预览第一时隙的一次性范围。
func (service Service) PreviewWorkflowScheduleAuthorization(ctx context.Context, scope TaskScope, id string, expiresAt time.Time) (WorkflowScheduleAuthorizationPreview, error) {
	current, err := service.CheckWorkflowScheduleRegistration(ctx, scope, id)
	if err != nil {
		return WorkflowScheduleAuthorizationPreview{}, err
	}
	return schedule.PreviewAuthorization(current.ScheduleRegistration, expiresAt, time.Now())
}
