// [INPUT]: 用户限定的资料范围、检查窗口、次数、时钟与简报摘要。
// [OUTPUT]: 长期只读委托的状态转换、下一次检查和去重回执。
// [POS]: 不调用模型或执行任务。宿主在独占锁内加载、核验和保存。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package personal

import (
	"errors"
	"regexp"
	"slices"
	"time"

	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
)

const (
	MaxChecks   = 512
	maxWindow   = 90 * 24 * time.Hour
	minInterval = time.Second
	maxInterval = 30 * 24 * time.Hour
)

var mandateID = regexp.MustCompile("^mandate_[0-9]{1,20}_[A-Za-z0-9_-]{22}$")

// MandateSpec 限制可读取的来源和时间。目标只能绑定明确工作区中的单个任务。
type MandateSpec struct {
	Title         string                     `json:"title"`
	Sources       []contract.AgentCapability `json:"sources"`
	GoalID        string                     `json:"goal_id,omitempty"`
	WorkspaceHash string                     `json:"workspace_hash,omitempty"`
	Every         time.Duration              `json:"interval_ns"`
	Until         time.Time                  `json:"until"`
	Checks        int                        `json:"checks"`
}

// Check 只保存观察锚点，不复制已删除的个人正文。
type Check struct {
	At      time.Time `json:"at"`
	Status  string    `json:"status"`
	Digest  string    `json:"digest"`
	Count   int       `json:"count"`
	Changed bool      `json:"changed"`
}

// Mandate 是一项只读职责，所有修改推进修订。暂停不补跑，撤销为终态。
type Mandate struct {
	ID          string      `json:"id"`
	Revision    uint64      `json:"revision"`
	Spec        MandateSpec `json:"spec"`
	AgentDigest string      `json:"agent_digest"`
	State       string      `json:"state"`
	Created     time.Time   `json:"created_at"`
	Updated     time.Time   `json:"updated_at"`
	Next        time.Time   `json:"next_at"`
	History     []Check     `json:"checks_performed"`
}

// ValidMandateID 阻止调用方把外部路径当作委托编号。
func ValidMandateID(id string) bool { return mandateID.MatchString(id) }

// NewMandate 首次检查立即到期。限额按实际检查扣减，包括无法核对的检查。
func NewMandate(spec MandateSpec, agent string, now time.Time) (Mandate, error) {
	spec.Sources = slices.Clone(spec.Sources)
	slices.Sort(spec.Sources)
	spec.Until = spec.Until.UTC()
	m := Mandate{ID: domain.NewID("mandate"), Revision: 1, Spec: spec, AgentDigest: agent, State: "active", Created: now.UTC(), Updated: now.UTC(), Next: now.UTC(), History: []Check{}}
	return m, m.Validate()
}

// Validate 阻止未知权限、预算越界、逆序记录或身份损坏进入执行。
func (m Mandate) Validate() error {
	s := m.Spec
	invalid := errors.New("invalid personal mandate")
	if !ValidMandateID(m.ID) || !contract.ValidEvidenceDigest(m.AgentDigest) || m.Created.IsZero() || m.Updated.Before(m.Created) || m.Next.Before(m.Created) || m.Revision <= uint64(len(m.History)) {
		return invalid
	}
	if m.State != "active" && m.State != "paused" && m.State != "revoked" {
		return invalid
	}
	if !cleanText(s.Title, 256) || s.Title == "" || s.Checks < 1 || s.Checks > MaxChecks || len(m.History) > s.Checks || s.Every < minInterval || s.Every > maxInterval || !s.Until.After(m.Created) || s.Until.Sub(m.Created) > maxWindow {
		return invalid
	}
	if len(s.Sources) == 0 && s.GoalID == "" {
		return invalid
	}
	if s.GoalID == "" {
		if s.WorkspaceHash != "" {
			return invalid
		}
	} else if !contract.ValidEvidenceDigest(s.WorkspaceHash) || !cleanText(s.GoalID, 128) {
		return invalid
	}
	for i, c := range s.Sources {
		if c != contract.CapabilityCalendar && c != contract.CapabilityReminder && c != contract.CapabilityTodo {
			return invalid
		}
		if i > 0 && s.Sources[i-1] >= c {
			return invalid
		}
	}
	prev := m.Created
	last := ""
	for _, h := range m.History {
		if h.At.Before(prev) || h.At.After(m.Updated) || !h.At.Before(s.Until) || !contract.ValidEvidenceDigest(h.Digest) || h.Changed != (last != h.Digest) || h.Count < 0 || h.Count > 3*MaxRecords {
			return invalid
		}
		if h.Status != Unknown && h.Status != Attention && h.Status != Clear {
			return invalid
		}
		last = h.Digest
		prev = h.At.Add(s.Every)
	}
	if m.Next.Before(prev) {
		return invalid
	}
	return nil
}

// Phase 用当前时钟重新计算有效状态。超过检查期限后不能沿用历史正常结论。
func (m Mandate) Phase(now time.Time) string {
	switch {
	case m.State == "revoked":
		return "revoked"
	case now.Before(m.Updated):
		return "clock_regressed"
	case !now.Before(m.Spec.Until):
		return "expired"
	case len(m.History) >= m.Spec.Checks:
		return "exhausted"
	case m.State == "paused":
		return "paused"
	case now.Before(m.Next):
		return "waiting"
	default:
		return "due"
	}
}

// Change 要求用户看过当前修订。恢复时保留原检查间隔和剩余额度。
func (m *Mandate) Change(action string, revision uint64, now time.Time) error {
	if m.Revision != revision || m.State == "revoked" || now.Before(m.Updated) {
		return errors.New("stale or revoked mandate")
	}
	phase := m.Phase(now)
	switch {
	case action == "revoke":
		m.State = "revoked"
	case action == "pause" && (phase == "due" || phase == "waiting"):
		m.State = "paused"
	case action == "resume" && phase == "paused":
		m.State = "active"
	default:
		return errors.New("mandate transition unavailable")
	}
	m.Updated = now.UTC()
	m.Revision++
	return m.Validate()
}

// Observe 每次只检查当前状态。错过多个周期也只记一条，不自动补发。
func (m *Mandate) Observe(b Brief) error {
	if m.Phase(b.At) != "due" {
		return errors.New("mandate is not due")
	}
	n := len(m.History)
	changed := n == 0 || m.History[n-1].Digest != b.Digest
	m.History = append(m.History, Check{At: b.At.UTC(), Status: b.Status, Digest: b.Digest, Count: len(b.Items), Changed: changed})
	m.Next = b.At.UTC().Add(m.Spec.Every)
	m.Updated = b.At.UTC()
	m.Revision++
	return m.Validate()
}
