// [INPUT]: 已冻结的任务配方身份、工作区和有限时间窗口。
// [OUTPUT]: 只读的精确时隙及独立领取键，不授予或启动执行。
// [POS]: 不读取时钟或持久状态；由 App 提供已核验的观察时间。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package workflow

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math"
	"time"
)

const (
	// recurringMaxSlots 限制单次授权的时隙上限。
	recurringMaxSlots = 8
	// recurringWindowLimit 限制一个连续计划的总时间跨度。
	recurringWindowLimit = 24 * time.Hour
	// recurringIntervalMin 避免生产配置形成高频循环；验证可注入虚拟时钟。
	recurringIntervalMin = time.Minute
)

// RecurringScheduleSpec 表达有限的周期草案；一次性首启授权不适用于本合同。
type RecurringScheduleSpec struct {
	ID                string        `json:"id"`
	Revision          uint64        `json:"revision"`
	WorkspaceHash     string        `json:"workspace_hash"`
	RecipeDigest      string        `json:"recipe_digest"`
	ConfigFingerprint string        `json:"config_fingerprint"`
	FirstAt           time.Time     `json:"first_at"`
	Interval          time.Duration `json:"interval"`
	Window            time.Duration `json:"window"`
	Count             int           `json:"count"`
}

// RecurringScheduleSlot 区分同一配方每次触发，并为后续持久去重留出独立键。
type RecurringScheduleSlot struct {
	Index     int       `json:"index"`
	At        time.Time `json:"at"`
	ExpiresAt time.Time `json:"expires_at"`
	ClaimKey  string    `json:"claim_key"`
}

// Validate 检查固定 UTC 时隙、有限次数和窗口不重叠；不核发授权。
func (spec RecurringScheduleSpec) Validate() error {
	if !validDefinitionID(spec.ID) || spec.Revision == 0 || spec.Revision > math.MaxInt64 ||
		!validDefinitionDigest(spec.WorkspaceHash) || !validDefinitionDigest(spec.RecipeDigest) || !validDefinitionDigest(spec.ConfigFingerprint) {
		return fmt.Errorf("%w: invalid recurring schedule anchors", ErrConflict)
	}
	if spec.FirstAt.IsZero() || spec.FirstAt.Location() != time.UTC || spec.FirstAt.Year() < 1 || spec.FirstAt.Year() > 9999 ||
		spec.Count < 2 || spec.Count > recurringMaxSlots || spec.Interval < recurringIntervalMin || spec.Interval > recurringWindowLimit || spec.Window <= 0 || spec.Window > spec.Interval {
		return fmt.Errorf("%w: invalid recurring time bounds", ErrConflict)
	}
	span := time.Duration(spec.Count-1)*spec.Interval + spec.Window
	if span > recurringWindowLimit || spec.FirstAt.Add(span).Year() > 9999 {
		return fmt.Errorf("%w: recurring window exceeds the allowed horizon", ErrConflict)
	}
	return nil
}

// Slots 纯计算可审阅计划；每个键绑定配方、修订、工作区与完整时间合同，不能作为授权摘要。
func (spec RecurringScheduleSpec) Slots() ([]RecurringScheduleSlot, error) {
	if err := spec.Validate(); err != nil {
		return nil, err
	}
	body, err := json.Marshal(spec)
	if err != nil {
		return nil, err
	}
	seed := sha256.Sum256(append([]byte("cairn-recurring-spec-v1\x00"), body...))
	slots := make([]RecurringScheduleSlot, spec.Count)
	for i := range slots {
		at := spec.FirstAt.Add(time.Duration(i) * spec.Interval)
		identity := sha256.Sum256([]byte(fmt.Sprintf("cairn-recurring-slot-v1\x00%x\x00%d\x00%s", seed, i+1, at.Format(time.RFC3339Nano))))
		slots[i] = RecurringScheduleSlot{Index: i + 1, At: at, ExpiresAt: at.Add(spec.Window), ClaimKey: fmt.Sprintf("sha256:%x", identity)}
	}
	return slots, nil
}

// RecurringSlotDecision 区分等待、当前时窗内和用尽，不表示允许运行。
type RecurringSlotDecision struct {
	Slot  *RecurringScheduleSlot `json:"slot,omitempty"`
	State string                 `json:"state"`
}

// NextSlot 返回观察时第一候选，不补过期项，也不复领已记录键。
func (spec RecurringScheduleSpec) NextSlot(at time.Time, claimed map[string]struct{}) (RecurringSlotDecision, error) {
	if at.IsZero() {
		return RecurringSlotDecision{}, fmt.Errorf("%w: explicit observation time required", ErrConflict)
	}
	slots, err := spec.Slots()
	if err != nil {
		return RecurringSlotDecision{}, err
	}
	for _, slot := range slots {
		if _, done := claimed[slot.ClaimKey]; done || !at.Before(slot.ExpiresAt) {
			continue
		}
		state := "within_window"
		if at.Before(slot.At) {
			state = "waiting"
		}
		return RecurringSlotDecision{Slot: &slot, State: state}, nil
	}
	return RecurringSlotDecision{State: "exhausted"}, nil
}
