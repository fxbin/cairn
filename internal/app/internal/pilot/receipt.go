// [INPUT]: 专属试点私有状态目录与规范申请字节。
// [OUTPUT]: 唯一探测领取、结算和冷读。
// [POS]: 只访问试点回执，调用方先复核策略与路由。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package pilot

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/capabilities/task"
	"github.com/fxbin/cairn/internal/contract"
)

const (
	ClaimFile      = "model-pilot-probe-v1.claim.json"
	completionFile = "model-pilot-probe-v1.completed.json"
	receiptLimit   = 4096
)

// completionReceipt 绑定原申请字节与专属探测结算。
type completionReceipt struct {
	Version             int    `json:"version"`
	ClaimSHA256         string `json:"claim_sha256"`
	EvidenceFingerprint string `json:"evidence_fingerprint"`
	PhysicalRequests    uint64 `json:"physical_requests"`
}

// RootCurrent 拒绝目录替换、权限变化和链接。
func RootCurrent(root *os.Root, dir string) bool {
	if root == nil || root.Name() != dir {
		return false
	}
	opened, err := root.Stat(".")
	current, otherErr := os.Lstat(dir)
	return err == nil && otherErr == nil && current.IsDir() && current.Mode().Perm() == 0700 && os.SameFile(opened, current)
}

// ReadReceipt 只读固定的两份私有回执，复核打开前后身份。
func ReadReceipt(root *os.Root, name string) ([]byte, error) {
	if name != ClaimFile && name != completionFile {
		return nil, task.ErrConflict
	}
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() <= 0 || info.Size() > receiptLimit {
		return nil, task.ErrConflict
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, task.ErrConflict
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !os.SameFile(info, actual) || actual.Size() != info.Size() {
		return nil, task.ErrConflict
	}
	raw, err := io.ReadAll(io.LimitReader(f, receiptLimit+1))
	if err != nil || int64(len(raw)) != info.Size() {
		return nil, task.ErrConflict
	}
	after, err := root.Lstat(name)
	if err != nil || !os.SameFile(info, after) || after.Size() != info.Size() || !after.ModTime().Equal(info.ModTime()) {
		return nil, task.ErrConflict
	}
	return raw, nil
}

// WriteReceipt 独占写入并同步文件和目录，再核对原字节。
func WriteReceipt(root *os.Root, name string, raw []byte) error {
	if (name != ClaimFile && name != completionFile) || len(raw) == 0 || len(raw) > receiptLimit {
		return task.ErrConflict
	}
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return errors.New("model pilot probe reservation already exists or is uncertain; no repeat")
	}
	n, writeErr := f.Write(raw)
	syncErr := f.Sync()
	closeErr := f.Close()
	if n != len(raw) || writeErr != nil || syncErr != nil || closeErr != nil {
		return task.ErrConflict
	}
	dir, err := root.Open(".")
	if err != nil {
		return task.ErrConflict
	}
	syncErr = dir.Sync()
	closeErr = dir.Close()
	if syncErr != nil || closeErr != nil {
		return task.ErrConflict
	}
	actual, err := ReadReceipt(root, name)
	if err != nil || !bytes.Equal(actual, raw) {
		return task.ErrConflict
	}
	return nil
}

// Reserve 在同一个私有状态目录独占领取，已有完成或不确定结果均拒绝。
func Reserve(dir string, raw []byte) (*os.Root, []byte, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, nil, task.ErrConflict
	}
	if !RootCurrent(root, dir) {
		root.Close()
		return nil, nil, task.ErrConflict
	}
	if _, err := root.Lstat(completionFile); !errors.Is(err, os.ErrNotExist) {
		root.Close()
		return nil, nil, task.ErrConflict
	}
	if err = WriteReceipt(root, ClaimFile, raw); err != nil || !RootCurrent(root, dir) {
		root.Close()
		return nil, nil, task.ErrConflict
	}
	return root, raw, nil
}

// Finish 只结算原始领取，拒绝重复或替换。
func Finish(root *os.Root, dir string, claim []byte, evidence string) error {
	if !RootCurrent(root, dir) || !contract.ValidEvidenceDigest(evidence) {
		return task.ErrConflict
	}
	actual, err := ReadReceipt(root, ClaimFile)
	if err != nil || !bytes.Equal(actual, claim) {
		return task.ErrConflict
	}
	raw, err := canonicaljson.Marshal(completionReceipt{1, fmt.Sprintf("sha256:%x", sha256.Sum256(claim)), evidence, 2})
	if err != nil {
		return err
	}
	if err = WriteReceipt(root, completionFile, raw); err != nil || !RootCurrent(root, dir) {
		return task.ErrConflict
	}
	return nil
}

// ReadEvidence 核对申请、完成回执和原始字节，不沿用普通 Provider 准入。
func ReadEvidence(dir string, expected []byte) (string, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", task.ErrConflict
	}
	defer root.Close()
	if !RootCurrent(root, dir) {
		return "", task.ErrConflict
	}
	claim, err := ReadReceipt(root, ClaimFile)
	if err != nil || !bytes.Equal(claim, expected) {
		return "", task.ErrConflict
	}
	completion, err := ReadReceipt(root, completionFile)
	if err != nil {
		return "", task.ErrConflict
	}
	var c completionReceipt
	if json.Unmarshal(completion, &c) != nil || c.Version != 1 || c.ClaimSHA256 != fmt.Sprintf("sha256:%x", sha256.Sum256(claim)) || c.PhysicalRequests != 2 || !contract.ValidEvidenceDigest(c.EvidenceFingerprint) {
		return "", task.ErrConflict
	}
	canonical, err := canonicaljson.Marshal(c)
	if err != nil || !bytes.Equal(canonical, completion) || !RootCurrent(root, dir) {
		return "", task.ErrConflict
	}
	return c.EvidenceFingerprint, nil
}
