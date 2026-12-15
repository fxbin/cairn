// [INPUT]: 独立指定的 PR、运行、尝试和三个提交，以及有界标准输入。
// [OUTPUT]: 仅报告未经认证的 v2 元数据一致性，不返回原始输入。
// [POS]: 命令边界不读取凭据、文件路径或远端，不进入任务验收。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 本文件提供离线检出核对入口。
// Author: fxbin
package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/canonicaljson"
)

// checkoutBundle 固定本地传输格式，与压缩包内的独立声明版本分离。
type checkoutBundle struct {
	Schema    string             `json:"schema"`
	Jobs      []checkoutJob      `json:"jobs"`
	Artifacts []checkoutArtifact `json:"artifacts"`
}

// checkoutJob 不接受外部传入的信任判断。
type checkoutJob struct {
	app.JobCIObservation
	CheckRunID uint64         `json:"check_run_id"`
	Steps      []checkoutStep `json:"steps"`
}

// checkoutStep 只携带比对所需的步骤元数据。
type checkoutStep struct {
	Number     uint64 `json:"number"`
	Name       string `json:"name"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
}

// checkoutArtifact 使用标准带填充的 Base64 内联归档，禁止指定下载位置。
type checkoutArtifact struct {
	ID     uint64 `json:"id"`
	Name   string `json:"name"`
	Digest string `json:"digest"`
	ZIP    []byte `json:"zip_base64"`
}

// checkoutFlags 只接受一组完整且不重复的外部锚点，不能由输入包自行决定。
func checkoutFlags(args []string) (app.PRAuditAnchor, bool, bool) {
	a := app.PRAuditAnchor{Repository: "fxbin/cairn", BaseBranch: "main", Policy: "cairn-pr-v1"}
	numbers := map[string]*uint64{"--pr": &a.Pull, "--run": &a.Run, "--attempt": &a.Attempt}
	commits := map[string]*string{"--expect-head": &a.Head, "--expect-base": &a.Base, "--expect-integration": &a.ExpectedIntegration}
	asJSON := false
	for len(args) > 0 {
		flag := args[0]
		args = args[1:]
		if flag == "--json" && !asJSON {
			asJSON = true
			continue
		}
		if len(args) == 0 {
			return a, false, false
		}
		v := args[0]
		args = args[1:]
		if dst := numbers[flag]; dst != nil {
			n, err := strconv.ParseUint(v, 10, 63)
			if err != nil || n == 0 || v[0] == '0' {
				return a, false, false
			}
			*dst = n
			delete(numbers, flag)
		} else if dst := commits[flag]; dst != nil && validDeliveryOID(v) && strings.Trim(v, "0") != "" {
			*dst = v
			delete(commits, flag)
		} else {
			return a, false, false
		}
	}
	return a, asJSON, len(numbers) == 0 && len(commits) == 0 && a.Head != a.Base && a.ExpectedIntegration != a.Base && a.ExpectedIntegration != a.Head
}

// decodeCheckoutBundle 对照规范化前后字段，拒绝重复、别名、遗漏、非规范编码和多余输入。
func decodeCheckoutBundle(r io.Reader) ([]app.PRCheckoutJobV2, []app.PRCheckoutArtifactV2, bool) {
	const limit = 256 << 10
	raw, err := io.ReadAll(io.LimitReader(r, limit+1))
	var b checkoutBundle
	if err != nil || len(raw) > limit || !utf8.Valid(raw) || json.Unmarshal(raw, &b) != nil ||
		b.Schema != "cairn-pr-checkout-bundle-v2" || len(b.Jobs) != 4 || len(b.Artifacts) != 4 {
		return nil, nil, false
	}
	jobs := make([]app.PRCheckoutJobV2, 0, 4)
	for _, j := range b.Jobs {
		if len(j.Steps) == 0 || len(j.Steps) > 128 {
			return nil, nil, false
		}
		job := app.PRCheckoutJobV2{JobCIObservation: j.JobCIObservation, CheckRunID: j.CheckRunID}
		for _, s := range j.Steps {
			if strings.TrimSpace(s.Name) == "" || strings.ContainsRune(s.Name, utf8.RuneError) || s.Status != "completed" || (s.Conclusion != "success" && s.Conclusion != "skipped") {
				return nil, nil, false
			}
			job.Steps = append(job.Steps, app.PRCheckoutStepV2(s))
		}
		jobs = append(jobs, job)
	}
	archives := make([]app.PRCheckoutArtifactV2, 0, 4)
	for _, a := range b.Artifacts {
		if len(a.ZIP) == 0 || len(a.ZIP) > 16<<10 {
			return nil, nil, false
		}
		archives = append(archives, app.PRCheckoutArtifactV2{ID: a.ID, PRCheckoutArtifact: app.PRCheckoutArtifact{Name: a.Name, Digest: a.Digest, ZIP: a.ZIP}})
	}
	original, err := canonicaljson.Marshal(json.RawMessage(raw))
	if err != nil {
		return nil, nil, false
	}
	typed, err := canonicaljson.Marshal(b)
	return jobs, archives, err == nil && bytes.Equal(original, typed)
}

// taskPRCheckoutInspect 只输出离线观测；诊断不回显输入、步骤或归档内容。
func (command Command) taskPRCheckoutInspect(args []string) int {
	const label = "task pr-checkout-inspect"
	anchor, asJSON, ok := checkoutFlags(args)
	if !ok {
		fmt.Fprintln(command.Stderr, label+" requires six exact anchors; see cairn help")
		return ExitUsage
	}
	jobs, archives, ok := decodeCheckoutBundle(os.Stdin)
	if !ok {
		fmt.Fprintln(command.Stderr, label+" invalid v2 stdin bundle")
		return ExitUsage
	}
	obs, err := app.InspectPRCheckoutArtifactsV2(anchor, jobs, archives)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" inconsistent v2 checkout metadata")
		return ExitFailed
	}
	if asJSON {
		return command.writeJSONOutput(label, obs)
	}
	fmt.Fprintf(command.Stdout, "PR #%d run=%d attempt=%d claimed=%s: %s; no approval or merge authorization\n", obs.Pull, obs.Run, obs.Attempt, obs.ClaimedCommit, obs.Status)
	return ExitOK
}
