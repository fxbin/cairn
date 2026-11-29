// [INPUT]: 经审批的测试 argv、装配的执行边界与环境白名单。
// [OUTPUT]: 返回进程退出码、合并输出和结构化测试计数。
// [POS]: 复用 ExecRunner 的工作区、HOME 和进程生命周期。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/fxbin/cairn/internal/contract"
	"github.com/fxbin/cairn/internal/ports"
)

// runTestsTimeout 限制单次测试命令墙钟时间。
const runTestsTimeout = 10 * time.Minute

// runTestsMaxOutput 限制写入 Result 的原始输出字节。
const runTestsMaxOutput = 256 * 1024

// runTestsMaxFailures 限制结构化失败列表长度。
const runTestsMaxFailures = 50

// RunTests 在工作区执行测试 argv 并结构化汇总结果。
type RunTests struct {
	Workspace Workspace
	Command   ExecCommand
}

// SideEffect 将测试子进程归为 process，由现有执行策略决定审批。
func (RunTests) SideEffect() contract.SideEffectClass { return contract.SideEffectProcess }

// Spec 返回 run_tests 的受限 JSON 参数定义。
func (tool RunTests) Spec() ports.ToolSpec {
	return ports.ToolSpec{
		Name:        "run_tests",
		Description: "Run a workspace test command (argv, no shell) and return structured results: exit code, duration, pass/fail counts, and failure samples parsed from go test / vitest / jest style output. Prefer go test ./... or your project's test script. Does not modify files.",
		Parameters:  json.RawMessage(`{"type":"object","additionalProperties":false,"required":["argv"],"properties":{"argv":{"type":"array","minItems":1,"items":{"type":"string","minLength":1}},"cwd":{"type":"string"},"timeout_ms":{"type":"integer","minimum":1000,"maximum":600000}}}`),
	}
}

// testFailure 是一条被解析出的失败用例。
type testFailure struct {
	Name    string `json:"name"`
	Message string `json:"message,omitempty"`
}

// runTestsResult 是 run_tests 的稳定数据形状。
type runTestsResult struct {
	Argv       []string      `json:"argv"`
	CWD        string        `json:"cwd,omitempty"`
	ExitCode   int           `json:"exit_code"`
	DurationMS int64         `json:"duration_ms"`
	Passed     int           `json:"passed"`
	Failed     int           `json:"failed"`
	Skipped    int           `json:"skipped"`
	Failures   []testFailure `json:"failures"`
	Framework  string        `json:"framework,omitempty"`
	OutputTail string        `json:"output_tail"`
	Truncated  bool          `json:"truncated"`
}

// runTestsArguments 是 run_tests 的内部解码参数。
type runTestsArguments struct {
	Argv      []string `json:"argv"`
	CWD       string   `json:"cwd"`
	TimeoutMS int      `json:"timeout_ms"`
}

var (
	reGoFail     = regexp.MustCompile(`(?m)^--- FAIL: (\S+)`)
	reGoPass     = regexp.MustCompile(`(?m)^--- PASS: (\S+)`)
	reGoSkip     = regexp.MustCompile(`(?m)^--- SKIP: (\S+)`)
	reGoSummary  = regexp.MustCompile(`(?m)^(ok|FAIL)\s+\S+`)
	reVitestFail = regexp.MustCompile(`(?m)^\s*(?:×|✗|FAIL)\s+(.+?)(?:\s+\(\d+.*)?$`)
	reJestFail   = regexp.MustCompile(`(?m)^\s*●\s+(.+)$`)
)

// Execute 运行测试命令并解析结构化结果。
func (tool RunTests) Execute(ctx context.Context, raw json.RawMessage) contract.ToolResult {
	var args runTestsArguments
	if err := json.Unmarshal(raw, &args); err != nil {
		return contract.ToolFailure("invalid_arguments", "run_tests arguments must include argv")
	}
	if len(args.Argv) == 0 {
		return contract.ToolFailure("invalid_arguments", "argv is required")
	}
	for _, part := range args.Argv {
		if part == "" || strings.ContainsRune(part, 0) {
			return contract.ToolFailure("invalid_arguments", "argv entries must be non-empty and free of NUL")
		}
	}
	timeout := args.TimeoutMS
	if timeout <= 0 {
		timeout = int(runTestsTimeout.Milliseconds())
	}
	if timeout > int(runTestsTimeout.Milliseconds()) {
		return contract.ToolFailure("invalid_arguments", "run_tests timeout exceeds 10 minutes")
	}
	if strings.TrimSpace(args.CWD) == "" {
		args.CWD = ""
	}
	command := tool.Command
	command.Workspace = tool.Workspace
	result := command.executeArgv(ctx, ExecArguments{
		Argv: args.Argv, CWD: args.CWD, TimeoutMS: timeout, MaxOutputBytes: runTestsMaxOutput,
	}, execRunOptions{requireHome: true, workspaceReadOnly: !command.HostWrite, format: formatRunTests})
	if result.Code == "start" {
		result.Code = "test_run_failed"
	}
	return result
}

// formatRunTests 保留正常退出的测试回执。中断或进程未启动时不报告测试计数。
func formatRunTests(data execCommandOutput, code string, outputBytes int64) contract.ToolResult {
	if code == "cancelled" {
		return contract.ToolFailure(code, "test command did not finish before cancellation or timeout")
	}
	output := string(contract.Redact([]byte(data.Stdout)))
	if data.Signal != "" || data.Backend == string(ExecBackendDocker) && isDockerLaunchExit(data.ExitCode) {
		return contract.ToolFailure("test_run_failed", incompleteCommandPreview(data.ExitCode, output))
	}
	parsed := parseTestOutput(output)
	parsed.Argv = data.Argv
	if data.CWD != "" {
		parsed.CWD = data.CWD
	}
	parsed.ExitCode = data.ExitCode
	parsed.DurationMS = data.DurationMS
	parsed.OutputTail = tailText(output, 8*1024)
	parsed.Truncated = data.OutputCapped
	preview := fmt.Sprintf("exit=%d failed=%d passed=%d", parsed.ExitCode, parsed.Failed, parsed.Passed)
	if parsed.Failed > 0 {
		preview += " · " + parsed.Failures[0].Name
	}
	return contract.ToolSuccess(parsed, preview, outputBytes, "", parsed.Truncated)
}

// tailText 返回去掉首尾空白后的末尾片段，空输入为空串。
func tailText(content string, limit int) string {
	content = strings.TrimSpace(content)
	if content == "" {
		return ""
	}
	if limit > 0 && len(content) > limit {
		content = content[len(content)-limit:]
		if idx := strings.IndexByte(content, '\n'); idx >= 0 && idx < len(content)-1 {
			content = content[idx+1:]
		}
	}
	return content
}

// parseTestOutput 从常见测试框架输出提取计数与失败样本。
func parseTestOutput(output string) runTestsResult {
	result := runTestsResult{Failures: []testFailure{}}
	// 先识别更具体的前端框架，避免 FAIL 包名被 go 汇总行误判。
	if reVitestFail.MatchString(output) || strings.Contains(output, "vitest") {
		result.Framework = "vitest"
		for _, match := range reVitestFail.FindAllStringSubmatch(output, -1) {
			result.Failed++
			if len(result.Failures) < runTestsMaxFailures {
				result.Failures = append(result.Failures, testFailure{Name: strings.TrimSpace(match[1])})
			}
		}
		return result
	}
	if reJestFail.MatchString(output) {
		result.Framework = "jest"
		for _, match := range reJestFail.FindAllStringSubmatch(output, -1) {
			name := strings.TrimSpace(match[1])
			if name == "" {
				continue
			}
			result.Failed++
			if len(result.Failures) < runTestsMaxFailures {
				result.Failures = append(result.Failures, testFailure{Name: name})
			}
		}
		return result
	}
	if reGoFail.MatchString(output) || reGoPass.MatchString(output) || reGoSkip.MatchString(output) || reGoSummary.MatchString(output) {
		result.Framework = "go"
		for _, match := range reGoFail.FindAllStringSubmatch(output, -1) {
			result.Failed++
			if len(result.Failures) < runTestsMaxFailures {
				result.Failures = append(result.Failures, testFailure{Name: match[1]})
			}
		}
		result.Passed = len(reGoPass.FindAllStringSubmatch(output, -1))
		result.Skipped = len(reGoSkip.FindAllStringSubmatch(output, -1))
		return result
	}
	// 无法识别框架时仍返回退出码，不伪造通过/失败计数。
	if strings.Contains(strings.ToLower(output), "fail") {
		result.Framework = "unknown"
		result.Failed = 1
		result.Failures = append(result.Failures, testFailure{Name: "unparsed", Message: "output contained fail but no framework pattern matched"})
	}
	return result
}
