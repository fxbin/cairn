// [INPUT]: 已登记草案、当前审阅锚点及用户指定的 UTC 截止时刻。
// [OUTPUT]: 一次性调度授权的审阅内容与稳定摘要，不发放授权。
// [POS]: App 只读预览，不连接调度器、工具执行或模型。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 预览只说明本次待确认内容，不能用于执行。
// Author: fxbin
package schedule

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

// AuthorizationTerms 固定本次提议的完整登记、唯一时隙和独占截止时刻。
type AuthorizationTerms struct {
	Registration workflow.ScheduleRegistration `json:"registration"`
	Slot         time.Time                     `json:"slot"`
	ExpiresAt    time.Time                     `json:"expires_at"`
	TriggerLimit int                           `json:"trigger_limit"`
}

// AuthorizationPreview 是供审阅的摘要，不是执行凭证。
type AuthorizationPreview struct {
	Mode           string             `json:"mode"`
	Terms          AuthorizationTerms `json:"terms"`
	ProposalDigest string             `json:"proposal_digest"`
	Authorized     bool               `json:"authorized"`
	Enabled        bool               `json:"enabled"`
}

// PreviewAuthorization 规范化时间并给审阅范围生成版本化摘要。
func PreviewAuthorization(registration workflow.ScheduleRegistration, expiresAt, now time.Time) (AuthorizationPreview, error) {
	slot := registration.FirstAt.UTC()
	expiresAt = expiresAt.UTC()
	if !slot.After(now) {
		return AuthorizationPreview{}, errors.New("registered first slot is no longer in the future")
	}
	if !expiresAt.After(slot) || expiresAt.After(slot.Add(registration.Interval)) {
		return AuthorizationPreview{}, errors.New("expiry must be after the first slot and no later than the next slot")
	}
	terms := AuthorizationTerms{
		Registration: registration, Slot: slot, ExpiresAt: expiresAt, TriggerLimit: 1,
	}
	body, err := json.Marshal(terms)
	if err != nil {
		return AuthorizationPreview{}, err
	}
	digest := sha256.Sum256(append([]byte("cairn-schedule-one-shot-preview-v1\x00"), body...))
	return AuthorizationPreview{
		Mode: "preview_only", Terms: terms, ProposalDigest: fmt.Sprintf("sha256:%x", digest),
		Authorized: false, Enabled: false,
	}, nil
}
