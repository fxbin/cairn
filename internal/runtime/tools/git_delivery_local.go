// [INPUT]: 依赖受限的工作区根、普通本地 Git 元数据和系统 Git 只读管道。
// [OUTPUT]: 提供交付核对专用的严格布局预检与有界原始字节读取。
// [POS]: 不与模型工具共享环境或截断结果，不接受调用方指定的 Git 选项。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 本文件只支持完整的本地普通克隆；不尝试修复、抓取或刷新其元数据。
// Author: fxbin
package tools

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"
)

var (
	errDeliveryLayout   = errors.New("unsupported local Git delivery layout, metadata or size")
	errDeliveryMismatch = errors.New("Git HEAD, index and inspected files do not match the proposed delivery")
	deliveryOID         = regexp.MustCompile(`^[0-9a-f]{40}$`)
	deliveryBranch      = regexp.MustCompile(`^refs/heads/[A-Za-z0-9][A-Za-z0-9_./-]*$`)
)

// deliveryRead 只读取根内有界普通文件，不把缺失、特殊节点或截断内容当成有效输入。
func deliveryRead(root *os.Root, path string, max int64) ([]byte, error) {
	info, err := root.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > max {
		return nil, errDeliveryLayout
	}
	f, err := root.Open(path)
	if err != nil {
		return nil, errDeliveryLayout
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !os.SameFile(info, actual) {
		return nil, errDeliveryLayout
	}
	b, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil || int64(len(b)) != info.Size() {
		return nil, errDeliveryLayout
	}
	return b, nil
}

// deliveryEntries 在分配完整目录前限制总条目；文件名必须可无损表示在观察摘要中。
func deliveryEntries(root *os.Root, dir string, remaining *int) ([]os.DirEntry, error) {
	f, err := root.Open(dir)
	if err != nil {
		return nil, errDeliveryLayout
	}
	defer f.Close()
	items, err := f.ReadDir(*remaining + 1)
	if err != nil && !errors.Is(err, io.EOF) || len(items) > *remaining {
		return nil, errDeliveryLayout
	}
	*remaining -= len(items)
	for _, item := range items {
		name := item.Name()
		if !utf8.ValidString(name) || strings.ContainsAny(name, "\\\t\r\n") || (!item.IsDir() && !item.Type().IsRegular()) {
			return nil, errDeliveryLayout
		}
	}
	return items, nil
}

// deliveryConfig 仅允许普通克隆生成的静态键。禁用 include、过滤器、外部助手、稀疏或部分克隆等扩展。
func deliveryConfig(data []byte) bool {
	if len(data) == 0 || !utf8.Valid(data) || bytes.ContainsAny(data, "\\\x00\r") {
		return false
	}
	section := ""
	format, bare, filemode := false, false, false
	for _, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") {
			switch {
			case line == "[core]" || line == "[user]" || line == `[remote "origin"]`:
				section = line
			case len(line) > 11 && strings.HasPrefix(line, `[branch "`) && strings.HasSuffix(line, `"]`) && deliveryBranch.MatchString("refs/heads/"+line[9:len(line)-2]):
				section = "[branch]"
			default:
				return false
			}
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			return false
		}
		v = strings.TrimSpace(v)
		switch section + "." + strings.ToLower(strings.TrimSpace(k)) {
		case "[core].repositoryformatversion":
			if v != "0" {
				return false
			}
			format = true
		case "[core].bare":
			if v != "false" {
				return false
			}
			bare = true
		case "[core].filemode":
			if v != "true" {
				return false
			}
			filemode = true
		case "[core].logallrefupdates", "[core].ignorecase", "[core].precomposeunicode":
			if v != "true" && v != "false" {
				return false
			}
		case "[user].name", "[user].email", `[remote "origin"].url`, `[remote "origin"].fetch`, "[branch].remote", "[branch].merge":
		default:
			return false
		}
	}
	return format && bare && filemode
}

// deliveryMetadata 在 Git 读取本地数据前拒绝链接、替换、外部对象、特殊索引和非常规仓库布局。
func deliveryMetadata(root *os.Root, expected string) error {
	if !deliveryOID.MatchString(expected) {
		return errDeliveryMismatch
	}
	info, err := root.Lstat(".git")
	if err != nil || !info.IsDir() {
		return errDeliveryLayout
	}
	var packed []byte
	left := 32768
	dirs := []string{".git"}
	for len(dirs) > 0 {
		dir := dirs[0]
		dirs = dirs[1:]
		items, err := deliveryEntries(root, dir, &left)
		if err != nil {
			return err
		}
		for _, item := range items {
			name := filepath.ToSlash(filepath.Join(dir, item.Name()))
			key := strings.ToLower(name)
			if len(name) > 1024 || strings.Count(name, "/") > 32 || strings.HasSuffix(key, ".lock") || strings.HasSuffix(key, ".promisor") || strings.HasPrefix(key, ".git/sharedindex.") {
				return errDeliveryLayout
			}
			switch key {
			case ".git/merge_head", ".git/cherry_pick_head", ".git/revert_head", ".git/rebase_head", ".git/sequencer", ".git/rebase-merge", ".git/rebase-apply", ".git/bisect_start":
				return errDeliveryLayout
			case ".git/commondir", ".git/config.worktree", ".git/shallow", ".git/worktrees", ".git/modules", ".git/refs/replace", ".git/info/grafts", ".git/info/sparse-checkout", ".git/info/attributes", ".git/objects/info/alternates", ".git/objects/info/http-alternates":
				return errDeliveryLayout
			case ".git/packed-refs":
				packed, err = deliveryRead(root, name, 2<<20)
				if err != nil || bytes.Contains(bytes.ToLower(packed), []byte("refs/replace/")) {
					return errDeliveryLayout
				}
			}
			if item.IsDir() {
				dirs = append(dirs, name)
			}
		}
	}
	cfg, err := deliveryRead(root, ".git/config", 64<<10)
	if err != nil || !deliveryConfig(cfg) {
		return errDeliveryLayout
	}
	head, err := deliveryRead(root, ".git/HEAD", 1024)
	if err != nil {
		return err
	}
	if ref, ok := strings.CutPrefix(strings.TrimSuffix(string(head), "\n"), "ref: "); ok {
		if !deliveryBranch.MatchString(ref) || filepath.Clean(ref) != ref || strings.Contains(ref, "..") {
			return errDeliveryLayout
		}
		path := filepath.Join(".git", ref)
		if _, err := root.Lstat(path); errors.Is(err, os.ErrNotExist) {
			head = nil
			for _, line := range strings.Split(string(packed), "\n") {
				oid, name, ok := strings.Cut(line, " ")
				if ok && name == ref {
					if head != nil || !deliveryOID.MatchString(oid) {
						return errDeliveryLayout
					}
					head = []byte(oid + "\n")
				}
			}
		} else {
			head, err = deliveryRead(root, path, 64)
			if err != nil {
				return err
			}
		}
	}
	if string(head) != expected+"\n" {
		return errDeliveryMismatch
	}
	return nil
}

// deliveryGit 在固定环境只运行本地对象查询，不走模型工具的清洗或部分输出协议。
func deliveryGit(ctx context.Context, root, input string, limit int) ([]byte, error) {
	return deliveryGitQuery(ctx, root, input, limit, "--batch")
}

// deliveryGitQuery 复用固定 Git 环境，不允许替换对象、补抓或联网。
func deliveryGitQuery(ctx context.Context, root, input string, limit int, format string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, gitReadTimeout)
	defer cancel()
	flags := []string{"--no-optional-locks", "--no-lazy-fetch", "--no-replace-objects", "--git-dir=" + filepath.Join(root, ".git"), "--work-tree=" + root, "-c", "core.fsmonitor=false", "-c", "core.hooksPath=/dev/null", "-c", "protocol.allow=never"}
	cmd := exec.CommandContext(ctx, "/usr/bin/git", append(flags, "cat-file", format)...)
	cmd.Dir = root
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_ALLOW_PROTOCOL=", "GIT_TERMINAL_PROMPT=0", "GIT_NO_LAZY_FETCH=1", "LC_ALL=C"}
	cmd.Stdin = strings.NewReader(input)
	out := &limitedBuffer{limit: limit}
	cmd.Stdout = out
	if err := cmd.Run(); err != nil || out.truncated {
		return nil, errDeliveryLayout
	}
	return out.buffer.Bytes(), nil
}
