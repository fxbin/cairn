// [INPUT]: 脚本模型、空工具注册表、内存 Journal 与显式宿主角色。
// [OUTPUT]: 验证无编码工具时的模型请求、运行终态和历史回放。
// [POS]: 仅验证执行引擎的角色注入，模型输出为预设值。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package agent

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/fxbin/cairn/internal/adapters/journal/memory"
	"github.com/fxbin/cairn/internal/domain"
	"github.com/fxbin/cairn/internal/ports"
	"github.com/fxbin/cairn/internal/runtime/tools"
)

func TestRunWithHostRoleWithoutCodingTools(t *testing.T) {
	for _, role := range []string{"个人助手", "自动化工作流"} {
		t.Run(role, func(t *testing.T) {
			ctx := context.Background()
			journal := memory.New()
			id := domain.NewRunID()
			for i, ev := range []domain.EventDraft{
				{RunID: id, WorkspaceHash: "fixture", Type: domain.EventRunCreated, Payload: json.RawMessage(`{"task":"整理日程","workspace":"/fixture"}`)},
				{RunID: id, WorkspaceHash: "fixture", Type: domain.EventRunStarted},
			} {
				if _, err := journal.Append(ctx, uint64(i), ev); err != nil {
					t.Fatal(err)
				}
			}
			registry, err := tools.NewRegistry()
			if err != nil {
				t.Fatal(err)
			}
			provider := &scriptedProvider{scripts: [][]ports.ModelEvent{{{Kind: ports.TextDelta, Text: "完成"}, {Kind: ports.Done}}}}
			loop := Loop{Journal: journal, Provider: provider, Tools: registry, Gate: readOnlyRoleGate{}, Model: "fixture", SystemPrompt: role, MaxTurns: 1}
			result, err := loop.Run(ctx, RunInput{RunID: id, Task: "整理日程", WorkspaceHash: "fixture"})
			if err != nil || result.Response != "完成" || len(provider.requests) != 1 {
				t.Fatalf("invalid result %v %v", result, err)
			}
			req := provider.requests[0]
			if len(req.Tools) != 0 || len(req.Messages) != 2 || req.Messages[0].Role != "system" || req.Messages[0].Content != role || req.Messages[1].Content != "整理日程" {
				t.Fatalf("unexpected request %#v", req)
			}
			events, err := journal.Load(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			projected, err := domain.Replay(events)
			if err != nil || projected.State != domain.RunCompleted {
				t.Fatalf("replay: %v, %v", projected.State, err)
			}
		})
	}
}

// readOnlyRoleGate 只提供固定观察值，拒绝任何工具和验证命令。
type readOnlyRoleGate struct{}

func (readOnlyRoleGate) WorkspaceObservation() (string, error) {
	return fmt.Sprintf("sha256:%x", sha256.Sum256([]byte("fixture"))), nil
}
func (readOnlyRoleGate) Decide(string, json.RawMessage) (AuthorizationDecision, error) {
	return AuthorizationDecision{}, errors.New("unexpected tool")
}
func (readOnlyRoleGate) DecideVerificationWithObservation(json.RawMessage, string, int, string, string) (AuthorizationDecision, error) {
	return AuthorizationDecision{}, errors.New("unexpected verifier")
}
func (readOnlyRoleGate) PlanPatch(json.RawMessage) (PatchPlan, error) {
	return PatchPlan{}, errors.New("unexpected patch")
}
