// [INPUT]: 已核验的任务、定义锚点、计划摘要、配置指纹与固定时间规则。
// [OUTPUT]: 可持久化的调度登记草案形状，不承载执行授权。
// [POS]: 工作流能力合同，不访问文件、数据库或运行环境。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 调度登记与执行状态分离；本文件没有启用或触发入口。
// Author: fxbin
package workflow

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
)

// ScheduleRegistration 是一次不可覆盖的登记草案；内容仅锚定已审阅计划和预期调度规则。
type ScheduleRegistration struct {
	ID                string        `json:"id"`
	WorkspaceHash     string        `json:"workspace_hash"`
	TaskID            string        `json:"task_id"`
	TaskRevision      uint64        `json:"task_revision"`
	Definition        DefinitionRef `json:"definition"`
	PlanDigest        string        `json:"plan_digest"`
	ConfigFingerprint string        `json:"config_fingerprint"`
	FirstAt           time.Time     `json:"first_at"`
	Interval          time.Duration `json:"interval"`
	Miss              MissPolicy    `json:"miss_policy"`
}

// Validate 检查持久化草案的有界字段；归属与审阅事实必须由应用层另行核对。
func (registration ScheduleRegistration) Validate() error {
	if !validDefinitionID(registration.ID) || !validDefinitionID(registration.TaskID) {
		return errors.New("invalid schedule registration identity")
	}
	if !validDefinitionDigest(registration.WorkspaceHash) || !validDefinitionDigest(registration.PlanDigest) ||
		!validDefinitionDigest(registration.ConfigFingerprint) {
		return errors.New("invalid schedule registration digest")
	}
	if registration.TaskRevision == 0 || registration.TaskRevision > math.MaxInt64 {
		return errors.New("invalid schedule registration task revision")
	}
	if err := registration.Definition.Validate(); err != nil {
		return err
	}
	if registration.FirstAt.IsZero() || registration.FirstAt.Location() != time.UTC ||
		registration.FirstAt.Year() < 1 || registration.FirstAt.Year() > 9999 || registration.Interval <= 0 {
		return errors.New("schedule registration requires a valid UTC first time and positive interval")
	}
	switch registration.Miss {
	case MissSkip, MissRunOnce, MissFail:
		return nil
	}
	return errors.New("invalid schedule registration missed-trigger policy")
}

// ScheduleDispatchWorkflowID 用可重现且与手工工作流分离的方式绑定同一次领取的实例身份。
func ScheduleDispatchWorkflowID(digest string, claimedAt time.Time) ID {
	key := "cairn-schedule-workflow-id-v1\x00" + digest + "\x00" + claimedAt.UTC().Format(time.RFC3339Nano)
	return ID(fmt.Sprintf("%s%x", scheduleDispatchWorkflowPrefix, sha256.Sum256([]byte(key))))
}

// scheduleDispatchWorkflowPrefix 保留给调度派生身份，普通工作流不使用。
const scheduleDispatchWorkflowPrefix = "wf_schedule_"

// IsScheduleDispatchWorkflowID 区分调度保留命名空间，不授予提交或启动权限。
func IsScheduleDispatchWorkflowID(id ID) bool {
	return strings.HasPrefix(string(id), scheduleDispatchWorkflowPrefix)
}
