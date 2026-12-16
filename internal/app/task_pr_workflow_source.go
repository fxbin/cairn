// [INPUT]: 独立固定的 PR 检出锚点、已复核工作流摘要及逐层 Git 对象。
// [OUTPUT]: 仅报告预期集成提交中的固定工作流与已复核的字节一致。
// [POS]: 纯内存离线核对，不证明 GitHub 如何选取或执行工作流，不授权合并。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"bytes"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

const (
	maxPRWorkflowCommit = 64 << 10
	maxPRWorkflowTree   = 256 << 10
	maxPRWorkflowBlob   = 256 << 10
)

// PRWorkflowSourceProof 是不可信的原始 Git 对象正文，按固定路径排列；不是制品或运行方证明。
type PRWorkflowSourceProof struct {
	Commit, RootTree, GitHubTree, WorkflowsTree, WorkflowBlob []byte
}

// PRWorkflowSourceObservation 仅说明一个明确集成提交中的工作流内容，不记录 CI 运行身份或授权位。
type PRWorkflowSourceObservation struct {
	Status, Integration, WorkflowSHA256 string
}

// InspectPRWorkflowSource 用待核对象之外取得的摘要核对固定工作流，且不读取本地工作树或调用 Git。
// 调用方须单独确认锚点与实际 CI 运行的关系，不能据此设置 TestedCheckoutVerified。
func InspectPRWorkflowSource(anchor PRAuditAnchor, approvedSHA256 string, proof PRWorkflowSourceProof) (PRWorkflowSourceObservation, error) {
	var zero PRWorkflowSourceObservation
	if !validPRCheckoutAnchor(anchor) || anchor.WorkflowID != prReviewWorkflowID ||
		!prAuditDigest.MatchString(approvedSHA256) || strings.Trim(strings.TrimPrefix(approvedSHA256, "sha256:"), "0") == "" {
		return zero, errors.New("invalid_workflow_source_anchor")
	}
	tree, ok := prWorkflowCommitTree(anchor, proof.Commit)
	if !ok {
		return zero, errors.New("invalid_workflow_source_commit")
	}
	for _, step := range []struct {
		body       []byte
		name, mode string
	}{
		{proof.RootTree, ".github", "40000"},
		{proof.GitHubTree, "workflows", "40000"},
		{proof.WorkflowsTree, "ci.yml", "100644"},
	} {
		if !matchesPRWorkflowObject("tree", tree, step.body, maxPRWorkflowTree) {
			return zero, errors.New("invalid_workflow_source_path")
		}
		tree, ok = prWorkflowTreeEntry(step.body, step.name, step.mode)
		if !ok {
			return zero, errors.New("invalid_workflow_source_path")
		}
	}
	if !matchesPRWorkflowObject("blob", tree, proof.WorkflowBlob, maxPRWorkflowBlob) {
		return zero, errors.New("invalid_workflow_source_blob")
	}
	hash := sha256.Sum256(proof.WorkflowBlob)
	if approvedSHA256 != "sha256:"+hex.EncodeToString(hash[:]) {
		return zero, errors.New("workflow_source_digest_mismatch")
	}
	return PRWorkflowSourceObservation{
		Status: "reviewed_workflow_source_matches", Integration: anchor.ExpectedIntegration, WorkflowSHA256: approvedSHA256,
	}, nil
}

// prWorkflowCommitTree 校验精确集成对象及有序双亲，允许不改变身份解释的附加提交头。
func prWorkflowCommitTree(anchor PRAuditAnchor, body []byte) (string, bool) {
	if !matchesPRWorkflowObject("commit", anchor.ExpectedIntegration, body, maxPRWorkflowCommit) {
		return "", false
	}
	header, _, found := bytes.Cut(body, []byte("\n\n"))
	lines := bytes.SplitN(header, []byte("\n"), 6)
	if !found || len(lines) < 5 || bytes.Count(header, []byte("\nparent ")) != 2 ||
		bytes.Contains(header, []byte("\ntree ")) || string(lines[1]) != "parent "+anchor.Base ||
		string(lines[2]) != "parent "+anchor.Head || !bytes.HasPrefix(lines[3], []byte("author ")) ||
		!bytes.HasPrefix(lines[4], []byte("committer ")) {
		return "", false
	}
	tree, prefixed := strings.CutPrefix(string(lines[0]), "tree ")
	return tree, prefixed && validPRAuditObject(tree)
}

// matchesPRWorkflowObject 按 Git 的 type/length/NUL 前缀复算对象地址；独立审批仍使用 SHA-256。
func matchesPRWorkflowObject(kind, oid string, body []byte, limit int) bool {
	if len(body) == 0 || len(body) > limit {
		return false
	}
	h := sha1.New()
	fmt.Fprintf(h, "%s %d\x00", kind, len(body))
	h.Write(body)
	return oid == hex.EncodeToString(h.Sum(nil))
}

// prWorkflowTreeEntry 解析整份有界树对象，只选取精确固定路径上的一个条目，不跟随链接。
func prWorkflowTreeEntry(body []byte, wantName, wantMode string) (string, bool) {
	const maxEntries = 4096
	last, oid := "", ""
	seen := make(map[string]struct{})
	for n := 0; len(body) > 0; n++ {
		raw, tail, ended := bytes.Cut(body, []byte{0})
		mode, name, split := strings.Cut(string(raw), " ")
		if n == maxEntries || !ended || !split || len(tail) < sha1.Size || name == "" ||
			name == "." || name == ".." || strings.ContainsAny(name, "/\\\r\n") {
			return "", false
		}
		order := name
		switch mode {
		case "40000":
			order += "/"
		case "100644", "100755", "120000", "160000":
		default:
			return "", false
		}
		key := strings.ToLower(name)
		_, duplicate := seen[key]
		if order <= last || duplicate {
			return "", false
		}
		seen[key] = struct{}{}
		last = order
		id := tail[:sha1.Size]
		if bytes.Equal(id, make([]byte, sha1.Size)) {
			return "", false
		}
		if strings.EqualFold(name, wantName) {
			if name != wantName || mode != wantMode || oid != "" {
				return "", false
			}
			oid = hex.EncodeToString(id)
		}
		body = tail[sha1.Size:]
	}
	return oid, oid != ""
}
