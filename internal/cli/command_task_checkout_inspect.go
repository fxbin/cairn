// [INPUT]: 通过 App 审阅用例核对。独立指定的 PR、运行、尝试和三个提交，可选复核摘要和制品目录或完整观察及按编号提供的归档，均限有界标准输入。
// [OUTPUT]: 仅报告未经认证的 v2 或组合证据一致性，不返回原始输入。
// [POS]: 命令边界不读取凭据、文件路径或远端，不进入任务验收。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 本文件提供离线检出核对入口。
// Author: fxbin
package cli

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/fxbin/cairn/internal/app/review"
	"github.com/fxbin/cairn/internal/canonicaljson"
)

const checkoutZIPLimit = 16 << 10

// checkoutBundle 固定本地传输格式，与压缩包内的独立声明版本分离。
type checkoutBundle struct {
	Schema    string             `json:"schema"`
	Jobs      []checkoutJob      `json:"jobs"`
	Artifacts []checkoutArtifact `json:"artifacts"`
}

// checkoutJob 不接受外部传入的信任判断。
type checkoutJob struct {
	review.JobCIObservation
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
func checkoutFlags(args []string) (review.PRAuditAnchor, string, bool, bool, bool) {
	a := review.PRAuditAnchor{Repository: "fxbin/cairn", BaseBranch: "main", Policy: "cairn-pr-v1"}
	numbers := map[string]*uint64{"--pr": &a.Pull, "--run": &a.Run, "--attempt": &a.Attempt}
	commits := map[string]*string{"--expect-head": &a.Head, "--expect-base": &a.Base, "--expect-integration": &a.ExpectedIntegration}
	var asJSON, requireCatalog bool
	var approvedDigest string
	for len(args) > 0 {
		flag := args[0]
		args = args[1:]
		if flag == "--require-catalog" && !requireCatalog {
			requireCatalog = true
			continue
		}
		if flag == "--json" && !asJSON {
			asJSON = true
			continue
		}
		if len(args) == 0 {
			return a, "", false, false, false
		}
		v := args[0]
		args = args[1:]
		if dst := numbers[flag]; dst != nil {
			n, err := strconv.ParseUint(v, 10, 63)
			if err != nil || n == 0 || v[0] == '0' {
				return a, "", false, false, false
			}
			*dst = n
			delete(numbers, flag)
		} else if dst := commits[flag]; dst != nil && validDeliveryOID(v) && strings.Trim(v, "0") != "" {
			*dst = v
			delete(commits, flag)
		} else if flag == "--expect-workflow" && a.WorkflowID == 0 {
			n, err := strconv.ParseUint(v, 10, 63)
			if err != nil || n == 0 || strconv.FormatUint(n, 10) != v {
				return a, "", false, false, false
			}
			a.WorkflowID = n
		} else if flag == "--reviewed-workflow-sha256" && approvedDigest == "" && validCheckoutWorkflowDigest(v) {
			approvedDigest = v
		} else {
			return a, "", false, false, false
		}
	}
	return a, approvedDigest, asJSON, requireCatalog, len(numbers) == 0 && len(commits) == 0 &&
		(!requireCatalog || a.Attempt == 1 && approvedDigest != "") &&
		a.Head != a.Base && a.ExpectedIntegration != a.Base && a.ExpectedIntegration != a.Head &&
		(a.WorkflowID != 0) == (approvedDigest != "")
}

// decodeCheckoutBundle 对照规范化前后字段，拒绝重复、别名、遗漏、非规范编码和多余输入。
func decodeCheckoutBundle(r io.Reader) ([]review.PRCheckoutJobV2, []review.PRCheckoutArtifactV2, bool) {
	const limit = 256 << 10
	raw, err := io.ReadAll(io.LimitReader(r, limit+1))
	var b checkoutBundle
	if err != nil || len(raw) > limit || !utf8.Valid(raw) || json.Unmarshal(raw, &b) != nil ||
		b.Schema != "cairn-pr-checkout-bundle-v2" || len(b.Jobs) != 4 || len(b.Artifacts) != 4 {
		return nil, nil, false
	}
	jobs := make([]review.PRCheckoutJobV2, 0, 4)
	for _, j := range b.Jobs {
		if len(j.Steps) == 0 || len(j.Steps) > 128 {
			return nil, nil, false
		}
		job := review.PRCheckoutJobV2{JobCIObservation: j.JobCIObservation, CheckRunID: j.CheckRunID}
		for _, s := range j.Steps {
			if strings.TrimSpace(s.Name) == "" || strings.ContainsRune(s.Name, utf8.RuneError) || s.Status != "completed" || (s.Conclusion != "success" && s.Conclusion != "skipped") {
				return nil, nil, false
			}
			job.Steps = append(job.Steps, review.PRCheckoutStepV2(s))
		}
		jobs = append(jobs, job)
	}
	archives := make([]review.PRCheckoutArtifactV2, 0, 4)
	for _, a := range b.Artifacts {
		if len(a.ZIP) == 0 || len(a.ZIP) > checkoutZIPLimit {
			return nil, nil, false
		}
		archives = append(archives, review.PRCheckoutArtifactV2{ID: a.ID, PRCheckoutArtifact: review.PRCheckoutArtifact{Name: a.Name, Digest: a.Digest, ZIP: a.ZIP}})
	}
	return jobs, archives, sameCheckoutCanonicalJSON(raw, b)
}

// taskPRCheckoutInspect 只输出离线观测；诊断不回显输入、步骤或归档内容。
func (command Command) taskPRCheckoutInspect(args []string) int {
	const label = "task pr-checkout-inspect"
	anchor, approvedDigest, asJSON, requireCatalog, ok := checkoutFlags(args)
	if !ok {
		fmt.Fprintln(command.Stderr, label+" requires six exact anchors; see cairn help")
		return ExitUsage
	}
	if approvedDigest != "" {
		return command.taskPRCheckoutSourceInspect(label, anchor, approvedDigest, asJSON, requireCatalog, os.Stdin)
	}
	jobs, archives, ok := decodeCheckoutBundle(os.Stdin)
	if !ok {
		fmt.Fprintln(command.Stderr, label+" invalid v2 stdin bundle")
		return ExitUsage
	}
	obs, err := review.InspectPRCheckoutArtifactsV2(anchor, jobs, archives)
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

// validCheckoutWorkflowDigest 拒绝非规范或未指定的信任锚。
func validCheckoutWorkflowDigest(value string) bool {
	sum, ok := strings.CutPrefix(value, "sha256:")
	if !ok || len(sum) != 64 || strings.ToLower(sum) != sum || strings.Trim(sum, "0") == "" {
		return false
	}
	_, err := hex.DecodeString(sum)
	return err == nil
}

// checkoutSourceBundle 用 JSON 对象包裹已有 v2 合同和作业检查输出，不从包内决定锚点。
type checkoutSourceBundle struct {
	Schema        string                `json:"schema"`
	Checkout      json.RawMessage       `json:"checkout,omitempty"`
	Capture       json.RawMessage       `json:"capture,omitempty"`
	Archives      json.RawMessage       `json:"archives,omitempty"`
	CheckRuns     json.RawMessage       `json:"check_runs,omitempty"`
	Catalog       json.RawMessage       `json:"catalog,omitempty"`
	WorkflowProof checkoutWorkflowProof `json:"workflow_proof"`
}

// checkoutWorkflowProof 只允许固定路径上的五个原始 Git 对象正文，不允许下载位置。
type checkoutWorkflowProof struct {
	Commit        []byte `json:"commit_base64"`
	RootTree      []byte `json:"root_tree_base64"`
	GitHubTree    []byte `json:"github_tree_base64"`
	WorkflowsTree []byte `json:"workflows_tree_base64"`
	WorkflowBlob  []byte `json:"workflow_blob_base64"`
}

// sameCheckoutCanonicalJSON 拒绝重复、别名、未知字段和非规范 Base64。
func sameCheckoutCanonicalJSON(raw []byte, value any) bool {
	original, err := canonicaljson.Marshal(json.RawMessage(raw))
	if err != nil {
		return false
	}
	typed, err := canonicaljson.Marshal(value)
	return err == nil && bytes.Equal(original, typed)
}

// checkoutCatalogInput 直接使用已保存的公开观察；不允许在外层重复声明检查记录。
type checkoutCatalogInput struct {
	CheckRuns json.RawMessage                 `json:"check_runs"`
	Artifacts []review.PRCheckoutCatalogEntry `json:"artifacts"`
}

// checkoutCaptureInput 保留公开观察中的作业，检查记录仍按独立大小上限严格解码。
type checkoutCaptureInput struct {
	checkoutCatalogInput
	Jobs []review.PRCheckoutJobV2 `json:"jobs"`
}

// checkoutArchiveInput 仅按制品编号提供内联归档，不重复声明目录中的名称和摘要。
type checkoutArchiveInput struct {
	ID  uint64 `json:"id"`
	ZIP []byte `json:"zip_base64"`
}

// decodeCheckoutCapture 只接收原样的五步投影，按编号配对而不依赖数组顺序。
// 目录、步骤、实际归档与独立锚点的一致性仍由应用层核对。
func decodeCheckoutCapture(raw, archives json.RawMessage) (checkoutCaptureInput, []review.PRCheckoutArtifactV2, bool) {
	const captureLimit = 32 << 10
	const archivesLimit = 128 << 10
	const projectedSteps = 5
	const count = 4
	var capture checkoutCaptureInput
	var inputs []checkoutArchiveInput
	if len(raw) > captureLimit || len(archives) > archivesLimit ||
		json.Unmarshal(raw, &capture) != nil || len(capture.Jobs) != count || len(capture.Artifacts) != count ||
		json.Unmarshal(archives, &inputs) != nil || len(inputs) != count ||
		!sameCheckoutCanonicalJSON(raw, capture) || !sameCheckoutCanonicalJSON(archives, inputs) {
		return checkoutCaptureInput{}, nil, false
	}
	for _, job := range capture.Jobs {
		if len(job.Steps) != projectedSteps || job.Steps[0] != (review.PRCheckoutStepV2{Number: 1, Name: "Set up job", Status: "completed", Conclusion: "success"}) {
			return checkoutCaptureInput{}, nil, false
		}
	}
	byID := make(map[uint64]review.PRCheckoutCatalogEntry, count)
	for _, entry := range capture.Artifacts {
		byID[entry.ID] = entry
	}
	artifacts := make([]review.PRCheckoutArtifactV2, 0, count)
	for _, input := range inputs {
		entry, ok := byID[input.ID]
		if !ok || input.ID == 0 || len(input.ZIP) == 0 || len(input.ZIP) > checkoutZIPLimit {
			return checkoutCaptureInput{}, nil, false
		}
		delete(byID, input.ID)
		artifacts = append(artifacts, review.PRCheckoutArtifactV2{ID: input.ID, PRCheckoutArtifact: review.PRCheckoutArtifact{
			Name: entry.Name, Digest: entry.Digest, ZIP: input.ZIP,
		}})
	}
	return capture, artifacts, true
}

// decodeCheckoutSourceBundle 复用原 v2 包解析；公开观察数据是本轮提供的离线记录，不是认证。
func decodeCheckoutSourceBundle(r io.Reader, requireCatalog bool) (review.PRCIEvidence, []review.PRCheckoutCatalogEntry, bool) {
	const limit = 2 << 20
	const checkRunsLimit = 16 << 10
	const catalogLimit = 32 << 10
	var zero review.PRCIEvidence
	var bundle checkoutSourceBundle
	raw, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil || len(raw) > limit || !utf8.Valid(raw) || json.Unmarshal(raw, &bundle) != nil {
		return zero, nil, false
	}
	var catalog checkoutCatalogInput
	var jobs []review.PRCheckoutJobV2
	var artifacts []review.PRCheckoutArtifactV2
	checks := bundle.CheckRuns
	direct := bundle.Schema == "cairn-pr-checkout-source-capture-v1"
	if direct {
		if !requireCatalog || len(bundle.Checkout) != 0 || len(bundle.Catalog) != 0 || len(checks) != 0 {
			return zero, nil, false
		}
		capture, paired, ok := decodeCheckoutCapture(bundle.Capture, bundle.Archives)
		if !ok {
			return zero, nil, false
		}
		catalog, checks, jobs, artifacts = capture.checkoutCatalogInput, capture.CheckRuns, capture.Jobs, paired
	} else if len(bundle.Capture) != 0 || len(bundle.Archives) != 0 {
		return zero, nil, false
	} else if requireCatalog {
		if bundle.Schema != "cairn-pr-checkout-source-catalog-v1" || len(checks) != 0 || len(bundle.Catalog) > catalogLimit ||
			json.Unmarshal(bundle.Catalog, &catalog) != nil || len(catalog.Artifacts) != 4 ||
			!sameCheckoutCanonicalJSON(bundle.Catalog, catalog) {
			return zero, nil, false
		}
		checks = catalog.CheckRuns
	} else if bundle.Schema != "cairn-pr-checkout-source-v1" || len(bundle.Catalog) != 0 {
		return zero, nil, false
	}
	workflow := bundle.WorkflowProof
	if len(workflow.Commit) == 0 || len(workflow.Commit) > 64<<10 {
		return zero, nil, false
	}
	for _, object := range [][]byte{workflow.RootTree, workflow.GitHubTree, workflow.WorkflowsTree, workflow.WorkflowBlob} {
		if len(object) == 0 || len(object) > 256<<10 {
			return zero, nil, false
		}
	}
	var checkRuns review.PRCheckRunObservation
	if len(checks) > checkRunsLimit || json.Unmarshal(checks, &checkRuns) != nil || !sameCheckoutCanonicalJSON(checks, checkRuns) ||
		!sameCheckoutCanonicalJSON(raw, bundle) {
		return zero, nil, false
	}
	if !direct {
		var ok bool
		jobs, artifacts, ok = decodeCheckoutBundle(bytes.NewReader(bundle.Checkout))
		if !ok {
			return zero, nil, false
		}
	}
	return review.PRCIEvidence{
		WorkflowSource: review.PRWorkflowSourceProof(workflow),
		CheckRuns:      checkRuns, Jobs: jobs, Artifacts: artifacts,
	}, catalog.Artifacts, true
}

// taskPRCheckoutSourceInspect 仅在显式组合模式按同一组输入核对，失败不回退到 v2。
func (command Command) taskPRCheckoutSourceInspect(label string, anchor review.PRAuditAnchor, approvedDigest string, asJSON, requireCatalog bool, stdin io.Reader) int {
	evidence, entries, ok := decodeCheckoutSourceBundle(stdin, requireCatalog)
	if !ok {
		fmt.Fprintln(command.Stderr, label+" invalid combined stdin bundle")
		return ExitUsage
	}
	var observation review.PRCIEvidenceObservation
	var err error
	if requireCatalog {
		observation, err = review.InspectPRCIEvidenceWithCatalog(anchor, approvedDigest, evidence, entries)
	} else {
		observation, err = review.InspectPRCIEvidence(anchor, approvedDigest, evidence)
	}
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" inconsistent combined CI evidence")
		return ExitFailed
	}
	if asJSON {
		return command.writeJSONOutput(label, observation)
	}
	fmt.Fprintf(command.Stdout, "PR #%d run=%d attempt=%d: %s; offline only, actual checkout unverified; no approval or merge authorization\n",
		observation.Pull, observation.Run, observation.Attempt, observation.Status)
	return ExitOK
}
