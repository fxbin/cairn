// [INPUT]: 已解析的助手角色、用户操作及受限本地状态根。
// [OUTPUT]: 按角色定义和资料类别隔离的有界读写，包含完整性校验。
// [POS]: 复用私有原子文件。独立于编码记忆与运行日志。模型端口不能取得写入函数。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/capabilities/personal"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/contract"
)

const (
	personalFormat    = 1
	personalFileLimit = 2 << 20
)

// PersonalRecord 是用户明确写入的独立资料，不能代表任务结果。
type PersonalRecord = personal.Record

// PersonalEntry 不包含授权、系统指令或任意文件位置。
type PersonalEntry = personal.Entry

// PersonalScope 将用户命令固定在一个角色的一个已声明类别。
type PersonalScope struct {
	StateDir string
	Agent    contract.AgentDefinition
	Category contract.AgentCapability
}

// personalFile 以完整角色摘要和类别分区。相同 ID 的不同定义不共享数据。
type personalFile struct {
	Version  int                      `json:"version"`
	Agent    string                   `json:"agent"`
	Category contract.AgentCapability `json:"category"`
	Records  []personal.Record        `json:"records"`
	Digest   string                   `json:"digest,omitempty"`
}

// fingerprint 覆盖身份和全部记录。损坏文件不能被当成空资料覆盖。
func (f personalFile) fingerprint() (string, error) {
	f.Digest = ""
	return canonicaljson.Fingerprint("cairn-personal-file-v1", f)
}

// locate 将用户输入限制在已验证的固定类别和十六进制文件名内。
func (s PersonalScope) locate() (string, personalFile, error) {
	d, err := config.ResolveAssistantDefinition(s.Agent)
	if err != nil {
		return "", personalFile{}, err
	}
	if err = config.ValidateAssistantAccess(d, []contract.AgentCapability{s.Category}); err != nil {
		return "", personalFile{}, err
	}
	root, err := assistantRoot(s.StateDir)
	if err != nil {
		return "", personalFile{}, err
	}
	return root, personalFile{Version: personalFormat, Agent: d.Fingerprint(), Category: s.Category, Records: []personal.Record{}}, nil
}

// name 仅根据已校验身份定位资料。
func (f personalFile) name() string {
	return "personal-" + strings.TrimPrefix(f.Agent, "sha256:") + "-" + string(f.Category) + ".json"
}

// read 校验单份规范编码、私有权限和每条记录。只读路径不创建文件。
func (f *personalFile) read(root *os.Root) error {
	raw, err := readAssistantData(root, f.name())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var saved personalFile
	if len(raw) > personalFileLimit || json.Unmarshal(raw, &saved) != nil || saved.Version != personalFormat || saved.Agent != f.Agent || saved.Category != f.Category || len(saved.Records) > personal.MaxRecords || saved.Records == nil {
		return ErrStateCorrupt
	}
	digest, err := saved.fingerprint()
	encoded, encodeErr := json.Marshal(saved)
	if err != nil || encodeErr != nil || saved.Digest != digest || !bytes.Equal(raw, encoded) {
		return ErrStateCorrupt
	}
	seen := make(map[string]bool)
	for _, r := range saved.Records {
		if r.Category != f.Category || seen[r.ID] || r.Validate() != nil {
			return ErrStateCorrupt
		}
		seen[r.ID] = true
	}
	*f = saved
	return nil
}

// write 在同一私有目录创建临时文件，同步并原子替换目标。
func (f personalFile) write(root *os.Root) error {
	digest, err := f.fingerprint()
	if err != nil {
		return err
	}
	f.Digest = digest
	data, err := json.Marshal(f)
	if err != nil || len(data) > personalFileLimit {
		return errors.New("个人资料超过存储上限")
	}
	return writeAssistantData(root, f.name(), data)
}

// All 仅供用户显式检查和删除。已关闭或过期的记录不得直接交给模型。
func (s PersonalScope) All() ([]PersonalRecord, error) {
	dir, f, err := s.locate()
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dir)
	if errors.Is(err, os.ErrNotExist) {
		return []PersonalRecord{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if err = f.read(root); err != nil {
		return nil, err
	}
	return f.Records, nil
}

// listAt 始终先过滤关闭和过期的记录。
func (s PersonalScope) listAt(now time.Time, today bool) ([]PersonalRecord, error) {
	records, err := s.All()
	if err != nil {
		return nil, err
	}
	return personal.Visible(records, now, today), nil
}

// List 返回可见记录。today 只选到期提醒、今日未结束事件和待办。
func (s PersonalScope) List(today bool) ([]PersonalRecord, error) { return s.listAt(time.Now(), today) }

// Add 按明确的用户请求记录个人资料。模型没有此端口。
func (s PersonalScope) Add(e PersonalEntry, ttl time.Duration) (PersonalRecord, error) {
	return s.update(func(rows []PersonalRecord) ([]PersonalRecord, PersonalRecord, error) {
		return personal.Add(rows, s.Category, e, ttl, time.Now())
	})
}

// Close 按 ID 收尾或移除记录。已冻结的运行事实保持不变。
func (s PersonalScope) Close(id string, remove bool) (PersonalRecord, error) {
	return s.update(func(rows []PersonalRecord) ([]PersonalRecord, PersonalRecord, error) {
		return personal.Close(rows, id, remove, time.Now())
	})
}

// update 在独占锁内重新核验文件并提交一次修改。
func (s PersonalScope) update(change func([]PersonalRecord) ([]PersonalRecord, PersonalRecord, error)) (out PersonalRecord, err error) {
	_, f, err := s.locate()
	if err != nil {
		return out, err
	}
	err = withAssistantState(s.StateDir, f.name(), true, func(root *os.Root) error {
		if readErr := f.read(root); readErr != nil {
			return readErr
		}
		var changeErr error
		f.Records, out, changeErr = change(f.Records)
		if changeErr != nil {
			return changeErr
		}
		return f.write(root)
	})
	if err != nil {
		return PersonalRecord{}, err
	}
	return out, nil
}

// PersonalToday 汇总本地已声明的个人日程，记录按一个共同的本地时间点筛选。
func PersonalToday(state string, d contract.AgentDefinition) ([]PersonalRecord, error) {
	now := time.Now()
	var all []PersonalRecord
	enabled := false
	for _, c := range []contract.AgentCapability{contract.CapabilityReminder, contract.CapabilityCalendar, contract.CapabilityTodo} {
		if !d.Has(c) {
			continue
		}
		enabled = true
		rows, err := (PersonalScope{StateDir: state, Agent: d, Category: c}).listAt(now, true)
		if err != nil {
			return nil, err
		}
		all = append(all, rows...)
	}
	if !enabled {
		return nil, errors.New("该角色没有本地日程能力")
	}
	return personal.Visible(all, now, true), nil
}
