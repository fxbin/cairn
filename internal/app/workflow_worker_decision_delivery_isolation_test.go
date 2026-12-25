// [INPUT]: 原 Run 创建媒体、通用负向入口与内存 Journal。
// [OUTPUT]: 验证决策交付不会回退普通控制、会话、脚本、状态或记忆资格。
// [POS]: 纯合成声明检查；不创建真实 Run、库、制品或调用 Provider。
package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/task"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/domain"
)

type decisionDeliveryIsolationJournalV1 map[domain.RunID][]domain.Event

func (j decisionDeliveryIsolationJournalV1) RunIDs(context.Context) ([]domain.RunID, error) {
	var ids []domain.RunID
	for id := range j {
		ids = append(ids, id)
	}
	return ids, nil
}

func (j decisionDeliveryIsolationJournalV1) Load(_ context.Context, id domain.RunID) ([]domain.Event, error) {
	return j[id], nil
}

func decisionDeliveryIsolationCreationV1(t *testing.T, id domain.RunID, hash, media string) domain.Event {
	t.Helper()
	payload := map[string]any{"task": "synthetic observation only", "workspace": "synthetic workspace"}
	if media != "" {
		payload["task_ref"] = contract.Ref{SHA256: "sha256:" + strings.Repeat("1", 64), Bytes: 1, MediaType: media}
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	ev, err := domain.NewEvent(domain.EventDraft{RunID: id, WorkspaceHash: hash, Type: domain.EventRunCreated,
		EventID: "synthetic-" + string(id), OccurredAt: time.Unix(1, 0).UTC(), Payload: raw}, 1, domain.GenesisHash)
	if err != nil {
		t.Fatal(err)
	}
	return ev
}

func TestDecisionDeliveryGenericIsolationV1(t *testing.T) {
	ctx := context.Background()
	hash := "sha256:" + strings.Repeat("2", 64)
	newEvent := decisionDeliveryIsolationCreationV1(t, "synthetic-delivery", hash, taskParallelDecisionDeliveryRunMediaTypeV1)
	ordinary := decisionDeliveryIsolationCreationV1(t, "synthetic-ordinary", hash, "")
	first := []domain.Event{newEvent}
	ordinaryEvents := []domain.Event{ordinary}
	t.Run("exact media and missing artifact refuse before fallback", func(t *testing.T) {
		owned, err := runCreationMarksWorkflow(newEvent)
		if err != nil || !owned {
			t.Fatalf("expected exclusive workflow media marker: %t %v", owned, err)
		}
		if err := rejectTaskParallelControlEventsV2("", hash, first); !errors.Is(err, ErrWorkflowRunControlled) {
			t.Fatalf("ordinary control must refuse: %v", err)
		}
		if _, _, err := restoreWorkflowRun(ctx, "", newEvent, nil, true); !errors.Is(err, ErrWorkflowRunControlled) {
			t.Fatalf("ordinary script restoration must refuse before Boot: %v", err)
		}
		if err := rejectTaskParallelBatchSecondForkV2(first); !errors.Is(err, ErrWorkflowRunControlled) {
			t.Fatalf("ordinary fork must refuse: %v", err)
		}
		if _, err := readSessionRunContract(first, "", hash, newEvent.RunID); !errors.Is(err, ErrWorkflowRunControlled) {
			t.Fatalf("ordinary session continuation must refuse before reading artifact: %v", err)
		}
		if err := rejectTaskParallelDecisionDeliverySourceV1(ctx, "", hash, newEvent.RunID, first); !errors.Is(err, ErrWorkflowRunControlled) {
			t.Fatalf("generic memory/verification source must refuse before Store: %v", err)
		}
	})
	t.Run("raw history only negative marker", func(t *testing.T) {
		j := decisionDeliveryIsolationJournalV1{newEvent.RunID: first, ordinary.RunID: ordinaryEvents}
		items, err := listRunHistory(ctx, j, hash, nil)
		if err != nil || len(items) != 2 {
			t.Fatalf("raw history unavailable: %v", err)
		}
		for _, item := range items {
			if item.BatchWorkflowReadOnly != (item.ID == newEvent.RunID) || item.Task != "synthetic observation only" {
				t.Fatalf("unexpected history authority marker: %+v", item)
			}
		}
	})
	t.Run("reserved workflow status never guesses old projection", func(t *testing.T) {
		for _, id := range []workflow.ID{
			workflow.ID(workflow.TaskParallelDecisionDeliveryWorkflowIDPrefixV1 + strings.Repeat("3", 64)),
			workflow.ID(workflow.TaskParallelDecisionDeliveryWorkflowIDPrefixV1 + "malformed"),
		} {
			if _, err := (Service{}).WorkflowStatus(ctx, "", "", config.Config{}, id); !errors.Is(err, ErrWorkflowRunControlled) {
				t.Fatalf("reserved mode must not enter generic state reader: %v", err)
			}
		}
	})
	t.Run("legacy accepted memory requires separate source qualification", func(t *testing.T) {
		for _, binding := range []*task.WorkflowBinding{
			{PlanMode: workflow.TaskParallelDecisionDeliveryModeV1},
			{WorkflowID: workflow.TaskParallelDecisionDeliveryWorkflowIDPrefixV1 + "malformed"},
			{DecisionDelivery: &task.WorkerDecisionDeliveryBindingV1{}},
			{PlanMode: workflow.TaskParallelPlanMode},
		} {
			if !legacyTaskMemorySourceExcluded(binding) {
				t.Fatal("reserved or already excluded binding gained old memory source authority")
			}
		}
		if legacyTaskMemorySourceExcluded(nil) || legacyTaskMemorySourceExcluded(&task.WorkflowBinding{WorkflowID: "wf_legacy"}) {
			t.Fatal("ordinary source qualification changed")
		}
	})
	t.Run("ordinary and old tagged media behavior unchanged", func(t *testing.T) {
		owned, err := runCreationMarksWorkflow(ordinary)
		if err != nil || owned || rejectTaskParallelControlEventsV2("", hash, ordinaryEvents) != nil || rejectTaskParallelDecisionDeliveryMediaV1(ordinaryEvents) != nil {
			t.Fatalf("ordinary run acquired decision control: %t %v", owned, err)
		}
		if calls, scripted, err := restoreWorkflowRun(ctx, "", ordinary, nil, true); err != nil || scripted || calls != nil {
			t.Fatalf("ordinary restore behavior changed: %v", err)
		}
		for _, media := range []string{workflowRunLinkMediaType, workflowScriptPlanMediaType, taskParallelBatchRunMediaTypeV1, taskParallelBatchSecondRunMediaTypeV2} {
			ev := decisionDeliveryIsolationCreationV1(t, "synthetic-old", hash, media)
			owned, err := runCreationMarksWorkflow(ev)
			if err != nil || !owned || rejectTaskParallelDecisionDeliveryMediaV1([]domain.Event{ev}) != nil {
				t.Fatalf("old workflow media was reclassified: %s %v", media, err)
			}
		}
	})
}
