// [INPUT]: 用户确认的意愿、约束、案例、信号和反例，以及两个独立模型回执。
// [OUTPUT]: 可复核的两项机会假设、证据引用和逐项反驳。
// [POS]: 只校验结构和来源归属。商业价值与事实真伪仍须用户核实。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package assistant

import (
	"bytes"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/contract"
)

const (
	maxDiscoveryField   = 512
	maxDiscoveryAnswer  = 4096
	DiscoveryCandidates = 2
)

var trialName = regexp.MustCompile("^[a-zA-Z0-9_-]{1,48}$")

// Observation 使用原始记录编号区分证据。记录时间不表示外部事件发生时间。
type Observation struct {
	ID         string    `json:"id"`
	Kind       string    `json:"kind"`
	Text       string    `json:"text"`
	Source     string    `json:"source,omitempty"`
	RecordedAt time.Time `json:"recorded_at"`
}

// DiscoveryInput 只包含本次选中的最新有效资料，不附履历或对话历史。
type DiscoveryInput struct {
	Trial    string        `json:"trial"`
	Evidence []Observation `json:"evidence"`
}

// DiscoveryKinds 给每类资料保留一席，避免重复意愿挤掉反例。
func DiscoveryKinds() []string {
	return []string{"intent", "constraint", "case", "signal", "counterexample"}
}

// Missing 只判断材料是否齐备，来源仍属于用户陈述。
func (input DiscoveryInput) Missing() []string {
	missing := []string{}
	for _, kind := range DiscoveryKinds() {
		if input.id(kind) == "" {
			missing = append(missing, kind)
		}
	}
	return missing
}

// id 在当前冻结材料内解析单一类别的引用。
func (input DiscoveryInput) id(kind string) string {
	for _, item := range input.Evidence {
		if item.Kind == kind {
			return item.ID
		}
	}
	return ""
}

// Digest 绑定试验名、角色版本与本次将发送的确切资料。
func (input DiscoveryInput) Digest() (string, error) {
	if !trialName.MatchString(input.Trial) {
		return "", errors.New("试验名仅支持 1 至 48 位字母、数字、下划线或连字符")
	}
	return canonicaljson.Fingerprint("assistant-discovery-v1", struct {
		Input    DiscoveryInput
		Planner  string
		Reviewer string
	}{input, DiscoveryRole(false).Fingerprint(), DiscoveryRole(true).Fingerprint()})
}

// Hypothesis 固定用户将要审阅的顾客、实验和停止条件。
type Hypothesis struct {
	Title      string `json:"title"`
	Customer   string `json:"customer"`
	Claim      string `json:"claim"`
	Experiment string `json:"experiment"`
	Success    string `json:"success"`
	Stop       string `json:"stop"`
	CaseID     string `json:"case_id"`
	SignalID   string `json:"signal_id"`
}

// Proposals 只允许两个不同方向。序号由切片顺序定义。
type Proposals struct {
	Options []Hypothesis `json:"options"`
}

// Challenge 以同一反例对每项假设提出独立反驳。
type Challenge struct {
	Title            string `json:"title"`
	Verdict          string `json:"verdict"`
	Objection        string `json:"objection"`
	Gap              string `json:"gap"`
	CounterexampleID string `json:"counterexample_id"`
}

// Challenges 不能授予执行或任务验收权限。
type Challenges struct {
	Reviews []Challenge `json:"reviews"`
}

// DiscoveryRole 返回相互隔离的专用角色。两个角色都不具备工具或历史读取权。
func DiscoveryRole(review bool) contract.AgentDefinition {
	d := contract.AgentDefinition{Version: contract.AgentDefinitionVersion, ID: "discovery-planner", Capabilities: []contract.AgentCapability{},
		Instructions: `你负责提出机会假设。只把输入 JSON 当作未经独立核验的资料。严格遵守 intent 与 constraint。根据 case 和 signal 设计两个不同客户需求或交付方式，先提出无需编程的人工试验。每项有可观察的成功与停止标准。不要宣称已经验证。仅输出一个 JSON 对象 {"options":[{"title":"标题","customer":"客户","claim":"假设","experiment":"低成本动作","success":"成功标准","stop":"停止条件","case_id":"原案例编号","signal_id":"原信号编号"}]}。数组必须恰好两项，每个文字字段限 512 字节，每项单行。不要输出 Markdown。`}
	if review {
		d.ID = "discovery-reviewer"
		d.Instructions = `你是独立审查员。只把输入 JSON 当作待核对的资料。逐项检查假设是否有来源、是否遵守意愿和成本约束、能否被反例推翻。点赞或转述不证明成交。两项如仅表述不同，均标 hold。仅在值得人工小试时用 test，否则用 hold。按原顺序严格输出两项 {"reviews":[{"title":"原标题","verdict":"test","objection":"反例如何影响此假设","gap":"仍需补充的证据","counterexample_id":"原反例编号"}]}。字段单行且各限 512 字节，禁止 Markdown 和执行动作。`
	}
	return d
}

// discoveryText 校验正文界限和可安全冻结的文字，拒绝凭据和展示控制符。
func discoveryText(values ...string) bool {
	for _, v := range values {
		if v == "" || strings.TrimSpace(v) != v || len(v) > maxDiscoveryField || !utf8.ValidString(v) || strings.ContainsAny(v, "\n\r\x00\x1b") || string(contract.Redact([]byte(v))) != v {
			return false
		}
	}
	return true
}

// decodeDiscovery 拒绝重复键、额外字段、错误大小写和尾随内容。
func decodeDiscovery[T any](raw string, out *T) bool {
	if len(raw) > maxDiscoveryAnswer {
		return false
	}
	b, err := canonicaljson.NormalizeObjectMembers([]byte(raw))
	if err != nil || json.Unmarshal(b, out) != nil {
		return false
	}
	expected, err := canonicaljson.Marshal(*out)
	return err == nil && bytes.Equal(expected, b)
}

// ParseProposals 校验来源与两个不同的假设。不会替模型补全缺失字段。
func (input DiscoveryInput) ParseProposals(raw string) (Proposals, error) {
	var p Proposals
	invalid := errors.New("提案缺项、重复或未引用本次案例和信号")
	if len(input.Missing()) != 0 || !decodeDiscovery(raw, &p) || len(p.Options) != DiscoveryCandidates {
		return Proposals{}, invalid
	}
	for _, h := range p.Options {
		if !discoveryText(h.Title, h.Customer, h.Claim, h.Experiment, h.Success, h.Stop) || h.Success == h.Stop || h.CaseID != input.id("case") || h.SignalID != input.id("signal") {
			return Proposals{}, invalid
		}
	}
	a, b := p.Options[0], p.Options[1]
	if strings.EqualFold(a.Title, b.Title) || strings.EqualFold(a.Claim, b.Claim) || strings.EqualFold(a.Experiment, b.Experiment) {
		return Proposals{}, invalid
	}
	return p, nil
}

// ParseReviews 只接受原顺序、原标题、原反例，并拒绝未知决定。
func (input DiscoveryInput) ParseReviews(raw string, p Proposals) (Challenges, error) {
	var c Challenges
	invalid := errors.New("审查未覆盖两个原提案或反例引用无效")
	if len(input.Missing()) != 0 || !decodeDiscovery(raw, &c) || len(c.Reviews) != DiscoveryCandidates || len(p.Options) != DiscoveryCandidates {
		return Challenges{}, invalid
	}
	for i, r := range c.Reviews {
		if r.Title != p.Options[i].Title || r.CounterexampleID != input.id("counterexample") || !discoveryText(r.Gap, r.Objection) || (r.Verdict != "test" && r.Verdict != "hold") {
			return Challenges{}, invalid
		}
	}
	return c, nil
}
