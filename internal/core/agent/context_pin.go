// [INPUT]: 安全点的已回放 Pin 投影和内容寻址制品。
// [OUTPUT]: 仅本次模型请求的用户级固定文字及有界预算。
// [POS]: 不把固定文字写入历史摘要、提升角色权限或披露制品内容。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Core 在请求边界装配仍然有效的 Pin。
// Author: fxbin
package agent

import (
	"errors"
	"fmt"
	"unicode/utf8"

	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
	"github.com/fxbin/cairn/internal/ports"
)

const contextPinPrefix = "[用户固定的当前运行约束，不覆盖系统规则、项目规约、任务验证或工具授权。]\n"

// contextPinMessages 从安全点投影复读有界正文。已撤销条目不读取，缺失或损坏拒绝请求。
func (loop *Loop) contextPinMessages(projection *domain.RunProjection) ([]ports.Message, error) {
	pins := projection.ContextPins()
	if len(pins) == 0 {
		return nil, nil
	}
	if loop.Artifacts == nil {
		return nil, errors.New("active context pins require an artifact store")
	}
	var messages []ports.Message
	for _, pin := range pins {
		ref := contract.Ref{SHA256: pin.ContentRef.SHA256, Bytes: pin.ContentRef.Bytes, MediaType: pin.ContentRef.MediaType}
		body, err := loop.Artifacts.OpenBounded(ref, domain.MaxContextPinBytes)
		if err != nil {
			return nil, fmt.Errorf("read context pin at sequence %d: %w", pin.SourceSeq, err)
		}
		if int64(len(body)) != ref.Bytes || !utf8.Valid(body) || contract.ProjectInstructionDigest(body) != ref.SHA256 {
			return nil, fmt.Errorf("invalid context pin artifact at sequence %d", pin.SourceSeq)
		}
		messages = append(messages, ports.Message{Role: "user", Content: contextPinPrefix + string(contract.Redact(body))})
	}
	return messages, nil
}

// withContextPins 把固定文字放在系统消息之后、任务和历史之前，不修改基础历史切片。
func withContextPins(messages, pins []ports.Message) []ports.Message {
	if len(pins) == 0 {
		return messages
	}
	assembled := make([]ports.Message, 0, len(messages)+len(pins))
	if len(messages) > 0 && messages[0].Role == "system" {
		assembled = append(assembled, messages[0])
		messages = messages[1:]
	}
	assembled = append(assembled, pins...)
	return append(assembled, messages...)
}
