// [INPUT]: 工作区、主 Run 和用户明确固定的文本或撤销标识。
// [OUTPUT]: 已持久化的上下文 Pin 元数据；正文经有界制品存储。
// [POS]: App 绑定归属并以 Journal CAS 写入，不在请求中执行用户文字。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 上下文固定的 App 提交与撤销。
// Author: fxbin
package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
	"github.com/fxbin/cairn/internal/ports"
	"github.com/fxbin/cairn/internal/runtime/artifact"
)

const maxContextPinAppendAttempts = 4

// ContextPinOptions 指定同一工作区的主 Run；不允许跨会话自动继承。
type ContextPinOptions struct {
	Scope SideSessionScope
	RunID domain.RunID
}

// ListContextPins 只读回放选定 Run，展示活动 Pin 的身份和来源，不打开正文。
func (service Service) ListContextPins(ctx context.Context, options ContextPinOptions) ([]domain.ContextPinRecord, error) {
	if !validContextPinRun(options.RunID) {
		return nil, fmt.Errorf("%w: context pin requires a main run ID", ErrSessionContinuation)
	}
	_, hash, err := workspaceFor(options.Scope.Workspace, options.Scope.Config)
	if err != nil {
		return nil, err
	}
	journal, err := openReadOnlyJournalContext(ctx, options.Scope.StateDir, hash)
	if err != nil {
		return nil, err
	}
	defer journal.Close()
	events, err := journal.Load(ctx, options.RunID)
	if err != nil {
		return nil, err
	}
	projection, err := contextMainRun(events, options.Scope.StateDir, hash, options.RunID)
	if err != nil {
		return nil, err
	}
	return projection.ContextPins(), nil
}

// AddContextPin 提交用户提供的完整脱敏文本。相同 Run 中相同的活动文本不重复写入。
func (service Service) AddContextPin(ctx context.Context, options ContextPinOptions, text string) (domain.ContextPinRecord, error) {
	text = strings.TrimSpace(text)
	if !utf8.ValidString(text) || len(text) == 0 || len(text) > domain.MaxContextPinBytes {
		return domain.ContextPinRecord{}, fmt.Errorf("%w: context pin requires valid text of 1 to %d bytes", ErrSessionContinuation, domain.MaxContextPinBytes)
	}
	text = string(contract.Redact([]byte(text)))
	if len(text) == 0 || len(text) > domain.MaxContextPinBytes {
		return domain.ContextPinRecord{}, fmt.Errorf("%w: redacted context pin does not fit the size limit", ErrSessionContinuation)
	}
	id := contract.ProjectInstructionDigest([]byte(string(options.RunID) + "\x00" + text))
	return service.appendContextPin(ctx, options, id, text, domain.EventContextPinAdded)
}

// RemoveContextPin 撤销活动条目，不擦除历史或继续注入旧的固定正文。
func (service Service) RemoveContextPin(ctx context.Context, options ContextPinOptions, id string) error {
	if !strings.HasPrefix(id, "sha256:") || len(id) != len(contract.ProjectInstructionDigest(nil)) {
		return fmt.Errorf("%w: context pin removal requires a pin ID", ErrSessionContinuation)
	}
	_, err := service.appendContextPin(ctx, options, id, "", domain.EventContextPinRemoved)
	return err
}

// appendContextPin 在有界重试中重新校验最新链头和同一 Run。冲突不盲目重复写入。
func (service Service) appendContextPin(ctx context.Context, options ContextPinOptions, id, text string, kind domain.EventType) (domain.ContextPinRecord, error) {
	if !validContextPinRun(options.RunID) {
		return domain.ContextPinRecord{}, fmt.Errorf("%w: context pin requires a main run ID", ErrSessionContinuation)
	}
	_, hash, err := workspaceFor(options.Scope.Workspace, options.Scope.Config)
	if err != nil {
		return domain.ContextPinRecord{}, err
	}
	readJournal, err := openReadOnlyJournalContext(ctx, options.Scope.StateDir, hash)
	if err != nil {
		return domain.ContextPinRecord{}, err
	}
	events, err := readJournal.Load(ctx, options.RunID)
	readJournal.Close()
	if err != nil {
		return domain.ContextPinRecord{}, err
	}
	if _, err := contextMainRun(events, options.Scope.StateDir, hash, options.RunID); err != nil {
		return domain.ContextPinRecord{}, err
	}
	journal, err := openJournal(options.Scope.StateDir, hash)
	if err != nil {
		return domain.ContextPinRecord{}, err
	}
	defer journal.Close()
	payload := domain.ContextPinPayload{PinID: id}
	for attempt := 0; attempt < maxContextPinAppendAttempts; attempt++ {
		events, err := journal.Load(ctx, options.RunID)
		if err != nil {
			return domain.ContextPinRecord{}, err
		}
		projection, err := contextMainRun(events, options.Scope.StateDir, hash, options.RunID)
		if err != nil {
			return domain.ContextPinRecord{}, err
		}
		if !acceptsContextMerge(projection) || !supportsContextInvocation(events, contextPinInvocationPrefix) {
			return domain.ContextPinRecord{}, fmt.Errorf("%w: context pin requires an active main run", ErrSessionContinuation)
		}
		pins := projection.ContextPins()
		if kind == domain.EventContextPinAdded {
			for _, pin := range pins {
				if pin.PinID == id {
					return pin, nil
				}
			}
			if len(pins) >= domain.MaxContextPinsPerRun {
				return domain.ContextPinRecord{}, fmt.Errorf("%w: active context pin limit reached", ErrSessionContinuation)
			}
			if payload.ContentRef == nil {
				store := artifact.Store{Root: manifestArtifactRoot(options.Scope.StateDir, hash)}
				ref, err := store.Put([]byte(text), "text/plain")
				if err != nil {
					return domain.ContextPinRecord{}, err
				}
				payload.ContentRef = &domain.ContextPinRef{SHA256: ref.SHA256, MediaType: ref.MediaType, Bytes: ref.Bytes}
			}
		}
		draft := domain.EventDraft{RunID: options.RunID, WorkspaceHash: hash, Type: kind, Payload: contract.MustEncodeRedactedJSON(payload)}
		if err := projection.ValidateDraft(draft); err != nil {
			return domain.ContextPinRecord{}, fmt.Errorf("%w: %v", ErrSessionContinuation, err)
		}
		event, err := journal.Append(ctx, projection.LastSeq, draft)
		if errors.Is(err, ports.ErrJournalConflict) {
			continue
		}
		if err != nil {
			return domain.ContextPinRecord{}, err
		}
		if payload.ContentRef == nil {
			return domain.ContextPinRecord{}, nil
		}
		return domain.ContextPinRecord{PinID: id, ContentRef: *payload.ContentRef, SourceSeq: event.Seq}, nil
	}
	return domain.ContextPinRecord{}, ports.ErrJournalConflict
}

// validContextPinRun 排除空目标和工作区队列的保留身份。
func validContextPinRun(id domain.RunID) bool {
	return strings.TrimSpace(string(id)) != "" && id != domain.QueueRunID
}

// contextMainRun 绑定主上下文操作到已重放的确切 Run 与冻结普通预设。仅检查配置制品，以保留损坏 Pin 的撤销能力。
func contextMainRun(events []domain.Event, stateDir, hash string, id domain.RunID) (domain.RunProjection, error) {
	if len(events) == 0 {
		return domain.RunProjection{}, fmt.Errorf("%w: context target not found", ErrSessionContinuation)
	}
	projection, err := domain.Replay(events)
	if err != nil {
		return domain.RunProjection{}, fmt.Errorf("%w: replay context target: %w", ErrStateCorrupt, err)
	}
	workflow, err := runCreationMarksWorkflow(events[0])
	if err != nil {
		return domain.RunProjection{}, err
	}
	if projection.WorkspaceHash != hash || projection.SessionID == "" || projection.ParentRunID != "" || workflow {
		return domain.RunProjection{}, fmt.Errorf("%w: context target must be a main session run", ErrSessionContinuation)
	}
	if projection.ID != id {
		return domain.RunProjection{}, fmt.Errorf("%w: context run identity mismatch", ErrStateCorrupt)
	}
	frozen, err := readFrozenRunConfig(events, stateDir, hash)
	if err != nil {
		return domain.RunProjection{}, fmt.Errorf("%w: verify context configuration: %w", ErrStateCorrupt, err)
	}
	var configView contract.FrozenRunConfig
	if len(frozen) == 0 || json.Unmarshal(frozen, &configView) != nil || configView.Projection.Preset == config.PresetSideSession {
		return domain.RunProjection{}, fmt.Errorf("%w: context operations require an ordinary session with a supported frozen configuration", ErrSessionContinuation)
	}
	return projection, nil
}
