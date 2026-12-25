//go:build !darwin && !linux

// [INPUT]: 其它平台上的独立决策交付 API 和刻意不可解析的合成路径。
// [OUTPUT]: 无状态、副作用、凭据或 Provider 访问的稳定不支持拒绝。
// [POS]: 纯边界回归；不启用该平台的私库、宿主或实际运行。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/ports"
)

func TestWorkerDecisionDeliveryUnsupportedPlatformV1(t *testing.T) {
	ctx := context.Background()
	parent := t.TempDir()
	workspace, state := filepath.Join(parent, "uncreated-workspace"), filepath.Join(parent, "uncreated-state")
	scope := TaskScope{Workspace: workspace, StateDir: state}
	svc := Service{NewProvider: func(config.Config) (ports.Provider, error) {
		t.Fatal("unsupported mode attempted provider assembly")
		return nil, nil
	}}
	require := func(name string, err error, result, zero any) {
		t.Helper()
		if !errors.Is(err, ErrWorkerDecisionDeliveryPlatformUnavailable) || !reflect.DeepEqual(result, zero) {
			t.Fatalf("%s did not fail closed before state access: %v", name, err)
		}
	}
	var pr TaskParallelModelPilotProviderReviewV1
	var prep WorkerDecisionDeliveryPreparationReviewV1
	var launch WorkerDecisionDeliveryLaunchReviewV1
	raw := []byte("intentionally malformed input")
	r, err := svc.ReviewGoalNextDecisionDeliveryV1(ctx, scope, raw, pr)
	require("prepare review", err, r, prep)
	prepared, err := svc.PrepareGoalNextDecisionDeliveryV1(ctx, scope, raw, pr, prep)
	require("prepare", err, prepared, WorkerDecisionDeliveryPreparedV1{})
	prepared, err = svc.ReadPreparedDecisionDeliveryV1(ctx, scope, "task_fixture", raw, pr)
	require("read prepared", err, prepared, WorkerDecisionDeliveryPreparedV1{})
	lr, err := svc.ReviewWorkerDecisionDeliveryLaunchV1(ctx, scope, "task_fixture", raw, pr)
	require("launch review", err, lr, launch)
	executed, err := svc.StartWorkerDecisionDeliveryV1(ctx, scope, raw, launch, "", "", nil, nil)
	require("start", err, executed, WorkerDecisionDeliveryExecutionV1{})
	evidence, err := svc.ReadWorkerDecisionDeliveryEvidenceV1(ctx, scope, raw, launch)
	require("evidence", err, evidence, WorkerDecisionDeliveryEvidenceV1{})
	gate, err := OpenRuntimeHostParallelDecisionDeliveryClaimGateV1(ctx, workspace, state, "", RuntimeHostSelectedTask{}, nil)
	require("host gate", err, gate, (*RuntimeHostParallelV2ClaimGate)(nil))
	attached, err := svc.attachWorkerDecisionDeliveryTaskLockedV1(ctx, scope, "task_fixture", raw, pr, nil, "")
	require("private attach", err, attached, workerDecisionDeliveryTaskArtifactsV1{})
	if workerDecisionDeliveryPlatformSupportedV1() {
		t.Fatal("unsupported build claims platform support")
	}
	// 即使构造出纯形状正确的专属成员，也不能绕过共同 Run 桥的负向准入。
	p := &taskParallelRunV2{
		wave: &taskParallelWaveV2{id: workflow.ID(workflow.TaskParallelDecisionDeliveryWorkflowIDPrefixV1 + strings.Repeat("a", 64)), delivery: &decisionDeliveryWaveV1{}},
		node: workflow.TaskParallelNodeV2{ID: "worker", Claim: &workflow.TaskParallelClaimV2{Allowance: 1}},
	}
	if p.deliveryRoleV1() {
		t.Fatal("unsupported mode admitted private Run bridge")
	}
	for _, path := range []string{workspace, state} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("unsupported mode accessed/created private state: %v", err)
		}
	}
	if entries, err := os.ReadDir(parent); err != nil || len(entries) != 0 {
		t.Fatalf("unsupported mode left state: %v", err)
	}
}
