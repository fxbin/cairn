// [INPUT]: 内建的合成文件与本机 Git。
// [OUTPUT]: Runtime 自己拥有的、可核对基线及撤除的 detached worktree。
// [POS]: 只服务离线排练，不接收外部仓库路径或发布权限。
// Author: fxbin
package sandboxeval

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	// WorkflowFixtureFile 是合成排练唯一受控的文件，不从模型或输入推导。
	WorkflowFixtureFile = "fixture.txt"
	// WorkflowFixtureBaseline 是固定 Git 提交的初始文件内容。
	WorkflowFixtureBaseline = "baseline\n"
	// WorkflowFixtureReviewed 是获准的唯一变更结果。
	WorkflowFixtureReviewed = "reviewed\n"
)

const workflowFixtureGitBinary = "/usr/bin/git"

// WorkflowFixture 持有 Runtime 创建的合成仓库、隔离检出和唯一基线。
type WorkflowFixture struct {
	root, source, workspace, state, home, commit string
}

// NewWorkflowFixture 创建没有远程、宿主 Git 配置、模板或钩子的合成仓库。
func NewWorkflowFixture(ctx context.Context) (*WorkflowFixture, error) {
	root, err := os.MkdirTemp("", "cairn-isolated-workflow-")
	if err != nil {
		return nil, err
	}
	return newWorkflowFixture(ctx, root)
}

// NewPrivateWorkflowFixture 只在调用方验证的私有父目录中创建独立排练。
func NewPrivateWorkflowFixture(ctx context.Context, parent, launch string) (*WorkflowFixture, error) {
	if !filepath.IsAbs(parent) {
		return nil, errors.New("isolated fixture parent must be absolute")
	}
	info, err := os.Lstat(parent)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode().Perm() != 0700 {
		return nil, errors.New("isolated fixture parent is not a private directory")
	}
	if len(launch) != 32 || strings.Trim(launch, "0123456789abcdef") != "" {
		return nil, errors.New("invalid isolated fixture launch ID")
	}
	root := filepath.Join(parent, launch)
	if err := os.Mkdir(root, 0700); err != nil {
		return nil, err
	}
	return newWorkflowFixture(ctx, root)
}

// newWorkflowFixture 共享一次性和保留排练的合成基线创建。
func newWorkflowFixture(ctx context.Context, root string) (*WorkflowFixture, error) {
	canonical, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, errors.Join(err, os.Remove(root))
	}
	f := workflowFixturePaths(canonical)
	if err := f.prepare(ctx); err != nil {
		return nil, errors.Join(err, os.RemoveAll(root))
	}
	return f, nil
}

// workflowFixturePaths 只从私有包的规范路径派生固定子目录。
func workflowFixturePaths(root string) *WorkflowFixture {
	return &WorkflowFixture{root: root, source: filepath.Join(root, "base"), workspace: filepath.Join(root, "worktree"), state: filepath.Join(root, "state"), home: filepath.Join(root, "home")}
}

// Root 返回排练所属私有包的规范路径，不改变文件或目录。
func (f *WorkflowFixture) Root() string { return f.root }

// prepare 只初始化拥有的目录，基线从实际 Git 提交读取。
func (f *WorkflowFixture) prepare(ctx context.Context) error {
	for _, d := range []string{f.home, f.source, f.state} {
		if err := os.Mkdir(d, 0700); err != nil {
			return err
		}
	}
	if _, err := f.git(ctx, f.source, "init", "--quiet", "--template=", "--initial-branch=fixture"); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(f.source, WorkflowFixtureFile), []byte(WorkflowFixtureBaseline), 0600); err != nil {
		return err
	}
	if _, err := f.git(ctx, f.source, "add", "--", WorkflowFixtureFile); err != nil {
		return err
	}
	if _, err := f.git(ctx, f.source, "-c", "user.name=Cairn WorkflowFixture", "-c", "user.email=fixture@example.invalid", "commit", "--quiet", "--no-gpg-sign", "-m", "seed offline fixture"); err != nil {
		return err
	}
	value, err := f.git(ctx, f.source, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return err
	}
	f.commit = strings.TrimSpace(value)
	if len(f.commit) != 40 && len(f.commit) != 64 {
		return errors.New("invalid isolated fixture commit")
	}
	if _, err := f.git(ctx, f.source, "worktree", "add", "--quiet", "--detach", f.workspace, f.commit); err != nil {
		return err
	}
	return f.check(ctx, "", WorkflowFixtureBaseline)
}

// Workspace 返回合成的工具视图根路径，不返回基线仓库。
func (f *WorkflowFixture) Workspace() string { return f.workspace }

// StateDir 返回不在工具视图内的工作流状态目录。
func (f *WorkflowFixture) StateDir() string { return f.state }

// BaseCommit 是实际冻结的 Git 提交标识，不能替代内容核对。
func (f *WorkflowFixture) BaseCommit() string { return f.commit }

// VerifyBaseline 在接受审批后和发送工具调用前校验基线与干净工作树。
func (f *WorkflowFixture) VerifyBaseline(ctx context.Context) error {
	return f.check(ctx, "", WorkflowFixtureBaseline)
}

// VerifyResult 校验基线未动，且隔离检出只发生预期的单文件改动。
func (f *WorkflowFixture) VerifyResult(ctx context.Context) error {
	return f.check(ctx, " M "+WorkflowFixtureFile+"\x00", WorkflowFixtureReviewed)
}

// check 同时验证 Git 身份、状态范围和文件实际内容，不能以 clean 代替完整性。
func (f *WorkflowFixture) check(ctx context.Context, changed, expected string) error {
	for _, entry := range []struct{ dir, status, value string }{{f.source, "", WorkflowFixtureBaseline}, {f.workspace, changed, expected}} {
		head, err := f.git(ctx, entry.dir, "rev-parse", "--verify", "HEAD^{commit}")
		if err != nil {
			return err
		}
		if strings.TrimSpace(head) != f.commit {
			return errors.New("isolated fixture Git identity changed")
		}
		status, err := f.git(ctx, entry.dir, "status", "--porcelain=v1", "-z", "--untracked-files=all", "--ignored")
		if err != nil {
			return err
		}
		if status != entry.status {
			return errors.New("isolated fixture contains an unexpected change")
		}
		path := filepath.Join(entry.dir, WorkflowFixtureFile)
		st, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if !st.Mode().IsRegular() || st.Size() != int64(len(entry.value)) {
			return errors.New("isolated fixture file identity changed")
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if string(data) != entry.value {
			return errors.New("isolated fixture contents changed")
		}
	}
	return nil
}

// Close 仅在工作树是已知干净或精确结果时清理；其余由调用者保留现场检查。
func (f *WorkflowFixture) Close() error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := f.check(ctx, "", WorkflowFixtureBaseline); err != nil {
		if verified := f.VerifyResult(ctx); verified != nil {
			return errors.Join(err, verified)
		}
		if err := os.WriteFile(filepath.Join(f.workspace, WorkflowFixtureFile), []byte(WorkflowFixtureBaseline), 0600); err != nil {
			return err
		}
	}
	if err := f.check(ctx, "", WorkflowFixtureBaseline); err != nil {
		return err
	}
	if _, err := f.git(ctx, f.source, "worktree", "remove", f.workspace); err != nil {
		return err
	}
	return os.RemoveAll(f.root)
}

// git 在已拥有的目录中执行固定参数，不从 PATH、用户配置或仓库外输入派发。
func (f *WorkflowFixture) git(ctx context.Context, dir string, args ...string) (string, error) {
	command := exec.CommandContext(ctx, workflowFixtureGitBinary, append([]string{"-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false", "-c", "core.autocrlf=false", "-C", dir}, args...)...)
	command.Env = []string{"HOME=" + f.home, "PATH=/usr/bin:/bin", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0", "LC_ALL=C"}
	out, err := command.Output()
	if err != nil {
		return "", fmt.Errorf("isolated fixture Git %s: %w", args[0], err)
	}
	return string(out), nil
}
