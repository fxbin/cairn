// [INPUT]: 原生确认展示的固定参数、独立配置和已冻结操作槽。
// [OUTPUT]: 验证交换、篡改、错误引用与配置扩权时拒绝展示。
// [POS]: 仅验证应用边界，不执行操作或调用原生认证。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package app

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"testing"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/config"
)

func TestBoundedReviewArgumentOrderAndLength(t *testing.T) {
	w, err := workflow.WorkerDecisionDeliveryPatchArgumentsV2()
	if err != nil {
		t.Fatal(err)
	}
	p, err := workflow.WorkerDecisionDeliveryProgramArgumentsV2()
	if err != nil {
		t.Fatal(err)
	}
	var scope BoundedWorkflowOperationGrantScopeV2
	for i, raw := range [][]byte{w, p} {
		scope.Slots[i].ArgumentsBytes = int64(len(raw))
		scope.Slots[i].ArgumentsSHA256 = fmt.Sprintf("sha256:%x", sha256.Sum256(raw))
	}
	if a, b, ok := BoundedReviewArguments(scope); !ok || !bytes.Equal(a, w) || !bytes.Equal(b, p) {
		t.Fatal("exact review rejected")
	}
	swapped := scope
	swapped.Slots[0], swapped.Slots[1] = scope.Slots[1], scope.Slots[0]
	badLength := scope
	badLength.Slots[1].ArgumentsBytes++
	for _, bad := range []BoundedWorkflowOperationGrantScopeV2{swapped, badLength, {}} {
		if a, b, ok := BoundedReviewArguments(bad); ok || a != nil || b != nil {
			t.Fatal("mismatched scope returned arguments")
		}
	}
}

func TestDecisionReviewConfigBoundary(t *testing.T) {
	cfg := withTestProvider(config.Defaults())
	cfg.Policy.EnvAllow = nil
	if !ValidDecisionReviewConfig(cfg) {
		t.Fatalf("valid explicit configuration rejected: %v", config.Validate(cfg))
	}
	for _, change := range []func(*config.Config){
		func(c *config.Config) { c.Provider.APIKeyEnv = "not a reference" },
		func(c *config.Config) { c.Provider.BaseURL = "https://127.0.0.1" },
		func(c *config.Config) { c.Provider.BaseURL = "https://provider.test/v1?x=y" },
		func(c *config.Config) { c.Prompt.SystemPrompt = "extra" },
		func(c *config.Config) { c.Policy.EnvAllow = []string{"EXTRA"} },
	} {
		edited := cfg
		change(&edited)
		if ValidDecisionReviewConfig(edited) {
			t.Fatal("unexpected scope expansion")
		}
	}
}
