// [INPUT]: 冻结的检出锚点、独立读取的作业及步骤和同次尝试的四份 v2 制品。
// [OUTPUT]: 只返回未认证的离线一致性观测；不接受旧版混用或回退。
// [POS]: 不联网、不写入，不证明来源、执行结果或可合并性。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 本文件比对检查编号、工作流提交和上传制品的独立声明。
// Author: fxbin
package review

import (
	"errors"
	"fmt"
	"math"
	"strings"
)

const (
	prCheckoutSchemaV2    = "cairn-checkout-v2"
	prCheckoutBindV2      = "cairn-bind-v2"
	prCheckoutJobCount    = 4
	maxPRCheckoutSteps    = 128
	maxPRCheckoutStepName = 512
)

// PRCheckoutArtifactV2 的 ID 来自制品清单，不能从步骤名称反推。
type PRCheckoutArtifactV2 struct {
	PRCheckoutArtifact
	ID uint64
}

// PRCheckoutStepV2 是作业步骤的原始顺序与状态，不接收日志或步骤输出。
type PRCheckoutStepV2 struct {
	Number     uint64 `json:"number"`
	Name       string `json:"name"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
}

// PRCheckoutJobV2 要求完整的独立作业观测。CheckRunID 来自该作业的检查链接，不能用作业 ID 代替。
type PRCheckoutJobV2 struct {
	JobCIObservation
	CheckRunID uint64             `json:"check_run_id"`
	Steps      []PRCheckoutStepV2 `json:"steps"`
}

// InspectPRCheckoutArtifactsV2 仅接受同次四门的 v2 输入。可信工作流、观测完整性和时效仍由外部独立核对。
func InspectPRCheckoutArtifactsV2(anchor PRAuditAnchor, jobs []PRCheckoutJobV2, artifacts []PRCheckoutArtifactV2) (PRCheckoutObservation, error) {
	var zero PRCheckoutObservation
	if !validPRCheckoutAnchor(anchor) || anchor.Pull > math.MaxInt64 || anchor.Run > math.MaxInt64 || anchor.Attempt > math.MaxInt64 {
		return zero, errors.New("invalid_checkout_anchor")
	}
	if len(jobs) != prCheckoutJobCount || len(artifacts) != prCheckoutJobCount {
		return zero, errors.New("incomplete_checkout_inputs")
	}
	run := PRAuditRunSnapshot{Run: anchor.Run, Attempt: anchor.Attempt}
	expected := make(map[string]PRCheckoutJobV2, prCheckoutJobCount)
	checks := make(map[uint64]bool, prCheckoutJobCount)
	for _, j := range jobs {
		if len(j.Name) > maxPRCheckoutStepName || j.ID > math.MaxInt64 || j.Head != anchor.Head ||
			j.CheckRunID == 0 || j.CheckRunID > math.MaxInt64 || checks[j.CheckRunID] {
			return zero, errors.New("invalid_checkout_job")
		}
		checks[j.CheckRunID] = true
		run.Jobs = append(run.Jobs, PRAuditJobSnapshot{ID: j.ID, Run: j.Run, Attempt: j.Attempt, Name: j.Name, Status: j.Status, Conclusion: j.Conclusion})
		expected[fmt.Sprintf("%s-%d-%d-%s", prCheckoutSchemaV2, anchor.Run, anchor.Attempt, j.Name)] = j
	}
	if !checkedPRAuditJobs(run) {
		return zero, errors.New("invalid_checkout_job")
	}
	ids := make(map[uint64]bool, prCheckoutJobCount)
	for _, a := range artifacts {
		if a.ID == 0 || a.ID > math.MaxInt64 || ids[a.ID] || len(a.Name) > maxPRCheckoutStepName {
			return zero, errors.New("invalid_checkout_artifact")
		}
		j, ok := expected[a.Name]
		if !ok || !matchesPRCheckoutUploadV2(j.Steps, a) {
			return zero, errors.New("checkout_upload_mismatch")
		}
		delete(expected, a.Name)
		ids[a.ID] = true
		receipt := expectedPRCheckoutReceipt(anchor, j.Name, prCheckoutSchemaV2)
		receipt.CheckRunID = j.CheckRunID
		receipt.WorkflowSHA = anchor.ExpectedIntegration
		if err := checkPRCheckoutReceipt(a.PRCheckoutArtifact, receipt); err != nil {
			return zero, err
		}
	}
	return PRCheckoutObservation{
		Status: "untrusted_checkout_v2_metadata_consistent", Pull: anchor.Pull, Run: anchor.Run,
		Attempt: anchor.Attempt, ClaimedCommit: anchor.ExpectedIntegration,
	}, nil
}

// matchesPRCheckoutUploadV2 要求核对、上传与绑定步骤唯一、连续且均成功，不能从其他步骤拼接编号或摘要。
func matchesPRCheckoutUploadV2(steps []PRCheckoutStepV2, artifact PRCheckoutArtifactV2) bool {
	if len(steps) > maxPRCheckoutSteps || !prAuditDigest.MatchString(artifact.Digest) {
		return false
	}
	want := [...]string{"核对 PR 实际检出身份", "保存 PR 检出身份",
		fmt.Sprintf("%s %d %s", prCheckoutBindV2, artifact.ID, strings.TrimPrefix(artifact.Digest, "sha256:"))}
	var prev uint64
	matched := 0
	for _, step := range steps {
		if step.Number <= prev || step.Number > math.MaxInt64 || len(step.Name) > maxPRCheckoutStepName {
			return false
		}
		if step.Name == want[0] || step.Name == want[1] || strings.HasPrefix(step.Name, "cairn-bind-") {
			if matched == len(want) || step.Name != want[matched] || step.Status != "completed" || step.Conclusion != "success" ||
				matched > 0 && step.Number != prev+1 {
				return false
			}
			matched++
		} else if matched > 0 && matched < len(want) {
			return false
		}
		prev = step.Number
	}
	return matched == len(want)
}
