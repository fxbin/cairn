// [INPUT]: 已解析的工作区目标、语言诊断器和装配的执行边界。
// [OUTPUT]: 返回可定位的诊断项。诊断器未运行或异常时返回失败。
// [POS]: 复用 ExecRunner 的 HOME、只读挂载和终止处理。诊断器禁止联网安装。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/ports"
)

// diagnosticsTimeout 限制单次诊断命令墙钟时间。
const diagnosticsTimeout = 60 * time.Second

// diagnosticsMaxItems 限制返回的诊断条数。
const diagnosticsMaxItems = 200

// diagnosticsMaxOutput 限制只读诊断器捕获的合并输出。
const diagnosticsMaxOutput = 256 * 1024

// LspDiagnostics 在工作区读取语言诊断（只读，不改文件）。
type LspDiagnostics struct {
	Workspace Workspace
	Command   ExecCommand
}

// SideEffect 声明诊断命令无工作区副作用。
func (LspDiagnostics) SideEffect() contract.SideEffectClass { return contract.SideEffectNone }

// Spec 返回 lsp_diagnostics 的受限 JSON 参数定义。
func (tool LspDiagnostics) Spec() ports.ToolSpec {
	return ports.ToolSpec{
		Name:        "lsp_diagnostics",
		Description: "Read type/lint diagnostics for the workspace (gopls check, go vet, or tsc). Returns structured file/line/severity/message items. Fails closed when no diagnostic engine is available.",
		Parameters:  json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"path":{"type":"string","description":"Optional workspace-relative file or directory to diagnose."},"engine":{"type":"string","enum":["auto","gopls","go_vet","tsc"],"description":"Force an engine; default auto."}}}`),
	}
}

// diagnosticItem 是一条可定位诊断。
type diagnosticItem struct {
	File     string `json:"file"`
	Line     int    `json:"line"`
	Column   int    `json:"column,omitempty"`
	Severity string `json:"severity"`
	Message  string `json:"message"`
}

// diagnosticsResult 是 lsp_diagnostics 的稳定数据形状。
type diagnosticsResult struct {
	Engine       string           `json:"engine"`
	Path         string           `json:"path,omitempty"`
	Items        []diagnosticItem `json:"items"`
	ItemCount    int              `json:"item_count"`
	OutputTail   string           `json:"output_tail,omitempty"`
	EngineBinary string           `json:"engine_binary,omitempty"`
}

// diagnosticsArguments 是 lsp_diagnostics 的内部解码参数。
type diagnosticsArguments struct {
	Path   string `json:"path"`
	Engine string `json:"engine"`
}

var (
	reGoplsLine = regexp.MustCompile(`(?m)^(.+?):(\d+):(\d+):\s+(.+)$`)
	reGoVetLine = regexp.MustCompile(`(?m)^(.+?):(\d+):(\d+):\s+(.+)$`)
	reTscLine   = regexp.MustCompile(`(?m)^(.+?)\((\d+),(\d+)\):\s+(error|warning)\s+TS\d+:\s*(.+)$`)
)

// Execute 选择引擎并返回结构化诊断。
func (tool LspDiagnostics) Execute(ctx context.Context, raw json.RawMessage) contract.ToolResult {
	var args diagnosticsArguments
	if len(raw) > 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, &args); err != nil {
			return contract.ToolFailure("invalid_arguments", "lsp_diagnostics arguments must be an object")
		}
	}
	root := tool.Workspace.Root
	if strings.TrimSpace(args.Path) == "" {
		args.Path = ""
	}
	target, relative, err := tool.Workspace.Resolve(args.Path)
	if err != nil {
		return contract.ToolFailure("invalid_path", err.Error())
	}
	engine := strings.TrimSpace(args.Engine)
	command := tool.Command
	command.Workspace = tool.Workspace
	command.HostConfined, command.HostWrite = true, false
	docker := command.executionBackend() == ExecBackendDocker
	var engines []string
	switch engine {
	case "", "auto":
		if hasGoModule(root) {
			engines = append(engines, "gopls", "go_vet")
		}
		engines = append(engines, "tsc")
	case "gopls", "go_vet", "tsc":
		engines = []string{engine}
	default:
		return contract.ToolFailure("invalid_arguments", "engine must be auto|gopls|go_vet|tsc")
	}
	project := target
	relativeProject := relative
	if info, err := os.Stat(target); err != nil || !info.IsDir() {
		project = filepath.Dir(target)
		relativeProject = filepath.Dir(relative)
	}
	if docker || runtime.GOOS == "linux" {
		// Docker 和 bubblewrap 将工作区绑定到 /workspace。同名宿主路径可能被覆盖。
		target = "./" + filepath.ToSlash(relative)
		project = "./" + filepath.ToSlash(relativeProject)
	}
	result := contract.ToolFailure("diagnostics_unavailable", "no diagnostic engine available (gopls/go/tsc)")
	for _, picked := range engines {
		attempts, err := planDiagnostics(picked, target, project, docker)
		if err != nil {
			result = contract.ToolFailure("diagnostics_unavailable", err.Error())
			continue
		}
		for _, argv := range attempts {
			result = command.executeArgv(ctx, ExecArguments{
				Argv: argv, TimeoutMS: int(diagnosticsTimeout.Milliseconds()), MaxOutputBytes: diagnosticsMaxOutput,
			}, execRunOptions{
				requireHome: true, workspaceReadOnly: true,
				format: func(data execCommandOutput, code string, outputBytes int64) contract.ToolResult {
					return formatDiagnostics(picked, args.Path, data, code, outputBytes)
				},
			})
			switch result.Code {
			case "sandbox_unavailable":
				return contract.ToolFailure("diagnostics_unavailable", result.Preview)
			case contract.CodeTerminationUnconfirmed:
				// 只读沙箱没有可提交对账的副作用。报告未确认终止并关闭工具回执。
				return contract.ToolFailure("diagnostics_failed", result.Preview)
			case "diagnostics_unavailable":
				continue
			default:
				return result
			}
		}
	}
	return result
}

// planDiagnostics 只选择既有诊断器。容器内仅在可执行文件缺失时换用另一个候选。
func planDiagnostics(engine, target, project string, docker bool) ([][]string, error) {
	switch engine {
	case "gopls":
		binary, err := diagnosticsBinary("gopls", docker)
		return [][]string{{binary, "check", target}}, err
	case "go_vet":
		binary, err := diagnosticsBinary("go", docker)
		return [][]string{{binary, "vet", "./..."}}, err
	case "tsc":
		flags := []string{"--noEmit", "--pretty", "false", "-p", project}
		if docker {
			return [][]string{
				append([]string{"npx", "--no-install", "tsc"}, flags...),
				append([]string{"tsc"}, flags...),
			}, nil
		}
		binary, err := diagnosticsBinary("npx", false)
		if err == nil {
			return [][]string{append([]string{binary, "--no-install", "tsc"}, flags...)}, nil
		}
		binary, err = diagnosticsBinary("tsc", false)
		return [][]string{append([]string{binary}, flags...)}, err
	default:
		return nil, errors.New("invalid diagnostic engine")
	}
}

// diagnosticsBinary 查找当前执行边界使用的命令名。
func diagnosticsBinary(name string, docker bool) (string, error) {
	if docker {
		return name, nil
	}
	binary, err := exec.LookPath(name)
	if err != nil {
		return "", fmt.Errorf("executable not found: %s", name)
	}
	return binary, nil
}

// hasGoModule 只判断目录是否含 Go 模块根。
func hasGoModule(root string) bool {
	info, err := os.Stat(filepath.Join(root, "go.mod"))
	return err == nil && !info.IsDir()
}

// formatDiagnostics 区分可定位的诊断与诊断器自身故障。
func formatDiagnostics(engine, path string, data execCommandOutput, code string, outputBytes int64) contract.ToolResult {
	if code == "cancelled" {
		return contract.ToolFailure(code, "diagnostics did not finish before cancellation or timeout")
	}
	output := string(contract.Redact([]byte(data.Stdout)))
	if data.Backend == string(ExecBackendDocker) && isDockerLaunchExit(data.ExitCode) {
		if data.ExitCode == dockerCommandNotFoundExit {
			return contract.ToolFailure("diagnostics_unavailable", incompleteCommandPreview(data.ExitCode, output))
		}
		return contract.ToolFailure("diagnostics_failed", incompleteCommandPreview(data.ExitCode, output))
	}
	items := parseDiagnostics(engine, output)
	if data.Signal != "" || code != "ok" && len(items) == 0 {
		return contract.ToolFailure("diagnostics_failed", incompleteCommandPreview(data.ExitCode, output))
	}
	truncated := data.OutputCapped || len(items) > diagnosticsMaxItems
	if len(items) > diagnosticsMaxItems {
		items = items[:diagnosticsMaxItems]
	}
	result := diagnosticsResult{
		Engine: engine, Path: path, EngineBinary: data.Argv[0],
		Items: items, ItemCount: len(items), OutputTail: tailText(output, 4*1024),
	}
	preview := fmt.Sprintf("%s · %d diagnostic(s)", engine, len(items))
	if len(items) > 0 {
		preview += " · " + items[0].File
	}
	return contract.ToolSuccess(result, preview, outputBytes, "", truncated)
}

// parseDiagnostics 按引擎解析诊断行。
func parseDiagnostics(engine, output string) []diagnosticItem {
	items := make([]diagnosticItem, 0, 8)
	lineRe := reGoVetLine
	if engine == "gopls" {
		lineRe = reGoplsLine
	}
	if engine == "tsc" {
		for _, match := range reTscLine.FindAllStringSubmatch(output, -1) {
			line, _ := strconv.Atoi(match[2])
			column, _ := strconv.Atoi(match[3])
			items = append(items, diagnosticItem{
				File:     match[1],
				Line:     line,
				Column:   column,
				Severity: match[4],
				Message:  match[5],
			})
		}
		return items
	}
	for _, raw := range strings.Split(output, "\n") {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		match := lineRe.FindStringSubmatch(raw)
		if match == nil {
			continue
		}
		line, _ := strconv.Atoi(match[2])
		column, _ := strconv.Atoi(match[3])
		items = append(items, diagnosticItem{
			File:     match[1],
			Line:     line,
			Column:   column,
			Severity: "error",
			Message:  match[4],
		})
	}
	return items
}
