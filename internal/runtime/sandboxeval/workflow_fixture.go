// [INPUT]: 内建的合成文件与本机 Git。
// [OUTPUT]: 可核对基线与撤除的 detached worktree、显式生成的独立合成候选。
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

// FixtureCandidate 只表示本次离线排练生成的 Git 对象及独立物化目录，不是发布许可。
type FixtureCandidate struct {
	Parent, Tree, Commit, View, FileMode string
}

// CreateCandidate 只在新建私有目录内写合成对象，不在原工作树暂存或提交。
// binding 仅作为本次证据的关联标记；实际 Git 内容和版本必须独立核对。
func (f *WorkflowFixture) CreateCandidate(ctx context.Context, binding [32]byte) (FixtureCandidate, error) {
	var empty FixtureCandidate
	if err := f.VerifyResult(ctx); err != nil {
		return empty, err
	}
	st, err := os.Lstat(filepath.Join(f.workspace, WorkflowFixtureFile))
	if err != nil || (st.Mode() != 0600 && st.Mode() != 0644) {
		return empty, errors.New("unsupported isolated candidate file mode")
	}
	root := filepath.Join(f.root, "candidate")
	repo, view := filepath.Join(root, "objects.git"), filepath.Join(root, "view")
	for _, dir := range []string{root, repo, view} {
		if err := os.Mkdir(dir, 0700); err != nil {
			return empty, err
		}
	}
	if _, err := f.git(ctx, repo, "init", "--quiet", "--bare", "--template=", "--initial-branch=reviewed"); err != nil {
		return empty, err
	}
	// 只重建固定的单文件树，父提交的原始正文必须能在这里还原同一身份。
	baseline, err := f.candidateTree(ctx, repo, WorkflowFixtureBaseline)
	if err != nil {
		return empty, err
	}
	raw, err := f.git(ctx, f.source, "--no-replace-objects", "cat-file", "commit", f.commit)
	if err != nil || len(raw) > 1024 || !strings.HasPrefix(raw, "tree "+baseline+"\nauthor ") {
		return empty, errors.New("isolated candidate baseline tree mismatch")
	}
	parent, err := f.gitInput(ctx, repo, raw, "hash-object", "-w", "-t", "commit", "--stdin")
	if err != nil || parent != f.commit+"\n" {
		return empty, errors.New("isolated candidate parent mismatch")
	}
	tree, err := f.candidateTree(ctx, repo, WorkflowFixtureReviewed)
	if err != nil {
		return empty, err
	}
	message := fmt.Sprintf("offline fixture candidate sha256:%x", binding)
	id, err := f.git(ctx, repo, "-c", "user.name=Cairn WorkflowFixture", "-c", "user.email=fixture@example.invalid", "commit-tree", tree, "-p", f.commit, "-m", message)
	if err != nil {
		return empty, err
	}
	commit := strings.TrimSuffix(id, "\n")
	if _, err := f.git(ctx, repo, "update-ref", "refs/heads/reviewed", commit, ""); err != nil {
		return empty, err
	}
	head, err := f.git(ctx, repo, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil || head != id {
		return empty, errors.New("isolated candidate commit mismatch")
	}
	actual, err := f.git(ctx, repo, "--no-replace-objects", "cat-file", "commit", commit)
	if err != nil || len(actual) > 1024 || !strings.HasPrefix(actual, "tree "+tree+"\nparent "+f.commit+"\nauthor ") || !strings.HasSuffix(actual, "\n\n"+message+"\n") {
		return empty, errors.New("isolated candidate lineage mismatch")
	}
	data, err := f.git(ctx, repo, "--no-replace-objects", "cat-file", "blob", commit+":"+WorkflowFixtureFile)
	if err != nil || data != WorkflowFixtureReviewed {
		return empty, errors.New("isolated candidate file mismatch")
	}
	// Git 的 100644 无法区分 0600 与 0644，按锁内实测权限还原，再由 App 比对完整观察值。
	file, err := os.OpenFile(filepath.Join(view, WorkflowFixtureFile), os.O_WRONLY|os.O_CREATE|os.O_EXCL, st.Mode().Perm())
	if err != nil {
		return empty, err
	}
	_, err = file.WriteString(data)
	if err := errors.Join(err, file.Close()); err != nil {
		return empty, err
	}
	return FixtureCandidate{Parent: f.commit, Tree: tree, Commit: commit, View: view, FileMode: fmt.Sprintf("%04o", st.Mode().Perm())}, nil
}

// candidateTree 在本次隔离对象库内生成唯一文件的树，不读取工作树索引。
func (f *WorkflowFixture) candidateTree(ctx context.Context, repo, value string) (string, error) {
	blob, err := f.gitInput(ctx, repo, value, "hash-object", "-w", "--stdin")
	if err != nil {
		return "", err
	}
	entry := "100644 blob " + strings.TrimSuffix(blob, "\n") + "\t" + WorkflowFixtureFile + "\n"
	tree, err := f.gitInput(ctx, repo, entry, "mktree")
	return strings.TrimSuffix(tree, "\n"), err
}

// Close 仅在工作树是已知干净或精确结果时清理；其余由调用者保留现场检查。
func (f *WorkflowFixture) Close() error {
	// 独立候选可能只写了一部分，不能凭原工作树干净就递归删除未知内容。
	if _, err := os.Lstat(filepath.Join(f.root, "candidate")); !errors.Is(err, os.ErrNotExist) {
		return errors.New("isolated candidate directory retained for inspection")
	}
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
	return f.gitInput(ctx, dir, "", args...)
}

// gitInput 只向内建 Git 命令传递合成文件或固定基线的对象正文。
func (f *WorkflowFixture) gitInput(ctx context.Context, dir, input string, args ...string) (string, error) {
	command := exec.CommandContext(ctx, workflowFixtureGitBinary, append([]string{"-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false", "-c", "core.autocrlf=false", "-C", dir}, args...)...)
	if input != "" {
		command.Stdin = strings.NewReader(input)
	}
	command.Env = []string{"HOME=" + f.home, "PATH=/usr/bin:/bin", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0", "LC_ALL=C"}
	out, err := command.Output()
	if err != nil {
		return "", fmt.Errorf("isolated fixture Git %s: %w", args[0], err)
	}
	return string(out), nil
}
