// [INPUT]: 用户选择的主 Run、压缩范围与可复核的精确关闭锚点。
// [OUTPUT]: 只读预览或排队事件标识；不报告未发生的压缩。
// [POS]: 单独的预览与提交入口，权限与并发校验仍由 App 执行。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Studio 历史压缩的窄桥。
// Author: fxbin
package desktop

import (
	"context"
	"strings"

	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/domain"
)

// ContextCompactRequest 表达互斥的前缀筛选、连续区间或明确确认的锚点。
type ContextCompactRequest struct {
	Workspace   string `json:"workspace"`
	StateDir    string `json:"state_dir,omitempty"`
	RunID       string `json:"run_id"`
	BeforeSeq   uint64 `json:"before_seq,omitempty"`
	KeepLast    *int   `json:"keep_last,omitempty"`
	ThroughSeq  uint64 `json:"through_seq,omitempty"`
	ThroughHash string `json:"through_hash,omitempty"`
	FirstSeq    uint64 `json:"first_seq,omitempty"`
	LastSeq     uint64 `json:"last_seq,omitempty"`
	FirstHash   string `json:"first_hash,omitempty"`
	LastHash    string `json:"last_hash,omitempty"`
}

// ContextCompactPreview 不混用前缀与区间范围。
type ContextCompactPreview struct {
	Prefix *app.ManualCompactionPreview `json:"prefix,omitempty"`
	Range  *app.CompactionRangeBoundary `json:"range,omitempty"`
}

// ContextCompactAck 只确认已排队的请求，不等同于已应用。
type ContextCompactAck struct {
	RequestSeq uint64 `json:"request_seq"`
}

// desktopCompactOptions 在桌面边界统一校验工作区、Run 和配置。
func desktopCompactOptions(request ContextCompactRequest) (app.ManualCompactionOptions, error) {
	workspace, err := absWorkspace(request.Workspace)
	if err != nil {
		return app.ManualCompactionOptions{}, err
	}
	if strings.TrimSpace(request.RunID) == "" {
		return app.ManualCompactionOptions{}, errInvalid("run_id is required")
	}
	cfg, err := loadConfiguration(workspace, request.StateDir)
	if err != nil {
		return app.ManualCompactionOptions{}, err
	}
	return app.ManualCompactionOptions{RunID: domain.RunID(request.RunID), Scope: app.SideSessionScope{
		Workspace: workspace, StateDir: resolveStateDir(request.StateDir), Config: cfg,
	}}, nil
}

// PreviewContextCompaction 仅读现有安全边界，不可提交或携带确认锚点。
func (service *Service) PreviewContextCompaction(ctx context.Context, request ContextCompactRequest) (ContextCompactPreview, error) {
	if request.ThroughSeq != 0 || request.ThroughHash != "" || request.FirstHash != "" || request.LastHash != "" {
		return ContextCompactPreview{}, errInvalid("compaction preview does not accept confirmed anchors")
	}
	options, err := desktopCompactOptions(request)
	if err != nil {
		return ContextCompactPreview{}, err
	}
	if request.FirstSeq != 0 || request.LastSeq != 0 {
		if request.BeforeSeq != 0 || request.KeepLast != nil {
			return ContextCompactPreview{}, errInvalid("choose either range or prefix preview")
		}
		view, err := service.api.service.PreviewManualCompactionRange(ctx, options, app.CompactionRangeSelection{
			FirstCloseSeq: request.FirstSeq, LastCloseSeq: request.LastSeq,
		})
		if err != nil {
			return ContextCompactPreview{}, err
		}
		return ContextCompactPreview{Range: &view}, nil
	}
	options.Selection = app.CompactionPrefixSelection{BeforeSeq: request.BeforeSeq, KeepLast: request.KeepLast}
	view, err := service.api.service.PreviewManualCompaction(ctx, options)
	if err != nil {
		return ContextCompactPreview{}, err
	}
	return ContextCompactPreview{Prefix: &view}, nil
}

// QueueContextCompaction 只接收明确确认的关闭锚点；不把预览参数当执行授权。
func (service *Service) QueueContextCompaction(ctx context.Context, request ContextCompactRequest) (ContextCompactAck, error) {
	if request.BeforeSeq != 0 || request.KeepLast != nil {
		return ContextCompactAck{}, errInvalid("prefix filters are preview only")
	}
	options, err := desktopCompactOptions(request)
	if err != nil {
		return ContextCompactAck{}, err
	}
	ranged := request.FirstSeq != 0 || request.LastSeq != 0 || request.FirstHash != "" || request.LastHash != ""
	if ranged {
		if request.ThroughSeq != 0 || request.ThroughHash != "" || request.FirstSeq == 0 || request.LastSeq == 0 || request.FirstHash == "" || request.LastHash == "" {
			return ContextCompactAck{}, errInvalid("range confirmation needs two close sequences and both anchor hashes")
		}
		seq, err := service.api.service.RequestManualCompactionRange(ctx, options, domain.ContextCompactionRange{
			First: domain.ContextRangeAnchor{CloseSeq: request.FirstSeq, EventHash: request.FirstHash},
			Last:  domain.ContextRangeAnchor{CloseSeq: request.LastSeq, EventHash: request.LastHash},
		})
		if err != nil {
			return ContextCompactAck{}, err
		}
		return ContextCompactAck{RequestSeq: seq}, nil
	}
	if request.ThroughSeq == 0 || request.ThroughHash == "" {
		return ContextCompactAck{}, errInvalid("prefix confirmation needs a close sequence and anchor hash")
	}
	options.ConfirmedAnchor = &domain.ContextCompactionAnchor{ThroughSeq: request.ThroughSeq, ThroughEventHash: request.ThroughHash}
	seq, err := service.api.service.RequestManualCompaction(ctx, options)
	if err != nil {
		return ContextCompactAck{}, err
	}
	return ContextCompactAck{RequestSeq: seq}, nil
}
