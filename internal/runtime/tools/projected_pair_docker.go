//go:build darwin || linux

// [INPUT]: 固定本机 Docker 端点、二进制与镜像标识。
// [OUTPUT]: 私有配置目录、守护进程和镜像核对。
// [POS]: 只允许原本机运行时，不获取镜像。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package tools

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/fxbin/cairn/internal/contract"
)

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

// projectedPairDaemonV1 描述本机 Docker 服务的受限身份。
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

// projectedPairImageV1 限定镜像检查所接受的元数据。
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
