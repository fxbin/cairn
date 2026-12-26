//go:build darwin || linux

// [INPUT]: 已冻结的投影基线，以及调用方专用、与控制工作区不相交的临时父目录。
// [OUTPUT]: 全新、独立、无 Git 元数据的已验可见文件视图。
// [POS]: 仅物化本地内容与可选的内部只读文件身份，不构成进程隔离、执行准入或历史证据。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package tools

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
)

// ProjectedRunView 拥有一份全新的可见副本及其清理句柄。调用方须保持临时父目录专用，
// 保证只有自身能写入（包括 ACL、挂载和同一身份的其它进程），视图不是沙箱或自动验收凭证。
type ProjectedRunView struct {
	path    string
	parent  *os.Root
	name    string
	info    os.FileInfo
	mu      sync.Mutex
	readPin *projectedReadIdentity
}

// Path 返回物化的可见根，不包含控制工作区或 Git 对象目录。
func (view *ProjectedRunView) Path() string { return view.path }

// Close 先撤销未消费的读取绑定，再按目录身份清理；清理失败仍可重试删除。
func (view *ProjectedRunView) Close() error { return view.close(false) }

// CloseAndDiscard 尝试一次按身份清理；即使删除失败也终止句柄所有权，不再允许重试。
func (view *ProjectedRunView) CloseAndDiscard() error { return view.close(true) }

// close 在持锁时撤销读取绑定，并按调用者是否保留所有权处理清理失败。
func (view *ProjectedRunView) close(discard bool) error {
	view.mu.Lock()
	defer view.mu.Unlock()
	view.readPin = nil
	if view.parent == nil {
		return nil
	}
	info, err := view.parent.Lstat(view.name)
	if err != nil || !os.SameFile(view.info, info) {
		_ = view.parent.Close()
		view.parent = nil
		return errProjectedViewCleanup
	}
	if err := view.parent.RemoveAll(view.name); err != nil {
		if discard {
			_ = view.parent.Close()
			view.parent = nil
		}
		return errProjectedViewCleanup
	}
	err = view.parent.Close()
	view.parent = nil
	if err != nil {
		return errProjectedViewCleanup
	}
	return nil
}

var (
	errProjectedViewParent  = errors.New("projected view requires a separate private temporary parent")
	errProjectedViewWrite   = errors.New("could not materialize projected view")
	errProjectedViewCleanup = errors.New("could not clean up projected view")
)

// MaterializeProjectedRunView 在调用方专用父目录中物化一份可见副本。必须传入已经冻结的完整
// 基线；源工作区需由调用方独占并持有其锁。文件仅取自同一次核对的内存字节，不再次读源；
// 受保护条目只核对 Git 元数据。失败时不返回路径，也不会回退到控制工作区。
func (workspace Workspace) MaterializeProjectedRunView(ctx context.Context, privateParent string, expected ProjectedGitBaseline) (*ProjectedRunView, error) {
	return workspace.materializeProjectedRunView(ctx, privateParent, expected, nil)
}

// materializeProjectedRunView 可在同一冻结库存中绑定一条独立选定的只读文件身份。
func (workspace Workspace) materializeProjectedRunView(ctx context.Context, privateParent string, expected ProjectedGitBaseline, approved *projectedReadIdentity) (_ *ProjectedRunView, err error) {
	if expected.Projection != "protected-absent-v1" || expected.Observation == "" || expected.ProtectedDigest == "" {
		return nil, errDeliveryMismatch
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	canonical, source, err := projectedViewSource(workspace.Root)
	if err != nil {
		return nil, err
	}
	workspace.Root = canonical
	parent, err := openProjectedViewParent(canonical, privateParent, source)
	if err != nil {
		return nil, err
	}
	keepParent := false
	defer func() {
		if !keepParent {
			_ = parent.Close()
		}
	}()

	capture := projectedBaselineCapture{source: source}
	baseline, err := workspace.checkProjectedGitBaseline(ctx, expected.Base, &capture)
	if err != nil {
		return nil, err
	}
	if baseline != expected {
		return nil, errDeliveryMismatch
	}
	var pin *projectedReadIdentity
	if approved != nil {
		identity := *approved
		if !capture.inventory.matchesProjectedRead(identity) {
			return nil, errProjectedRead
		}
		pin = &identity
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	name := ".cairn-view-" + rand.Text()
	if err := parent.Mkdir(name, 0700); err != nil {
		return nil, errProjectedViewWrite
	}
	viewInfo, statErr := parent.Lstat(name)
	if statErr != nil || !viewInfo.IsDir() {
		return nil, errors.Join(errProjectedViewWrite, errProjectedViewCleanup)
	}
	defer func() {
		if !keepParent {
			current, statErr := parent.Lstat(name)
			if statErr != nil || !os.SameFile(viewInfo, current) || parent.RemoveAll(name) != nil {
				err = errors.Join(err, errProjectedViewCleanup)
			}
		}
	}()

	root, err := parent.OpenRoot(name)
	if err != nil {
		return nil, errProjectedViewWrite
	}
	defer root.Close()
	info, err := root.Stat(".")
	if err != nil || !os.SameFile(viewInfo, info) || info.Mode().Perm() != 0700 {
		return nil, errProjectedViewWrite
	}
	if err := writeProjectedView(ctx, root, capture.inventory); err != nil {
		return nil, err
	}
	path := filepath.Join(parent.Name(), name)
	if current, err := os.Lstat(path); err != nil || !os.SameFile(viewInfo, current) {
		return nil, errProjectedViewWrite
	}
	view := workspace.ObservationView(nil)
	view.Root = path
	if _, err := root.Lstat(".git"); !errors.Is(err, os.ErrNotExist) {
		return nil, errProjectedViewWrite
	}
	if actual, err := view.Observation(); err != nil || actual != baseline.Observation {
		return nil, errProjectedViewWrite
	}
	if current, err := os.Lstat(path); err != nil || !os.SameFile(viewInfo, current) {
		return nil, errProjectedViewWrite
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if current, err := os.Lstat(workspace.Root); err != nil || !os.SameFile(source, current) {
		return nil, errDeliveryLayout
	}
	keepParent = true
	return &ProjectedRunView{path: path, parent: parent, name: name, info: viewInfo, readPin: pin}, nil
}

// projectedViewSource 重新规范化传入的源，并保留供打开时复核的目录身份。
func projectedViewSource(path string) (string, os.FileInfo, error) {
	if !filepath.IsAbs(path) {
		return "", nil, errDeliveryLayout
	}
	raw, err := os.Lstat(path)
	if err != nil || !raw.IsDir() {
		return "", nil, errDeliveryLayout
	}
	canonical, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", nil, errDeliveryLayout
	}
	actual, err := os.Lstat(canonical)
	if err != nil || !os.SameFile(raw, actual) {
		return "", nil, errDeliveryLayout
	}
	return canonical, actual, nil
}

// openProjectedViewParent 校验目录身份、Unix 权限和与源目录双向不相交。
func openProjectedViewParent(workspaceRoot, parentPath string, source os.FileInfo) (*os.Root, error) {
	if !filepath.IsAbs(parentPath) {
		return nil, errProjectedViewParent
	}
	raw, err := os.Lstat(parentPath)
	if err != nil || !raw.IsDir() || raw.Mode().Perm() != 0700 || raw.Mode()&(os.ModeSetgid|os.ModeSetuid|os.ModeSticky) != 0 {
		return nil, errProjectedViewParent
	}
	owner, ok := raw.Sys().(*syscall.Stat_t)
	if !ok || uint32(owner.Uid) != uint32(os.Geteuid()) {
		return nil, errProjectedViewParent
	}
	canonical, err := filepath.EvalSymlinks(parentPath)
	if err != nil {
		return nil, errProjectedViewParent
	}
	parent, err := os.OpenRoot(canonical)
	if err != nil {
		return nil, errProjectedViewParent
	}
	actual, err := parent.Stat(".")
	if err != nil || !os.SameFile(raw, actual) ||
		!projectedViewDisjoint(canonical, source) || !projectedViewDisjoint(workspaceRoot, actual) {
		_ = parent.Close()
		return nil, errProjectedViewParent
	}
	return parent, nil
}

// projectedViewDisjoint 按目录身份查祖先，避免 macOS 路径大小写别名改变比较结果。
func projectedViewDisjoint(path string, other os.FileInfo) bool {
	for {
		info, err := os.Stat(path)
		if err != nil || os.SameFile(info, other) {
			return false
		}
		parent := filepath.Dir(path)
		if parent == path {
			return true
		}
		path = parent
	}
}

// writeProjectedView 只创建库存记录的目录和常规文件，不复制链接或其它元数据。
func writeProjectedView(ctx context.Context, root *os.Root, inv deliveryInventory) error {
	names := make([]string, 0, len(inv.modes))
	for name := range inv.modes {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return err
		}
		entry, ok := inv.allowed[name]
		if !ok || !filepath.IsLocal(name) || filepath.Clean(name) != name || inv.workspace.excludedFromProjectedView(name) || inv.workspace.Ignore(name) {
			return errProjectedViewWrite
		}
		mode := inv.modes[name]
		if entry.mode == "40000" {
			if mode != 0700 && mode != 0755 {
				return errProjectedViewWrite
			}
			if err := root.Mkdir(name, 0700); err != nil {
				return errProjectedViewWrite
			}
			dir, err := root.Open(name)
			if err != nil {
				return errProjectedViewWrite
			}
			err = dir.Chmod(mode)
			closeErr := dir.Close()
			if err != nil || closeErr != nil {
				return errProjectedViewWrite
			}
			continue
		}
		if mode != 0600 && mode != 0644 && mode != 0700 && mode != 0755 {
			return errProjectedViewWrite
		}
		indexMode, oid, ok := strings.Cut(inv.index[name], " ")
		blob, found := inv.objects[oid]
		if !ok || !found || entry.mode != indexMode || entry.oid != oid || blob.kind != "blob" {
			return errProjectedViewWrite
		}
		f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return errProjectedViewWrite
		}
		n, writeErr := f.Write(blob.body)
		modeErr := f.Chmod(mode)
		closeErr := f.Close()
		if writeErr != nil || n != len(blob.body) || modeErr != nil || closeErr != nil {
			return errProjectedViewWrite
		}
	}
	return nil
}
