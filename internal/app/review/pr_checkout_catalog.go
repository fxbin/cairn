// [INPUT]: 独立固定的 PR 锚点、公开检查与同次作业、完整的 Actions 制品目录。
// [OUTPUT]: 与四门上传步骤一致的目录条目；不证明下载内容、工作流来源或实际检出。
// [POS]: 纯内存比对，不联网、不落地、不授予审批或合并权限。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 本文件将固定工作流的检出步骤与制品目录关联。
// Author: fxbin
package review

import (
	"errors"
	"fmt"
	"math"
	"strings"
)

// PRCheckoutCatalog 只接受完整单页；混有其他尝试或其他制品的目录不予推断。
type PRCheckoutCatalog struct {
	TotalCount int                      `json:"total_count"`
	Artifacts  []PRCheckoutCatalogEntry `json:"artifacts"`
}

// PRCheckoutCatalogEntry 取自目录而非上传步骤。过期状态缺失时不能当作仍可下载。
type PRCheckoutCatalogEntry struct {
	ID          uint64               `json:"id"`
	Name        string               `json:"name"`
	Digest      string               `json:"digest"`
	SizeInBytes uint64               `json:"size_in_bytes"`
	Expired     *bool                `json:"expired"`
	WorkflowRun PRCheckoutCatalogRun `json:"workflow_run"`
}

// PRCheckoutCatalogRun 限定本仓库的源提交；尝试编号另由独立作业和制品名共同核对。
type PRCheckoutCatalogRun struct {
	ID               uint64 `json:"id"`
	RepositoryID     uint64 `json:"repository_id"`
	HeadRepositoryID uint64 `json:"head_repository_id"`
	HeadSHA          string `json:"head_sha"`
}

// InspectPRCheckoutCatalog 按作业顺序返回四份匹配的目录元数据。任何缺口都不返回部分结果。
// 该比对不认证输入来源或内容，也不以目录替代实际归档、PR 关联和人工复核。
func InspectPRCheckoutCatalog(anchor PRAuditAnchor, checks PRCheckRunObservation, jobs []PRCheckoutJobV2, catalog PRCheckoutCatalog) ([]PRCheckoutCatalogEntry, error) {
	if err := checkPRCheckoutJobLinks(anchor, checks, jobs, len(catalog.Artifacts), false); err != nil {
		return nil, err
	}
	if anchor.Pull > math.MaxInt64 || anchor.Run > math.MaxInt64 || anchor.Attempt > math.MaxInt64 || catalog.TotalCount != prCheckoutJobCount {
		return nil, errors.New("invalid_checkout_catalog")
	}
	run := PRCheckoutCatalogRun{ID: anchor.Run, RepositoryID: cairnPRRepositoryID, HeadRepositoryID: cairnPRRepositoryID, HeadSHA: anchor.Head}
	byName := make(map[string]PRCheckoutCatalogEntry, prCheckoutJobCount)
	seen := make(map[uint64]bool, prCheckoutJobCount)
	for _, entry := range catalog.Artifacts {
		if entry.WorkflowRun != run || entry.Expired == nil || *entry.Expired ||
			entry.ID == 0 || entry.ID > math.MaxInt64 || seen[entry.ID] ||
			entry.SizeInBytes == 0 || entry.SizeInBytes > maxPRCheckoutArchive ||
			len(entry.Name) > maxPRCheckoutStepName || byName[entry.Name].ID != 0 ||
			!prAuditDigest.MatchString(entry.Digest) || strings.Trim(strings.TrimPrefix(entry.Digest, "sha256:"), "0") == "" {
			return nil, errors.New("invalid_checkout_catalog_entry")
		}
		seen[entry.ID] = true
		expired := *entry.Expired
		entry.Expired = &expired
		byName[entry.Name] = entry
	}
	out := make([]PRCheckoutCatalogEntry, 0, prCheckoutJobCount)
	for _, job := range jobs {
		name := fmt.Sprintf("%s-%d-%d-%s", prCheckoutSchemaV2, anchor.Run, anchor.Attempt, job.Name)
		entry, ok := byName[name]
		if !ok || !matchesPRCatalogSteps(job.Steps, entry) {
			return nil, errors.New("checkout_catalog_job_mismatch")
		}
		delete(byName, name)
		out = append(out, entry)
	}
	return out, nil
}

// matchesPRCatalogSteps 固定已复核工作流中检出和连续三步的位置，不从步骤文本反推制品身份。
func matchesPRCatalogSteps(steps []PRCheckoutStepV2, entry PRCheckoutCatalogEntry) bool {
	const checkout = "Run actions/checkout@fbc6f3992d24b796d5a048ff273f7fcc4a7b6c09"
	if len(steps) < 5 || steps[1].Number != 2 || steps[1].Name != checkout ||
		steps[1].Status != "completed" || steps[1].Conclusion != "success" ||
		steps[2].Number != 3 || steps[2].Name != "核对 PR 实际检出身份" {
		return false
	}
	return matchesPRCheckoutUploadV2(steps, PRCheckoutArtifactV2{
		ID: entry.ID, PRCheckoutArtifact: PRCheckoutArtifact{Name: entry.Name, Digest: entry.Digest},
	})
}
