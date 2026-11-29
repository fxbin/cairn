//go:build darwin

// seatbelt_darwin.go 在 macOS 上用 sandbox-exec 包裹 host 后端命令：
// 默认拒绝网络与工作区外写入，写权限跟随 Policy.Write 档位。
// 与 Codex/DSH 同构：OS 原生沙箱 + 工作区写 + 越界审批。
// Author: fxbin
// [INPUT]: 规范工作区、临时目录范围与命令约束。
// [OUTPUT]: 平台沙箱规则只允许对应档位的文件访问。
// [POS]: 受控命令与只读诊断复用的原生沙箱。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
package tools

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// SeatbeltExecutable 是 macOS 自带的沙箱入口。
const SeatbeltExecutable = "/usr/bin/sandbox-exec"

// SeatbeltProfileVersion 是 seatbelt 配置文件版本头。
const SeatbeltProfileVersion = "1"

// seatbeltAlwaysWritableRoots 是平台固定的系统临时根：macOS 默认的临时目录位于
// /private/var/folders，/tmp 与 /var 是指向 /private 的符号链接，两种拼写都放行。
// 编译器缓存与测试临时写落在这些根之下；工作区之外的其它位置默认不可写。当前进程
// 使用其他临时目录时，由 sandboxTempRoots 追加其规范路径。
var seatbeltAlwaysWritableRoots = []string{"/private/tmp", "/tmp", "/var/folders", "/private/var/folders"}

// seatbeltUnquotableChars 是无法安全写进 profile 字符串的字符。Seatbelt 对路径中的空白
// 与引号敏感，工作区根和额外放行的临时目录都先失败关闭，而不是生成错误的 profile。
const seatbeltUnquotableChars = " \t\n\""

// SeatbeltAvailable 判断 seatbelt 入口是否存在。
func SeatbeltAvailable() bool {
	info, err := os.Stat(SeatbeltExecutable)
	return err == nil && !info.IsDir()
}

// sandboxTempLayout 返回 macOS 上沙箱始终可写的固定临时根。Seatbelt 不自建任何路径，
// 没有沙箱提供的临时根。固定临时根的第一个必须是规范的真实路径：受控 HOME 退回到
// 它时直接使用这个拼写。
func sandboxTempLayout() (fixed, provided []string) {
	return seatbeltAlwaysWritableRoots, nil
}

// SeatbeltProfile 生成 sandbox-exec 配置文本：默认拒绝，按档位放行。
func SeatbeltProfile(options SeatbeltOptions) (string, error) {
	return seatbeltProfile(options, currentSandboxTempInput())
}

// seatbeltProfile 是 SeatbeltProfile 的可注入实现：input 提供当前进程的临时目录环境，
// 测试传入固定值。
func seatbeltProfile(options SeatbeltOptions, input sandboxTempInput) (string, error) {
	// 工作区根的三类无效取值附上同一原因码：错误文本照常给命令结果，只读诊断只取原因码。
	if strings.TrimSpace(options.WorkspaceRoot) == "" {
		return "", newSandboxConfinementError(SandboxConfinementWorkspaceRoot, "workspace root is required for seatbelt profile")
	}
	root := filepath.Clean(options.WorkspaceRoot)
	if !filepath.IsAbs(root) {
		return "", newSandboxConfinementError(SandboxConfinementWorkspaceRoot, "workspace root must be absolute")
	}
	// Seatbelt 对路径中的空格敏感；先失败关闭而不是生成错误 profile。
	if strings.ContainsAny(root, seatbeltUnquotableChars) {
		return "", newSandboxConfinementError(SandboxConfinementWorkspaceRoot, "workspace root must not contain whitespace or quotes")
	}
	var b strings.Builder
	fmt.Fprintf(&b, "(version %s)\n", SeatbeltProfileVersion)
	b.WriteString("(deny default)\n")
	// 进程与基础只读面
	b.WriteString("(allow process-exec)\n")
	b.WriteString("(allow process-fork)\n")
	b.WriteString("(allow process-info-pidinfo)\n")
	b.WriteString("(allow process-info-pidfdinfo)\n")
	b.WriteString("(allow sysctl-read)\n")
	b.WriteString("(allow mach-lookup)\n")
	b.WriteString("(allow file-ioctl)\n")
	b.WriteString("(allow file-read-metadata)\n")
	b.WriteString("(allow file-read*)\n")
	b.WriteString("(allow file-write-data (literal \"/dev/null\"))\n")
	b.WriteString("(allow file-write-data (literal \"/dev/stdout\"))\n")
	b.WriteString("(allow file-write-data (literal \"/dev/stderr\"))\n")
	// 临时目录：编译器/测试缓存常用。内核按符号链接解析后的规范路径匹配
	// subpath 规则，macOS 用户级临时目录实际位于 /private/var/folders
	//（/var 是指向 /private/var 的符号链接），仅写 /var/folders 在真实系统
	// 上不可达，必须同时放行规范路径。子进程继承的 TMPDIR 指向别处时同样放行其
	// 规范路径，否则它连工作目录都建不出来；过宽的临时目录在此失败关闭。
	tempRoots, err := sandboxTempRoots(seatbeltAlwaysWritableRoots, input, sandboxTempScopeOf(root, options.WriteMode == SeatbeltWriteWorkspace, input))
	if err != nil {
		return "", err
	}
	for _, tempRoot := range tempRoots {
		if strings.ContainsAny(tempRoot, seatbeltUnquotableChars) {
			return "", newSandboxConfinementError(SandboxConfinementTempDir, "sandbox temp dir %q must not contain whitespace or quotes", input.TempDir())
		}
		if options.WorkspaceReadOnly {
			fmt.Fprintf(&b, "(allow file-write* (require-all (subpath %q) (require-not (subpath %q))))\n", tempRoot, root)
		} else {
			fmt.Fprintf(&b, "(allow file-write* (subpath %q))\n", tempRoot)
		}
	}
	if options.WriteMode == SeatbeltWriteWorkspace && !options.WorkspaceReadOnly {
		fmt.Fprintf(&b, "(allow file-write* (subpath \"%s\"))\n", root)
	}
	if options.AllowNetwork {
		b.WriteString("(allow network*)\n")
	} else {
		b.WriteString("(deny network*)\n")
	}
	return b.String(), nil
}

// WrapSeatbelt 将 argv 包成 sandbox-exec 调用；profile 为空时失败关闭。
func WrapSeatbelt(profilePath string, argv []string) ([]string, error) {
	if strings.TrimSpace(profilePath) == "" {
		return nil, fmt.Errorf("seatbelt profile path is required")
	}
	if len(argv) == 0 {
		return nil, fmt.Errorf("argv is required")
	}
	wrapped := []string{SeatbeltExecutable, "-f", profilePath, "--"}
	return append(wrapped, argv...), nil
}

// HostWriteModeFromPolicy 将写策略字符串映射到 seatbelt 写档。
func HostWriteModeFromPolicy(writePolicy string) SeatbeltWriteMode {
	switch strings.ToLower(strings.TrimSpace(writePolicy)) {
	case "deny":
		return SeatbeltWriteNone
	default:
		return SeatbeltWriteWorkspace
	}
}
