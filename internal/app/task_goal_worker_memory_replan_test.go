// [INPUT]: 同一目标的两次扫描及原验收尾项。
// [OUTPUT]: 重排末项不允许更换目标、已验收前缀或验收来源。
// [POS]: 独立检查引用关系，不发起运行。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package app

import (
	"github.com/fxbin/cairn/internal/capabilities/task"
	"github.com/fxbin/cairn/internal/contract"
	"testing"
)

func TestReplannedMemoryPrefix(t *testing.T) {
	scan := func(next TaskID, status, digest string) goalSequenceScan {
		source := &TaskView{Task: Task{ID: "a", Revision: 4, WorkflowBinding: &task.WorkflowBinding{WorkflowID: "workflow", GoalSequenceDigest: "before"}, Completion: &task.Evidence{RunID: "review", WorkflowID: "workflow", Sequence: 7, EventHash: "head", AcceptanceDigest: residentDigest([]byte("criteria")), EvidenceRef: &contract.Ref{SHA256: residentDigest([]byte("report"))}}}}
		return goalSequenceScan{preview: GoalNextTaskPreview{GoalTaskID: "goal", GoalRevision: 1, AcceptedPrefix: 1, Total: 2, TaskID: next, CriterionID: "tail", Status: status, SequenceDigest: digest}, candidates: []goalNextCandidate{{TaskID: "a", CriterionID: "initial"}, {TaskID: next, CriterionID: "tail"}}, predecessor: source}
	}
	old := scan("old", goalNextReview, "before")
	current := func() goalSequenceScan { return scan("new", goalNextBlocked, "after") }
	if v, err := goalReplannedMemoryLineage(old, current()); err != nil || v.Predecessor.TaskID != "a" {
		t.Fatalf("有效前缀被拒绝 %v", err)
	}
	for name, mutate := range map[string]func(*goalSequenceScan){
		"goal":           func(s *goalSequenceScan) { s.preview.GoalTaskID = "other" },
		"revision":       func(s *goalSequenceScan) { s.preview.GoalRevision++ },
		"criterion":      func(s *goalSequenceScan) { s.preview.CriterionID = "unrelated" },
		"changed_prefix": func(s *goalSequenceScan) { s.candidates[0].Plan.TaskRevision++ },
		"same_task":      func(s *goalSequenceScan) { s.preview.TaskID = "old" },
		"missing":        func(s *goalSequenceScan) { s.predecessor = nil },
		"evidence":       func(s *goalSequenceScan) { s.predecessor.Completion.EventHash = "other" },
		"foreign":        func(s *goalSequenceScan) { s.predecessor.WorkflowBinding.GoalSequenceDigest = "other" },
	} {
		t.Run(name, func(t *testing.T) {
			s := current()
			mutate(&s)
			if _, err := goalReplannedMemoryLineage(old, s); err == nil {
				t.Fatal("不一致的历史引用被接受")
			}
		})
	}
}
