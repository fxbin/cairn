// [INPUT]: 已核验的本地记录、资料来源检查状态、目标观察和本地时钟。
// [OUTPUT]: 今日承诺、优先处理建议、日历冲突和稳定的变化摘要。
// [POS]: 只读投影。缺少来源与已核对为空是不同结论。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package personal

import (
	"time"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/contract"
)

const (
	Checked     = "checked"
	Missing     = "missing"
	Unavailable = "unavailable"
	Excluded    = "not_requested"
	Attention   = "attention"
	Unknown     = "unknown"
	Clear       = "clear"
)

// Coverage 描述本次实际核对范围。未请求的类别不参与结论。
type Coverage struct {
	Category contract.AgentCapability `json:"category"`
	Status   string                   `json:"status"`
}

// Commitment 保留记录编号、时间和类别，可按 ID 回到原始记录。
type Commitment struct {
	Record
	Status    string   `json:"status"`
	Conflicts []string `json:"conflicts,omitempty"`
}

// GoalObservation 只报告已绑定的任务版本和状态。不会将任务进度解释为目标验收。
type GoalObservation struct {
	Approval      bool   `json:"pending_approval,omitempty"`
	Sequence      uint64 `json:"workflow_sequence,omitempty"`
	HostLaunch    string `json:"host_launch_digest,omitempty"`
	WorkflowStep  int    `json:"workflow_step,omitempty"`
	Reconcile     int    `json:"reconcile_count,omitempty"`
	WorkflowState string `json:"workflow_state,omitempty"`
	ID            string `json:"id"`
	Revision      uint64 `json:"revision"`
	State         string `json:"state"`
	Remaining     int    `json:"remaining"`
	Workflow      string `json:"workflow,omitempty"`
}

// Brief 是明确指定范围内的观察。观察时间不进入变化摘要。
type Brief struct {
	NextAction string           `json:"next_action,omitempty"`
	FocusID    string           `json:"focus_id,omitempty"`
	At         time.Time        `json:"checked_at"`
	Status     string           `json:"status"`
	Coverage   []Coverage       `json:"coverage"`
	Items      []Commitment     `json:"items"`
	Goal       *GoalObservation `json:"goal,omitempty"`
	Digest     string           `json:"digest"`
}

// BuildBrief 按今日视图汇总，以半开时间区间识别重叠。缺失类别不掩盖已知待办。
func BuildBrief(now time.Time, coverage []Coverage, records []Record, goal *GoalObservation) (Brief, error) {
	b := Brief{At: now, Status: Clear, Coverage: coverage, Goal: goal, Items: []Commitment{}}
	known := false
	for _, s := range coverage {
		if s.Status == Checked {
			known = true
		} else if s.Status != Excluded {
			b.Status = Unknown
		}
	}
	if !known {
		b.Status = Unknown
	}
	for _, r := range Visible(records, now, true) {
		item := Commitment{Record: r, Status: "scheduled"}
		switch r.Category {
		case contract.CapabilityTodo:
			item.Status = "undated"
			if r.At != nil {
				item.Status = "today"
				if r.At.Before(now) {
					item.Status = "overdue"
				}
			}
		case contract.CapabilityReminder:
			item.Status = "due"
		case contract.CapabilityCalendar:
			if !r.At.After(now) {
				item.Status = "in_progress"
			}
			for i := range b.Items {
				prior := &b.Items[i]
				if prior.Category == contract.CapabilityCalendar && prior.Until.After(*r.At) && r.Until.After(*prior.At) {
					prior.Conflicts = append(prior.Conflicts, r.ID)
					item.Conflicts = append(item.Conflicts, prior.ID)
				}
			}
		}
		b.Items = append(b.Items, item)
	}
	if b.Status == Clear && (len(b.Items) > 0 || goal != nil && goal.State != "completed") {
		b.Status = Attention
	}
	b.NextAction, b.FocusID = b.nextAction()
	projection := b
	projection.At = time.Time{}
	digest, err := canonicaljson.Fingerprint("cairn-personal-brief-v1", projection)
	b.Digest = digest
	return b, err
}

// nextAction 优先对账和审批，再提示日程冲突和近期承诺。未知状态不能给出正常结论。
func (b Brief) nextAction() (string, string) {
	if b.Goal != nil {
		if b.Goal.Reconcile != 0 {
			return "核对未确认的操作，不要重复执行", b.Goal.ID
		}
		if b.Goal.Approval {
			return "复核等待审批的操作", b.Goal.ID
		}
	}
	for _, item := range b.Items {
		if len(item.Conflicts) > 0 {
			return "确认重叠日程的取舍", item.ID
		}
	}
	for _, item := range b.Items {
		if item.Status == "due" || item.Status == "overdue" {
			return "核对已到期的承诺", item.ID
		}
	}
	if b.Status == Unknown {
		return "补齐未核实的来源，不能据此判断全部正常", ""
	}
	if len(b.Items) != 0 {
		return "核对下一项安排", b.Items[0].ID
	}
	if b.Goal != nil && b.Goal.State != "completed" {
		return "核对目标进度与后续安排", b.Goal.ID
	}
	return "", ""
}
