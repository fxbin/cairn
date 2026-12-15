// [INPUT]: 本地 Git 树、可选的候选与父提交，以及未物化受保护路径的工作区。
// [OUTPUT]: 为基线和交付核对共用投影文件、索引与对象校验。
// [POS]: Local read-only evidence; does not authorize delivery or read excluded blobs.
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 本文件以 Git 元数据核对未物化的受保护内容。
// Author: fxbin

package tools

import (
	"bytes"
	"context"
	"encoding/hex"
	"os"
	"strings"
)

// projectedCommitTree 读取提交的树地址；指定父提交时要求精确的单亲关系。
func projectedCommitTree(commit deliveryObject, parent string) (string, error) {
	header, _, ok := bytes.Cut(commit.body, []byte("\n\n"))
	lines := strings.Split(string(header), "\n")
	if !ok || commit.kind != "commit" || len(lines) < 3 {
		return "", errDeliveryLayout
	}
	tree, ok := strings.CutPrefix(lines[0], "tree ")
	if !ok || !deliveryOID.MatchString(tree) {
		return "", errDeliveryLayout
	}
	if parent != "" && (len(lines) < 4 || lines[1] != "parent "+parent || bytes.Count(header, []byte("\nparent ")) != 1 ||
		!strings.HasPrefix(lines[2], "author ") || !strings.HasPrefix(lines[3], "committer ")) {
		return "", errDeliveryMismatch
	}
	return tree, nil
}

// projectedTreeEntry 只记录树项的模式和对象地址。
type projectedTreeEntry struct{ mode, oid string }

// projectedGitTree 在条目和深度上限内解析普通 Git 目录，不读取叶子文件。
func projectedGitTree(ctx context.Context, root, oid string) (map[string]projectedTreeEntry, error) {
	type directory struct{ path, oid string }
	todo := []directory{{"", oid}}
	result := map[string]projectedTreeEntry{}
	remaining := 4096
	for len(todo) > 0 {
		pending := todo
		todo = nil
		for len(pending) > 0 {
			n := min(len(pending), 32)
			batch := pending[:n]
			pending = pending[n:]
			ids := make([]string, 0, n)
			for _, d := range batch {
				ids = append(ids, d.oid)
			}
			if err := projectedCheckHeaders(ctx, root, ids, "tree"); err != nil {
				return nil, err
			}
			objects, err := deliveryBatch(ctx, root, ids, 4<<20)
			if err != nil {
				return nil, err
			}
			for i, obj := range objects {
				if obj.kind != "tree" || len(obj.body) == 0 {
					return nil, errDeliveryLayout
				}
				seen := map[string]bool{}
				last := ""
				for data := obj.body; len(data) > 0; {
					remaining--
					raw, tail, ok := bytes.Cut(data, []byte{0})
					mode, name, split := strings.Cut(string(raw), " ")
					path := batch[i].path + name
					key := strings.ToLower(name)
					if remaining < 0 || !ok || !split || len(tail) < 20 || name == "" || name == "." || name == ".." ||
						key == ".git" || key == ".gitattributes" || key == ".gitmodules" || strings.ContainsAny(name, "/\\\r\n\t") ||
						len(path) > 1024 || strings.Count(path, "/") > 32 || seen[key] {
						return nil, errDeliveryLayout
					}
					seen[key] = true
					order := name
					if mode == "40000" {
						order += "/"
					}
					if order <= last {
						return nil, errDeliveryLayout
					}
					last = order
					id := hex.EncodeToString(tail[:20])
					data = tail[20:]
					entry := projectedTreeEntry{mode, id}
					result[path] = entry
					switch mode {
					case "100644", "100755":
					case "40000":
						todo = append(todo, directory{path + "/", id})
					default:
						return nil, errDeliveryLayout
					}
				}
			}
		}
	}
	return result, nil
}

// projectedProtected 仅按已有敏感路径规则判断目标或其祖先目录。
func projectedProtected(path string) bool {
	for {
		if sensitivePath(path) {
			return true
		}
		i := strings.LastIndexByte(path, '/')
		if i < 0 {
			return false
		}
		path = path[:i]
	}
}

// CheckProjectedGitDelivery 核对未物化的受保护文件在父树和候选树中完全一致。
func (workspace Workspace) CheckProjectedGitDelivery(ctx context.Context, head, base string) (LocalGitDelivery, error) {
	var empty LocalGitDelivery
	if !deliveryOID.MatchString(base) || base == head {
		return empty, errDeliveryMismatch
	}
	root, err := os.OpenRoot(workspace.Root)
	if err != nil {
		return empty, errDeliveryLayout
	}
	defer root.Close()
	if err = deliveryMetadata(root, head); err != nil {
		return empty, err
	}
	commits, err := deliveryBatch(ctx, workspace.Root, []string{head, base}, 2<<20)
	if err != nil {
		return empty, err
	}
	tree, err := projectedCommitTree(commits[0], base)
	if err != nil {
		return empty, err
	}
	baseTree, err := projectedCommitTree(commits[1], "")
	if err != nil {
		return empty, err
	}
	before, err := projectedGitTree(ctx, workspace.Root, baseTree)
	if err != nil {
		return empty, err
	}
	after, err := projectedGitTree(ctx, workspace.Root, tree)
	if err != nil {
		return empty, err
	}
	check, err := workspace.projectedCheckout(ctx, root, before, after, nil)
	if err != nil {
		return empty, err
	}
	check.Head, check.Tree, check.Parent = head, tree, base
	return check, nil
}

// projectedCheckout 在读取可见文件前拒绝物化的受保护路径，并核对完整索引和两棵树的排除范围。
func (workspace Workspace) projectedCheckout(ctx context.Context, root *os.Root, before, after map[string]projectedTreeEntry, verified *deliveryInventory) (LocalGitDelivery, error) {
	var empty LocalGitDelivery
	inv := deliveryInventory{root: root, workspace: workspace, remaining: 2049, byteLimit: 24 << 20, index: map[string]string{}, objects: map[string]deliveryObject{}}
	if verified != nil {
		inv.allowed = after
		inv.modes = make(map[string]os.FileMode)
	}
	if _, err := inv.directory(ctx, "."); err != nil {
		return empty, err
	}
	omitted, visible := 0, 0
	var omittedIDs []string
	for path, entry := range before {
		if workspace.Ignore(path) && !projectedProtected(path) {
			return empty, errDeliveryLayout
		}
		if projectedProtected(path) && after[path] != entry {
			return empty, errDeliveryMismatch
		}
	}
	for path, entry := range after {
		if workspace.Ignore(path) && !projectedProtected(path) {
			return empty, errDeliveryLayout
		}
		if projectedProtected(path) {
			if before[path] != entry {
				return empty, errDeliveryMismatch
			}
			if entry.mode != "40000" {
				omitted++
				omittedIDs = append(omittedIDs, entry.oid)
			}
			continue
		}
		if entry.mode == "40000" {
			continue
		}
		if inv.index[path] != entry.mode+" "+entry.oid {
			return empty, errDeliveryMismatch
		}
		visible++
	}
	if len(inv.index) != visible {
		return empty, errDeliveryMismatch
	}
	if err := projectedCheckHeaders(ctx, workspace.Root, omittedIDs, "blob"); err != nil {
		return empty, err
	}
	for path, entry := range after {
		if projectedProtected(path) && entry.mode != "40000" {
			inv.index[path] = entry.mode + " " + entry.oid
		}
	}
	if err := inv.checkIndex(); err != nil {
		return empty, err
	}
	ids := make([]string, 0, visible)
	for id, obj := range inv.objects {
		if obj.kind == "blob" {
			ids = append(ids, id)
		}
	}
	materialized, err := deliveryBatch(ctx, workspace.Root, ids, 28<<20)
	if err != nil {
		return empty, err
	}
	for i, id := range ids {
		if materialized[i].kind != "blob" || !bytes.Equal(materialized[i].body, inv.objects[id].body) {
			return empty, errDeliveryMismatch
		}
	}
	if verified != nil {
		*verified = inv
	}
	return LocalGitDelivery{Observation: observationDigest(inv.entries), Files: visible, Bytes: inv.size, Projection: "protected-absent-v1", Omitted: omitted}, nil
}

// projectedCheckHeaders 在读取对象前仅确认其类型，受保护文件止于此步。
func projectedCheckHeaders(ctx context.Context, root string, ids []string, kind string) error {
	if len(ids) == 0 {
		return nil
	}
	out, err := deliveryGitQuery(ctx, root, strings.Join(ids, "\n")+"\n", len(ids)*64, "--batch-check=%(objectname) %(objecttype)")
	if err != nil {
		return err
	}
	for _, id := range ids {
		line, rest, ok := bytes.Cut(out, []byte{'\n'})
		if !ok || string(line) != id+" "+kind {
			return errDeliveryMismatch
		}
		out = rest
	}
	if len(out) != 0 {
		return errDeliveryLayout
	}
	return nil
}
