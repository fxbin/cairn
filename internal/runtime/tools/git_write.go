// git_write.go 提供 git_commit 受控提交工具：只暂存并提交指定的字面路径，
// 不纳入已有的无关暂存；策略层按工作区写处理。
// Author: fxbin
package tools

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"encoding/json"
	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/ports"
)

// gitCommitTimeout 限制提交命令墙钟。
const gitCommitTimeout = 30 * time.Second

// gitCommitMetadataMaxBytes 多于正常 Git 目录路径所需空间，拒绝异常或截断的定位结果。
const gitCommitMetadataMaxBytes = 16 << 10

// GitCommit 保持有界的本地提交操作，提交路径与暂存路径一致。
type GitCommit struct{ Workspace Workspace }

// SideEffect 声明 git_commit 会改变工作区 Git 状态。
func (GitCommit) SideEffect() contract.SideEffectClass { return contract.SideEffectWorkspace }

// Spec 返回 git_commit 的受限 JSON 参数定义。
func (tool GitCommit) Spec() ports.ToolSpec {
	return ports.ToolSpec{
		Name:        "git_commit",
		Description: "Create a git commit from explicit workspace-relative paths only (git add <paths> + git commit -m). Does not support flags, hooks bypass, or amend. Requires approval like other writes.",
		Parameters:  json.RawMessage(`{"type":"object","additionalProperties":false,"required":["message","paths"],"properties":{"message":{"type":"string","minLength":1},"paths":{"type":"array","minItems":1,"maxItems":64,"items":{"type":"string","minLength":1}}}}`),
	}
}

// gitCommitResult 是 git_commit 稳定结果。
type gitCommitResult struct {
	Commit  string   `json:"commit,omitempty"`
	Paths   []string `json:"paths"`
	Message string   `json:"message"`
}

// Execute 执行按路径限定的提交；显式不信任、绝对路径或路径含 .. 时拒绝。
func (tool GitCommit) Execute(ctx context.Context, raw json.RawMessage) contract.ToolResult {
	if contract.IsExplicitlyUntrustedWorkspace(tool.Workspace.Root) {
		return contract.ToolFailure("untrusted_workspace", "git_commit is disabled in explicitly untrusted workspaces")
	}
	var args struct {
		Message string   `json:"message"`
		Paths   []string `json:"paths"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return contract.ToolFailure("invalid_arguments", "git_commit requires message and paths")
	}
	if strings.TrimSpace(args.Message) == "" || len(args.Paths) == 0 {
		return contract.ToolFailure("invalid_arguments", "message and paths are required")
	}
	if strings.HasPrefix(args.Message, "-") {
		return contract.ToolFailure("invalid_arguments", "message must not look like a git flag")
	}
	relative := make([]string, 0, len(args.Paths))
	for _, item := range args.Paths {
		if strings.TrimSpace(item) == "" || strings.Contains(item, "..") || strings.HasPrefix(item, "/") {
			return contract.ToolFailure("invalid_arguments", "paths must be workspace-relative without ..")
		}
		_, rel, err := tool.Workspace.Resolve(item)
		if err != nil {
			return contract.ToolFailure("invalid_path", err.Error())
		}
		relative = append(relative, rel)
	}
	if _, err := gitVersion(ctx, tool.Workspace.Root); err != nil {
		return contract.ToolFailure("git_unavailable", err.Error())
	}
	if code, message := gitCommitPreflight(ctx, tool.Workspace.Root); code != "" {
		return contract.ToolFailure(code, message)
	}
	addArgs := append([]string{"--literal-pathspecs", "add", "--"}, relative...)
	if _, err := runGitRead(ctx, tool.Workspace.Root, 4096, addArgs...); err != nil {
		return contract.ToolFailure("git_add_failed", err.Error())
	}
	// Git 自己按相同的路径构造提交并保留其他暂存。先查索引再裸提交会留下竞态。
	commitArgs := append([]string{"--literal-pathspecs", "commit", "--only", "-m", args.Message, "--"}, relative...)
	output, err := runGitRead(ctx, tool.Workspace.Root, 8192, commitArgs...)
	if err != nil {
		return contract.ToolFailure("git_commit_failed", err.Error())
	}
	revOutput, revErr := runGitRead(ctx, tool.Workspace.Root, 256, "rev-parse", "HEAD")
	commitID := ""
	if revErr == nil {
		commitID = strings.TrimSpace(revOutput.text)
	}
	data := gitCommitResult{Commit: commitID, Paths: relative, Message: args.Message}
	preview := "committed " + commitID
	if commitID == "" {
		preview = "commit created"
	}
	return contract.ToolSuccess(data, preview, int64(len(output.text)), "", false)
}

// gitCommitPreflight 在改动索引之前拒绝进行中的合并或序列操作。
// 每个链接工作树使用 Git 自己解析的元数据目录；命令原始输出不进入工具结果。
func gitCommitPreflight(ctx context.Context, root string) (code, message string) {
	const unknown = "cannot verify Git operation state; nothing was staged"
	runCtx, cancel := context.WithTimeout(ctx, gitReadTimeout)
	defer cancel()
	command := exec.CommandContext(runCtx, "git", "rev-parse", "--absolute-git-dir")
	command.Dir = root
	output := &limitedBuffer{limit: gitCommitMetadataMaxBytes}
	command.Stdout = output
	if err := command.Run(); err != nil || output.truncated {
		return "git_state_unavailable", unknown
	}
	gitDir, ok := strings.CutSuffix(output.String(), "\n")
	if !ok || strings.ContainsAny(gitDir, "\x00\r\n") || !filepath.IsAbs(gitDir) {
		return "git_state_unavailable", unknown
	}
	if info, err := os.Stat(gitDir); err != nil || !info.IsDir() {
		return "git_state_unavailable", unknown
	}
	for _, marker := range []string{"MERGE_HEAD", "CHERRY_PICK_HEAD", "REVERT_HEAD", "REBASE_HEAD", "rebase-merge", "rebase-apply", "sequencer"} {
		if _, err := os.Lstat(filepath.Join(gitDir, marker)); err == nil {
			return "git_operation_in_progress", "finish or abort the existing Git operation before using git_commit; nothing was staged"
		} else if !os.IsNotExist(err) {
			return "git_state_unavailable", unknown
		}
	}
	return "", ""
}

// GitLog 读取有限条数的提交摘要。
type GitLog struct{ Workspace Workspace }

// SideEffect 声明 GitLog 无副作用。
func (GitLog) SideEffect() contract.SideEffectClass { return contract.SideEffectNone }

// Spec 返回 git_log 的受限 JSON 参数定义。
func (tool GitLog) Spec() ports.ToolSpec {
	return ports.ToolSpec{
		Name:        "git_log",
		Description: "Read recent git commits (oneline, limited count) without changing the repository.",
		Parameters:  json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"limit":{"type":"integer","minimum":1,"maximum":100}}}`),
	}
}

// Execute 返回 oneline 日志。
func (tool GitLog) Execute(ctx context.Context, raw json.RawMessage) contract.ToolResult {
	var args struct {
		Limit int `json:"limit"`
	}
	if len(raw) > 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, &args); err != nil {
			return contract.ToolFailure("invalid_arguments", "git_log arguments invalid")
		}
	}
	if args.Limit <= 0 {
		args.Limit = 20
	}
	if args.Limit > 100 {
		args.Limit = 100
	}
	output, err := runGitRead(ctx, tool.Workspace.Root, gitReadMaxOutput,
		"log", fmt.Sprintf("-%d", args.Limit), "--oneline", "--no-decorate")
	if err != nil {
		return contract.ToolFailure("git_log_failed", err.Error())
	}
	return contract.ToolSuccess(map[string]any{"limit": args.Limit, "log": output.text}, "read log", int64(output.bytes), "", output.truncated)
}
