//go:build darwin || linux

// [INPUT]: 已审阅的冻结投影计划、独立代次及调用方独占的空临时目录。
// [OUTPUT]: 清理视图后仅返回绑定摘要，失败不传出路径或正文。
// [POS]: 只检查本地初始视图；不启动工作流、不证明执行或授权。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"

	"github.com/fxbin/cairn/internal/runtime/lock"
	"github.com/fxbin/cairn/internal/runtime/tools"
)

var (
	errProjectedPreview        = errors.New("projected view preview unavailable")
	errProjectedPreviewCleanup = errors.New("projected view preview cleanup failed")
	previewParentName          = regexp.MustCompile(`^cairn-preview-[0-9]+$`)
)

// PreviewProjectedRunView 在既有工作区锁内只读核对冷库中保存的计划，独立观察临时副本后立即清理。
// 调用方分配独立代次，并独占源和以 os.MkdirTemp("/tmp", "cairn-preview-") 创建的父目录
// （含 ACL、挂载和同身份进程）；父目录由调用方释放。代次及摘要均不授予权限。
func (service Service) PreviewProjectedRunView(ctx context.Context, scope TaskScope, id TaskID, anchor TaskPlanReviewAnchor, generation uint64, privateParent string) (string, error) {
	result, err := service.previewProjectedRunView(ctx, scope, id, anchor, generation, privateParent, nil)
	return result.ViewBinding, err
}

// ProjectedFileObservation 只含本地比对结果，不证明来源、运行或授权。
type ProjectedFileObservation struct {
	ViewBinding string `json:"view_binding"`
	SHA256      string `json:"sha256"`
	Bytes       int64  `json:"bytes"`
}

// ObserveApprovedProjectedFile 复用冷态预览边界，仅在锁内读取事先批准的单个可见文件。
// 调用者须先从独立已审的公开基线冻结文件身份，并按预览要求独占源和临时父目录。
func (service Service) ObserveApprovedProjectedFile(ctx context.Context, scope TaskScope, id TaskID, anchor TaskPlanReviewAnchor, generation uint64, privateParent string, approved tools.ProjectedApprovedFile) (ProjectedFileObservation, error) {
	return service.previewProjectedRunView(ctx, scope, id, anchor, generation, privateParent, &approved)
}

// previewProjectedRunView 共享锁、冷态计划核对、独立观察及清理；缺少显式绑定不读取单个文件。
func (service Service) previewProjectedRunView(ctx context.Context, scope TaskScope, id TaskID, anchor TaskPlanReviewAnchor, generation uint64, privateParent string, approved *tools.ProjectedApprovedFile) (result ProjectedFileObservation, err error) {
	if err := ctx.Err(); err != nil {
		return ProjectedFileObservation{}, err
	}
	if generation == 0 || anchor.TaskRevision == 0 || anchor.DefinitionRevision == 0 || !validIssueDigest(anchor.Digest) {
		return ProjectedFileObservation{}, ErrTaskConflict
	}
	scope, hash, err := scope.resolve()
	if err != nil || requireIsolatedVerificationState(scope.Workspace, scope.StateDir) != nil || !validPreviewParent(privateParent, scope.StateDir) {
		return ProjectedFileObservation{}, errProjectedPreview
	}
	lease, err := lock.AcquireExisting(workspaceLockPath(scope.StateDir, hash))
	if err != nil {
		return ProjectedFileObservation{}, errProjectedPreview
	}
	defer func() {
		if lease.Release() != nil {
			result, err = ProjectedFileObservation{}, errProjectedPreviewCleanup
		}
	}()
	ready, current, err := readIssuePlan(ctx, scope, id, anchor)
	if err != nil || ready.ProjectedBaseline == nil || current.WorkspaceHash != hash {
		return ProjectedFileObservation{}, errProjectedPreview
	}
	ws, actual, err := workspaceFor(scope.Workspace, scope.Config)
	if err != nil || actual != hash {
		return ProjectedFileObservation{}, errProjectedPreview
	}
	b := ready.ProjectedBaseline
	expected := tools.ProjectedGitBaseline{
		Base: b.Base, Tree: b.Tree, Observation: b.Observation,
		Files: b.Files, Bytes: b.Bytes, Projection: b.Projection,
		Omitted: b.Omitted, ProtectedDigest: b.ProtectedDigest,
	}
	source := ws.ObservationView(scope.Config.Verification.VolatilePaths)
	var view *tools.ProjectedRunView
	if approved == nil {
		view, err = source.MaterializeProjectedRunView(ctx, privateParent, expected)
	} else {
		view, err = source.MaterializeProjectedRunViewForApprovedFile(ctx, privateParent, expected, *approved)
	}
	if err != nil {
		if !validPreviewParent(privateParent, scope.StateDir) {
			return ProjectedFileObservation{}, errProjectedPreviewCleanup
		}
		return ProjectedFileObservation{}, errProjectedPreview
	}
	closeView := view.Close
	if approved != nil {
		closeView = view.CloseAndDiscard
	}
	defer func() {
		if closeView() != nil || !validPreviewParent(privateParent, scope.StateDir) {
			result, err = ProjectedFileObservation{}, errProjectedPreviewCleanup
		}
	}()
	copyView := ws.ObservationView(nil)
	copyView.Root = view.Path()
	observed, err := copyView.Observation()
	if err != nil {
		return ProjectedFileObservation{}, errProjectedPreview
	}
	meta := ProjectedRunViewMetadata{
		TaskID: id, PlanDigest: anchor.Digest, WorkspaceHash: hash,
		ConfigFingerprint: scope.Config.Fingerprint(), Generation: generation,
		Baseline: expected, Observation: observed,
	}
	result.ViewBinding, err = meta.BindingDigest(current, ready, generation)
	if err != nil {
		return ProjectedFileObservation{}, errProjectedPreview
	}
	if approved != nil {
		result.SHA256, result.Bytes, err = view.ObserveApprovedFile(ctx)
		if err != nil {
			return ProjectedFileObservation{}, errProjectedPreview
		}
	}
	if err := ctx.Err(); err != nil {
		return ProjectedFileObservation{}, err
	}
	return result, nil
}

// validPreviewParent 只接受固定系统临时根的直属空目录，排除受保护路径与状态目录。
// 物化器另外按目录身份核对工作区双向隔离、所有者与权限。
func validPreviewParent(parent, stateDir string) bool {
	root := "/tmp"
	if runtime.GOOS == "darwin" {
		root = "/private/tmp"
	}
	if !filepath.IsAbs(parent) || filepath.Clean(parent) != parent || !previewParentName.MatchString(filepath.Base(parent)) {
		return false
	}
	canonical, err := filepath.EvalSymlinks(parent)
	if err != nil || canonical != filepath.Join(root, filepath.Base(parent)) || (parent != canonical && parent != filepath.Join("/tmp", filepath.Base(parent))) {
		return false
	}
	state, err := os.Stat(stateDir)
	if err != nil || !state.IsDir() {
		return false
	}
	raw, err := os.Lstat(parent)
	if err != nil || !raw.IsDir() || raw.Mode().Perm() != 0700 {
		return false
	}
	dir, err := os.Open(canonical)
	if err != nil {
		return false
	}
	defer dir.Close()
	info, err := dir.Stat()
	if err != nil || !os.SameFile(raw, info) || os.SameFile(info, state) {
		return false
	}
	for path := root; ; path = filepath.Dir(path) {
		ancestor, err := os.Stat(path)
		if err != nil || os.SameFile(ancestor, state) {
			return false
		}
		if filepath.Dir(path) == path {
			break
		}
	}
	_, err = dir.Readdirnames(1)
	return err == io.EOF
}
