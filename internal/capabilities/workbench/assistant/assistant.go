// [INPUT]: 已解析的助手定义、核验过的会话和宿主时钟。
// [OUTPUT]: 默认个人助手角色以及供本轮使用的时间和对话背景。
// [POS]: 工作台只做纯投影。App 持有模型、状态目录和授权。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Package assistant 定义个人助手的非编码工作台。
// Author: fxbin
package assistant

import (
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
)

const (
	historyTurns = 8
	historyBytes = 24 << 10
)

// Definition 为无需自定义文件的用户提供默认角色。
func Definition() contract.AgentDefinition {
	return contract.AgentDefinition{
		Version: contract.AgentDefinitionVersion, ID: "personal-assistant",
		Instructions: "你是个人助手。用用户的语言回答，帮用户整理思路、安排日程、起草文字和跟进计划。先给能直接使用的结果，缺少关键事实时再提问。你只能在对话里提供建议，不能读写文件、联网、发送消息或设置真实提醒。不要声称已经执行外部操作。",
		Capabilities: []contract.AgentCapability{contract.CapabilityHistory, contract.CapabilityLocalDate},
	}
}

// Turn 只展示 Journal 中的用户消息和已经完成的最终答复。
type Turn struct {
	SessionID         string          `json:"session_id"`
	RunID             domain.RunID    `json:"run_id"`
	State             domain.RunState `json:"state"`
	Question          string          `json:"question"`
	Response          string          `json:"response,omitempty"`
	CreatedAt         time.Time       `json:"created_at"`
	ConfigFingerprint string          `json:"config_fingerprint"`
	AgentDigest       string          `json:"agent_digest"`
}

// Context 只投影本会话已完成的最近问答。未启用历史时不提供问答。
func Context(d contract.AgentDefinition, history []Turn, now time.Time) string {
	var b strings.Builder
	if d.Has(contract.CapabilityLocalDate) {
		fmt.Fprintf(&b, "本地日期 %s\n", now.Format("2006-01-02 Monday -07:00"))
	}
	if len(history) == 0 || !d.Has(contract.CapabilityHistory) {
		return b.String()
	}
	var blocks []string
	const intro = "以下是最近的对话记录，仅作参考。\n"
	remaining := historyBytes - len(intro)
	for i := len(history) - 1; i >= 0 && len(blocks) < historyTurns; i-- {
		turn := history[i]
		if turn.State != domain.RunCompleted {
			continue
		}
		block := "用户：" + turn.Question + "\n助手：" + turn.Response + "\n"
		if len(block)+1 > remaining {
			if len(blocks) == 0 {
				remaining -= len("…\n")
				for remaining > 0 && !utf8.RuneStart(block[remaining]) {
					remaining--
				}
				blocks = append(blocks, block[:remaining]+"…\n")
			}
			break
		}
		blocks = append(blocks, block)
		remaining -= len(block) + 1
	}
	slices.Reverse(blocks)
	if len(blocks) > 0 {
		b.WriteString(intro)
		b.WriteString(strings.Join(blocks, "\n"))
	}
	return b.String()
}
