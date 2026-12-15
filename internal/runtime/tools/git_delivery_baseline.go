// [INPUT]: 由调用方独立确认的完整基线提交地址和未物化受保护路径的本地副本。
// [OUTPUT]: 有界可见观察及排除清单摘要，不输出被排除的路径或正文。
// [POS]: 只核对本次基线，不证明历史运行、远端身份或授权。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 本文件在运行前独立核对基线，不接受从候选反推的父提交。
// Author: fxbin
package tools

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"sort"
	"strings"
)

// ProjectedGitBaseline 区分可见文件的实测值和只核对元数据的受保护文件。
type ProjectedGitBaseline struct {
	Base            string `json:"base"`
	Tree            string `json:"tree"`
	Observation     string `json:"workspace_observation"`
	Files           int    `json:"files"`
	Bytes           int64  `json:"bytes"`
	Projection      string `json:"projection"`
	Omitted         int    `json:"omitted_tracked_files"`
	ProtectedDigest string `json:"protected_digest"`
}

// CheckProjectedGitBaseline 只核对指定的当前基线；不接受缩写、自动选择 HEAD 或放宽普通交付规则。
func (workspace Workspace) CheckProjectedGitBaseline(ctx context.Context, base string) (ProjectedGitBaseline, error) {
	return workspace.checkProjectedGitBaseline(ctx, base, nil)
}

// checkProjectedGitBaseline 可带回同一轮核对的可见库存；调用方只在完整基线匹配后使用。
func (workspace Workspace) checkProjectedGitBaseline(ctx context.Context, base string, verified *deliveryInventory) (ProjectedGitBaseline, error) {
	var empty ProjectedGitBaseline
	if !deliveryOID.MatchString(base) || strings.Trim(base, "0") == "" {
		return empty, errDeliveryMismatch
	}
	root, err := os.OpenRoot(workspace.Root)
	if err != nil {
		return empty, errDeliveryLayout
	}
	defer root.Close()
	if err := deliveryMetadata(root, base); err != nil {
		return empty, err
	}
	ids := []string{base}
	if err := projectedCheckHeaders(ctx, workspace.Root, ids, "commit"); err != nil {
		return empty, err
	}
	commit, err := deliveryBatch(ctx, workspace.Root, ids, 1<<20)
	if err != nil {
		return empty, err
	}
	tree, err := projectedCommitTree(commit[0], "")
	if err != nil {
		return empty, err
	}
	entries, err := projectedGitTree(ctx, workspace.Root, tree)
	if err != nil {
		return empty, err
	}
	// 以树中的原路径检查，避免不区分大小写或规范化文件名的文件系统
	// 经由别名把受保护文件交给后续的可见文件遍历。
	for path := range entries {
		if projectedProtected(path) {
			if _, err := root.Lstat(path); !errors.Is(err, os.ErrNotExist) {
				return empty, errDeliveryLayout
			}
		}
	}
	digest, err := protectedManifestDigest(entries)
	if err != nil {
		return empty, err
	}
	check, err := workspace.projectedCheckout(ctx, root, entries, entries, verified)
	if err != nil {
		return empty, err
	}
	if err := deliveryMetadata(root, base); err != nil {
		return empty, err
	}
	return ProjectedGitBaseline{
		Base: base, Tree: tree, Observation: check.Observation, Files: check.Files, Bytes: check.Bytes,
		Projection: check.Projection, Omitted: check.Omitted, ProtectedDigest: digest,
	}, nil
}

// protectedManifestDigest 用排序后的路径、模式和对象地址绑定排除清单。可见与受保护文件共用对象时拒绝读取。
func protectedManifestDigest(entries map[string]projectedTreeEntry) (string, error) {
	protected := make(map[string]bool)
	var paths []string
	for path, entry := range entries {
		if entry.mode != "40000" && projectedProtected(path) {
			protected[entry.oid] = true
			paths = append(paths, path)
		}
	}
	for path, entry := range entries {
		if protected[entry.oid] && !projectedProtected(path) {
			return "", errDeliveryLayout
		}
	}
	sort.Strings(paths)
	h := sha256.New()
	h.Write([]byte("cairn/protected-manifest/v1\x00"))
	for _, path := range paths {
		entry := entries[path]
		h.Write([]byte(path + "\x00" + entry.mode + "\x00" + entry.oid + "\x00"))
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}
