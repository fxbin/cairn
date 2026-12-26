// [INPUT]: 冻结目标清单与部分已核验的任务。
// [OUTPUT]: 验证有序进度、未核验后缀、必需缺项及混合版本拒绝。
// [POS]: 不写任务库或访问模型。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package goal

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/fxbin/cairn/internal/contract"
)

func TestOrderedCoverage(t *testing.T) {
	candidates := []Candidate{{TaskID: "a", CriterionID: "c"}, {TaskID: "b", CriterionID: "c"}, {TaskID: "d", CriterionID: "d"}}
	prior := Preview{GoalTaskID: "g", GoalRevision: 1, TaskID: "b", CriterionID: "c", SequenceDigest: "sha256:" + strings.Repeat("a", 64), SequenceVersion: Version, Total: 3, AcceptedPrefix: 1, Status: Blocked, ReviewOnly: true}
	raw, err := json.Marshal(prior)
	if err != nil {
		t.Fatal(err)
	}
	var decoded Preview
	if err := DecodeCheckpoint(raw, &decoded, Version); err != nil || decoded != prior {
		t.Fatal("failed to read matching checkpoint", err)
	}
	if err := DecodeCheckpoint(raw, &decoded, Version+1); err == nil {
		t.Fatal("accepted foreign version")
	}
	progress := Project(prior, candidates, &Blocker{Reason: "stop"})
	acceptance := contract.AcceptanceContract{Criteria: []contract.AcceptanceCriterion{{ID: "c"}, {ID: "d"}, {ID: "missing", Required: true}}}
	got, err := Coverage(acceptance, progress)
	if err != nil || len(got.Criteria) != 3 || got.Criteria[0].Accepted != 1 || got.Criteria[0].Blocked != 1 || got.Criteria[1].NotEvaluated != 1 ||
		got.UncoveredRequiredCriteria != 1 || !got.ReviewOnly {
		t.Fatalf("view=%+v err=%v", got, err)
	}
	progress.Items[0].Status = "unrecognized"
	if _, err := Coverage(acceptance, progress); err == nil {
		t.Fatal("unknown status accepted")
	}
}
