// [INPUT]: 当前工作区内各自具备双确认的一次性调度清单。
// [OUTPUT]: 可审阅的有限批次及显式运行结果，每条仍停在人工验收。
// [POS]: 仅前台进程串行等待；不写新授权、不循环、不补跑、不安装服务。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

const (
	// scheduleForegroundHostMaxEntries 限制一份显式前台批次的任务数。
	scheduleForegroundHostMaxEntries = 8
	// scheduleForegroundHostMaxWindow 限制前台批次等待范围，不创建无限期驻留任务。
	scheduleForegroundHostMaxWindow = 24 * time.Hour
)

// ScheduleForegroundHostEntry 引用两份既有回执；清单本身不授予新权限。
type ScheduleForegroundHostEntry struct {
	ScheduleID  string `json:"schedule_id"`
	StartDigest string `json:"start_digest"`
	TailDigest  string `json:"tail_digest"`
}

// ScheduleForegroundHostSlot 显示冻结时隙，不回显确认凭据。
type ScheduleForegroundHostSlot struct {
	ScheduleID   string    `json:"schedule_id"`
	TaskID       TaskID    `json:"task_id"`
	TaskRevision uint64    `json:"task_revision"`
	Slot         time.Time `json:"slot"`
	ExpiresAt    time.Time `json:"expires_at"`
}

// ScheduleForegroundHostPlan 只读预览；摘要固定执行顺序、状态根和既有双确认。
type ScheduleForegroundHostPlan struct {
	Slots      []ScheduleForegroundHostSlot `json:"slots"`
	PlanDigest string                       `json:"plan_digest"`
}

// ScheduleForegroundHostItem 返回该批次已实际调用的单条登记结果。
type ScheduleForegroundHostItem struct {
	ScheduleID string          `json:"schedule_id"`
	Outcome    WorkflowOutcome `json:"outcome"`
}

// ScheduleForegroundHostResult 只保存该次前台观察，不是恢复令牌。
type ScheduleForegroundHostResult struct {
	Items     []ScheduleForegroundHostItem `json:"items"`
	StoppedAt string                       `json:"stopped_at,omitempty"`
	Reason    string                       `json:"reason,omitempty"`
}

// PreviewScheduleForegroundHost 预览单一工作区内不同任务、不重叠的有界清单。
func (service Service) PreviewScheduleForegroundHost(ctx context.Context, scope TaskScope, entries []ScheduleForegroundHostEntry) (ScheduleForegroundHostPlan, error) {
	if len(entries) == 0 || len(entries) > scheduleForegroundHostMaxEntries {
		return ScheduleForegroundHostPlan{}, fmt.Errorf("%w: foreground batch requires 1 to %d entries", workflow.ErrConflict, scheduleForegroundHostMaxEntries)
	}
	scope, hash, err := scope.resolve()
	if err != nil {
		return ScheduleForegroundHostPlan{}, err
	}
	now := time.Now().UTC()
	plan := ScheduleForegroundHostPlan{Slots: make([]ScheduleForegroundHostSlot, 0, len(entries))}
	seen := make(map[TaskID]bool, len(entries))
	var priorExpiry time.Time
	for _, entry := range entries {
		if !workflow.DefinitionID(entry.ScheduleID).Valid() || entry.StartDigest == "" || entry.TailDigest == "" || entry.StartDigest == entry.TailDigest {
			return ScheduleForegroundHostPlan{}, fmt.Errorf("%w: each entry requires a valid schedule and separate confirmed receipts", workflow.ErrConflict)
		}
		start, err := service.readForegroundScheduleConsent(ctx, scope, entry.ScheduleID, entry.StartDigest)
		if err != nil {
			return ScheduleForegroundHostPlan{}, err
		}
		tail, err := service.liveScheduleTailOptIn(ctx, scope, entry.ScheduleID, entry.StartDigest, entry.TailDigest)
		if err != nil {
			return ScheduleForegroundHostPlan{}, err
		}
		checked, err := service.CheckWorkflowScheduleRegistration(ctx, scope, entry.ScheduleID)
		if err != nil {
			return ScheduleForegroundHostPlan{}, err
		}
		contract := tail.Terms.Original
		taskID := TaskID(contract.Registration.TaskID)
		if checked.ScheduleRegistration != contract.Registration || start.Terms != contract || seen[taskID] ||
			!contract.Slot.After(now) || contract.Slot.Before(priorExpiry) || tail.Terms.ExpiresAt.After(now.Add(scheduleForegroundHostMaxWindow)) {
			return ScheduleForegroundHostPlan{}, fmt.Errorf("%w: batch requires distinct tasks and ordered, nonoverlapping future slots", workflow.ErrConflict)
		}
		seen[taskID] = true
		priorExpiry = tail.Terms.ExpiresAt
		plan.Slots = append(plan.Slots, ScheduleForegroundHostSlot{ScheduleID: entry.ScheduleID, TaskID: taskID, TaskRevision: contract.Registration.TaskRevision, Slot: contract.Slot, ExpiresAt: tail.Terms.ExpiresAt})
	}
	fingerprint := struct {
		Workspace string
		StateDir  string
		Config    string
		Entries   []ScheduleForegroundHostEntry
	}{Workspace: hash, StateDir: scope.StateDir, Config: scope.Config.Fingerprint(), Entries: entries}
	body, err := json.Marshal(fingerprint)
	if err != nil {
		return ScheduleForegroundHostPlan{}, err
	}
	sum := sha256.Sum256(append([]byte("cairn-schedule-foreground-host-v1\x00"), body...))
	plan.PlanDigest = fmt.Sprintf("sha256:%x", sum)
	return plan, nil
}

// RunScheduleForegroundHost 要求显式审阅摘要，只遍历一次。缺时、撤销或任何非人工门结果停止批次。
func (service Service) RunScheduleForegroundHost(ctx context.Context, loadScope func() (TaskScope, error), entries []ScheduleForegroundHostEntry, expected string, sink EventSink) (ScheduleForegroundHostResult, error) {
	if loadScope == nil || expected == "" || len(entries) == 0 || len(entries) > scheduleForegroundHostMaxEntries {
		return ScheduleForegroundHostResult{}, workflow.ErrConflict
	}
	entries = append([]ScheduleForegroundHostEntry(nil), entries...)
	scope, err := loadScope()
	if err != nil {
		return ScheduleForegroundHostResult{}, err
	}
	scope, hash, err := scope.resolve()
	if err != nil {
		return ScheduleForegroundHostResult{}, err
	}
	plan, err := service.PreviewScheduleForegroundHost(ctx, scope, entries)
	if err != nil {
		return ScheduleForegroundHostResult{}, err
	}
	if plan.PlanDigest != expected {
		return ScheduleForegroundHostResult{}, fmt.Errorf("%w: exact foreground plan digest must match", workflow.ErrConflict)
	}
	pinnedScope := func() (TaskScope, error) {
		current, err := loadScope()
		if err != nil {
			return TaskScope{}, err
		}
		current, currentHash, err := current.resolve()
		if err != nil {
			return TaskScope{}, err
		}
		if currentHash != hash || current.StateDir != scope.StateDir || current.Config.Fingerprint() != scope.Config.Fingerprint() {
			return TaskScope{}, ErrConfigDrift
		}
		return current, nil
	}
	result := ScheduleForegroundHostResult{Items: make([]ScheduleForegroundHostItem, 0, len(entries))}
	for i, entry := range entries {
		if err := ctx.Err(); err != nil {
			result.StoppedAt, result.Reason = entry.ScheduleID, "cancelled"
			return result, err
		}
		if !time.Now().Before(plan.Slots[i].Slot) {
			result.StoppedAt, result.Reason = entry.ScheduleID, "missed_slot_no_catch_up"
			return result, fmt.Errorf("%w: next slot already arrived before its foreground wait", workflow.ErrConflict)
		}
		outcome, err := service.AwaitWorkflowScheduleWithTail(ctx, pinnedScope, entry.ScheduleID, entry.StartDigest, entry.TailDigest, sink)
		if outcome.View.WorkflowID != "" {
			result.Items = append(result.Items, ScheduleForegroundHostItem{ScheduleID: entry.ScheduleID, Outcome: outcome})
		}
		if err != nil {
			result.StoppedAt, result.Reason = entry.ScheduleID, "blocked"
			return result, err
		}
		if outcome.View.Phase != "waiting_human" || outcome.View.Verification == nil || outcome.View.Finished {
			result.StoppedAt, result.Reason = entry.ScheduleID, "requires_attention"
			return result, nil
		}
	}
	return result, nil
}
