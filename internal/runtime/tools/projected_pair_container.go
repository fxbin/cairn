//go:build darwin || linux

// [INPUT]: 容器检查回执、冻结挂载和命令参数。
// [OUTPUT]: 创建参数、隔离边界与可回收对象身份核验。
// [POS]: 仅移除归属已确认的容器。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/fxbin/cairn/internal/contract"
)

// projectedPairContainerV1 仅保留容器归属、隔离和生命周期核验所需字段。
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

// projectedPairCreatedV1 核对容器尚未开始工作的初始状态。
func projectedPairCreatedV1(v projectedPairContainerV1) bool {
	start, startErr := time.Parse(time.RFC3339Nano, v.State.StartedAt)
	finish, finishErr := time.Parse(time.RFC3339Nano, v.State.FinishedAt)
	return startErr == nil && finishErr == nil && start.IsZero() && finish.IsZero() &&
		v.State.Status == "created" && !v.State.Running && !v.State.Paused && !v.State.Restarting && !v.State.Dead &&
		v.State.Pid == 0 && v.State.Error == ""
}

// projectedPairTerminalV1 核对终态与退出证据，拒绝未知结果。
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
