//go:build e2e

// [INPUT]: 依赖独立 CLI、本地固定响应和一次性 Git 仓库。
// [OUTPUT]: 验证本地候选必须与已审工作区、索引和精确 HEAD 一致。
// [POS]: 复用原有跨进程任务夹具，不联外、不代替人工验收。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 本文件验证候选核对而非 Git 写入能力；提交仅由测试夹具创建。
// Author: fxbin
package e2e_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/cli"
)

// TestReviewedTaskDeliveryCheck 要求已审候选通过，错头、索引漂移及重新提交的不同内容被拒绝。
func TestReviewedTaskDeliveryCheck(t *testing.T) {
	const gitPath = "/usr/bin/git"
	if err := exec.Command(gitPath, "--no-lazy-fetch", "--version").Run(); err != nil {
		t.Skip("需要支持禁止延迟抓取的系统 Git")
	}
	fixture := taskCLI{buildCairnBinary(t), t.TempDir(), t.TempDir(), filepath.Join(t.TempDir(), "config.yaml")}
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(gitPath, append([]string{"-c", "user.name=Fixture", "-c", "user.email=local@example.invalid", "-c", "core.hooksPath=/dev/null"}, args...)...)
		cmd.Dir = fixture.workspace
		cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_ALLOW_PROTOCOL="}
		result, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %s: %v: %s", args[0], err, result)
		}
		return strings.TrimSpace(string(result))
	}
	write := func(path, content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	// 只验证夹具首轮写入的指定字节，不把旧夹具的错误算法当作通过了功能测试。
	write(fixture.config, baseSignalConfig(autonomousProvider(t))+`
policy:
  write: allow
  exec: allow
verification:
  commands:
    - id: bytes
      argv: ["/usr/bin/cmp", "double.go", "expected.txt"]
`)
	write(filepath.Join(fixture.workspace, "expected.txt"), brokenDouble)
	git("init", "-q", "-b", "main")
	git("add", "expected.txt")
	git("commit", "-qm", "初始输入")
	parent := git("rev-parse", "HEAD")
	run := func(out any, args ...string) {
		t.Helper()
		data := fixture.run(t, 0, append([]string{"task"}, args...)...)
		if out != nil {
			if err := json.Unmarshal(data, out); err != nil {
				t.Fatal(err)
			}
		}
	}
	var created app.TaskView
	run(&created, "create", "写入指定样本", "--accept", "与预置文本逐字节相同", "--check", "bytes", "--criterion-id", "content")
	id := string(created.ID)
	var plan app.TaskPlan
	run(&plan, "plan", id, "--expected-revision", "0")
	run(nil, "save-plan", id, "--task-revision", "1", "--plan-digest", plan.Digest, "--expected-revision", "0")
	anchor := []string{id, "--task-revision", "1", "--definition-revision", "1", "--plan-digest", plan.Digest}
	var admission app.ReviewedTaskExecutionAdmission
	run(&admission, append([]string{"plan-admission"}, anchor...)...)
	anchor = append(anchor, "--config-fingerprint", admission.ConfigFingerprint)
	run(nil, append([]string{"prepare-reviewed-plan"}, anchor...)...)
	run(nil, append([]string{"run-reviewed-plan"}, anchor...)...)
	reviewed := fixture.get(t, created.ID)
	if reviewed.Workflow == nil || reviewed.Workflow.Verification == nil || reviewed.Workflow.Phase != "waiting_human" {
		t.Fatal("缺少待人工验收的核验报告")
	}
	seq := strconv.FormatUint(reviewed.Workflow.Sequence, 10)
	check := func(head string, expected int) []byte {
		t.Helper()
		return fixture.run(t, expected, "task", "delivery-check", id, "--head", head, "--expect-seq", seq)
	}
	git("add", "double.go")
	git("commit", "-qm", "待验候选")
	head := git("rev-parse", "HEAD")
	var got app.TaskDeliveryCheck
	if err := json.Unmarshal(check(head, 0), &got); err != nil {
		t.Fatal(err)
	}
	report := reviewed.Workflow.Verification
	if got.Head != head || got.Tree != git("rev-parse", "HEAD^{tree}") || got.Parent != parent ||
		got.ProgramRunID != report.ProgramRunID || got.ReviewRunID != report.ReviewRunID || got.VerificationDigest == "" || got.Phase != "waiting_human" {
		t.Fatal("候选未绑定到指定提交和受信核验")
	}
	check(parent, cli.ExitFailed)
	path := filepath.Join(fixture.workspace, "double.go")
	write(path, fixedDouble)
	git("add", "double.go")
	write(path, brokenDouble)
	check(head, cli.ExitFailed)
	write(path, fixedDouble)
	git("commit", "-qm", "不同于核验版本")
	check(git("rev-parse", "HEAD"), cli.ExitFailed)
	after := fixture.get(t, created.ID)
	if after.Revision != reviewed.Revision || after.Workflow == nil || after.Workflow.Sequence != reviewed.Workflow.Sequence || after.Completion != nil {
		t.Fatal("核对不应推进任务或工作流")
	}
}
