// [INPUT]: 宿主控制用例提供本机身份核验。显式静止的 V2 合成证据副本、原工作区身份和 Task/Goal/Host/链头。
// [OUTPUT]: 原双轮观察及同次已核验的 typed Workflow DTO，十进制锚点不经浮点。
// [POS]: 只读证据入口；不装配、执行、读取默认配置或复制文件。SQLite 副文件可能由驱动维护。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	hostctrl "github.com/fxbin/cairn/internal/app/internal/host"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/config"
)

// ErrDetachedTaskParallelObservationScopeV2 表示显式私有证据范围或文件身份不可核验。
var ErrDetachedTaskParallelObservationScopeV2 = errors.New("explicit canonical private detached V2 fixture evidence required")

// DetachedTaskParallelObservationInputV2 仅允许操作者明确选择的固定证据；没有默认项。
type DetachedTaskParallelObservationInputV2 struct {
	Workspace          string `json:"workspace"`
	StateDir           string `json:"state_dir"`
	ConfigPath         string `json:"config_path"`
	GoalHandoffPath    string `json:"goal_handoff_path"`
	TaskID             string `json:"task_id"`
	TaskRevision       string `json:"task_revision"`
	WorkflowID         string `json:"workflow_id"`
	GoalSequenceDigest string `json:"goal_sequence_digest"`
	HostID             string `json:"host_id"`
	ExpectedHeadSeq    string `json:"expected_head_seq"`
	ExpectedHeadHash   string `json:"expected_head_hash"`
}

// DetachedTaskParallelObservationViewV2 只返回同次已核验观察；不把原 Run 标识当操作令牌。
type DetachedTaskParallelObservationViewV2 struct {
	Recovery            TaskParallelRecoveryViewV2 `json:"recovery"`
	Workflow            *WorkflowStatusView        `json:"workflow,omitempty"`
	TaskRevisionDecimal string                     `json:"task_revision_decimal"`
	GoalRevisionDecimal string                     `json:"goal_revision_decimal"`
	HeadSequenceDecimal string                     `json:"head_sequence_decimal"`
}

// ReadDetachedTaskParallelObservationV2 不从环境或默认根读取配置，且仅接固定结构的独立静止副本。
// 路径核对和状态元数据前后观察不是针对同 UID 恶意并发修改的文件系统隔离。
func (service Service) ReadDetachedTaskParallelObservationV2(ctx context.Context, input DetachedTaskParallelObservationInputV2) (DetachedTaskParallelObservationViewV2, error) {
	var zero DetachedTaskParallelObservationViewV2
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	if !detachedTaskParallelObservationPlatform() {
		return zero, ErrDetachedTaskParallelObservationScopeV2
	}
	rev, ok := detachedObservationRevision(input.TaskRevision)
	head, headOK := detachedObservationRevision(input.ExpectedHeadSeq)
	suffix, prefixOK := strings.CutPrefix(input.WorkflowID, workflow.TaskParallelWorkflowIDPrefixV2)
	if !ok || !headOK || !strings.HasPrefix(input.TaskID, "task_") || !detachedObservationToken(input.TaskID) ||
		!prefixOK || !validIssueDigest("sha256:"+suffix) || !validIssueDigest(input.GoalSequenceDigest) ||
		!ValidRuntimeHostControlID(input.HostID) || !validIssueDigest("sha256:"+input.ExpectedHeadHash) {
		return zero, ErrTaskConflict
	}
	b, err := openDetachedTaskParallelObservationV2(input)
	if err != nil {
		return zero, err
	}
	defer b.root.Close()
	conf, confInfo, err := b.readFile("config.json", int64(config.RuntimeHostFixtureConfigMaxBytes))
	if err != nil {
		return zero, err
	}
	handoff, handoffInfo, err := b.readFile("handoff.json", int64(GoalHandoffMaxBytes))
	if err != nil {
		return zero, err
	}
	cfg, err := config.LoadRuntimeHostFixtureJSON(conf)
	if err != nil {
		return zero, err
	}
	scope := TaskScope{Workspace: input.Workspace, StateDir: input.StateDir, Config: cfg}
	// 派生的哈希与既有 workspaceFor 同义；状态预检不读取任意文件正文。
	digest := sha256.Sum256([]byte(input.Workspace))
	hexHash := hex.EncodeToString(digest[:])
	before, err := b.stateShape("sha256:"+hexHash, input.HostID)
	if err != nil {
		return zero, err
	}
	if err := b.checkInputs(confInfo, handoffInfo); err != nil {
		return zero, err
	}
	observation, err := service.readTaskParallelRecoveryObservationV2(ctx, scope, handoff, TaskParallelRecoveryQueryV2{
		TaskID: TaskID(input.TaskID), TaskRevision: rev, WorkflowID: workflow.ID(input.WorkflowID),
		GoalSequenceDigest: input.GoalSequenceDigest, HostID: input.HostID, DetachedEvidenceCopy: true,
		ExpectedHead: &workflow.RunAnchor{Sequence: head, EventHash: input.ExpectedHeadHash},
	})
	// 即使 App 核验返回失败，路径及源副本仍要重新核对；绝不返回部分观察。
	after, shapeErr := b.stateShape("sha256:"+hexHash, input.HostID)
	if shapeErr != nil || !sameDetachedStateShape(before, after, "sha256:"+hexHash) || b.checkInputs(confInfo, handoffInfo) != nil {
		return zero, ErrDetachedTaskParallelObservationScopeV2
	}
	if err != nil {
		return zero, err
	}
	v := observation.view
	if !v.ReadOnly || v.DispatchAuthorized || v.EvidenceLocation != "detached_evidence_copy" ||
		v.HostLiveness != "not_observed" || v.WorkflowHead == nil || v.WorkflowHead.Sequence != head ||
		v.WorkflowHead.EventHash != input.ExpectedHeadHash {
		return zero, ErrStateCorrupt
	}
	result := DetachedTaskParallelObservationViewV2{
		Recovery: v, TaskRevisionDecimal: strconv.FormatUint(v.TaskRevision, 10),
		GoalRevisionDecimal: strconv.FormatUint(v.GoalRevision, 10), HeadSequenceDecimal: strconv.FormatUint(head, 10),
	}
	if v.Attached {
		w := observation.task.Workflow
		if w == nil || w.ParallelV2 == nil || w.PlanMode != workflow.TaskParallelPlanMode ||
			w.WorkflowID != input.WorkflowID || w.TaskID != input.TaskID || w.Sequence != head ||
			w.ParallelV2.HeadHash != input.ExpectedHeadHash || w.TaskState != v.TaskState {
			return zero, ErrStateCorrupt
		}
		result.Workflow = w
	}
	return result, nil
}

func detachedObservationRevision(raw string) (uint64, bool) {
	n, err := strconv.ParseUint(raw, 10, 64)
	return n, err == nil && n != 0 && strconv.FormatUint(n, 10) == raw
}

func detachedObservationToken(value string) bool {
	if value == "" || len(value) > 128 {
		return false
	}
	for _, c := range value {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

type detachedObservationRootV2 struct {
	root   *os.Root
	pins   map[string]os.FileInfo
	parent string
	state  string
}

func openDetachedTaskParallelObservationV2(input DetachedTaskParallelObservationInputV2) (detachedObservationRootV2, error) {
	var result detachedObservationRootV2
	bad := ErrDetachedTaskParallelObservationScopeV2
	for _, path := range []string{input.Workspace, input.StateDir, input.ConfigPath, input.GoalHandoffPath} {
		if !filepath.IsAbs(path) || filepath.Clean(path) != path || strings.ContainsRune(path, 0) {
			return result, bad
		}
	}
	wp, ep := filepath.Dir(input.Workspace), filepath.Dir(input.StateDir)
	wproof, eproof := filepath.Dir(wp), filepath.Dir(ep)
	if filepath.Base(input.Workspace) != "workspace" || filepath.Base(wproof) != "task-parallel-v2-proof" ||
		filepath.Base(filepath.Dir(wproof)) != ".vidt" || !detachedObservationToken(filepath.Base(wp)) ||
		filepath.Base(input.StateDir) != "state" || filepath.Base(eproof) != "task-parallel-v2-desktop-evidence" ||
		filepath.Base(filepath.Dir(eproof)) != ".vidt" || !detachedObservationToken(filepath.Base(ep)) ||
		input.ConfigPath != filepath.Join(ep, "config.json") || input.GoalHandoffPath != filepath.Join(ep, "handoff.json") ||
		hostctrl.PathWithin(wproof, eproof) || hostctrl.PathWithin(eproof, wproof) {
		return result, bad
	}
	pins := map[string]os.FileInfo{}
	for _, name := range []string{wproof, wp, input.Workspace, eproof, ep, input.StateDir} {
		info, err := detachedPrivateDirectory(name)
		if err != nil {
			return result, err
		}
		pins[name] = info
	}
	// 只比较原 sibling state 的目录身份，不打开其中任何文件。
	original, err := os.Lstat(filepath.Join(wp, "state"))
	if err == nil && (!original.IsDir() || os.SameFile(original, pins[input.StateDir])) || err != nil && !errors.Is(err, os.ErrNotExist) {
		return result, bad
	}
	root, err := os.OpenRoot(ep)
	if err != nil {
		return result, bad
	}
	opened, err := root.Stat(".")
	if err != nil || !detachedObservationDirectoryInfo(opened) || !os.SameFile(opened, pins[ep]) {
		root.Close()
		return result, bad
	}
	return detachedObservationRootV2{root: root, pins: pins, parent: ep, state: input.StateDir}, nil
}

func detachedPrivateDirectory(path string) (os.FileInfo, error) {
	real, e := filepath.EvalSymlinks(path)
	info, err := os.Lstat(path)
	if e != nil || err != nil || real != path || !detachedObservationDirectoryInfo(info) {
		return nil, ErrDetachedTaskParallelObservationScopeV2
	}
	return info, nil
}

func sameDetachedObservationFile(a, b os.FileInfo) bool {
	return detachedObservationFileInfo(a) && detachedObservationFileInfo(b) && os.SameFile(a, b) &&
		a.Mode() == b.Mode() && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

func (b detachedObservationRootV2) readFile(name string, maximum int64) ([]byte, os.FileInfo, error) {
	bad := ErrDetachedTaskParallelObservationScopeV2
	if name != "config.json" && name != "handoff.json" {
		return nil, nil, bad
	}
	info, err := b.root.Lstat(name)
	if err != nil || !detachedObservationFileInfo(info) || info.Size() < 1 || info.Size() > maximum {
		return nil, nil, bad
	}
	f, err := hostctrl.OpenReceipt(b.root, name)
	if err != nil {
		return nil, nil, bad
	}
	defer f.Close()
	fromFD, err := f.Stat()
	if err != nil || !sameDetachedObservationFile(info, fromFD) {
		return nil, nil, bad
	}
	body, err := io.ReadAll(io.LimitReader(f, maximum+1))
	afterFD, fdErr := f.Stat()
	afterPath, pathErr := b.root.Lstat(name)
	if err != nil || fdErr != nil || pathErr != nil || !sameDetachedObservationFile(info, afterFD) ||
		!sameDetachedObservationFile(info, afterPath) || int64(len(body)) != info.Size() || int64(len(body)) > maximum {
		return nil, nil, bad
	}
	return body, info, nil
}

func (b detachedObservationRootV2) checkInputs(conf, handoff os.FileInfo) error {
	for path, before := range b.pins {
		now, err := detachedPrivateDirectory(path)
		if err != nil || !os.SameFile(before, now) {
			return ErrDetachedTaskParallelObservationScopeV2
		}
	}
	for name, before := range map[string]os.FileInfo{"config.json": conf, "handoff.json": handoff} {
		now, err := b.root.Lstat(name)
		if err != nil || !sameDetachedObservationFile(before, now) {
			return ErrDetachedTaskParallelObservationScopeV2
		}
	}
	return nil
}

// stateShape 只浏览指定状态副本的有界元数据，不读制品或 DB 正文。仅接受原工作区与原宿主两支。
func (b detachedObservationRootV2) stateShape(hash, hostID string) (map[string]os.FileInfo, error) {
	bad := ErrDetachedTaskParallelObservationScopeV2
	state, err := b.root.OpenRoot("state")
	if err != nil {
		return nil, bad
	}
	defer state.Close()
	info, err := state.Stat(".")
	if err != nil || !detachedObservationDirectoryInfo(info) || !os.SameFile(info, b.pins[b.state]) {
		return nil, bad
	}
	hostDir := "runtime-host-" + strings.TrimPrefix(hash, "sha256:")
	shape := map[string]os.FileInfo{}
	var total int64
	var walk func(*os.Root, string, int) error
	walk = func(dir *os.Root, prefix string, depth int) error {
		if depth > 12 {
			return bad
		}
		f, err := dir.Open(".")
		if err != nil {
			return bad
		}
		defer f.Close()
		for {
			entries, err := f.ReadDir(64)
			if err != nil && !errors.Is(err, io.EOF) {
				return bad
			}
			for _, entry := range entries {
				n := entry.Name()
				if len(shape) >= 4096 || !filepath.IsLocal(n) || filepath.Base(n) != n ||
					prefix == "" && n != "workspaces" && n != hostDir ||
					prefix == "workspaces" && n != hash || prefix == hostDir && n != hostID {
					return bad
				}
				rel := filepath.Join(prefix, n)
				info, err := dir.Lstat(n)
				if err != nil {
					return bad
				}
				shape[rel] = info
				if detachedObservationDirectoryInfo(info) {
					sub, err := dir.OpenRoot(n)
					if err != nil {
						return bad
					}
					opened, e := sub.Stat(".")
					if e != nil || !detachedObservationDirectoryInfo(opened) || !os.SameFile(opened, info) {
						sub.Close()
						return bad
					}
					e = walk(sub, rel, depth+1)
					sub.Close()
					if e != nil {
						return e
					}
				} else {
					if !detachedObservationFileInfo(info) || info.Size() < 0 || info.Size() > 32*1024*1024 {
						return bad
					}
					total += info.Size()
					if total > 64*1024*1024 {
						return bad
					}
				}
			}
			if errors.Is(err, io.EOF) {
				break
			}
		}
		return nil
	}
	if err := walk(state, "", 0); err != nil {
		return nil, err
	}
	for _, required := range []string{"workspaces", filepath.Join("workspaces", hash), hostDir, filepath.Join(hostDir, hostID)} {
		if !detachedObservationDirectoryInfo(shape[required]) {
			return nil, bad
		}
	}
	return shape, nil
}

func detachedSidecarV2(path, hash string) bool {
	prefix := filepath.Join("workspaces", hash)
	for _, name := range []string{"tasks.db", "runs.db", "workflow.db"} {
		if path == filepath.Join(prefix, name+"-wal") || path == filepath.Join(prefix, name+"-shm") {
			return true
		}
	}
	return false
}

func sameDetachedStateShape(before, after map[string]os.FileInfo, hash string) bool {
	for p, a := range before {
		b := after[p]
		if detachedSidecarV2(p, hash) {
			continue
		}
		if a.IsDir() {
			if !detachedObservationDirectoryInfo(b) || !os.SameFile(a, b) {
				return false
			}
		} else if !sameDetachedObservationFile(a, b) {
			return false
		}
	}
	for p := range after {
		if before[p] == nil && !detachedSidecarV2(p, hash) {
			return false
		}
	}
	return true
}
