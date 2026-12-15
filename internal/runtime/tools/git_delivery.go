// [INPUT]: 依赖 verifier 工作区视图、显式 SHA-1 HEAD、普通索引及有界本地对象。
// [OUTPUT]: 暴露当前物化内容与单父 Git 候选的一致性观察，不生成提交或授权。
// [POS]: 只读交付核对，不把 Git 标识当成工作区验证版本或跨机器权限保证。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 本文件按 Git 原始对象和原有 SHA-256 观察两种格式核对同一批文件。
// Author: fxbin
package tools

import (
	"bytes"
	"context"
	"crypto/sha1" // 仅用于 Git 对象地址及索引格式，验证版本仍使用 SHA-256。
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// LocalGitDelivery 只表示本次读取，不是签名或验收回执。
type LocalGitDelivery struct {
	Head        string `json:"head"`
	Tree        string `json:"tree"`
	Parent      string `json:"parent"`
	Observation string `json:"workspace_observation"`
	Files       int    `json:"files"`
	Bytes       int64  `json:"bytes"`
	Projection  string `json:"projection,omitempty"`
	Omitted     int    `json:"omitted_tracked_files,omitempty"`
}

// deliveryObject 保留核对原始 Git 对象所需的类型和字节。
type deliveryObject struct {
	kind string
	body []byte
}

// deliveryInventory 同步积累有界观察、Git 目录及普通索引条目。
type deliveryInventory struct {
	root      *os.Root
	workspace Workspace
	remaining int
	size      int64
	byteLimit int64
	entries   []string
	index     map[string]string
	objects   map[string]deliveryObject
	allowed   map[string]projectedTreeEntry
	modes     map[string]os.FileMode
}

// deliveryHash 按 Git 原始对象格式计算地址，不读取额外过滤器或属性。
func deliveryHash(kind string, b []byte) string {
	h := sha1.New()
	fmt.Fprintf(h, "%s %d\x00", kind, len(b))
	h.Write(b)
	return hex.EncodeToString(h.Sum(nil))
}

// directory 在读取同一份字节时生成 Git 树和工作区观察，拒绝所有未被双方共同覆盖的条目。
func (inv *deliveryInventory) directory(ctx context.Context, dir string) (string, error) {
	items, err := deliveryEntries(inv.root, dir, &inv.remaining)
	if err != nil {
		return "", err
	}
	// Git 按目录名后追加斜杠的字节序排列同级条目。
	order := func(e os.DirEntry) string {
		if e.IsDir() {
			return e.Name() + "/"
		}
		return e.Name()
	}
	sort.Slice(items, func(i, j int) bool { return order(items[i]) < order(items[j]) })
	var tree bytes.Buffer
	for _, item := range items {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		rel := filepath.ToSlash(filepath.Join(dir, item.Name()))
		if rel == ".git" && item.IsDir() {
			continue
		}
		switch strings.ToLower(item.Name()) {
		case ".git", ".gitmodules", ".gitattributes":
			return "", errDeliveryLayout
		}
		if len(rel) > 1024 || strings.Count(rel, "/") > 32 || inv.workspace.Ignore(rel) {
			return "", errDeliveryLayout
		}
		if inv.allowed != nil {
			entry, ok := inv.allowed[rel]
			if !ok || projectedProtected(rel) || item.IsDir() != (entry.mode == "40000") {
				return "", errDeliveryLayout
			}
		}
		info, err := inv.root.Lstat(rel)
		if err != nil || info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
			return "", errDeliveryLayout
		}
		if inv.modes != nil {
			inv.modes[rel] = info.Mode().Perm()
		}
		mode, oid := "40000", ""
		switch {
		case info.IsDir() && item.IsDir():
			inv.entries = append(inv.entries, observationDirectory(info.Mode().Perm(), rel))
			oid, err = inv.directory(ctx, rel)
			if err != nil {
				return "", err
			}
		case info.Mode().IsRegular():
			b, err := deliveryRead(inv.root, rel, min(4<<20, inv.byteLimit-inv.size))
			if err != nil {
				return "", err
			}
			inv.size += int64(len(b))
			digest := sha256.Sum256(b)
			inv.entries = append(inv.entries, observationFile(info.Mode().Perm(), rel, digest[:]))
			mode = "100644"
			if info.Mode().Perm()&0100 != 0 {
				mode = "100755"
			}
			oid = deliveryHash("blob", b)
			inv.index[rel] = mode + " " + oid
			if prior, ok := inv.objects[oid]; ok && (prior.kind != "blob" || !bytes.Equal(prior.body, b)) {
				return "", errDeliveryMismatch
			}
			inv.objects[oid] = deliveryObject{"blob", b}
		default:
			return "", errDeliveryLayout
		}
		raw, _ := hex.DecodeString(oid)
		fmt.Fprintf(&tree, "%s %s\x00", mode, item.Name())
		tree.Write(raw)
	}
	if tree.Len() == 0 {
		return "", errDeliveryLayout
	}
	oid := deliveryHash("tree", tree.Bytes())
	if prior, ok := inv.objects[oid]; ok && (prior.kind != "tree" || !bytes.Equal(prior.body, tree.Bytes())) {
		return "", errDeliveryMismatch
	}
	inv.objects[oid] = deliveryObject{"tree", tree.Bytes()}
	return oid, nil
}

// checkIndex 解析普通 v2 索引；只允许标准 stage 0、正常模式及可选的树缓存，拒绝跳过工作区的标记。
func (inv *deliveryInventory) checkIndex() error {
	data, err := deliveryRead(inv.root, ".git/index", 4<<20)
	if err != nil || len(data) < 32 || string(data[:8]) != "DIRC\x00\x00\x00\x02" {
		return errDeliveryLayout
	}
	body := data[:len(data)-sha1.Size]
	sum := sha1.Sum(body)
	if !bytes.Equal(sum[:], data[len(body):]) || int(binary.BigEndian.Uint32(body[8:12])) != len(inv.index) {
		return errDeliveryMismatch
	}
	rest := body[12:]
	last := ""
	for range len(inv.index) {
		if len(rest) < 63 {
			return errDeliveryLayout
		}
		n := int(binary.BigEndian.Uint16(rest[60:62]))
		length := (62 + n + 8) &^ 7
		if n == 0 || n > 1024 || len(rest) < length || !bytes.Equal(rest[62+n:length], make([]byte, length-62-n)) {
			return errDeliveryLayout
		}
		path := string(rest[62 : 62+n])
		if path <= last || inv.index[path] != fmt.Sprintf("%o %x", binary.BigEndian.Uint32(rest[24:28]), rest[40:60]) {
			return errDeliveryMismatch
		}
		last = path
		rest = rest[length:]
	}
	if len(rest) > 0 && (len(rest) < 8 || string(rest[:4]) != "TREE" || int(binary.BigEndian.Uint32(rest[4:8])) != len(rest)-8) {
		return errDeliveryLayout
	}
	return nil
}

// deliveryBatch 按完整地址物化本地对象，逐一复算地址、类型与长度，拒绝缺失或截断。
func deliveryBatch(ctx context.Context, root string, ids []string, limit int) ([]deliveryObject, error) {
	output, err := deliveryGit(ctx, root, strings.Join(ids, "\n")+"\n", limit)
	if err != nil {
		return nil, err
	}
	var objects []deliveryObject
	for _, id := range ids {
		line, rest, ok := bytes.Cut(output, []byte("\n"))
		fields := strings.Fields(string(line))
		if !ok || len(fields) != 3 || fields[0] != id {
			return nil, errDeliveryLayout
		}
		n, err := strconv.Atoi(fields[2])
		if err != nil || n < 0 || n >= len(rest) || rest[n] != '\n' || deliveryHash(fields[1], rest[:n]) != id {
			return nil, errDeliveryMismatch
		}
		objects = append(objects, deliveryObject{fields[1], rest[:n]})
		output = rest[n+1:]
	}
	if len(output) != 0 {
		return nil, errDeliveryLayout
	}
	return objects, nil
}

// CheckGitDelivery 验证工作区、索引、提交对象和单父候选的精确一致性；不写 Git 或工作区。
func (workspace Workspace) CheckGitDelivery(ctx context.Context, head string) (LocalGitDelivery, error) {
	var empty LocalGitDelivery
	root, err := os.OpenRoot(workspace.Root)
	if err != nil {
		return empty, errDeliveryLayout
	}
	defer root.Close()
	if err := deliveryMetadata(root, head); err != nil {
		return empty, err
	}
	inv := deliveryInventory{root: root, workspace: workspace, remaining: 2049, byteLimit: 16 << 20, index: make(map[string]string), objects: make(map[string]deliveryObject)}
	tree, err := inv.directory(ctx, ".")
	if err != nil {
		return empty, err
	}
	if err := inv.checkIndex(); err != nil {
		return empty, err
	}
	commit, err := deliveryBatch(ctx, workspace.Root, []string{head}, 1<<20)
	if err != nil {
		return empty, err
	}
	header, _, ok := bytes.Cut(commit[0].body, []byte("\n\n"))
	lines := strings.Split(string(header), "\n")
	if commit[0].kind != "commit" || !ok || len(lines) < 4 || lines[0] != "tree "+tree || !strings.HasPrefix(lines[1], "parent ") || !strings.HasPrefix(lines[2], "author ") || !strings.HasPrefix(lines[3], "committer ") {
		return empty, errDeliveryMismatch
	}
	parent := strings.TrimPrefix(lines[1], "parent ")
	if !deliveryOID.MatchString(parent) || bytes.Count(header, []byte("\nparent ")) != 1 {
		return empty, errDeliveryLayout
	}
	ids := []string{parent}
	for id := range inv.objects {
		ids = append(ids, id)
	}
	materialized, err := deliveryBatch(ctx, workspace.Root, ids, 20<<20)
	if err != nil {
		return empty, err
	}
	if materialized[0].kind != "commit" {
		return empty, errDeliveryLayout
	}
	for i, id := range ids[1:] {
		expected, got := inv.objects[id], materialized[i+1]
		if expected.kind != got.kind || !bytes.Equal(expected.body, got.body) {
			return empty, errDeliveryMismatch
		}
	}
	return LocalGitDelivery{Head: head, Tree: tree, Parent: parent, Observation: observationDigest(inv.entries), Files: len(inv.index), Bytes: inv.size}, nil
}
