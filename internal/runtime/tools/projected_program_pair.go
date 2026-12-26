//go:build darwin || linux

// [INPUT]: 独立 Git-free 视图、冻结命令与 Docker 身份。
// [OUTPUT]: 源文件核对和单次程序运行的有界观察。
// [POS]: 不认证任务验收，拒绝隔离降级。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package tools

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/fxbin/cairn/internal/contract"
)

var (
	errProjectedPairViewV1   = errors.New("projected verification view unavailable or changed")
	errProjectedPairDockerV1 = fmt.Errorf("explicit projected Docker isolation unavailable: %w", errors.ErrUnsupported)
	errProjectedPairResultV1 = errors.New("projected verification observation incomplete or unknown")
)

// projectedPairSHA256V1 为原始字节生成规范摘要，不处理或保存正文。
func projectedPairSHA256V1(b []byte) string {
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// projectedPairBaselineV1 只接受原有有界、排除保护内容的冻结基线。
func projectedPairBaselineV1(expected ProjectedGitBaseline) bool {
	return deliveryOID.MatchString(expected.Base) && strings.Trim(expected.Base, "0") != "" &&
		deliveryOID.MatchString(expected.Tree) && strings.Trim(expected.Tree, "0") != "" &&
		expected.Projection == "protected-absent-v1" && projectedPairDigestV1(expected.Observation) &&
		projectedPairDigestV1(expected.ProtectedDigest) && expected.Files > 0 && expected.Files <= 2048 &&
		expected.Bytes >= 0 && expected.Bytes <= 24<<20 && expected.Omitted >= 0
}

// InspectProjectedProgramSourceFilesV1 从原已有的同一次 Git/可见内容核对中返回
// 完整的可见文件摘要清单。不创建临时视图，不打开被保护条目，不调用 Docker。
func InspectProjectedProgramSourceFilesV1(ctx context.Context, workspace Workspace, expected ProjectedGitBaseline) ([]ProjectedProgramPairFileV1, error) {
	if !projectedPairBaselineV1(expected) {
		return nil, errProjectedPairViewV1
	}
	canonical, source, err := projectedViewSource(workspace.Root)
	if err != nil || canonical != workspace.Root {
		return nil, errProjectedPairViewV1
	}
	capture := projectedBaselineCapture{source: source}
	baseline, err := workspace.checkProjectedGitBaseline(ctx, expected.Base, &capture)
	if err != nil || baseline != expected {
		return nil, errors.Join(errProjectedPairViewV1, err)
	}
	inv := capture.inventory
	files := make([]ProjectedProgramPairFileV1, 0, expected.Files)
	var total int64
	for name := range inv.modes {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		entry, ok := inv.allowed[name]
		if !ok || workspace.excludedFromProjectedView(name) || workspace.Ignore(name) {
			return nil, errProjectedPairViewV1
		}
		if entry.mode == "40000" {
			continue
		}
		mode, oid, ok := strings.Cut(inv.index[name], " ")
		object, found := inv.objects[oid]
		if !ok || !found || object.kind != "blob" || entry.oid != oid || entry.mode != mode ||
			(mode != "100644" && mode != "100755") {
			return nil, errProjectedPairViewV1
		}
		n := int64(len(object.body))
		total += n
		files = append(files, ProjectedProgramPairFileV1{Path: filepath.ToSlash(name), Mode: mode, Bytes: n, SHA256: projectedPairSHA256V1(object.body)})
	}
	if len(files) != expected.Files || total != expected.Bytes {
		return nil, errProjectedPairViewV1
	}
	slices.SortFunc(files, func(a, b ProjectedProgramPairFileV1) int { return strings.Compare(a.Path, b.Path) })
	return files, nil
}

// InspectProjectedProgramPairFilesV1 核对已独立材料化的实际视图，只返回完整可见
// 相对文件清单。由调用方持有专用父目录，视图锁阻止并发 Close，不产生执行许可。
func InspectProjectedProgramPairFilesV1(ctx context.Context, view *ProjectedRunView, expected ProjectedGitBaseline) ([]ProjectedProgramPairFileV1, error) {
	if view == nil {
		return nil, errProjectedPairViewV1
	}
	view.mu.Lock()
	defer view.mu.Unlock()
	files, _, err := inspectProjectedPairViewLockedV1(ctx, view, expected)
	return files, err
}

// inspectProjectedPairViewLockedV1 以根句柄读取，保持原 Observation 编码，并拒绝
// 额外链接、隐藏目录、硬链接、特殊文件、大小及物理身份漂移。
func inspectProjectedPairViewLockedV1(ctx context.Context, view *ProjectedRunView, expected ProjectedGitBaseline) ([]ProjectedProgramPairFileV1, string, error) {
	if view.parent == nil || view.readPin != nil || !projectedPairBaselineV1(expected) {
		return nil, "", errProjectedPairViewV1
	}
	current, err := view.parent.Lstat(view.name)
	if err != nil || !os.SameFile(view.info, current) || !current.IsDir() || current.Mode().Perm() != 0700 {
		return nil, "", errProjectedPairViewV1
	}
	pathInfo, err := os.Lstat(view.path)
	canonical, canonicalErr := filepath.EvalSymlinks(view.path)
	if err != nil || canonicalErr != nil || canonical != view.path || !os.SameFile(current, pathInfo) {
		return nil, "", errProjectedPairViewV1
	}
	root, err := view.parent.OpenRoot(view.name)
	if err != nil {
		return nil, "", errProjectedPairViewV1
	}
	defer root.Close()
	start, err := root.Stat(".")
	if err != nil || !os.SameFile(view.info, start) {
		return nil, "", errProjectedPairViewV1
	}
	ws := (Workspace{Root: view.path}).ObservationView(nil)
	files := make([]ProjectedProgramPairFileV1, 0, expected.Files)
	entries := make([]string, 0, expected.Files)
	var total int64
	err = fs.WalkDir(root.FS(), ".", func(name string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil || ctx.Err() != nil {
			return errors.Join(errProjectedPairViewV1, ctx.Err())
		}
		if name == "." {
			return nil
		}
		if len(entries) >= 2048 || !filepath.IsLocal(name) || filepath.Clean(name) != name ||
			ws.Ignore(name) || ws.excludedFromProjectedView(name) {
			return errProjectedPairViewV1
		}
		info, err := root.Lstat(name)
		if err != nil || info.Mode()&(os.ModeSymlink|os.ModeSetgid|os.ModeSetuid|os.ModeSticky) != 0 {
			return errProjectedPairViewV1
		}
		mode := info.Mode().Perm()
		if info.IsDir() {
			if mode != 0700 && mode != 0755 {
				return errProjectedPairViewV1
			}
			entries = append(entries, observationDirectory(mode, filepath.ToSlash(name)))
			return nil
		}
		st, ok := info.Sys().(*syscall.Stat_t)
		if !ok || st.Nlink != 1 || !info.Mode().IsRegular() || info.Size() < 0 ||
			info.Size() > 4<<20 || info.Size() > expected.Bytes-total ||
			(mode != 0600 && mode != 0644 && mode != 0700 && mode != 0755) {
			return errProjectedPairViewV1
		}
		f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
		if err != nil {
			return errProjectedPairViewV1
		}
		opened, statErr := f.Stat()
		if statErr != nil || !os.SameFile(info, opened) || opened.Mode() != info.Mode() || opened.Size() != info.Size() ||
			!opened.ModTime().Equal(info.ModTime()) {
			_ = f.Close()
			return errProjectedPairViewV1
		}
		h := sha256.New()
		n, readErr := io.CopyN(h, f, info.Size()+1)
		end, endErr := f.Stat()
		closeErr := f.Close()
		after, afterErr := root.Lstat(name)
		if !errors.Is(readErr, io.EOF) || closeErr != nil || endErr != nil || afterErr != nil ||
			n != info.Size() || !os.SameFile(info, end) || !os.SameFile(info, after) ||
			after.Mode() != info.Mode() || after.Size() != info.Size() || !info.ModTime().Equal(after.ModTime()) ||
			!info.ModTime().Equal(end.ModTime()) || info.Size() != end.Size() || info.Mode() != end.Mode() {
			return errProjectedPairViewV1
		}
		total += n
		gitMode := "100644"
		if mode&0100 != 0 {
			gitMode = "100755"
		}
		digest := h.Sum(nil)
		relative := filepath.ToSlash(name)
		entries = append(entries, observationFile(mode, relative, digest))
		files = append(files, ProjectedProgramPairFileV1{Path: relative, Bytes: n, Mode: gitMode, SHA256: "sha256:" + hex.EncodeToString(digest)})
		return nil
	})
	if err != nil {
		return nil, "", err
	}
	obs := observationDigest(entries)
	end, err := view.parent.Lstat(view.name)
	pathInfo, pathErr := os.Lstat(view.path)
	if err != nil || pathErr != nil || !os.SameFile(view.info, end) || !os.SameFile(view.info, pathInfo) ||
		len(files) != expected.Files || total != expected.Bytes || obs != expected.Observation || ctx.Err() != nil {
		return nil, obs, errors.Join(errProjectedPairViewV1, ctx.Err())
	}
	slices.SortFunc(files, func(a, b ProjectedProgramPairFileV1) int { return strings.Compare(a.Path, b.Path) })
	return files, obs, nil
}

// RunProjectedProgramCommandV1 仅在调用方拥有并原子领取的两个独立视图之一运行
// 明确的单个命令索引。调用方负责双 worker 共同等待、关闭各自视图及上层证据追加。
// 不创建任务、无需也不接受普通 Provider、通用 Docker 默认配置或未知重派权限。
func RunProjectedProgramCommandV1(ctx context.Context, view *ProjectedRunView, expected ProjectedGitBaseline, frozen, current ProjectedProgramPairProfileV1, commands []contract.VerificationCommandSpec, commandIndex int) (receipt ProjectedProgramPairCommandReceiptV1, output []byte, err error) {
	receipt = ProjectedProgramPairCommandReceiptV1{CommandIndex: commandIndex, ExitCode: -1, Outcome: "not_started"}
	if err := ValidateProjectedProgramPairProfileV1(frozen, current, commands); err != nil {
		return receipt, nil, err
	}
	if commandIndex < 0 || commandIndex >= projectedPairCommandsV1 || view == nil || ctx.Err() != nil {
		return receipt, nil, errors.Join(errProjectedPairProfileV1, ctx.Err())
	}
	spec := commands[commandIndex]
	a, err := projectedPairArgumentsV1(spec)
	if err != nil {
		return receipt, nil, err
	}
	receipt.ID, receipt.ArgumentsSHA256 = spec.ID, projectedPairSHA256V1(spec.Arguments)
	receipt.ImageID, receipt.DaemonID = frozen.ImageID, frozen.DockerDaemonID
	view.mu.Lock()
	defer view.mu.Unlock()
	_, obs, err := inspectProjectedPairViewLockedV1(ctx, view, expected)
	receipt.BeforeObservation = obs
	if err != nil {
		return receipt, nil, err
	}
	defer func() {
		_, after, observeErr := inspectProjectedPairViewLockedV1(context.Background(), view, expected)
		receipt.AfterObservation = after
		if observeErr != nil || after != receipt.BeforeObservation {
			receipt.Outcome = "unknown"
			receipt.OutputSHA256, receipt.OutputBytes, output = "", 0, nil
			err = errors.Join(err, errProjectedPairViewV1, observeErr)
		}
	}()
	if strings.ContainsAny(view.path, ",\"") || strings.ContainsFunc(view.path, unicode.IsControl) {
		return receipt, nil, errProjectedPairViewV1
	}
	d, err := newProjectedPairDockerV1(view.parent.Name(), frozen)
	if err != nil {
		return receipt, nil, err
	}
	defer func() {
		if closeErr := d.close(); closeErr != nil {
			receipt.Outcome = "unknown"
			receipt.OutputSHA256, receipt.OutputBytes, output = "", 0, nil
			err = errors.Join(err, closeErr)
		}
	}()
	if err := d.daemon(ctx); err != nil {
		return receipt, nil, err
	}
	if err := d.image(ctx); err != nil {
		return receipt, nil, err
	}
	name := "cairn-project-pair-" + rand.Text()
	filter := "name=" + name
	if !d.absent(ctx, filter) {
		return receipt, nil, errProjectedPairDockerV1
	}
	raw, createErr := d.control(ctx, d.createArgs(view.path, name, a)...)
	id := strings.TrimSpace(string(raw))
	if createErr != nil || !projectedPairContainerIDV1(id) {
		// 未获 create ACK：仅从实际唯一标签、名称和完整 ID 核对自己的容器后回收；
		// 不猜测已经启动，不因查询失败判定不存在。
		receipt.Outcome = "unknown"
		if d.daemon(context.Background()) == nil {
			if v, inspectErr := d.inspect(context.Background(), name); inspectErr == nil && projectedPairOwnerV1(v, "", name, frozen.ImageID) {
				receipt.ContainerID = v.ID
				receipt.Started = projectedPairStartedV1(v)
				receipt.ContainerRemoved = d.removeOwned(v.ID, name)
				if receipt.ContainerRemoved && projectedPairCreatedV1(v) {
					receipt.Outcome = "not_started"
				}
			}
			// create 返回不确定时，即使此刻列表为空，也不能证明 daemon 不会稍后完成创建。
		}
		return receipt, nil, errProjectedPairDockerV1
	}
	// 在任何工作负载启动前，须用真实 inspect 确认此容器和全部运行安全属性。
	receipt.ContainerID = id
	before, inspectErr := d.inspect(ctx, id)
	if inspectErr != nil || !projectedPairOwnerV1(before, id, name, frozen.ImageID) {
		receipt.Outcome = "unknown"
		return receipt, nil, errProjectedPairDockerV1
	}
	cleanupAttempted := false
	removeContainer := func() bool {
		if !cleanupAttempted {
			cleanupAttempted = true
			receipt.ContainerRemoved = d.removeOwned(id, name)
		}
		return receipt.ContainerRemoved
	}
	defer func() {
		if !cleanupAttempted {
			removeContainer()
		}
		if !receipt.ContainerRemoved {
			receipt.Outcome = "unknown"
			receipt.OutputSHA256, receipt.OutputBytes, output = "", 0, nil
			err = errors.Join(err, errProjectedPairDockerV1)
		}
	}()
	if !validProjectedPairContainerV1(before, frozen, a, view.path, id, name) || !projectedPairCreatedV1(before) {
		receipt.Started = projectedPairStartedV1(before)
		if !projectedPairCreatedV1(before) {
			receipt.Outcome = "unknown"
		}
		return receipt, nil, errProjectedPairDockerV1
	}
	receipt.MountVerified = true
	if err := d.daemon(ctx); err != nil {
		return receipt, nil, err
	}
	if err := d.checkFiles(); err != nil {
		return receipt, nil, err
	}
	_, beforeStart, observeErr := inspectProjectedPairViewLockedV1(ctx, view, expected)
	if observeErr != nil || beforeStart != receipt.BeforeObservation {
		return receipt, nil, errors.Join(errProjectedPairViewV1, observeErr)
	}
	if ctx.Err() != nil {
		return receipt, nil, ctx.Err()
	}
	fresh, freshErr := d.inspect(ctx, id)
	if freshErr != nil || !validProjectedPairContainerV1(fresh, frozen, a, view.path, id, name) || !projectedPairCreatedV1(fresh) {
		receipt.Outcome = "unknown"
		receipt.MountVerified = false
		return receipt, nil, errProjectedPairDockerV1
	}
	// 工作负载只能通过现有有界进程、取消、回收实现。formatter 合并两路原始字节，
	// 不回显正文；截断/未知终态不返回可当作完整制品的输出。
	var captured []byte
	var capturedCode string
	var capturedExit = -1
	var formatted bool
	format := func(data execCommandOutput, code string, count int64) contract.ToolResult {
		formatted, capturedCode, capturedExit = true, code, data.ExitCode
		receipt.OutputCapped = data.OutputCapped
		if !data.OutputCapped && data.Stderr == "" && int64(len(data.Stdout)) == count &&
			count >= 0 && count <= int64(a.MaxOutputBytes) {
			captured = append([]byte{}, []byte(data.Stdout)...)
		}
		result := contract.ToolSuccess(struct{}{}, "", count, "", data.OutputCapped)
		if code != "ok" {
			result.OK, result.Code = false, code
		}
		return result
	}
	observeTerminal := func(v projectedPairContainerV1) {
		receipt.Started = receipt.Started || projectedPairStartedV1(v)
		receipt.Terminal = projectedPairTerminalV1(v)
		if receipt.Terminal {
			receipt.ExitCode = v.State.ExitCode
		}
	}
	cleanup := func() error {
		v, e := d.inspect(context.Background(), id)
		if e == nil && validProjectedPairContainerV1(v, frozen, a, view.path, id, name) {
			observeTerminal(v)
		} else {
			receipt.MountVerified = false
		}
		if !removeContainer() {
			return errProjectedPairDockerV1
		}
		return nil
	}
	receipt.Outcome = "unknown"
	result := runCommandShared(ctx, a, ExecBackendDocker, d.command("container", "start", "--attach", id), cleanup, 2*time.Second, nil, format)
	if !cleanupAttempted {
		after, e := d.inspect(context.Background(), id)
		if e != nil || !validProjectedPairContainerV1(after, frozen, a, view.path, id, name) {
			receipt.MountVerified = false
		} else {
			observeTerminal(after)
		}
		removeContainer()
	}
	receipt.RuntimeVerified = d.daemon(context.Background()) == nil && d.image(context.Background()) == nil
	if !receipt.RuntimeVerified || !receipt.MountVerified || !receipt.ContainerRemoved || result.Code == contract.CodeTerminationUnconfirmed {
		return receipt, nil, errProjectedPairResultV1
	}
	if capturedCode == "cancelled" || ctx.Err() != nil {
		receipt.Outcome = "cancelled"
		return receipt, nil, errProjectedPairResultV1
	}
	if !receipt.Started || !receipt.Terminal || !formatted || receipt.ExitCode != capturedExit {
		return receipt, nil, errProjectedPairResultV1
	}
	if receipt.OutputCapped || captured == nil {
		receipt.Outcome = "failed"
		return receipt, nil, errProjectedPairResultV1
	}
	receipt.OutputSHA256, receipt.OutputBytes = projectedPairSHA256V1(captured), int64(len(captured))
	if receipt.ExitCode > 0 && !result.OK && result.Code == "nonzero_exit" && capturedCode == "nonzero_exit" {
		// 已确认终态业务失败；Go error 仅代表不能信任或完整关联的观察。
		receipt.Outcome = "failed"
		return receipt, captured, nil
	}
	if receipt.ExitCode != 0 || !result.OK || capturedCode != "ok" {
		receipt.OutputSHA256, receipt.OutputBytes = "", 0
		return receipt, nil, errProjectedPairResultV1
	}
	receipt.Outcome = "completed"
	return receipt, captured, nil
}
