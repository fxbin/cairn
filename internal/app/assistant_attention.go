// [INPUT]: 本机日程、委托与宿主回执、探索报告和当前有效材料。
// [OUTPUT]: 只读关注清单、未覆盖来源与需复核的异常。
// [POS]: 向原生桌面提供最小展示字段。禁止转交记忆原文和模型请求。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/personal"
	"github.com/fxbin/cairn/internal/contract"
)

// AttentionItem 只保存展示文本、来源编号和状态。引用不能启动任务。
type AttentionItem struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Detail string `json:"detail"`
	Status string `json:"status"`
}

// AttentionView 缺失来源单列，避免空列表被解释为全部完成。
type AttentionView struct {
	At            string          `json:"at"`
	Agenda        []AttentionItem `json:"agenda"`
	Mandates      []AttentionItem `json:"mandates"`
	Opportunities []AttentionItem `json:"opportunities"`
	Issues        []AttentionItem `json:"issues"`
	Gaps          []string        `json:"gaps"`
}

// Attention 只读默认角色的今日事项和有效机会。单份损坏不遮蔽其他来源。
func (service Service) Attention(ctx context.Context, state string) (AttentionView, error) {
	v := AttentionView{Agenda: []AttentionItem{}, Mandates: []AttentionItem{}, Opportunities: []AttentionItem{}, Issues: []AttentionItem{}, Gaps: []string{}}
	b, err := service.Brief(ctx, BriefScope{StateDir: state, Sources: []contract.AgentCapability{contract.CapabilityCalendar, contract.CapabilityReminder, contract.CapabilityTodo}})
	if err != nil {
		return v, err
	}
	v.At = b.At.Format(time.RFC3339)
	names := map[string]string{"todo": "待办", "calendar": "日历", "reminder": "提醒", "case": "案例", "signal": "信号", "constraint": "约束", "intent": "意愿", "counterexample": "反例"}
	for _, source := range b.Coverage {
		label := names[string(source.Category)]
		switch source.Status {
		case personal.Missing:
			v.Gaps = append(v.Gaps, label+"未录入")
		case personal.Unavailable:
			v.Issues = append(v.Issues, AttentionItem{ID: string(source.Category), Title: label + "读取失败", Detail: "请核对本机记录", Status: "unavailable"})
		}
	}
	for _, item := range b.Items {
		detail := names[string(item.Category)]
		if item.At != nil {
			detail += " · " + item.At.Local().Format("01/02 15:04")
		}
		if item.Until != nil {
			detail += " – " + item.Until.Local().Format("15:04")
		}
		status := item.Status
		if len(item.Conflicts) > 0 {
			status = "conflict"
		}
		v.Agenda = append(v.Agenda, AttentionItem{ID: item.ID, Title: item.Text, Detail: detail, Status: status})
	}
	preview, err := service.PreviewDiscovery(state, "first")
	if err != nil {
		v.Issues = append(v.Issues, AttentionItem{ID: "memory", Title: "探索材料无法核对", Detail: "请核对材料完整性和长度", Status: "unavailable"})
	} else if len(preview.Missing) > 0 {
		var missing []string
		for _, key := range preview.Missing {
			missing = append(missing, names[key])
		}
		v.Gaps = append(v.Gaps, "探索还缺"+strings.Join(missing, "、"))
	}
	dir, err := assistantRoot(state)
	if err != nil {
		return v, err
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return v, ctx.Err()
	}
	if err != nil {
		return v, err
	}
	var studies []os.DirEntry
	for _, e := range entries {
		if err = ctx.Err(); err != nil {
			return v, err
		}
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok {
			continue
		}
		if personal.ValidMandateID(id) {
			service.attentionMandate(ctx, state, id, &v)
		}
		if studyID.MatchString(id) {
			studies = append(studies, e)
		}
	}
	// 限制单次回放的报告数量。报告身份是摘要，必须按修改时间选取。
	const reportLimit = 12
	type candidate struct {
		id string
		at time.Time
	}
	var recent []candidate
	for _, entry := range studies {
		info, e := entry.Info()
		if e != nil {
			v.Gaps = append(v.Gaps, "有探索报告无法定位")
			continue
		}
		recent = append(recent, candidate{strings.TrimSuffix(entry.Name(), ".json"), info.ModTime()})
	}
	sort.SliceStable(recent, func(i, j int) bool { return recent[i].at.After(recent[j].at) })
	if len(recent) > reportLimit {
		v.Gaps = append(v.Gaps, fmt.Sprintf("只核对最近更新的 %d 份探索报告", reportLimit))
		recent = recent[:reportLimit]
	}
	for _, item := range recent {
		if err = ctx.Err(); err != nil {
			return v, err
		}
		service.attentionStudy(ctx, state, item.id, &v)
	}
	return v, ctx.Err()
}

// attentionMandate 分别呈现委托状态与宿主锁。当前结论不能沿用到错过检查之后。
func (service Service) attentionMandate(ctx context.Context, state, id string, v *AttentionView) {
	m, err := service.RunMandate(ctx, MandateCommand{StateDir: state, ID: id, Action: "status"})
	if err != nil {
		v.Issues = append(v.Issues, AttentionItem{ID: id, Title: "委托无法读取", Detail: "请核对原始记录", Status: "unavailable"})
		return
	}
	if m.Phase == "revoked" {
		return
	}
	host, err := service.HostStatus(ctx, state, id)
	if err != nil {
		host.State = "unavailable"
	}
	label := map[string]string{"leased": "宿主持锁", "not_started": "未启动后台", "interrupted": "后台中断", "failed": "后台失败", "finished": "后台已结束", "control_changed": "后台已停止", "unavailable": "宿主状态未知"}[host.State]
	detail := fmt.Sprintf("%s · 已查 %d/%d 次", label, len(m.History), m.Spec.Checks)
	status := m.Phase
	if status == "waiting" {
		detail += " · 下次 " + m.Next.Local().Format("01/02 15:04")
		status = m.Assessment
	}
	if err != nil || host.State == "failed" || host.State == "interrupted" || m.Phase == "clock_regressed" {
		v.Issues = append(v.Issues, AttentionItem{ID: id, Title: m.Spec.Title, Detail: detail, Status: "check_host"})
		return
	}
	v.Mandates = append(v.Mandates, AttentionItem{ID: id, Title: m.Spec.Title, Detail: detail, Status: status})
}

// attentionStudy 只向用户展示仍与当前材料匹配的候选。未确认的动作仅提示核对。
func (service Service) attentionStudy(ctx context.Context, state, id string, v *AttentionView) {
	report, err := service.DiscoveryHistory(ctx, state, id)
	if err != nil {
		v.Issues = append(v.Issues, AttentionItem{ID: id, Title: "探索报告无法核验", Detail: "请检查原会话和回执", Status: "unavailable"})
		return
	}
	if report.Phase == "adopted" {
		return
	}
	if report.Phase != "awaiting_choice" {
		v.Issues = append(v.Issues, AttentionItem{ID: id, Title: "探索尚未确认", Detail: "核对原记录 · " + report.Phase, Status: "review"})
		return
	}
	current, err := service.PreviewDiscovery(state, report.Input.Trial)
	if err != nil || current.Digest != report.InputDigest {
		v.Issues = append(v.Issues, AttentionItem{ID: id, Title: "探索材料已变化或失效", Detail: "重新核对材料后再决定", Status: "stale"})
		return
	}
	for i, option := range report.Options {
		review := report.Reviews[i]
		v.Opportunities = append(v.Opportunities, AttentionItem{ID: id, Title: option.Title, Detail: fmt.Sprintf("方案 %d · %s · 待核实 %s", i+1, option.Experiment, review.Gap), Status: review.Verdict})
	}
}
