// [INPUT]: 外部冻结的 PR 检出锚点和同次尝试的四份 GitHub 制品。
// [OUTPUT]: 仅返回未认证的检出元数据一致性观测或稳定错误码。
// [POS]: 纯内存比对，不联网、不落地、不认证来源、不授予验收或合并权限。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 本文件核对四个作业声明的检出身份，不推断实际执行情况。
// Author: fxbin
package app

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
)

const (
	prCheckoutSchema     = "cairn-checkout-v1"
	prCheckoutFile       = "cairn-checkout.json"
	maxPRCheckoutArchive = 16 << 10
	maxPRCheckoutReceipt = 1 << 10
)

// PRCheckoutArtifact 的名称和 sha256: 摘要来自制品清单。摘要一致不等于来源可信。
type PRCheckoutArtifact struct {
	Name, Digest string
	ZIP          []byte
}

// PRCheckoutObservation 不携带认证位，不能用来设置 TestedCheckoutVerified。
type PRCheckoutObservation struct {
	Status             string
	Pull, Run, Attempt uint64
	ClaimedCommit      string
}

// InspectPRCheckoutArtifacts 只比对锚点中的检出字段；不检查任务、工作流来源、门禁结果或时效。
func InspectPRCheckoutArtifacts(anchor PRAuditAnchor, artifacts []PRCheckoutArtifact) (PRCheckoutObservation, error) {
	var zero PRCheckoutObservation
	if anchor.Repository != prAuditProject || anchor.BaseBranch != "main" || anchor.Policy != prAuditPolicy ||
		anchor.Pull == 0 || anchor.Run == 0 || anchor.Attempt == 0 ||
		!validPRAuditObject(anchor.Base) || !validPRAuditObject(anchor.Head) || !validPRAuditObject(anchor.ExpectedIntegration) ||
		anchor.Base == anchor.Head || anchor.Base == anchor.ExpectedIntegration || anchor.Head == anchor.ExpectedIntegration {
		return zero, errors.New("invalid_checkout_anchor")
	}
	jobs := make(map[string]string, 4)
	for _, job := range []string{"gate", "frontend", "desktop", "bwrap-e2e"} {
		jobs[fmt.Sprintf("%s-%d-%d-%s", prCheckoutSchema, anchor.Run, anchor.Attempt, job)] = job
	}
	if len(artifacts) != len(jobs) {
		return zero, errors.New("incomplete_checkout_artifacts")
	}
	for _, artifact := range artifacts {
		if len(artifact.Name) > 80 {
			return zero, errors.New("unexpected_checkout_artifact")
		}
		job, ok := jobs[artifact.Name]
		if !ok {
			return zero, errors.New("unexpected_checkout_artifact")
		}
		delete(jobs, artifact.Name)
		body, ok := readPRCheckoutReceipt(artifact)
		if !ok {
			return zero, errors.New("invalid_checkout_archive")
		}
		// 与生产端 sort_keys=True 的紧凑 ASCII 格式逐字节比较，拒绝重复键、别名和额外字段。
		expected, err := json.Marshal(map[string]any{
			"schema": prCheckoutSchema, "repository": prAuditProject, "workflow": prAuditWorkflow,
			"event": "pull_request", "pull": anchor.Pull, "run": anchor.Run, "attempt": anchor.Attempt, "job": job,
			"tested_ref": fmt.Sprintf("refs/pull/%d/merge", anchor.Pull), "tested_commit": anchor.ExpectedIntegration,
			"tested_base": anchor.Base, "tested_head": anchor.Head,
		})
		if err != nil || !bytes.Equal(body, expected) {
			return zero, errors.New("checkout_receipt_mismatch")
		}
	}
	return PRCheckoutObservation{
		Status: "untrusted_checkout_metadata_consistent", Pull: anchor.Pull, Run: anchor.Run,
		Attempt: anchor.Attempt, ClaimedCommit: anchor.ExpectedIntegration,
	}, nil
}

// readPRCheckoutReceipt 只在内存中读取单个普通文件，压缩包和实际解压结果分别设限。
func readPRCheckoutReceipt(artifact PRCheckoutArtifact) ([]byte, bool) {
	data := artifact.ZIP
	if len(data) < 30+len(prCheckoutFile) || len(data) > maxPRCheckoutArchive {
		return nil, false
	}
	// 无注释 ZIP 的结束记录固定占最后 22 字节；不接收尾随数据。
	if string(data[len(data)-22:len(data)-18]) != "PK\x05\x06" {
		return nil, false
	}
	sum := sha256.Sum256(data)
	if artifact.Digest != "sha256:"+hex.EncodeToString(sum[:]) {
		return nil, false
	}
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil || len(z.File) != 1 || z.Comment != "" {
		return nil, false
	}
	f := z.File[0]
	if f.Name != prCheckoutFile || !f.Mode().IsRegular() || f.Comment != "" ||
		f.Flags & ^uint16(0x080e) != 0 || (f.Method != zip.Store && f.Method != zip.Deflate) ||
		f.CompressedSize64 > uint64(len(data)) || f.UncompressedSize64 == 0 || f.UncompressedSize64 > maxPRCheckoutReceipt {
		return nil, false
	}
	// 标准库按中央目录取名；同时约束首个本地文件头，不能用不同名称、方法或前缀替换。
	offset, err := f.DataOffset()
	u16 := binary.LittleEndian.Uint16
	if err != nil || string(data[:4]) != "PK\x03\x04" || u16(data[6:8]) != f.Flags || u16(data[8:10]) != f.Method ||
		int(u16(data[26:28])) != len(prCheckoutFile) || string(data[30:30+len(prCheckoutFile)]) != prCheckoutFile ||
		offset != int64(30+len(prCheckoutFile)+int(u16(data[28:30]))) {
		return nil, false
	}
	r, err := f.Open()
	if err != nil {
		return nil, false
	}
	body, err := io.ReadAll(io.LimitReader(r, maxPRCheckoutReceipt+1))
	closeErr := r.Close()
	if err != nil || closeErr != nil || uint64(len(body)) != f.UncompressedSize64 || crc32.ChecksumIEEE(body) != f.CRC32 {
		return nil, false
	}
	return body, true
}
