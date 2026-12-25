// [INPUT]: 用户选择的任务、仓库投影视图、两个明确验证命令、文件证据和本机隔离声明。
// [OUTPUT]: 严格规范化的单次并行离线验证计划及审阅摘要。
// [POS]: 纯领域合同，只冻结声明；不读仓库、不启动命令、不产生授权或验收。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package workflow

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"path"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/contract"
)

const (
	ProjectVerificationPairVersionV1 = 1
	ProjectVerificationPairModeV1    = "offline-project-verification-pair-v1"
	// ProjectVerificationPairLocalModeV1 仅标识显式本地普通任务来源；App 须另行核对，不扩大原 Issue 路径。
	ProjectVerificationPairLocalModeV1    = "offline-project-verification-local-pair-v1"
	ProjectVerificationPairReadScopeV1    = "full-visible-projection"
	ProjectVerificationPairMaxCommandsV1  = 2
	ProjectVerificationPairMaxPlanBytesV1 = 128 << 10

	projectVerificationPairDomainV1          = "cairn.workflow.offline-project-verification-pair.v1"
	projectVerificationPairMaxFilesV1        = 64
	projectVerificationPairMaxArgvV1         = 64
	projectVerificationPairMaxArgBytesV1     = 4 << 10
	projectVerificationPairMaxArgumentsV1    = 64 << 10
	projectVerificationPairMaxTimeoutMSV1    = 600_000
	projectVerificationPairMaxOutputBytesV1  = 256 << 10
	projectVerificationPairMaxPinnedBytesV1  = 4 << 20
	projectVerificationPairMaxPathBytesV1    = 1024
	projectVerificationPairMaxPathSegmentsV1 = 32
)

// ErrProjectVerificationPairPlanV1 不回显可能含敏感内容的计划输入。
var ErrProjectVerificationPairPlanV1 = errors.New("invalid reviewed offline project verification pair plan")

// ProjectVerificationPairProgramV1 冻结显式本机 Docker 身份和资源档位，不认证实际守护进程。
// 本模式仅可使用本地镜像、无网络、递归只读工作区、只读根、无回退的实际边界。
type ProjectVerificationPairProgramV1 struct {
	ImageID            string `json:"image_id"`
	UID                uint32 `json:"uid"`
	GID                uint32 `json:"gid"`
	MaxPIDs            int    `json:"max_pids"`
	DockerBinaryPath   string `json:"docker_binary_path"`
	DockerBinarySHA256 string `json:"docker_binary_sha256"`
	DockerSocketPath   string `json:"docker_socket_path"`
	DockerDaemonID     string `json:"docker_daemon_id"`
	DockerSocketDevice uint64 `json:"docker_socket_device"`
	DockerSocketInode  uint64 `json:"docker_socket_inode"`
}

// ProjectVerificationPairFileV1 固定需核对的可见文件；它不是文件读取 ACL。
type ProjectVerificationPairFileV1 struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Bytes  int64  `json:"bytes"`
	Mode   string `json:"mode"`
}

// ProjectVerificationPairPlanV1 显式允许审阅整个已冻结可见投影，而非只允许读取 Files。
// Commands 的顺序即角色/证据次序；两个角色都从同一基线独立读取，不继承对方状态或审批。
// CriterionID 冻结明确选定标准；App 仍须核对原验收合同中该标准恰含两条原检查。
// Mode 精确分隔原 Issue 与显式本地普通任务，分别核对来源；不替调用方选取模式。
// 任务的真实身份、原任务计划与工作区归属仍须由 App 在执行前重新核验。
type ProjectVerificationPairPlanV1 struct {
	Version          int                                `json:"version"`
	Mode             string                             `json:"mode"`
	LaunchID         string                             `json:"launch_id"`
	WorkspaceHash    string                             `json:"workspace_hash"`
	StateScopeHash   string                             `json:"state_scope_hash"`
	TaskID           string                             `json:"task_id"`
	TaskRevision     uint64                             `json:"task_revision"`
	AcceptanceDigest string                             `json:"acceptance_digest"`
	CriterionID      string                             `json:"criterion_id"`
	ReadScope        string                             `json:"read_scope"`
	Baseline         ProjectedPlanBaseline              `json:"baseline"`
	Program          ProjectVerificationPairProgramV1   `json:"program"`
	Commands         []contract.VerificationCommandSpec `json:"commands"`
	Files            []ProjectVerificationPairFileV1    `json:"files"`
	MaxCommands      int                                `json:"max_commands"`
}

func projectVerificationPairTextV1(s string, max int) bool {
	return s != "" && len(s) <= max && utf8.ValidString(s) &&
		strings.TrimSpace(s) != "" && !strings.ContainsFunc(s, unicode.IsControl) &&
		string(contract.Redact([]byte(s))) == s
}

// 路径按 POSIX 拼写冻结，实际无链接/同一目录身份仍由 Runtime 核验。
func projectVerificationPairAbsolutePathV1(s string) bool {
	return projectVerificationPairTextV1(s, projectVerificationPairMaxPathBytesV1) &&
		strings.TrimSpace(s) == s && path.IsAbs(s) && s != "/" && path.Clean(s) == s &&
		!strings.ContainsAny(s, "\\:") && strings.Count(s, "/") <= projectVerificationPairMaxPathSegmentsV1
}

func projectVerificationPairRelativePathV1(s string) bool {
	if !projectVerificationPairTextV1(s, projectVerificationPairMaxPathBytesV1) ||
		strings.TrimSpace(s) != s || path.IsAbs(s) || path.Clean(s) != s ||
		s == "." || s == ".." || strings.HasPrefix(s, "../") || strings.ContainsAny(s, "\\:") ||
		strings.Count(s, "/") >= projectVerificationPairMaxPathSegmentsV1 {
		return false
	}
	// 不允许凭据、Git 元数据或显然敏感的文件证据坐标；实际完整保护判断仍归投影器所有。
	for _, part := range strings.Split(strings.ToLower(s), "/") {
		if part == ".git" || part == ".ssh" || part == ".aws" || part == ".gnupg" ||
			part == ".env" || strings.HasPrefix(part, ".env.") || part == ".npmrc" ||
			part == ".netrc" || part == "_netrc" || strings.Contains(part, "credential") ||
			part == "id_rsa" || part == "id_dsa" || part == "id_ecdsa" || part == "id_ed25519" ||
			strings.HasSuffix(part, ".pem") || strings.HasSuffix(part, ".key") ||
			strings.HasSuffix(part, ".p12") || strings.HasSuffix(part, ".pfx") {
			return false
		}
		stem, _, _ := strings.Cut(part, ".")
		if stem == "secrets" || stem == "tokens" {
			return false
		}
	}
	return true
}

func (p ProjectVerificationPairProgramV1) validate() error {
	if !parallelDigest(p.ImageID) || p.UID == 0 || p.UID == math.MaxUint32 ||
		p.GID == 0 || p.GID == math.MaxUint32 || p.MaxPIDs < 1 || p.MaxPIDs > 1024 ||
		!projectVerificationPairAbsolutePathV1(p.DockerBinaryPath) || !parallelDigest(p.DockerBinarySHA256) ||
		!projectVerificationPairAbsolutePathV1(p.DockerSocketPath) || p.DockerBinaryPath == p.DockerSocketPath ||
		p.DockerSocketDevice == 0 || p.DockerSocketInode == 0 ||
		!projectVerificationPairTextV1(p.DockerDaemonID, 128) ||
		strings.ContainsFunc(p.DockerDaemonID, func(r rune) bool { return r < 0x21 || r > 0x7e }) {
		return ErrProjectVerificationPairPlanV1
	}
	return nil
}

// 不把明显的启动、网络、数据库、安装或 shell 入口解释为只读验证。
// 这只是拒绝已知不适用命令，不是任意程序行为的证明；实际进程必须使用冻结隔离。
func projectVerificationPairExecutableV1(argv []string) bool {
	executable := argv[0]
	if !projectVerificationPairAbsolutePathV1(executable) {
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

// ProjectVerificationPairCommandArgumentsV1 使用既有参数合同，但拒绝默认值、目录别名、
// 非规范 JSON、环境覆盖及凭据引用。结果仍只是一条明确冻结的提议，不产生调用授权。
func ProjectVerificationPairCommandArgumentsV1(spec contract.VerificationCommandSpec) (contract.ExecArguments, error) {
	var zero contract.ExecArguments
	if !contract.ValidAcceptanceIdentifier(spec.ID) ||
		string(contract.Redact([]byte(spec.ID))) != spec.ID ||
		len(spec.Arguments) == 0 || len(spec.Arguments) > projectVerificationPairMaxArgumentsV1 ||
		!utf8.Valid(spec.Arguments) {
		return zero, ErrProjectVerificationPairPlanV1
	}
	args, err := contract.ParseExecArguments(spec.Arguments)
	if err != nil || args.CWD != "." || args.Env != nil || args.EnvRefs != nil ||
		args.TimeoutMS < 1 || args.TimeoutMS > projectVerificationPairMaxTimeoutMSV1 ||
		args.MaxOutputBytes < 1 || args.MaxOutputBytes > projectVerificationPairMaxOutputBytesV1 ||
		len(args.Argv) == 0 || len(args.Argv) > projectVerificationPairMaxArgvV1 {
		return zero, ErrProjectVerificationPairPlanV1
	}
	for _, arg := range args.Argv {
		if !projectVerificationPairTextV1(arg, projectVerificationPairMaxArgBytesV1) {
			return zero, ErrProjectVerificationPairPlanV1
		}
		flag, _, _ := strings.Cut(arg, "=")
		if strings.HasPrefix(flag, "-") && contract.SensitiveKey(strings.TrimLeft(flag, "-")) {
			return zero, ErrProjectVerificationPairPlanV1
		}
	}
	if !projectVerificationPairExecutableV1(args.Argv) {
		return zero, ErrProjectVerificationPairPlanV1
	}
	// 比较整个原始对象，拒绝重复键、未知字段、缺省参数、字段别名及空环境覆盖。
	canonical, err := canonicaljson.Marshal(args)
	if err != nil || !bytes.Equal(canonical, spec.Arguments) {
		return zero, ErrProjectVerificationPairPlanV1
	}
	return args, nil
}

// Validate 仅验证类型、形状、预算与同一冻结计划的内在一致性。
func (p ProjectVerificationPairPlanV1) Validate() error {
	if p.Version != ProjectVerificationPairVersionV1 || (p.Mode != ProjectVerificationPairModeV1 && p.Mode != ProjectVerificationPairLocalModeV1) ||
		p.ReadScope != ProjectVerificationPairReadScopeV1 || p.MaxCommands != ProjectVerificationPairMaxCommandsV1 ||
		!validDefinitionID(p.LaunchID) || !parallelDigest(p.WorkspaceHash) || !parallelDigest(p.StateScopeHash) ||
		!validDefinitionID(p.TaskID) || !strings.HasPrefix(p.TaskID, "task_") || len(p.TaskID) <= len("task_") ||
		p.TaskRevision == 0 || p.TaskRevision > math.MaxInt64 || !parallelDigest(p.AcceptanceDigest) ||
		!contract.ValidAcceptanceIdentifier(p.CriterionID) || string(contract.Redact([]byte(p.CriterionID))) != p.CriterionID ||
		p.Baseline.validate() != nil || !parallelDigest(p.Baseline.Observation) ||
		!parallelDigest(p.Baseline.ProtectedDigest) || !parallelDigest(p.Baseline.ConfigFingerprint) ||
		p.Program.validate() != nil || len(p.Commands) != ProjectVerificationPairMaxCommandsV1 ||
		p.Commands[0].ID == p.Commands[1].ID ||
		len(p.Files) == 0 || len(p.Files) > projectVerificationPairMaxFilesV1 || len(p.Files) > p.Baseline.Files {
		return ErrProjectVerificationPairPlanV1
	}
	left, err := ProjectVerificationPairCommandArgumentsV1(p.Commands[0])
	if err != nil {
		return err
	}
	right, err := ProjectVerificationPairCommandArgumentsV1(p.Commands[1])
	if err != nil {
		return err
	}
	// 不允许只换角色名、时间或输出额度就将同一命令冒充两个独立验证。
	if left.CWD == right.CWD && slices.Equal(left.Argv, right.Argv) {
		return ErrProjectVerificationPairPlanV1
	}
	var total int64
	seen := make(map[string]bool, len(p.Files))
	for i, f := range p.Files {
		key := strings.ToLower(f.Path)
		if !projectVerificationPairRelativePathV1(f.Path) || !parallelDigest(f.SHA256) ||
			f.Bytes < 0 || f.Bytes > projectVerificationPairMaxPinnedBytesV1 ||
			(f.Mode != "100644" && f.Mode != "100755") || seen[key] ||
			(i > 0 && p.Files[i-1].Path >= f.Path) {
			return ErrProjectVerificationPairPlanV1
		}
		seen[key] = true
		total += f.Bytes
	}
	if total > p.Baseline.Bytes {
		return ErrProjectVerificationPairPlanV1
	}
	raw, err := canonicaljson.Marshal(p)
	if err != nil || len(raw) == 0 || len(raw) > ProjectVerificationPairMaxPlanBytesV1 {
		return ErrProjectVerificationPairPlanV1
	}
	return nil
}

// EncodeProjectVerificationPairPlanV1 返回唯一的规范计划字节，不持久化任何事件。
func EncodeProjectVerificationPairPlanV1(p ProjectVerificationPairPlanV1) ([]byte, error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}
	return canonicaljson.Marshal(p)
}

// DecodeProjectVerificationPairPlanV1 必须逐字节匹配规范编码；不容许未知字段、重复键或空值别名。
func DecodeProjectVerificationPairPlanV1(raw []byte) (ProjectVerificationPairPlanV1, error) {
	var p ProjectVerificationPairPlanV1
	if len(raw) == 0 || len(raw) > ProjectVerificationPairMaxPlanBytesV1 || !utf8.Valid(raw) ||
		json.Unmarshal(raw, &p) != nil {
		return ProjectVerificationPairPlanV1{}, ErrProjectVerificationPairPlanV1
	}
	encoded, err := EncodeProjectVerificationPairPlanV1(p)
	if err != nil || !bytes.Equal(encoded, raw) {
		return ProjectVerificationPairPlanV1{}, ErrProjectVerificationPairPlanV1
	}
	return p, nil
}

// Digest 只绑定审阅声明，不表示实际执行、批准或任何验收成立。
func (p ProjectVerificationPairPlanV1) Digest() (string, error) {
	if err := p.Validate(); err != nil {
		return "", err
	}
	return canonicaljson.Fingerprint(projectVerificationPairDomainV1, p)
}
