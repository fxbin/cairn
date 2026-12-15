// [INPUT]: 受信规划层冻结的隔离声明、当前声明及单条固定验证命令。
// [OUTPUT]: 拒绝配置或命令漂移。声明相符仍返回不支持，不产生执行许可。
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
	"regexp"
	"strings"
	"unicode"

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
