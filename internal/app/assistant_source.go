// [INPUT]: 用户指定的公开地址或带来源的导出流、材料类别和定位词。
// [OUTPUT]: 有界摘录及确认摘要。再次取材一致后才保存到探索角色。
// [POS]: 资料不发给模型。复用个人记录的期限、撤回和独占锁。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"errors"
	"io"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/capabilities/personal"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/runtime/tools"
)

// DiscoverySource 公开网络读取与本地导出输入互斥。导出内容不解析成文件路径。
type DiscoverySource struct {
	URL, Label, Kind, Match string
	Export                  io.Reader
}

// SourceExcerpt 仅含会写入记忆的单条材料与校验摘要。重复确认不延长有效期。
type SourceExcerpt struct {
	Entry    PersonalEntry `json:"entry"`
	Digest   string        `json:"digest"`
	RecordID string        `json:"record_id,omitempty"`
}

// ReadDiscoverySource 从首个匹配位置提取单行。确认绑定角色、类型、出处及实际保存的文字。
func (Service) ReadDiscoverySource(ctx context.Context, state string, s DiscoverySource, confirm string) (SourceExcerpt, error) {
	const excerptBytes = 512
	var result SourceExcerpt
	bad := errors.New("请选择 case、signal 或 counterexample，指定一个公开地址或带出处的导出流")
	switch s.Kind {
	case "case", "signal", "counterexample":
	default:
		return result, bad
	}
	var raw []byte
	var err error
	origin := s.URL
	switch {
	case s.URL != "" && s.Export == nil && s.Label == "":
		if len(s.URL) > excerptBytes || string(contract.Redact([]byte(s.URL))) != s.URL {
			return result, bad
		}
		raw, err = tools.PublicSource(ctx, s.URL)
	case s.URL == "" && s.Export != nil && strings.TrimSpace(s.Label) != "":
		origin = "导出 · " + s.Label
		raw, err = io.ReadAll(io.LimitReader(s.Export, tools.WebFetchMaxBytes+1))
	default:
		return result, bad
	}
	if err != nil {
		return result, err
	}
	if len(raw) > tools.WebFetchMaxBytes || !utf8.Valid(raw) {
		return result, errors.New("仅接收不超过 256 KiB 的 UTF-8 导出")
	}
	normalized := strings.Join(strings.Fields(string(raw)), " ")
	start := strings.Index(normalized, s.Match)
	if start < 0 || len(s.Match) > excerptBytes || normalized == "" {
		return result, errors.New("没有找到匹配摘录")
	}
	normalized = normalized[start:]
	if len(normalized) > excerptBytes {
		n := excerptBytes
		for !utf8.RuneStart(normalized[n]) {
			n--
		}
		normalized = strings.TrimSpace(normalized[:n])
	}
	if strings.IndexFunc(normalized+origin, func(r rune) bool { return unicode.IsControl(r) || unicode.In(r, unicode.Bidi_Control) }) >= 0 {
		return result, bad
	}
	entry := PersonalEntry{Kind: s.Kind, Source: origin, Text: normalized}
	if _, _, err = personal.Add(nil, contract.CapabilityMemory, entry, 0, time.Now()); err != nil {
		return result, err
	}
	agent, err := SelectAssistant("explorer", "")
	if err != nil {
		return result, err
	}
	result.Entry = entry
	result.Digest, err = canonicaljson.Fingerprint("explorer-source-v1-"+agent.Fingerprint(), entry)
	if err != nil || confirm == "" {
		return result, err
	}
	if confirm != result.Digest {
		return SourceExcerpt{}, errors.New("摘录、类别或出处变化，请重新核对")
	}
	scope := PersonalScope{StateDir: state, Agent: agent, Category: contract.CapabilityMemory}
	record, err := scope.update(func(rows []PersonalRecord) ([]PersonalRecord, PersonalRecord, error) {
		if err := ctx.Err(); err != nil {
			return nil, PersonalRecord{}, err
		}
		now := time.Now()
		for _, r := range rows {
			if r.Entry == entry && r.Expires != nil && now.Before(*r.Expires) {
				return rows, r, nil
			}
		}
		return personal.Add(rows, scope.Category, entry, 0, now)
	})
	result.RecordID = record.ID
	return result, err
}
