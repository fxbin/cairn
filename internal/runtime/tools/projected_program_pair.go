//go:build darwin || linux

// [INPUT]: 已独立材料化的 Git-free 视图、冻结的双命令及本地 Docker 身份。
// [OUTPUT]: 唯一命令索引的实际容器观察及有界原始输出；不认证任务验收。
// [POS]: 专用无 Provider 只读投影程序；复用既有 Docker 安全骨架和进程回收。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package tools

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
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

// projectedPairDockerV1 拥有一个私有空 Docker 配置目录及固定的本机端点身份。
// 所有查询、启动和清理均用同一绝对二进制、显式 UNIX socket、空环境。
type projectedPairDockerV1 struct {
	profile                ProjectedProgramPairProfileV1
	binaryInfo, socketInfo os.FileInfo
	parent                 *os.Root
	configInfo             os.FileInfo
	configName, configPath string
}

const (
	projectedPairControlLimitV1         = 1 << 20
	projectedPairBinaryLimitV1    int64 = 128 << 20
	projectedPairControlTimeoutV1       = 8 * time.Second
)

// projectedPairBinaryV1 重读被审阅的普通可执行文件，拒绝链接、替换及摘要漂移。
func projectedPairBinaryV1(p ProjectedProgramPairProfileV1) (os.FileInfo, error) {
	canonical, canonErr := filepath.EvalSymlinks(p.DockerBinaryPath)
	i, err := os.Lstat(p.DockerBinaryPath)
	if err != nil || canonErr != nil || canonical != p.DockerBinaryPath || !i.Mode().IsRegular() ||
		i.Mode().Perm()&0111 == 0 || i.Mode().Perm()&0022 != 0 || i.Mode()&(os.ModeSetuid|os.ModeSetgid) != 0 ||
		i.Size() < 1 || i.Size() > projectedPairBinaryLimitV1 {
		return nil, errProjectedPairDockerV1
	}
	f, err := os.OpenFile(p.DockerBinaryPath, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, errProjectedPairDockerV1
	}
	defer f.Close()
	start, err := f.Stat()
	if err != nil || !os.SameFile(i, start) || i.Size() != start.Size() || i.Mode() != start.Mode() ||
		!start.ModTime().Equal(i.ModTime()) {
		return nil, errProjectedPairDockerV1
	}
	h := sha256.New()
	n, err := io.CopyN(h, f, i.Size()+1)
	end, e := f.Stat()
	again, a := os.Lstat(p.DockerBinaryPath)
	if !errors.Is(err, io.EOF) || e != nil || a != nil || n != i.Size() || !os.SameFile(i, end) || !os.SameFile(i, again) ||
		i.Size() != end.Size() || i.Size() != again.Size() || i.Mode() != end.Mode() || i.Mode() != again.Mode() ||
		!i.ModTime().Equal(end.ModTime()) || !i.ModTime().Equal(again.ModTime()) ||
		"sha256:"+hex.EncodeToString(h.Sum(nil)) != p.DockerBinarySHA256 {
		return nil, errProjectedPairDockerV1
	}
	return i, nil
}

// projectedPairSocketV1 核对实际本机 UNIX socket 的规范路径和已冻结设备/ inode。
func projectedPairSocketV1(p ProjectedProgramPairProfileV1) (os.FileInfo, error) {
	canonical, canonErr := filepath.EvalSymlinks(p.DockerSocketPath)
	info, err := os.Lstat(p.DockerSocketPath)
	if err != nil || canonErr != nil || canonical != p.DockerSocketPath || info.Mode()&os.ModeSocket == 0 {
		return nil, errProjectedPairDockerV1
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || uint64(st.Dev) != p.DockerSocketDevice || uint64(st.Ino) != p.DockerSocketInode {
		return nil, errProjectedPairDockerV1
	}
	return info, nil
}

// newProjectedPairDockerV1 不访问环境默认 Docker context 或宿主凭据配置。
// privateParent 必须由调用者独占；只有本次新建的配置目录在所有返回路径上可清理。
func newProjectedPairDockerV1(privateParent string, profile ProjectedProgramPairProfileV1) (*projectedPairDockerV1, error) {
	bin, err := projectedPairBinaryV1(profile)
	if err != nil {
		return nil, err
	}
	socket, err := projectedPairSocketV1(profile)
	if err != nil {
		return nil, err
	}
	parentPath, canonErr := filepath.EvalSymlinks(privateParent)
	i, err := os.Lstat(privateParent)
	if err != nil || canonErr != nil || parentPath != privateParent || !filepath.IsAbs(privateParent) ||
		!i.IsDir() || i.Mode().Perm() != 0700 || i.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
		return nil, errProjectedPairDockerV1
	}
	st, ok := i.Sys().(*syscall.Stat_t)
	if !ok || uint32(st.Uid) != uint32(os.Geteuid()) {
		return nil, errProjectedPairDockerV1
	}
	parent, err := os.OpenRoot(privateParent)
	if err != nil {
		return nil, errProjectedPairDockerV1
	}
	actual, err := parent.Stat(".")
	if err != nil || !os.SameFile(i, actual) {
		_ = parent.Close()
		return nil, errProjectedPairDockerV1
	}
	name := ".cairn-pair-docker-" + rand.Text()
	if err := parent.Mkdir(name, 0700); err != nil {
		_ = parent.Close()
		return nil, errProjectedPairDockerV1
	}
	info, err := parent.Lstat(name)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 {
		_ = parent.Close()
		return nil, errProjectedPairDockerV1
	}
	return &projectedPairDockerV1{profile: profile, binaryInfo: bin, socketInfo: socket, parent: parent, configInfo: info, configName: name, configPath: filepath.Join(privateParent, name)}, nil
}

// close 仅移除本次空配置的已验证目录身份；不修改用户、镜像或其他容器。
func (d *projectedPairDockerV1) close() error {
	if d.parent == nil {
		return errProjectedPairDockerV1
	}
	info, err := d.parent.Lstat(d.configName)
	if err != nil || !os.SameFile(info, d.configInfo) {
		_ = d.parent.Close()
		d.parent = nil
		return errProjectedPairDockerV1
	}
	err = d.parent.Remove(d.configName)
	closeErr := d.parent.Close()
	d.parent = nil
	if err != nil || closeErr != nil {
		return errProjectedPairDockerV1
	}
	return nil
}

// checkFiles 每次命令前后验证端点、二进制和私有配置身份，并拒绝配置注入。
func (d *projectedPairDockerV1) checkFiles() error {
	bin, b := projectedPairBinaryV1(d.profile)
	socket, s := projectedPairSocketV1(d.profile)
	if b != nil || s != nil || !os.SameFile(bin, d.binaryInfo) || !os.SameFile(socket, d.socketInfo) ||
		d.parent == nil {
		return errProjectedPairDockerV1
	}
	info, err := d.parent.Lstat(d.configName)
	pathInfo, pathErr := os.Lstat(d.configPath)
	if err != nil || pathErr != nil || !os.SameFile(info, d.configInfo) || !os.SameFile(pathInfo, info) {
		return errProjectedPairDockerV1
	}
	f, err := d.parent.Open(d.configName)
	if err != nil {
		return errProjectedPairDockerV1
	}
	defer f.Close()
	entries, err := f.ReadDir(1)
	if !errors.Is(err, io.EOF) || len(entries) != 0 {
		return errProjectedPairDockerV1
	}
	return nil
}

// command 不允许 Docker CLI 从默认 context、代理或环境读取宿主身份。
func (d *projectedPairDockerV1) command(args ...string) *exec.Cmd {
	argv := []string{"--config", d.configPath, "--host", "unix://" + d.profile.DockerSocketPath}
	cmd := exec.Command(d.profile.DockerBinaryPath, append(argv, args...)...)
	cmd.Env = []string{}
	cmd.Dir = d.configPath
	return cmd
}

// control 是有界本机 Docker 控制面查询/创建/清理，不承载任何工作负载。
// 不回显 Docker 输出、宿主路径或配置；工作负载统一走现有 runCommandShared。
func (d *projectedPairDockerV1) control(ctx context.Context, args ...string) ([]byte, error) {
	if err := d.checkFiles(); err != nil {
		return nil, err
	}
	c, cancel := context.WithTimeout(ctx, projectedPairControlTimeoutV1)
	defer cancel()
	spec := d.command(args...)
	cmd := exec.CommandContext(c, spec.Path, spec.Args[1:]...)
	cmd.Env, cmd.Dir = spec.Env, spec.Dir
	cmd.WaitDelay = time.Second
	stdout := &limitedBuffer{limit: projectedPairControlLimitV1}
	stderr := &limitedBuffer{limit: projectedPairControlLimitV1}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	err := cmd.Run()
	if after := d.checkFiles(); err != nil || after != nil || stdout.truncated || stderr.truncated {
		return nil, errProjectedPairDockerV1
	}
	return []byte(stdout.String()), nil
}

type projectedPairDaemonV1 struct {
	ID              string   `json:"ID"`
	OSType          string   `json:"OSType"`
	KernelVersion   string   `json:"KernelVersion"`
	SecurityOptions []string `json:"SecurityOptions"`
}

// projectedPairKernelV1 递归只读 bind 必须由支持该语义的 Linux kernel 执行。
func projectedPairKernelV1(v string) bool {
	parts := strings.Split(v, ".")
	if len(parts) < 2 {
		return false
	}
	major, a := strconv.Atoi(parts[0])
	minor, b := strconv.Atoi(parts[1])
	return a == nil && b == nil && (major > 5 || major == 5 && minor >= 12)
}

// daemon 从显式端点重新核对身份及支持递归只读的实际平台。
func (d *projectedPairDockerV1) daemon(ctx context.Context) error {
	raw, err := d.control(ctx, "info", "--format", "{{json .}}")
	var v projectedPairDaemonV1
	if err != nil || json.Unmarshal(raw, &v) != nil || v.ID != d.profile.DockerDaemonID ||
		v.OSType != "linux" || !projectedPairKernelV1(v.KernelVersion) {
		return errProjectedPairDockerV1
	}
	for _, security := range v.SecurityOptions {
		if strings.HasPrefix(security, "name=seccomp") && !strings.Contains(security, "unconfined") {
			return nil
		}
	}
	return errProjectedPairDockerV1
}

type projectedPairImageV1 struct {
	ID     string `json:"Id"`
	OS     string `json:"Os"`
	Config struct {
		Entrypoint, Env, OnBuild []string
		Volumes, ExposedPorts    map[string]json.RawMessage
		Healthcheck              *json.RawMessage
	}
}

const projectedPairDefaultPATHV1 = "PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"

// validProjectedPairImageV1 拒绝镜像自带入口、隐式挂载、健康检查及额外环境。
// 固定入口由明确审阅的 argv[0] 装配，不依赖镜像 CMD/ENTRYPOINT。
func validProjectedPairImageV1(v projectedPairImageV1, id string) bool {
	return v.ID == id && v.OS == "linux" && len(v.Config.Entrypoint) == 0 &&
		len(v.Config.Volumes) == 0 && len(v.Config.ExposedPorts) == 0 && len(v.Config.OnBuild) == 0 &&
		v.Config.Healthcheck == nil && (len(v.Config.Env) == 0 || slices.Equal(v.Config.Env, []string{projectedPairDefaultPATHV1}))
}

// image 只读取本地精确镜像 ID，从不解析标签或拉取。
func (d *projectedPairDockerV1) image(ctx context.Context) error {
	raw, err := d.control(ctx, "image", "inspect", "--format", "{{json .}}", d.profile.ImageID)
	var v projectedPairImageV1
	if err != nil || json.Unmarshal(raw, &v) != nil || !validProjectedPairImageV1(v, d.profile.ImageID) {
		return errProjectedPairDockerV1
	}
	return nil
}

// CheckProjectedProgramRuntimeV1 是明确调用方的只读 Docker 预检。
// 只读取固定本机端点、镜像及私有配置，无容器创建、进程工作负载或任务授权。
func CheckProjectedProgramRuntimeV1(ctx context.Context, privateParent string, frozen, current ProjectedProgramPairProfileV1, commands []contract.VerificationCommandSpec) (err error) {
	if err := ValidateProjectedProgramPairProfileV1(frozen, current, commands); err != nil {
		return err
	}
	d, err := newProjectedPairDockerV1(privateParent, frozen)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, d.close()) }()
	if err := d.daemon(ctx); err != nil {
		return err
	}
	return d.image(ctx)
}

type projectedPairContainerV1 struct {
	ID                string `json:"Id"`
	Name, Image, Path string
	Args              []string
	Config            struct {
		User, WorkingDir, Image string
		Entrypoint, Cmd, Env    []string
		Labels                  map[string]string
		Volumes, ExposedPorts   map[string]json.RawMessage
		Healthcheck             *struct{ Test []string }
	}
	HostConfig struct {
		ReadonlyRootfs, Privileged, AutoRemove, PublishAllPorts                                                                      bool
		NetworkMode, PidMode, IpcMode, UTSMode, UsernsMode, CgroupnsMode, Runtime                                                    string
		PidsLimit                                                                                                                    *int64
		CapAdd, CapDrop, SecurityOpt, Binds, VolumesFrom, GroupAdd, Links, ExtraHosts, DNS, DNSOptions, DNSSearch, DeviceCgroupRules []string
		Devices, DeviceRequests                                                                                                      []json.RawMessage
		PortBindings                                                                                                                 map[string]json.RawMessage
		Sysctls                                                                                                                      map[string]string
		Tmpfs                                                                                                                        map[string]string
		RestartPolicy                                                                                                                struct{ Name string }
		Mounts                                                                                                                       []struct {
			Type, Source, Target string
			ReadOnly             bool
			BindOptions          *struct {
				Propagation                                                                  string
				NonRecursive, CreateMountpoint, ReadOnlyNonRecursive, ReadOnlyForceRecursive bool
			}
		}
	}
	Mounts []struct {
		Type, Source, Destination, Propagation string
		RW                                     bool
	}
	NetworkSettings struct{ Networks map[string]json.RawMessage }
	State           struct {
		Status, Error, StartedAt, FinishedAt         string
		Running, Paused, Restarting, Dead, OOMKilled bool
		Pid, ExitCode                                int
	}
}

// projectedPairContainerIDV1 只接受 Docker 给出的完整、非零容器 ID。
func projectedPairContainerIDV1(id string) bool {
	return projectedPairDigestV1("sha256:" + id)
}

// inspect 查询本次显式端点上的容器，不接受无效或非完整返回身份。
func (d *projectedPairDockerV1) inspect(ctx context.Context, id string) (projectedPairContainerV1, error) {
	var v projectedPairContainerV1
	b, err := d.control(ctx, "container", "inspect", "--format", "{{json .}}", id)
	if err != nil || json.Unmarshal(b, &v) != nil || !projectedPairContainerIDV1(v.ID) {
		return projectedPairContainerV1{}, errProjectedPairDockerV1
	}
	return v, nil
}

const projectedPairOwnerLabelV1 = "cairn.projected.verification.v1"

// projectedPairOwnerV1 只由真实 create/inspect 中的精确新名称、标签、ID 建立，
// 不因路径或 PID 缺席认领其他容器。
func projectedPairOwnerV1(v projectedPairContainerV1, id, name, image string) bool {
	return projectedPairContainerIDV1(v.ID) && (id == "" || v.ID == id) && v.Name == "/"+name &&
		v.Image == image && v.Config.Labels[projectedPairOwnerLabelV1] == name
}

// projectedPairEnvV1 仅接受既有 /tmp HOME/TMPDIR 与固定镜像默认 PATH。
func projectedPairEnvV1(values []string) bool {
	want := map[string]bool{"HOME=/tmp": false, "TMPDIR=/tmp": false, projectedPairDefaultPATHV1: false}
	for _, text := range values {
		seen, ok := want[text]
		if !ok || seen {
			return false
		}
		want[text] = true
	}
	return want["HOME=/tmp"] && want["TMPDIR=/tmp"]
}

// projectedPairTmpfsV1 验证既有受限 tmpfs 声明，没有额外挂载参数。
func projectedPairTmpfsV1(v map[string]string) bool {
	raw, ok := v["/tmp"]
	if !ok || len(v) != 1 {
		return false
	}
	parts := strings.Split(raw, ",")
	slices.Sort(parts)
	return slices.Equal(parts, []string{"nodev", "nosuid", "rw", "size=64m"}) ||
		slices.Equal(parts, []string{"nodev", "nosuid", "rw", "size=67108864"})
}

// validProjectedPairMountV1 要求 Docker inspect 的实际 HostConfig 与有效 Mounts
// 都绑定同一可见路径，且具备强制递归只读语义；缺失关键字段不推断成功。
func validProjectedPairMountV1(v projectedPairContainerV1, viewPath string) bool {
	host := v.HostConfig
	if len(host.Mounts) != 1 || !projectedPairTmpfsV1(host.Tmpfs) || len(host.Binds) != 0 || len(host.VolumesFrom) != 0 {
		return false
	}
	mount := host.Mounts[0]
	if mount.Type != "bind" || mount.Source != viewPath || mount.Target != "/workspace" || !mount.ReadOnly ||
		mount.BindOptions == nil || mount.BindOptions.Propagation != "rprivate" || !mount.BindOptions.ReadOnlyForceRecursive ||
		mount.BindOptions.NonRecursive || mount.BindOptions.ReadOnlyNonRecursive || mount.BindOptions.CreateMountpoint {
		return false
	}
	seenBind, seenTmp := false, false
	for _, actual := range v.Mounts {
		switch actual.Type {
		case "bind":
			if seenBind || actual.Source != viewPath || actual.Destination != "/workspace" || actual.RW || actual.Propagation != "rprivate" {
				return false
			}
			seenBind = true
		case "tmpfs":
			if seenTmp || actual.Source != "" || actual.Destination != "/tmp" || !actual.RW {
				return false
			}
			seenTmp = true
		default:
			return false
		}
	}
	return seenBind
}

// validProjectedPairContainerV1 严格校验真正将要启动的容器，而不是只核对 argv。
func validProjectedPairContainerV1(v projectedPairContainerV1, p ProjectedProgramPairProfileV1, a contract.ExecArguments, viewPath, id, name string) bool {
	if !projectedPairOwnerV1(v, id, name, p.ImageID) || v.Config.Image != p.ImageID ||
		v.Config.User != fmt.Sprintf("%d:%d", p.UID, p.GID) || v.Config.WorkingDir != "/workspace" ||
		v.Path != a.Argv[0] || !slices.Equal(v.Args, a.Argv[1:]) ||
		!slices.Equal(v.Config.Entrypoint, []string{a.Argv[0]}) || !slices.Equal(v.Config.Cmd, a.Argv[1:]) ||
		!projectedPairEnvV1(v.Config.Env) || len(v.Config.Volumes) != 0 || len(v.Config.ExposedPorts) != 0 ||
		(v.Config.Healthcheck != nil && !slices.Equal(v.Config.Healthcheck.Test, []string{"NONE"})) {
		return false
	}
	h := v.HostConfig
	if !h.ReadonlyRootfs || h.Privileged || h.AutoRemove || h.PublishAllPorts || h.NetworkMode != "none" ||
		h.PidsLimit == nil || *h.PidsLimit != int64(p.MaxPIDs) || len(h.CapAdd) != 0 || !slices.Equal(h.CapDrop, []string{"ALL"}) ||
		len(h.SecurityOpt) != 1 || (h.SecurityOpt[0] != "no-new-privileges" && h.SecurityOpt[0] != "no-new-privileges=true" && h.SecurityOpt[0] != "no-new-privileges:true") ||
		h.PidMode != "" || h.IpcMode != "private" || h.UTSMode != "" || (h.UsernsMode != "" && h.UsernsMode != "private") ||
		h.CgroupnsMode != "private" || h.Runtime != "runc" || (h.RestartPolicy.Name != "no" && h.RestartPolicy.Name != "") ||
		len(h.Devices) != 0 || len(h.DeviceRequests) != 0 || len(h.DeviceCgroupRules) != 0 || len(h.GroupAdd) != 0 ||
		len(h.Links) != 0 || len(h.ExtraHosts) != 0 || len(h.DNS) != 0 || len(h.DNSSearch) != 0 || len(h.DNSOptions) != 0 ||
		len(h.PortBindings) != 0 || len(h.Sysctls) != 0 || !validProjectedPairMountV1(v, viewPath) {
		return false
	}
	for network := range v.NetworkSettings.Networks {
		if network != "none" {
			return false
		}
	}
	return true
}

// projectedPairStartedV1 与 projectedPairTerminalV1 仅根据实际 Docker 状态判定。
func projectedPairStartedV1(v projectedPairContainerV1) bool {
	t, err := time.Parse(time.RFC3339Nano, v.State.StartedAt)
	return err == nil && !t.IsZero()
}

func projectedPairCreatedV1(v projectedPairContainerV1) bool {
	start, startErr := time.Parse(time.RFC3339Nano, v.State.StartedAt)
	finish, finishErr := time.Parse(time.RFC3339Nano, v.State.FinishedAt)
	return startErr == nil && finishErr == nil && start.IsZero() && finish.IsZero() &&
		v.State.Status == "created" && !v.State.Running && !v.State.Paused && !v.State.Restarting && !v.State.Dead &&
		v.State.Pid == 0 && v.State.Error == ""
}

func projectedPairTerminalV1(v projectedPairContainerV1) bool {
	start, e := time.Parse(time.RFC3339Nano, v.State.StartedAt)
	finish, f := time.Parse(time.RFC3339Nano, v.State.FinishedAt)
	return e == nil && f == nil && !start.IsZero() && !finish.IsZero() && !finish.Before(start) &&
		v.State.Status == "exited" && !v.State.Running && !v.State.Paused && !v.State.Restarting && !v.State.Dead &&
		v.State.Pid == 0 && v.State.Error == "" && v.State.ExitCode >= 0
}

// absent 只从成功的有界本机查询认定没有指定容器。
func (d *projectedPairDockerV1) absent(ctx context.Context, filter string) bool {
	raw, err := d.control(ctx, "container", "ls", "--all", "--quiet", "--no-trunc", "--filter", filter)
	return err == nil && strings.TrimSpace(string(raw)) == ""
}

// removeOwned 只回收先前独立验证的确切容器 ID；不按名称删除，不重试工作负载。
func (d *projectedPairDockerV1) removeOwned(id, name string) bool {
	ctx := context.Background()
	if !projectedPairContainerIDV1(id) || d.daemon(ctx) != nil {
		return false
	}
	v, err := d.inspect(ctx, id)
	if err != nil {
		return d.absent(ctx, "id="+id)
	}
	if !projectedPairOwnerV1(v, id, name, d.profile.ImageID) {
		return false
	}
	_, _ = d.control(ctx, "container", "rm", "--force", id)
	return d.daemon(ctx) == nil && d.absent(ctx, "id="+id)
}

// createArgs 使用原始共用 Docker 沙箱骨架，覆盖入口、非 root 用户及专用 namespace。
// 不传任何额外环境、端口、主机目录或 Docker socket 给容器。
func (d *projectedPairDockerV1) createArgs(viewPath, name string, a contract.ExecArguments) []string {
	p := d.profile
	argv := []string{"container", "create", "--name", name, "--label", projectedPairOwnerLabelV1 + "=" + name,
		"--user", fmt.Sprintf("%d:%d", p.UID, p.GID), "--entrypoint", a.Argv[0], "--no-healthcheck",
		"--ipc", "private", "--cgroupns", "private", "--runtime", "runc", "--restart", "no"}
	argv = append(argv, dockerSandboxArgs(p.MaxPIDs, viewPath, "/workspace", true)...)
	argv = append(argv, p.ImageID)
	return append(argv, a.Argv[1:]...)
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
