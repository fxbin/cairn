// [INPUT]: 依赖只读 Run Journal、事件回放和脱敏合同。
// [OUTPUT]: 提供绑定安全点的活动会话快照预览。
// [POS]: 从同一提交前缀生成来源锚点和有界上下文。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 活动会话快照服务于用户发起的隔离讨论。
// Author: fxbin
package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/fxbin/cairn/internal/adapters/journal/sqlite"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
)

const (
	contextSnapshotVersion  = 1
	contextSnapshotMaxBytes = 8 * 1024
)

// ContextSnapshot 绑定同一工作区的安全点与脱敏文本。时间取自已提交的事件。
type ContextSnapshot struct {
	Version         int                      `json:"version"`
	ID              string                   `json:"id"`
	Source          domain.SessionForkSource `json:"source"`
	SourceSessionID string                   `json:"source_session_id"`
	ContextRef      contract.Ref             `json:"context_ref"`
	CreatedAt       time.Time                `json:"created_at"`
}

// ContextSnapshotView 返回只读投影。ContextRef 描述正文摘要，预览不写制品。
type ContextSnapshotView struct {
	Snapshot ContextSnapshot `json:"snapshot"`
	Context  string          `json:"context"`
}

// ContextSnapshotOptions 选择来源 Run，以及可选的精确历史边界。
type ContextSnapshotOptions struct {
	Workspace     string
	StateDir      string
	Config        config.Config
	RunID         domain.RunID
	LastSeq       uint64
	LastEventHash string
}

// PreviewContextSnapshot 在一个只读查询中读取已提交事件。显式边界可在来源推进后重读。
func (service Service) PreviewContextSnapshot(ctx context.Context, options ContextSnapshotOptions) (ContextSnapshotView, error) {
	if options.RunID == "" || options.RunID == domain.QueueRunID || (options.LastSeq == 0) != (options.LastEventHash == "") {
		return ContextSnapshotView{}, fmt.Errorf("%w: snapshot requires a run ID and a paired sequence and event hash", ErrSessionContinuation)
	}
	_, workspaceHash, err := workspaceFor(options.Workspace, options.Config)
	if err != nil {
		return ContextSnapshotView{}, err
	}
	journal, err := openReadOnlyJournalContext(ctx, options.StateDir, workspaceHash)
	if errors.Is(err, os.ErrNotExist) {
		return ContextSnapshotView{}, fmt.Errorf("%w: source run not found", ErrSessionContinuation)
	}
	if err != nil {
		if sqlite.IsStateCorruptError(err) {
			return ContextSnapshotView{}, fmt.Errorf("%w: open source journal: %w", ErrStateCorrupt, err)
		}
		return ContextSnapshotView{}, err
	}
	defer journal.Close()
	events, err := journal.Load(ctx, options.RunID)
	if err != nil {
		if ctx.Err() != nil {
			return ContextSnapshotView{}, ctx.Err()
		}
		return ContextSnapshotView{}, fmt.Errorf("%w: load snapshot source: %w", ErrStateCorrupt, err)
	}
	boundary := contextSnapshotBoundary(events, options.LastSeq)
	if boundary == 0 {
		return ContextSnapshotView{}, fmt.Errorf("%w: source run has no snapshot boundary at the requested sequence", ErrSessionContinuation)
	}
	prefix := events[:boundary]
	projection, err := domain.Replay(prefix)
	if err != nil {
		return ContextSnapshotView{}, fmt.Errorf("%w: replay snapshot source: %w", ErrStateCorrupt, err)
	}
	last := prefix[len(prefix)-1]
	eventHash := "sha256:" + last.EventHash
	if options.LastEventHash != "" && options.LastEventHash != eventHash {
		return ContextSnapshotView{}, fmt.Errorf("%w: snapshot source event hash mismatch", ErrSessionContinuation)
	}
	if projection.ID != options.RunID || projection.WorkspaceHash != workspaceHash || projection.SessionID == "" ||
		projection.State != domain.RunRunning || projection.CurrentTurn != nil ||
		projection.PendingApproval != nil || projection.PendingOperation != nil {
		return ContextSnapshotView{}, fmt.Errorf("%w: snapshot source is not a settled session boundary", ErrSessionContinuation)
	}
	workflowOwned, err := runCreationMarksWorkflow(prefix[0])
	if err != nil {
		return ContextSnapshotView{}, err
	}
	if projection.ParentRunID != "" || workflowOwned {
		return ContextSnapshotView{}, fmt.Errorf("%w: an internal run cannot source a context snapshot", ErrSessionContinuation)
	}
	if err := checkSessionRunMode(prefix, options.StateDir, workspaceHash, options.RunID, false); err != nil {
		return ContextSnapshotView{}, err
	}
	if err := ctx.Err(); err != nil {
		return ContextSnapshotView{}, err
	}
	return buildContextSnapshot(projection, last, eventHash)
}

// contextSnapshotBoundary 只接受已启动或正常关闭的轮次。挂起的验证不会进入快照。
func contextSnapshotBoundary(events []domain.Event, requested uint64) int {
	boundary := 0
	verifying := false
	for index, event := range events {
		if requested != 0 && event.Seq > requested {
			break
		}
		switch event.Type {
		case domain.EventVerificationStarted:
			verifying = true
		case domain.EventVerificationFinished:
			verifying = false
		case domain.EventTurnClosed:
			var closed domain.TurnClosedPayload
			if json.Unmarshal(event.Payload, &closed) != nil || (closed.Outcome != "continue" && closed.Outcome != "final") {
				continue
			}
			fallthrough
		case domain.EventRunStarted:
			if !verifying && (requested == 0 || event.Seq == requested) {
				boundary = index + 1
			}
		}
	}
	return boundary
}

// buildContextSnapshot 仅读取投影中的任务与验证事实。模型响应和操作详情留在来源日志。
func buildContextSnapshot(run domain.RunProjection, anchor domain.Event, eventHash string) (ContextSnapshotView, error) {
	status := "尚无验证结果"
	if run.LastVerificationSeq != 0 {
		if run.LastVerificationSeq <= run.LastMutationSeq {
			status = "最近一次验证早于工作区变更"
		} else if run.VerificationSucceeded {
			status = "最近一次验证通过"
		} else {
			status = "最近一次未取得验证通过结果"
		}
	}
	header := fmt.Sprintf("以下是旁路讨论的只读历史资料。\n来源 Run %s · Session %s · 事件 %d · %s\n验证状态 %s\n来源任务\n",
		run.ID, run.SessionID, anchor.Seq, eventHash, status)
	if len(header)+len("…") > contextSnapshotMaxBytes {
		return ContextSnapshotView{}, fmt.Errorf("%w: snapshot source metadata exceeds the context limit", ErrSessionContinuation)
	}
	task := strings.ToValidUTF8(strings.TrimSpace(string(contract.Redact([]byte(run.Task)))), "")
	if limit := contextSnapshotMaxBytes - len(header); len(task) > limit {
		const suffix = "…"
		task = task[:limit-len(suffix)]
		for !utf8.ValidString(task) {
			task = task[:len(task)-1]
		}
		task += suffix
	}
	content := header + task
	snapshot := ContextSnapshot{
		Version: contextSnapshotVersion,
		Source: domain.SessionForkSource{
			RunID: run.ID, WorkspaceHash: run.WorkspaceHash, LastSeq: anchor.Seq, LastEventHash: eventHash,
		},
		SourceSessionID: run.SessionID,
		ContextRef: contract.Ref{
			SHA256: contract.ProjectInstructionDigest([]byte(content)), Bytes: int64(len(content)), MediaType: "text/plain",
		},
		CreatedAt: anchor.OccurredAt.UTC(),
	}
	identity, err := json.Marshal(snapshot)
	if err != nil {
		return ContextSnapshotView{}, err
	}
	snapshot.ID = contract.ProjectInstructionDigest(identity)
	return ContextSnapshotView{Snapshot: snapshot, Context: content}, nil
}
