//go:build darwin

// [INPUT]: 双程用量、原 Worker 运行事实、固定 MiniMax 配置、确切宿主首启及一次性传输。
// [OUTPUT]: 独占发送意图、物理收口与语义结果；未确认结果绝不重发。
// [POS]: 专属合成试点的单次 Provider 包装；不改变普通 Provider。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"sync/atomic"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/domain"
	"github.com/fxbin/cairn/internal/ports"
)

const residentWorkerRoleV1 = "resident-worker"

type residentMiniMaxRuntimeV1 struct {
	scope                           TaskScope
	review                          ResidentMiniMaxPilotReviewV1
	attempt                         ResidentHostLaunchAttempt
	attemptDigest                   string
	lease                           *ResidentHostLease
	base, host                      *os.Root
	secret                          string
	next                            http.RoundTripper
	audit                           *taskParallelPilotAuditV1
	workerConfigFingerprint, prompt string
	worker                          *residentMiniMaxWorkerReceiptV1
	send                            *residentMiniMaxSendReceiptV1
	used                            atomic.Bool
}

type residentMiniMaxWorkerReceiptV1 struct {
	ReviewDigest      string `json:"review_digest"`
	HostID            string `json:"host_id"`
	AttemptDigest     string `json:"attempt_digest"`
	RunID             string `json:"run_id"`
	CreationEventID   string `json:"creation_event_id"`
	ConfigFingerprint string `json:"config_fingerprint"`
}
type residentMiniMaxSendReceiptV1 struct {
	Worker              residentMiniMaxWorkerReceiptV1 `json:"worker"`
	ModelStartEventHash string                         `json:"model_start_event_hash"`
	BodySHA256          string                         `json:"body_sha256"`
	BodyBytes           int                            `json:"body_bytes"`
}

func (p *residentMiniMaxRuntimeV1) valid() bool {
	return p.lease.ValidateOwner(p.attempt.HostID, p.attempt.Selection, p.attemptDigest) == nil &&
		VerifyResidentHostDispatch(p.base, p.host, p.attempt, p.attemptDigest) == nil &&
		readResidentMiniMaxReservationV1(p.scope, p.review) == nil
}

func (p *residentMiniMaxRuntimeV1) record(name string, value any) error {
	if !p.valid() {
		return ErrTaskConflict
	}
	raw, err := json.Marshal(value)
	if err != nil || len(raw) > residentMiniMaxReceiptMaxV1 {
		return ErrTaskConflict
	}
	return writeResidentReceipt(p.host, name, raw)
}

func (p *residentMiniMaxRuntimeV1) reserveWorker(payload workflow.StepStartedPayload) error {
	if p.worker != nil || payload.StepID != taskWorkerStepID || payload.Attempt != 1 || payload.RunID == "" || payload.CreationEventID == "" ||
		payload.ConfigFingerprint != p.workerConfigFingerprint {
		return ErrTaskConflict
	}
	w := residentMiniMaxWorkerReceiptV1{p.review.Digest, p.attempt.HostID, p.attemptDigest, payload.RunID, payload.CreationEventID, payload.ConfigFingerprint}
	if err := p.record(residentMiniMaxWorkerV1, w); err != nil {
		return err
	}
	p.worker = &w
	return nil
}

// RoundTrip 检查真实 SDK wire，确认原 Run 的唯一 durable 请求已开始才消耗物理槽。
func (p *residentMiniMaxRuntimeV1) RoundTrip(req *http.Request) (*http.Response, error) {
	endpoint := strings.TrimRight(p.scope.Config.Provider.BaseURL, "/") + "/v1/messages"
	if p.send != nil || p.worker == nil || !p.valid() || req == nil || req.URL == nil || req.URL.String() != endpoint || req.Method != http.MethodPost || req.GetBody == nil || req.Context().Err() != nil {
		return nil, ErrTaskConflict
	}
	body, err := req.GetBody()
	if err != nil {
		return nil, ErrTaskConflict
	}
	raw, err := io.ReadAll(io.LimitReader(body, taskParallelModelPilotMaxBodyV1+1))
	closeErr := body.Close()
	if err != nil || closeErr != nil || len(raw) == 0 || len(raw) > taskParallelModelPilotMaxBodyV1 {
		return nil, ErrTaskConflict
	}
	type textBlock struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	var wire struct {
		Model     string `json:"model"`
		MaxTokens int    `json:"max_tokens"`
		System    string `json:"system"`
		Messages  []struct {
			Role    string      `json:"role"`
			Content []textBlock `json:"content"`
		} `json:"messages"`
		Stream bool `json:"stream"`
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if dec.Decode(&wire) != nil || dec.Decode(new(any)) != io.EOF || wire.Model != p.review.Provider.Model || wire.MaxTokens != p.review.Provider.MaxOutputTokens ||
		!wire.Stream || wire.System != residentMiniMaxSystemV1 ||
		len(wire.Messages) != 1 || wire.Messages[0].Role != "user" || len(wire.Messages[0].Content) != 1 || wire.Messages[0].Content[0] != (textBlock{"text", p.prompt}) {
		return nil, ErrTaskConflict
	}
	j, err := openReadOnlyJournalContext(req.Context(), p.scope.StateDir, p.review.Provider.WorkspaceHash)
	if err != nil {
		return nil, ErrTaskConflict
	}
	events, loadErr := j.Load(req.Context(), domain.RunID(p.worker.RunID))
	closeErr = j.Close()
	if loadErr != nil || closeErr != nil || len(events) < 2 || events[0].Type != domain.EventRunCreated || events[0].EventID != p.worker.CreationEventID || events[0].WorkspaceHash != p.review.Provider.WorkspaceHash {
		return nil, ErrTaskConflict
	}
	if _, err := domain.Replay(events); err != nil {
		return nil, ErrTaskConflict
	}
	count := 0
	for _, e := range events {
		if e.Type == domain.EventModelRequestStarted {
			count++
		}
		if e.OperationID != nil {
			return nil, ErrTaskConflict
		}
	}
	last := events[len(events)-1]
	if count != 1 || last.Type != domain.EventModelRequestStarted {
		return nil, ErrTaskConflict
	}
	proof, spent, err := readResidentMiniMaxStrictProbeV2(p.scope, p.review.Provider, p.review.AdmissionEvidence)
	if err != nil || proof != p.review.ProbeReceiptSHA256 || spent != p.review.ProbeOutputTokens || !residentWorkerFits(spent, wire.MaxTokens) {
		return nil, ErrTaskConflict
	}
	send := residentMiniMaxSendReceiptV1{*p.worker, last.EventHash, residentDigest(raw), len(raw)}
	if err := p.record(residentMiniMaxSendV1, send); err != nil {
		return nil, ErrTaskConflict
	}
	p.send = &send
	if req.Context().Err() != nil || !p.valid() {
		return nil, ErrTaskConflict
	}
	physical := &taskParallelPilotTransportV1{next: p.next, endpoint: endpoint, role: residentWorkerRoleV1, cap: 1, audit: p.audit}
	return physical.RoundTrip(req)
}

func (p *residentMiniMaxRuntimeV1) provider(cfg config.Config) (ports.Provider, error) {
	if cfg.Fingerprint() != p.workerConfigFingerprint || !p.valid() {
		return nil, ErrTaskConflict
	}
	client, err := (Service{}).providerWithDecisionThroughReviewRequestPolicyV2(p.scope.Config, p.review.Provider, p, p.secret)
	if err != nil {
		return nil, ErrTaskConflict
	}
	return residentMiniMaxProviderV1{p, taskParallelPilotProviderV1{Provider: client, audit: p.audit, role: residentWorkerRoleV1, maxOutputTokens: p.review.Provider.MaxOutputTokens}}, nil
}

type residentMiniMaxProviderV1 struct {
	runtime *residentMiniMaxRuntimeV1
	client  ports.Provider
}

func (s residentMiniMaxProviderV1) Stream(ctx context.Context, req ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	p := s.runtime
	if !p.used.CompareAndSwap(false, true) || p.worker == nil || !p.valid() || req.Model != p.review.Provider.Model || len(req.Messages) != 2 ||
		req.Messages[0].Role != "system" || req.Messages[1].Role != "user" || req.Messages[1].Content != p.prompt {
		return ErrTaskConflict
	}
	for _, m := range req.Messages {
		if m.ToolCallID != "" || len(m.ToolCalls) > 0 || len(m.ProtocolBlocks) > 0 {
			return ErrTaskConflict
		}
	}
	// 固定合成提示，不外发环境信息或工具描述。
	req.Messages = []ports.Message{{Role: "system", Content: residentMiniMaxSystemV1}, {Role: "user", Content: p.prompt}}
	req.Tools = nil
	var answer string
	var usage *ports.Usage
	done := false
	err := s.client.Stream(ctx, req, func(e ports.ModelEvent) error {
		if done {
			return ErrTaskConflict
		}
		switch e.Kind {
		case ports.TextDelta:
			if len(answer)+len(e.Text) > 128 {
				return ErrTaskConflict
			}
			answer += e.Text
		case ports.UsageEvent:
			if usage != nil || e.Usage == nil || e.Usage.CompletionTokens <= 0 || e.Usage.CompletionTokens > p.review.Provider.MaxOutputTokens || e.Usage.PromptTokens <= 0 || e.Usage.TotalTokens-e.Usage.CompletionTokens != e.Usage.PromptTokens {
				return ErrTaskConflict
			}
			copy := *e.Usage
			usage = &copy
		case ports.Done:
			if e.StopReason != "end_turn" {
				return ErrTaskConflict
			}
			done = true
		default:
			return ErrTaskConflict
		}
		return nil
	})
	rows := taskParallelPilotRoleRowsV1(p.audit, residentWorkerRoleV1)
	if len(rows) != 1 || p.send == nil || rows[0].BodySHA256 != p.send.BodySHA256 || rows[0].BodyBytes != p.send.BodyBytes || p.record(residentMiniMaxPhysicalV1, rows[0]) != nil {
		return errors.New("resident model physical result unconfirmed")
	}
	if err != nil || !taskParallelPilotPhysicalSuccessV1(rows[0]) || !done || usage == nil || answer != residentMiniMaxAnswerV1 || ctx.Err() != nil {
		return errors.New("resident model semantic result unconfirmed")
	}
	if p.record(residentMiniMaxSemanticV1, struct {
		AnswerSHA256 string      `json:"answer_sha256"`
		Usage        ports.Usage `json:"usage"`
		StopReason   string      `json:"stop_reason"`
	}{residentDigest([]byte(answer)), *usage, "end_turn"}) != nil {
		return ErrTaskConflict
	}
	if err := emit(ports.ModelEvent{Kind: ports.TextDelta, Text: answer}); err != nil {
		return err
	}
	if err := emit(ports.ModelEvent{Kind: ports.UsageEvent, Usage: usage}); err != nil {
		return err
	}
	return emit(ports.ModelEvent{Kind: ports.Done, StopReason: "end_turn"})
}
