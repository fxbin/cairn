// [INPUT]: 旁路冻结快照、完成事件和目标主 Run Journal。
// [OUTPUT]: 预览可选原文、提交精确合并及查询持久回执。
// [POS]: 应用门面校验来源及目标。Core 独占上下文消费。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 用户显式选择旁路结论后，经目标 Journal 交给 Core。
// Author: fxbin
package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
	"github.com/fxbin/cairn/internal/ports"
	"github.com/fxbin/cairn/internal/runtime/artifact"
)

const (
	contextMergeMaxExcerpts = 8
	contextMergeMaxResponse = 64 * 1024
	contextMergeQueued      = "queued"
	contextMergeRejected    = "rejected"
)

// contextMergeInvocationPrefix 标记实际启动的 Core 支持合并。旧调用标识仍可回放。
const contextMergeInvocationPrefix = "invoke_merge_v1"

// contextPinInvocationPrefix 标记当前 Core 支持 Pin；保留已有合并前缀兼容。
const contextPinInvocationPrefix = contextMergeInvocationPrefix + "_pin_v1"

// manualCompactInvocationPrefix 排除仍在使用旧 Core 的活跃进程。
const manualCompactInvocationPrefix = contextPinInvocationPrefix + "_compact_v1"

// selectiveCompactInvocationPrefix 声明活跃 Core 支持精确关闭边界。
const selectiveCompactInvocationPrefix = manualCompactInvocationPrefix + "_selective_v1"

// rangeCompactInvocationPrefix 标识能消费独立区间请求的新 Core。
const rangeCompactInvocationPrefix = selectiveCompactInvocationPrefix + "_range_v1"

var contextSnapshotAnchorLine = regexp.MustCompile(`(?m)^来源 Run (\S+) · Session (.+) · 事件 ([0-9]+) · (sha256:[a-f0-9]{64})$`)

// ContextMergeOptions 选择完成的旁路回复、主 Run 和确认的原文片段。
type ContextMergeOptions struct {
	Scope           SideSessionScope
	SideSessionID   string
	SideRunID       domain.RunID
	TargetRunID     domain.RunID
	SourceEventHash string
	Excerpts        []string
}

// ContextMergePreview 提供用于用户选择的持久旁路终态原文及锚点。
type ContextMergePreview struct {
	SourceRunID     domain.RunID `json:"source_run_id"`
	TargetRunID     domain.RunID `json:"target_run_id"`
	SourceEventHash string       `json:"source_event_hash"`
	Response        string       `json:"response"`
}

// ContextMergeReceipt 报告提交及消费状态。目标终止且未消费时为 rejected。
type ContextMergeReceipt struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Reason string `json:"reason,omitempty"`
}

// resolvedContextMerge 保存共享的只读来源和选择预览。
type resolvedContextMerge struct {
	preview   ContextMergePreview
	source    domain.ContextMergeSource
	sessionID string
}

// PreviewContextMerge 只读核对旁路归属和可继续的目标 Run。
func (service Service) PreviewContextMerge(ctx context.Context, options ContextMergeOptions) (ContextMergePreview, error) {
	resolved, err := service.resolveContextMerge(ctx, options)
	if err != nil {
		return ContextMergePreview{}, err
	}
	target, err := readContextMergeTarget(ctx, options.Scope, resolved.source.Origin.WorkspaceHash, options.TargetRunID)
	if err != nil {
		return ContextMergePreview{}, err
	}
	if !acceptsContextMerge(target) || target.SessionID != resolved.sessionID {
		return ContextMergePreview{}, fmt.Errorf("%w: context merge requires an active target in the source session", ErrSessionContinuation)
	}
	if err := validateContextMergeLineage(ctx, options.Scope, resolved, target); err != nil {
		return ContextMergePreview{}, err
	}
	return resolved.preview, nil
}

// MergeContext 以 CAS 提交选定片段。同一来源、目标及片段集合只接受一次。
func (service Service) MergeContext(ctx context.Context, options ContextMergeOptions) (ContextMergeReceipt, error) {
	if options.SourceEventHash == "" {
		return ContextMergeReceipt{}, fmt.Errorf("%w: context merge requires the previewed source event hash", ErrSessionContinuation)
	}
	resolved, err := service.resolveContextMerge(ctx, options)
	if err != nil {
		return ContextMergeReceipt{}, err
	}
	content, err := contextMergeContent(options.Excerpts, resolved)
	if err != nil {
		return ContextMergeReceipt{}, err
	}
	id := contract.ProjectInstructionDigest([]byte(string(options.TargetRunID) + "\x00" + content))
	hash := resolved.source.Origin.WorkspaceHash
	target, err := readContextMergeTarget(ctx, options.Scope, hash, options.TargetRunID)
	if err != nil {
		return ContextMergeReceipt{}, err
	}
	if err := validateContextMergeLineage(ctx, options.Scope, resolved, target); err != nil {
		return ContextMergeReceipt{}, err
	}
	journal, err := openJournal(options.Scope.StateDir, hash)
	if err != nil {
		return ContextMergeReceipt{}, err
	}
	defer journal.Close()
	var encodedRef json.RawMessage
	for attempt := 0; attempt <= domain.MaxContextMergesPerRun+1; attempt++ {
		events, err := journal.Load(ctx, options.TargetRunID)
		if err != nil {
			return ContextMergeReceipt{}, err
		}
		projection, err := contextMergeTarget(events, hash)
		if err != nil {
			return ContextMergeReceipt{}, err
		}
		if receipt, found := projectContextMergeReceipt(events, projection.State, id); found {
			return receipt, nil
		}
		if !acceptsContextMerge(projection) || projection.SessionID != resolved.sessionID || !contextMergeInvocation(events) {
			return ContextMergeReceipt{}, fmt.Errorf("%w: context merge target is no longer active", ErrSessionContinuation)
		}
		if encodedRef == nil {
			store := artifact.Store{Root: manifestArtifactRoot(options.Scope.StateDir, hash)}
			ref, err := store.Put([]byte(content), "text/plain")
			if err != nil {
				return ContextMergeReceipt{}, err
			}
			ref.TruncatedPreview = ""
			encodedRef = contract.MustEncodeRedactedJSON(ref)
		}
		payload := domain.ContextMergeInput{
			InputID: id, Kind: domain.ContextMergeKind, ContentRef: encodedRef, Source: &resolved.source,
		}
		draft := domain.EventDraft{
			RunID: options.TargetRunID, WorkspaceHash: hash, Type: domain.EventSteeringInputSubmitted,
			Payload: contract.MustEncodeRedactedJSON(payload),
		}
		if err := projection.ValidateDraft(draft); err != nil {
			return ContextMergeReceipt{}, fmt.Errorf("%w: %v", ErrSessionContinuation, err)
		}
		if _, err := journal.Append(ctx, projection.LastSeq, draft); errors.Is(err, ports.ErrJournalConflict) {
			continue
		} else if err != nil {
			return ContextMergeReceipt{}, err
		}
		return ContextMergeReceipt{ID: id, Status: contextMergeQueued}, nil
	}
	return ContextMergeReceipt{}, ports.ErrJournalConflict
}

// ContextMergeStatus 从目标 Journal 查询精确回执。
func (service Service) ContextMergeStatus(ctx context.Context, scope SideSessionScope, targetRunID domain.RunID, id string) (ContextMergeReceipt, error) {
	_, hash, err := workspaceFor(scope.Workspace, scope.Config)
	if err != nil {
		return ContextMergeReceipt{}, err
	}
	journal, err := openReadOnlyJournalContext(ctx, scope.StateDir, hash)
	if err != nil {
		return ContextMergeReceipt{}, err
	}
	defer journal.Close()
	events, err := journal.Load(ctx, targetRunID)
	if err != nil {
		return ContextMergeReceipt{}, err
	}
	target, err := contextMergeTarget(events, hash)
	if err != nil {
		return ContextMergeReceipt{}, err
	}
	if receipt, found := projectContextMergeReceipt(events, target.State, id); found {
		return receipt, nil
	}
	return ContextMergeReceipt{}, fmt.Errorf("%w: context merge receipt not found", ErrSessionContinuation)
}

// projectContextMergeReceipt 区分安全点消费与目标终止前未消费。
func projectContextMergeReceipt(events []domain.Event, state domain.RunState, id string) (ContextMergeReceipt, bool) {
	for index := len(events) - 1; index >= 0; index-- {
		event := events[index]
		if event.Type != domain.EventSteeringInputSubmitted && event.Type != domain.EventSteeringInputConsumed {
			continue
		}
		var payload domain.ContextMergeInput
		if json.Unmarshal(event.Payload, &payload) != nil || payload.Kind != domain.ContextMergeKind || payload.InputID != id {
			continue
		}
		if event.Type == domain.EventSteeringInputConsumed {
			return ContextMergeReceipt{ID: id, Status: payload.Outcome}, true
		}
		if state != domain.RunRunning {
			return ContextMergeReceipt{ID: id, Status: contextMergeRejected, Reason: "target_closed"}, true
		}
		return ContextMergeReceipt{ID: id, Status: contextMergeQueued}, true
	}
	return ContextMergeReceipt{}, false
}

// resolveContextMerge 固定来源旁路完成事件，并回放旁路根保存的主锚点。
func (service Service) resolveContextMerge(ctx context.Context, options ContextMergeOptions) (resolvedContextMerge, error) {
	side, err := service.InspectSideSession(ctx, options.Scope, options.SideSessionID, options.SideRunID)
	if err != nil {
		return resolvedContextMerge{}, err
	}
	if side.Projection.State != domain.RunCompleted || len(side.Events) == 0 {
		return resolvedContextMerge{}, fmt.Errorf("%w: context merge requires a completed side run", ErrSessionContinuation)
	}
	event := side.Events[len(side.Events)-1]
	var output domain.RunCompletedPayload
	if event.Type != domain.EventRunCompleted || json.Unmarshal(event.Payload, &output) != nil ||
		strings.TrimSpace(output.FinalResponse) == "" || len(output.FinalResponse) > contextMergeMaxResponse {
		return resolvedContextMerge{}, fmt.Errorf("%w: side run has no selectable completion text", ErrSessionContinuation)
	}
	eventHash := "sha256:" + event.EventHash
	if options.SourceEventHash != "" && options.SourceEventHash != eventHash {
		return resolvedContextMerge{}, fmt.Errorf("%w: context merge source event hash changed", ErrSessionContinuation)
	}
	origin, err := service.contextMergeOrigin(ctx, options.Scope, options.SideSessionID, options.SideRunID)
	if err != nil {
		return resolvedContextMerge{}, err
	}
	return resolvedContextMerge{
		preview: ContextMergePreview{SourceRunID: options.SideRunID, TargetRunID: options.TargetRunID, SourceEventHash: eventHash, Response: output.FinalResponse},
		source: domain.ContextMergeSource{Origin: origin.Source, SideSessionID: options.SideSessionID,
			SideRunID: options.SideRunID, SideEventSeq: event.Seq, SideEventHash: eventHash},
		sessionID: origin.SourceSessionID,
	}, nil
}

// contextMergeOrigin 只从旁路根的既有制品取锚点。重算主快照后逐字节核对，兼容旧根。
func (service Service) contextMergeOrigin(ctx context.Context, scope SideSessionScope, sessionID string, selected domain.RunID) (ContextSnapshot, error) {
	options, err := scope.historyOptions(sessionID)
	if err != nil {
		return ContextSnapshot{}, err
	}
	journal, err := openReadOnlyJournalContext(ctx, options.StateDir, options.workspaceHash)
	if err != nil {
		return ContextSnapshot{}, err
	}
	defer journal.Close()
	tree, err := buildSessionTree(ctx, journal, options.workspaceHash)
	if err != nil {
		return ContextSnapshot{}, err
	}
	if len(tree.Roots) != 1 {
		return ContextSnapshot{}, fmt.Errorf("%w: invalid side session roots", ErrStateCorrupt)
	}
	root := tree.Roots[0]
	visited := map[domain.RunID]bool{}
	for selected != root {
		node, ok := tree.Nodes[selected]
		if !ok || node.SessionID != sessionID || node.PrevRunID == "" || visited[selected] {
			return ContextSnapshot{}, fmt.Errorf("%w: side run is disconnected from its snapshot", ErrStateCorrupt)
		}
		visited[selected] = true
		selected = node.PrevRunID
	}
	if err := verifySideSessionRun(ctx, journal, options, root); err != nil {
		return ContextSnapshot{}, err
	}
	events, err := journal.Load(ctx, root)
	if err != nil {
		return ContextSnapshot{}, err
	}
	if len(events) == 0 {
		return ContextSnapshot{}, fmt.Errorf("%w: side snapshot root not found", ErrStateCorrupt)
	}
	var created domain.RunCreatedPayload
	var ref contract.Ref
	if json.Unmarshal(events[0].Payload, &created) != nil || json.Unmarshal(created.PriorContextRef, &ref) != nil || ref.MediaType != "text/plain" {
		return ContextSnapshot{}, fmt.Errorf("%w: side snapshot reference missing", ErrStateCorrupt)
	}
	store := artifact.Store{Root: manifestArtifactRoot(options.StateDir, options.workspaceHash)}
	content, err := store.OpenBounded(ref, contextSnapshotMaxBytes)
	if err != nil {
		return ContextSnapshot{}, err
	}
	match := contextSnapshotAnchorLine.FindStringSubmatch(string(content))
	if len(match) != 5 {
		return ContextSnapshot{}, fmt.Errorf("%w: side snapshot source anchor missing", ErrStateCorrupt)
	}
	sequence, err := strconv.ParseUint(match[3], 10, 64)
	if err != nil {
		return ContextSnapshot{}, fmt.Errorf("%w: invalid side snapshot source sequence", ErrStateCorrupt)
	}
	view, err := service.PreviewContextSnapshot(ctx, ContextSnapshotOptions{
		Workspace: scope.Workspace, StateDir: scope.StateDir, Config: scope.Config,
		RunID: domain.RunID(match[1]), LastSeq: sequence, LastEventHash: match[4],
	})
	if err != nil {
		return ContextSnapshot{}, err
	}
	if view.Context != string(content) || view.Snapshot.SourceSessionID != match[2] {
		return ContextSnapshot{}, fmt.Errorf("%w: side snapshot no longer matches the verified source", ErrStateCorrupt)
	}
	return view.Snapshot, nil
}

// readContextMergeTarget 核对主 Run 冻结预设及持久化归属。
func readContextMergeTarget(ctx context.Context, scope SideSessionScope, hash string, runID domain.RunID) (domain.RunProjection, error) {
	journal, err := openReadOnlyJournalContext(ctx, scope.StateDir, hash)
	if err != nil {
		return domain.RunProjection{}, err
	}
	defer journal.Close()
	events, err := journal.Load(ctx, runID)
	if err != nil {
		return domain.RunProjection{}, err
	}
	target, err := contextMergeTarget(events, hash)
	if err != nil {
		return domain.RunProjection{}, err
	}
	if err := checkSessionRunMode(events, scope.StateDir, hash, runID, false); err != nil {
		return domain.RunProjection{}, err
	}
	if target.State == domain.RunRunning && !contextMergeInvocation(events) {
		return domain.RunProjection{}, fmt.Errorf("%w: target invocation does not support context merge", ErrSessionContinuation)
	}
	return target, nil
}

// acceptsContextMerge 排除等待对账的副作用停点，保留普通等待审批。
func acceptsContextMerge(target domain.RunProjection) bool {
	return target.State == domain.RunRunning && target.Phase() != "waiting_reconcile"
}

// contextMergeInvocation 校验最近的实际启动或恢复者声明支持合并。
func contextMergeInvocation(events []domain.Event) bool {
	return supportsContextInvocation(events, contextMergeInvocationPrefix)
}

// supportsContextInvocation 核对活跃进程声明的实际能力，不从当前 CLI 版本猜测。
func supportsContextInvocation(events []domain.Event, prefix string) bool {
	for index := len(events) - 1; index >= 0; index-- {
		event := events[index]
		// 对账与拒绝仍在写收尾事件时，不接受外部追加。
		switch event.Type {
		case domain.EventOperationReconciled, domain.EventApprovalDenied:
			return false
		case domain.EventTurnClosed:
			var closed domain.TurnClosedPayload
			if json.Unmarshal(event.Payload, &closed) != nil || closed.Outcome == "failed" || closed.Outcome == "cancelled" {
				return false
			}
		}
		if event.Type != domain.EventRunStarted && event.Type != domain.EventRunResumed {
			continue
		}
		var payload struct {
			Invocation string `json:"invocation"`
		}
		return json.Unmarshal(event.Payload, &payload) == nil &&
			strings.HasPrefix(payload.Invocation, prefix+"_")
	}
	return false
}

// contextMergeTarget 回放目标运行，并排除队列、内部工作流和子运行。
func contextMergeTarget(events []domain.Event, hash string) (domain.RunProjection, error) {
	if len(events) == 0 || events[0].RunID == domain.QueueRunID {
		return domain.RunProjection{}, fmt.Errorf("%w: context merge target run not found", ErrSessionContinuation)
	}
	target, err := domain.Replay(events)
	if err != nil {
		return domain.RunProjection{}, fmt.Errorf("%w: replay context merge target: %w", ErrStateCorrupt, err)
	}
	workflow, err := runCreationMarksWorkflow(events[0])
	if err != nil {
		return domain.RunProjection{}, err
	}
	if target.WorkspaceHash != hash || target.SessionID == "" || target.ParentRunID != "" || workflow {
		return domain.RunProjection{}, fmt.Errorf("%w: context merge target must be a main session run", ErrSessionContinuation)
	}
	return target, nil
}

// validateContextMergeLineage 要求目标处于旁路来源之后的同一会话链。
func validateContextMergeLineage(ctx context.Context, scope SideSessionScope, resolved resolvedContextMerge, target domain.RunProjection) error {
	if target.SessionID != resolved.sessionID {
		return fmt.Errorf("%w: context merge target belongs to another session", ErrSessionContinuation)
	}
	journal, err := openReadOnlyJournalContext(ctx, scope.StateDir, target.WorkspaceHash)
	if err != nil {
		return err
	}
	defer journal.Close()
	seen := map[domain.RunID]bool{}
	for target.ID != resolved.source.Origin.RunID {
		if target.PrevRunID == "" || seen[target.ID] {
			return fmt.Errorf("%w: context merge target does not descend from the source run", ErrSessionContinuation)
		}
		seen[target.ID] = true
		events, err := journal.Load(ctx, target.PrevRunID)
		if err != nil {
			return err
		}
		target, err = contextMergeTarget(events, target.WorkspaceHash)
		if err != nil {
			return err
		}
		if target.SessionID != resolved.sessionID || !target.Terminal() {
			return fmt.Errorf("%w: invalid context merge target ancestry", ErrStateCorrupt)
		}
	}
	return nil
}

// contextMergeContent 固定按回复出现顺序排列的片段，只保留被选原文及来源标识。
func contextMergeContent(excerpts []string, resolved resolvedContextMerge) (string, error) {
	if len(excerpts) == 0 || len(excerpts) > contextMergeMaxExcerpts {
		return "", errors.New("context merge requires one to eight exact excerpts")
	}
	// selection 记录片段在来源回复中的位置。
	type selection struct {
		start int
		text  string
	}
	selections := make([]selection, 0, len(excerpts))
	for _, excerpt := range excerpts {
		index := strings.Index(resolved.preview.Response, excerpt)
		if index < 0 || strings.TrimSpace(excerpt) == "" || !utf8.ValidString(excerpt) || len(excerpt) > domain.ContextMergeMaxBytes {
			return "", errors.New("context merge excerpt must be exact source text within the size limit")
		}
		selections = append(selections, selection{start: index, text: excerpt})
	}
	slices.SortFunc(selections, func(left, right selection) int { return left.start - right.start })
	var selected []string
	end := 0
	for _, item := range selections {
		if item.start < end {
			return "", errors.New("context merge excerpts overlap or repeat")
		}
		end = item.start + len(item.text)
		selected = append(selected, item.text)
	}
	document, err := json.Marshal(selected)
	if err != nil {
		return "", err
	}
	s := resolved.source
	content := fmt.Sprintf("旁路 %s / %s · 事件 %d · %s\n来源主 Run %s · 事件 %d · %s\n用户选入的原文片段：\n%s",
		s.SideSessionID, s.SideRunID, s.SideEventSeq, s.SideEventHash, s.Origin.RunID, s.Origin.LastSeq, s.Origin.LastEventHash, document)
	if len(content) > domain.ContextMergeMaxBytes || string(contract.Redact([]byte(content))) != content {
		return "", errors.New("context merge content exceeds its limit or requires redaction")
	}
	return content, nil
}
