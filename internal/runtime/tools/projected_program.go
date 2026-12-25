// [INPUT]: 受信规划层冻结的隔离声明、当前声明及显式单条或双条固定验证命令。
// [OUTPUT]: 拒绝配置或命令漂移。旧单条声明相符仍返回不支持；双条声明亦不产生执行许可。
// [POS]: 投影程序验证的纯数据边界。无工具注册、进程、环境或文件访问。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package tools

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/contract"
)

// ProjectedProgramProfile 仅声明一个本地镜像和一个无 Git 投影视图。
// 只接受完整镜像 ID，不解析标签。所有字段按值冻结，不包含环境、凭据和宿主路径。
type ProjectedProgramProfile struct {
	Backend             ExecBackend
	ImageID             string
	MaxPIDs             int
	UID, GID            uint32
	Network             string
	PullPolicy          string
	ReadOnlyRoot        bool
	WorkspaceMode       string
	Fallback            string
	CommandsFingerprint string
}

var projectedImageID = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// CheckProjectedProgram 只比较声明，不能替代来源校验、授权和真实隔离证明。
// frozen 必须来自独立冻结的验证计划，不能从当前请求反推。既不接受默认
// 档位，也不把错误回退到通用命令工具。返回值永远非 nil。
func CheckProjectedProgram(frozen, current ProjectedProgramProfile, commands []contract.VerificationCommandSpec) error {
	if frozen != current {
		return errors.New("projected verification profile differs from the frozen plan")
	}
	if frozen.Backend != ExecBackendDocker || !projectedImageID.MatchString(frozen.ImageID) ||
		validateDockerImageAndPIDs(frozen.ImageID, frozen.MaxPIDs) != nil ||
		frozen.UID == 0 || frozen.GID == 0 || frozen.UID == ^uint32(0) || frozen.GID == ^uint32(0) ||
		frozen.Network != "none" || frozen.PullPolicy != "never" || !frozen.ReadOnlyRoot ||
		frozen.WorkspaceMode != "git-free-recursive-readonly" || frozen.Fallback != "deny" {
		return errors.New("projected verification requires an explicit isolated read-only profile")
	}
	if len(commands) != 1 || !contract.ValidAcceptanceIdentifier(commands[0].ID) {
		return errors.New("projected verification requires exactly one identified check")
	}
	raw := commands[0].Arguments
	if len(raw) > 64<<10 {
		return errors.New("projected verification arguments exceed the size limit")
	}
	args, err := contract.ParseExecArguments(raw)
	if err != nil || args.CWD != "." || len(args.Env) != 0 || len(args.EnvRefs) != 0 {
		return errors.New("projected verification requires a root command without environment overrides")
	}
	// 只接受装配层生成的完整规范参数，不接受重复键、缺省预算或目录别名。
	encoded, err := json.Marshal(args)
	if err != nil || !bytes.Equal(encoded, raw) {
		return errors.New("projected verification arguments must use the frozen canonical encoding")
	}
	for _, arg := range args.Argv {
		if strings.TrimSpace(arg) == "" || strings.ContainsFunc(arg, unicode.IsControl) {
			return errors.New("invalid projected verification argument")
		}
	}
	digest, err := contract.FingerprintVerificationCommands(commands)
	if err != nil || digest != frozen.CommandsFingerprint {
		return errors.New("projected verification command differs from the frozen plan")
	}
	// 镜像、实际挂载和命令执行边界尚无可信运行时证明。此处绝不授予启动权限。
	return fmt.Errorf("projected verification isolation not established: %w", errors.ErrUnsupported)
}

// ProjectedProgramPairProfileV1 将原冻结安全档位与显式本机 Docker 身份绑定。
// 两份档位必须分别来自已经审阅的计划与当前调用，不从当前配置反推授权。
type ProjectedProgramPairProfileV1 struct {
	ProjectedProgramProfile
	DockerBinaryPath   string
	DockerBinarySHA256 string
	DockerSocketPath   string
	DockerSocketDevice uint64
	DockerSocketInode  uint64
	DockerDaemonID     string
}

// ProjectedProgramPairFileV1 是已验证可见文件的相对身份，不含正文。
type ProjectedProgramPairFileV1 struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Bytes  int64  `json:"bytes"`
	Mode   string `json:"mode"`
}

// ProjectedProgramPairCommandReceiptV1 仅记录单次专属容器的观测事实。
// 不证明整个任务已验收；未知启动、退出、回收或视图漂移不得标为完成。
type ProjectedProgramPairCommandReceiptV1 struct {
	ID                string `json:"id"`
	ArgumentsSHA256   string `json:"arguments_sha256"`
	CommandIndex      int    `json:"command_index"`
	ContainerID       string `json:"container_id"`
	ImageID           string `json:"image_id"`
	DaemonID          string `json:"daemon_id"`
	Outcome           string `json:"outcome"`
	Started           bool   `json:"started"`
	Terminal          bool   `json:"terminal"`
	ContainerRemoved  bool   `json:"container_removed"`
	RuntimeVerified   bool   `json:"runtime_verified"`
	MountVerified     bool   `json:"mount_verified"`
	ExitCode          int    `json:"exit_code"`
	OutputSHA256      string `json:"output_sha256"`
	OutputBytes       int64  `json:"output_bytes"`
	OutputCapped      bool   `json:"output_capped"`
	BeforeObservation string `json:"before_observation"`
	AfterObservation  string `json:"after_observation"`
}

const (
	projectedPairCommandsV1     = 2
	projectedPairOutputLimitV1  = 256 << 10
	projectedPairTimeoutLimitV1 = 600_000
)

var errProjectedPairProfileV1 = errors.New("invalid frozen projected verification pair profile")

// ValidateProjectedProgramPairProfileV1 比较明确双命令的完整原始档位。
// 仅纯数据验证；成功不认证实际 Docker、视图、工作流领取或执行权限。
func ValidateProjectedProgramPairProfileV1(frozen, current ProjectedProgramPairProfileV1, commands []contract.VerificationCommandSpec) error {
	p := frozen.ProjectedProgramProfile
	if frozen != current || p.Backend != ExecBackendDocker || !projectedPairDigestV1(p.ImageID) ||
		validateDockerImageAndPIDs(p.ImageID, p.MaxPIDs) != nil ||
		p.UID == 0 || p.GID == 0 || p.UID == ^uint32(0) || p.GID == ^uint32(0) ||
		p.Network != "none" || p.PullPolicy != "never" || !p.ReadOnlyRoot ||
		p.WorkspaceMode != "git-free-recursive-readonly" || p.Fallback != "deny" ||
		!projectedPairPathV1(frozen.DockerBinaryPath) || !projectedPairDigestV1(frozen.DockerBinarySHA256) ||
		!projectedPairPathV1(frozen.DockerSocketPath) || strings.ContainsAny(frozen.DockerSocketPath, "%?#") ||
		frozen.DockerBinaryPath == frozen.DockerSocketPath || frozen.DockerSocketDevice == 0 || frozen.DockerSocketInode == 0 ||
		!projectedPairTextV1(frozen.DockerDaemonID, 128) || strings.ContainsFunc(frozen.DockerDaemonID, func(r rune) bool { return r < 0x21 || r > 0x7e }) ||
		len(commands) != projectedPairCommandsV1 || commands[0].ID == commands[1].ID {
		return errProjectedPairProfileV1
	}
	left, err := projectedPairArgumentsV1(commands[0])
	if err != nil {
		return err
	}
	right, err := projectedPairArgumentsV1(commands[1])
	if err != nil || slices.Equal(left.Argv, right.Argv) {
		return errProjectedPairProfileV1
	}
	digest, err := contract.FingerprintVerificationCommands(commands)
	if err != nil || digest != p.CommandsFingerprint {
		return errProjectedPairProfileV1
	}
	return nil
}

// projectedPairDigestV1 排除空/全零或非规范摘要。
func projectedPairDigestV1(v string) bool {
	return projectedImageID.MatchString(v) && v != "sha256:"+strings.Repeat("0", 64)
}

// projectedPairTextV1 把不可信文本限制到无控制字符、无凭据正文的冻结参数。
func projectedPairTextV1(s string, maximum int) bool {
	return s != "" && len(s) <= maximum && utf8.ValidString(s) && strings.TrimSpace(s) != "" &&
		!strings.ContainsFunc(s, unicode.IsControl) && string(contract.Redact([]byte(s))) == s
}

// projectedPairPathV1 不解释路径别名或用户目录展开。
func projectedPairPathV1(s string) bool {
	return projectedPairTextV1(s, 1024) && strings.TrimSpace(s) == s && path.IsAbs(s) &&
		s != "/" && path.Clean(s) == s && strings.Count(s, "/") <= 32 && !strings.ContainsAny(s, "\\:")
}

// projectedPairArgumentsV1 在实际执行边界重复核对原始规范参数，不读写凭据。
func projectedPairArgumentsV1(spec contract.VerificationCommandSpec) (contract.ExecArguments, error) {
	var zero contract.ExecArguments
	if !contract.ValidAcceptanceIdentifier(spec.ID) || !projectedPairTextV1(spec.ID, 128) ||
		len(spec.Arguments) == 0 || len(spec.Arguments) > 64<<10 || !utf8.Valid(spec.Arguments) {
		return zero, errProjectedPairProfileV1
	}
	a, err := contract.ParseExecArguments(spec.Arguments)
	if err != nil || a.CWD != "." || a.Env != nil || a.EnvRefs != nil ||
		a.TimeoutMS < 1 || a.TimeoutMS > projectedPairTimeoutLimitV1 ||
		a.MaxOutputBytes < 1 || a.MaxOutputBytes > projectedPairOutputLimitV1 || len(a.Argv) == 0 || len(a.Argv) > 64 {
		return zero, errProjectedPairProfileV1
	}
	for _, arg := range a.Argv {
		if !projectedPairTextV1(arg, 4<<10) {
			return zero, errProjectedPairProfileV1
		}
		flag, _, _ := strings.Cut(arg, "=")
		if strings.HasPrefix(flag, "-") && contract.SensitiveKey(strings.TrimLeft(flag, "-")) {
			return zero, errProjectedPairProfileV1
		}
	}
	if !projectedPairExecutableV1(a.Argv) {
		return zero, errProjectedPairProfileV1
	}
	canonical, err := canonicaljson.Marshal(a)
	if err != nil || !bytes.Equal(canonical, spec.Arguments) {
		return zero, errProjectedPairProfileV1
	}
	return a, nil
}

// projectedPairExecutableV1 继续拒绝已知启动、shell、安装、网络、数据库入口。
// 这不是任意代码行为的证明；实际隔离仍由独立容器和冻结视图建立。
func projectedPairExecutableV1(argv []string) bool {
	executable := argv[0]
	if !projectedPairPathV1(executable) {
		return false
	}
	for _, mounted := range []string{"/workspace", "/tmp", "/run", "/proc", "/sys", "/dev"} {
		if executable == mounted || strings.HasPrefix(executable, mounted+"/") {
			return false
		}
	}
	name := strings.ToLower(path.Base(executable))
	switch name {
	case "sh", "bash", "dash", "zsh", "fish", "ksh", "csh", "tcsh", "ash", "pwsh", "powershell", "cmd",
		"env", "sudo", "su", "busybox", "xargs", "nohup", "setsid", "chroot", "nsenter", "unshare",
		"curl", "wget", "nc", "netcat", "nmap", "ssh", "scp", "sftp", "rsync", "ftp", "telnet",
		"docker", "podman", "kubectl", "git",
		"psql", "mysql", "mariadb", "sqlplus", "redis-cli", "mongosh", "mongo", "sqlite3", "duckdb", "sqlcmd",
		"npm", "npx", "pnpm", "yarn", "pip", "pip3", "uv", "poetry", "apt", "apt-get", "yum", "apk", "brew":
		return false
	case "go":
		if len(argv) < 2 || (argv[1] != "test" && argv[1] != "vet") {
			return false
		}
	}
	if name == "node" || name == "nodejs" || strings.HasPrefix(name, "python") || name == "ruby" || name == "perl" || name == "php" {
		for _, a := range argv[1:] {
			flag, _, _ := strings.Cut(a, "=")
			switch flag {
			case "-c", "-e", "-p", "-r", "--eval", "--print", "--command":
				return false
			}
		}
	}
	return true
}
