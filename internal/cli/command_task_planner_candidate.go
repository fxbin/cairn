// [INPUT]: 用户明确选择的本地候选文件及 Task 修订。
// [OUTPUT]: 带来源锚点的人工审阅候选，不给出工作流授权。
// [POS]: 只读预览，不接收执行字段，不调用模型。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package cli

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/fxbin/cairn/internal/app"
)

// taskPlannerCandidate 解析本地规划候选并核对精确任务版本。
func (command Command) taskPlannerCandidate(ctx context.Context, arguments []string) int {
	const label = "task planner-review"
	flags := command.appFlags(label, "<task-id> <proposal.json> --task-revision <n>")
	revision := flags.Uint64("task-revision", 0, "exact current reviewed task revision")
	if !flags.parse(arguments, 2) {
		return ExitUsage
	}
	if *revision == 0 {
		flags.Usage()
		return ExitUsage
	}
	raw, err := readTaskPlannerCandidate(flags.Arg(1))
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return ExitUsage
	}
	scope, err := command.taskScope(flags)
	if err != nil {
		fmt.Fprintln(command.Stderr, "configuration error:", err)
		return ExitUsage
	}
	candidate, err := command.Service.PreviewTaskPlannerCandidate(ctx, scope, app.TaskID(flags.Arg(0)), *revision, raw)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return exitFor(err)
	}
	if flags.jsonOutput {
		return command.writeJSONOutput(label, candidate)
	}
	fmt.Fprintf(command.Stdout, "Review only; task %s rev %d (not saved or executable)\n", candidate.TaskID, candidate.TaskRevision)
	for _, step := range candidate.Suggestions {
		fmt.Fprintf(command.Stdout, "[%s] %s\n  Checkpoint: %s\n", step.Phase, step.Goal, step.Checkpoint)
	}
	fmt.Fprintf(command.Stdout, "Candidate digest: %s\n", candidate.CandidateDigest)
	return ExitOK
}

// readTaskPlannerCandidate 只读有界普通文件，不输出传入的路径或正文作为错误。
func readTaskPlannerCandidate(path string) ([]byte, error) {
	return readBoundedCandidate(path, app.TaskPlannerCandidateMaxBytes)
}

// readBoundedCandidate 限制候选文件的读取范围，且不在错误中回显路径或内容。
func readBoundedCandidate(path string, maxBytes int64) ([]byte, error) {
	invalid := fmt.Errorf("a readable bounded regular candidate JSON file is required")
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxBytes {
		return nil, invalid
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, invalid
	}
	defer file.Close()
	actual, err := file.Stat()
	if err != nil || !actual.Mode().IsRegular() || !os.SameFile(info, actual) {
		return nil, invalid
	}
	raw, err := io.ReadAll(io.LimitReader(file, maxBytes+1))
	if err != nil || int64(len(raw)) > maxBytes {
		return nil, invalid
	}
	return raw, nil
}
