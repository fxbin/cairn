// [INPUT]: 三代保留前缀和最小制品集合。
// [OUTPUT]: 约束版本选择、缺失、混用及损坏后缀的失败类别。
// [POS]: 仅覆盖分派，不将制品存在当作完整性通过。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package parallelcompat

import (
	"errors"
	"strings"
	"testing"

	"github.com/fxbin/cairn/internal/capabilities/task"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

func TestModeRejectsDowngrade(t *testing.T) {
	suffix := strings.Repeat("a", 64)
	single := workflow.TaskParallelWorkflowIDPrefixV2 + suffix
	first := workflow.TaskParallelBatchWorkflowIDPrefixV1 + suffix
	second := workflow.TaskParallelBatchSecondWorkflowIDPrefixV2 + suffix
	one := Artifacts{DefinitionJSON: []byte("definition")}
	pair := one
	pair.BatchPlanJSON = []byte("batch")
	complete := pair
	complete.SourceReceiptJSON = []byte("source")
	complete.MaterialJSON = []byte("material")
	noMaterial := complete
	noMaterial.MaterialJSON = nil
	noSource := complete
	noSource.SourceReceiptJSON = nil
	for _, tc := range []struct {
		name, id string
		files    Artifacts
		mode     string
		err      error
	}{
		{"single", single, one, workflow.TaskParallelPlanMode, nil},
		{"first", first, pair, workflow.TaskParallelBatchModeV1, nil},
		{"second", second, complete, workflow.TaskParallelBatchSecondModeV2, nil},
		{"missing_definition", single, Artifacts{}, "", ErrArtifacts},
		{"missing_batch", first, one, "", ErrArtifacts},
		{"missing_source", second, noSource, "", ErrArtifacts},
		{"missing_material", second, noMaterial, "", ErrArtifacts},
		{"mixed_first", first, complete, "", ErrArtifacts},
		{"mixed_single", single, pair, "", task.ErrConflict},
		{"truncated", second[:len(second)-1], complete, "", ErrArtifacts},
		{"zero", workflow.TaskParallelBatchSecondWorkflowIDPrefixV2 + workflow.GenesisHash, complete, "", ErrArtifacts},
		{"unknown", "ordinary", one, "", task.ErrConflict},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Mode(workflow.ID(tc.id), tc.files)
			if got != tc.mode || !errors.Is(err, tc.err) {
				t.Fatalf("mode %q, err %v", got, err)
			}
		})
	}
}
