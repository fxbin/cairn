//go:build darwin || linux

// [INPUT]: 由调用方独立冻结并在材料化时绑定的单个可见文件身份。
// [OUTPUT]: 一次只读尝试的字节数及 SHA-256，无路径、正文或授权。
// [POS]: 内部原语；不操作控制工作区，不启动工作流、进程或模型。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package tools

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

const projectedReadMaxBytes int64 = 64 << 10

var errProjectedRead = errors.New("projected approved file read unavailable")

// ProjectedApprovedFile 是调用者从独立公开来源预先冻结的单文件身份，不包含授权声明。
type ProjectedApprovedFile struct {
	Base   string
	Path   string
	SHA256 [sha256.Size]byte
	Mode   os.FileMode
	Bytes  int64
}

// MaterializeProjectedRunViewForApprovedFile 只给独占的物化视图安装一次性读取绑定。
func (workspace Workspace) MaterializeProjectedRunViewForApprovedFile(ctx context.Context, privateParent string, expected ProjectedGitBaseline, approved ProjectedApprovedFile) (*ProjectedRunView, error) {
	if approved.Base == "" || approved.Base != expected.Base || approved.SHA256 == ([sha256.Size]byte{}) ||
		approved.Bytes <= 0 || approved.Bytes > projectedReadMaxBytes || !approved.Mode.IsRegular() ||
		!filepath.IsLocal(approved.Path) || filepath.Clean(approved.Path) != approved.Path {
		return nil, errProjectedRead
	}
	pin := projectedReadIdentity{path: approved.Path, digest: approved.SHA256, mode: approved.Mode, size: approved.Bytes}
	return workspace.materializeProjectedRunView(ctx, privateParent, expected, &pin)
}

// ObserveApprovedFile 消费当前绑定，只返回实际观察的摘要与字节数。
func (view *ProjectedRunView) ObserveApprovedFile(ctx context.Context) (digest string, size int64, err error) {
	observation, err := view.readApprovedFile(ctx)
	if err != nil {
		return "", 0, err
	}
	return fmt.Sprintf("sha256:%x", observation.digest), observation.size, nil
}

// projectedReadIdentity 由上层预先独立选定；材料化不从当前文件反向补全身份。
type projectedReadIdentity struct {
	path   string
	digest [sha256.Size]byte
	mode   os.FileMode
	size   int64
}

// projectedReadObservation 仅用于本地观察，不是授权或执行证据。
type projectedReadObservation struct {
	digest [sha256.Size]byte
	size   int64
}

// matchesProjectedRead 只复用已验投影的同一份内存库存，不额外读源文件或扫描。
func (inv deliveryInventory) matchesProjectedRead(pin projectedReadIdentity) bool {
	if pin.size <= 0 || pin.size > projectedReadMaxBytes || !filepath.IsLocal(pin.path) ||
		filepath.Clean(pin.path) != pin.path || inv.workspace.excludedFromProjectedView(pin.path) || inv.workspace.Ignore(pin.path) {
		return false
	}
	entry, ok := inv.allowed[pin.path]
	if !ok || inv.modes[pin.path] != pin.mode || (entry.mode != "100644" && entry.mode != "100755") {
		return false
	}
	mode, oid, ok := strings.Cut(inv.index[pin.path], " ")
	if !ok || mode != entry.mode || oid != entry.oid {
		return false
	}
	blob, ok := inv.objects[oid]
	return ok && blob.kind == "blob" && int64(len(blob.body)) == pin.size && sha256.Sum256(blob.body) == pin.digest
}

// readApprovedFile 只对当前私有视图绑定的文件尝试一次。成功只回摘要，尝试后不保留读取能力。
func (view *ProjectedRunView) readApprovedFile(ctx context.Context) (projectedReadObservation, error) {
	var zero projectedReadObservation
	view.mu.Lock()
	defer view.mu.Unlock()
	if view.parent == nil || view.readPin == nil {
		return zero, errProjectedRead
	}
	pin := *view.readPin
	view.readPin = nil
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	root, err := view.parent.OpenRoot(view.name)
	if err != nil {
		return zero, errProjectedRead
	}
	defer root.Close()
	dir, err := root.Stat(".")
	if err != nil || !os.SameFile(dir, view.info) {
		return zero, errProjectedRead
	}
	start, err := root.Lstat(pin.path)
	if err != nil || !matchesProjectedReadFile(start, pin) {
		return zero, errProjectedRead
	}
	file, err := root.OpenFile(pin.path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return zero, errProjectedRead
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !matchesProjectedReadFile(opened, pin) || !os.SameFile(start, opened) {
		return zero, errProjectedRead
	}
	h := sha256.New()
	n, err := io.CopyN(h, file, pin.size+1)
	if !errors.Is(err, io.EOF) || n != pin.size || !bytes.Equal(h.Sum(nil), pin.digest[:]) {
		return zero, errProjectedRead
	}
	end, err := root.Lstat(pin.path)
	if err != nil || !matchesProjectedReadFile(end, pin) || !os.SameFile(opened, end) || !opened.ModTime().Equal(end.ModTime()) {
		return zero, errProjectedRead
	}
	dir, err = view.parent.Lstat(view.name)
	if err != nil || !os.SameFile(dir, view.info) {
		return zero, errProjectedRead
	}
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	return projectedReadObservation{digest: pin.digest, size: n}, nil
}

// matchesProjectedReadFile 排除非普通文件、额外硬链接及尺寸或权限变化。
func matchesProjectedReadFile(info os.FileInfo, pin projectedReadIdentity) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Nlink == 1 && info.Mode().IsRegular() &&
		info.Mode() == pin.mode && info.Size() == pin.size
}
