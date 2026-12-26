// [INPUT]: 用户录入的意愿、案例、信号、反例和日程。
// [OUTPUT]: 可撤回的个人记忆以及本地日历、待办和提醒视图。
// [POS]: 纯数据规则。持久化与授权由宿主负责。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Package personal 提供个人资料与只读日程能力。
// Author: fxbin
package personal

import (
	"errors"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
)

const (
	DefaultTTL     = 30 * 24 * time.Hour
	maxTTL         = 90 * 24 * time.Hour
	maxTextBytes   = 1024
	maxSourceBytes = 512
	MaxRecords     = 256
)

var recordID = regexp.MustCompile("^item_[0-9]{1,20}_[A-Za-z0-9_-]{22}$")

// Entry 仅接受用户输入。模型不能创建、完成或撤销记录。
type Entry struct {
	Text   string     `json:"text"`
	Kind   string     `json:"kind,omitempty"`
	Source string     `json:"source,omitempty"`
	At     *time.Time `json:"at,omitempty"`
	Until  *time.Time `json:"until,omitempty"`
}

// Record 是一条本地资料。到期记忆不再召回，已关闭事项不进入日程。
type Record struct {
	ID       string                   `json:"id"`
	Category contract.AgentCapability `json:"category"`
	Entry
	Created time.Time  `json:"created_at"`
	Expires *time.Time `json:"expires_at,omitempty"`
	Closed  *time.Time `json:"closed_at,omitempty"`
}

// cleanText 不允许把已知凭据、控制字符或超长文本变成持久资料。
func cleanText(s string, limit int) bool {
	return len(s) <= limit && utf8.ValidString(s) && strings.TrimSpace(s) == s &&
		!strings.ContainsAny(s, "\x00\r\n") && string(contract.Redact([]byte(s))) == s
}

// Validate 约束互斥的记忆、事件与提醒字段。读写使用相同合同。
func (r Record) Validate() error {
	if !recordID.MatchString(r.ID) || r.Created.IsZero() || r.Text == "" || !cleanText(r.Text, maxTextBytes) || !cleanText(r.Source, maxSourceBytes) {
		return errors.New("个人记录无效，请使用不含凭据的单行文字")
	}
	if r.Category == contract.CapabilityMemory {
		if r.Closed != nil || r.At != nil || r.Until != nil || r.Expires == nil || !r.Expires.After(r.Created) || r.Expires.Sub(r.Created) > maxTTL {
			return errors.New("记忆的有效期必须大于零且不超过 90 天")
		}
		switch r.Kind {
		case "intent", "constraint", "preference", "background":
		case "case", "signal", "counterexample":
			if r.Source == "" {
				return errors.New("案例、信号和反例需要 --source 标明出处")
			}
		default:
			return errors.New("记忆类型应为 intent、constraint、preference、background、case、signal 或 counterexample")
		}
		return nil
	}
	if r.Expires != nil || r.Kind != "" || r.Source != "" || (r.Closed != nil && r.Closed.Before(r.Created)) || (r.At != nil && r.At.IsZero()) {
		return errors.New("invalid agenda fields")
	}
	switch r.Category {
	case contract.CapabilityCalendar:
		if r.At == nil || r.Until == nil || !r.Until.After(*r.At) {
			return errors.New("日历需要 --at 和晚于开始时间的 --until")
		}
	case contract.CapabilityReminder:
		if r.At == nil || r.Until != nil {
			return errors.New("提醒需要 --at")
		}
	case contract.CapabilityTodo:
		if r.Until != nil {
			return errors.New("待办只接受可选截止时间 --at")
		}
	default:
		return errors.New("unknown personal category")
	}
	return nil
}

// Add 按用户选择的类别创建条目。下次新增时清理同类过期记忆。
func Add(records []Record, c contract.AgentCapability, entry Entry, ttl time.Duration, now time.Time) ([]Record, Record, error) {
	r := Record{ID: domain.NewID("item"), Category: c, Entry: entry, Created: now.UTC()}
	if c == contract.CapabilityMemory {
		if ttl == 0 {
			ttl = DefaultTTL
		}
		expiry := r.Created.Add(ttl)
		r.Expires = &expiry
	} else if ttl != 0 {
		return nil, Record{}, errors.New("only memory accepts TTL")
	}
	if err := r.Validate(); err != nil {
		return nil, Record{}, err
	}
	out := make([]Record, 0, len(records)+1)
	for _, old := range records {
		if old.Expires != nil && !old.Expires.After(now) {
			continue
		}
		out = append(out, old)
	}
	if len(out) >= MaxRecords {
		return nil, Record{}, errors.New("个人记录已达上限，请先移除旧记录")
	}
	return append(out, r), r, nil
}

// Close 按精确 ID 完成待办、取消事件或确认提醒。删除操作不返回原文。
func Close(records []Record, id string, remove bool, now time.Time) ([]Record, Record, error) {
	for i, r := range records {
		if r.ID != id {
			continue
		}
		if remove {
			out := append([]Record{}, records[:i]...)
			return append(out, records[i+1:]...), Record{ID: id, Category: r.Category}, nil
		}
		if r.Category == contract.CapabilityMemory || r.Closed != nil {
			return nil, Record{}, errors.New("该条目不能再次完成")
		}
		closed := now.UTC()
		r.Closed = &closed
		if err := r.Validate(); err != nil {
			return nil, Record{}, err
		}
		out := append([]Record{}, records...)
		out[i] = r
		return out, r, nil
	}
	return nil, Record{}, errors.New("未找到指定记录")
}

// Visible 将进行中的日程与今日待办按时间排序。到期提醒持续展示到用户确认。
func Visible(records []Record, now time.Time, today bool) []Record {
	y, m, d := now.Date()
	start := time.Date(y, m, d, 0, 0, 0, 0, now.Location())
	end := start.AddDate(0, 0, 1)
	out := make([]Record, 0, len(records))
	for _, r := range records {
		if r.Closed != nil || r.Expires != nil && !now.Before(*r.Expires) {
			continue
		}
		if today {
			switch r.Category {
			case contract.CapabilityMemory:
				continue
			case contract.CapabilityCalendar:
				if !r.At.Before(end) || !r.Until.After(now) {
					continue
				}
			case contract.CapabilityReminder:
				if r.At.After(now) {
					continue
				}
			case contract.CapabilityTodo:
				if r.At != nil && !r.At.Before(end) {
					continue
				}
			}
		}
		out = append(out, r)
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.At == nil && b.At == nil {
			return a.Created.After(b.Created)
		}
		return a.At != nil && (b.At == nil || a.At.Before(*b.At))
	})
	return out
}

// SelectMemories 按工作台给定的优先级与数量上限选择已核验记忆。
func SelectMemories(kinds []string, rows []Record, limit int) []Record {
	var out []Record
	for _, kind := range kinds {
		for _, r := range rows {
			if len(out) >= limit {
				return out
			}
			if r.Kind == kind && r.Category == contract.CapabilityMemory {
				out = append(out, r)
			}
		}
	}
	return out
}
