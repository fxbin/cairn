// [INPUT]: Exact local head and parent, plus a checkout without protected files.
// [OUTPUT]: Bounded projected checkout, index and unchanged protected tree proof.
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

type projectedTreeEntry struct{ mode, oid string }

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

// CheckProjectedGitDelivery proves that omitted files are absent in the live
// checkout and unchanged in both commit trees. It never materializes them.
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
	// The regular inventory rejects any physically present protected path.
	inv := deliveryInventory{root: root, workspace: workspace, remaining: 2049, byteLimit: 24 << 20, index: map[string]string{}, objects: map[string]deliveryObject{}}
	if _, err = inv.directory(ctx, "."); err != nil {
		return empty, err
	}
	omitted, visible := 0, 0
	var omittedIDs []string
	protected := func(path string) bool {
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
	for path, entry := range before {
		if workspace.Ignore(path) && !protected(path) {
			return empty, errDeliveryLayout
		}
		if protected(path) && after[path] != entry {
			return empty, errDeliveryMismatch
		}
	}
	for path, entry := range after {
		if workspace.Ignore(path) && !protected(path) {
			return empty, errDeliveryLayout
		}
		if protected(path) {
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
	if err := projectedCheckBlobHeaders(ctx, workspace.Root, omittedIDs); err != nil {
		return empty, err
	}
	for path, entry := range after {
		if protected(path) && entry.mode != "40000" {
			inv.index[path] = entry.mode + " " + entry.oid
		}
	}
	if err = inv.checkIndex(); err != nil {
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
	return LocalGitDelivery{Head: head, Tree: tree, Parent: base, Observation: observationDigest(inv.entries), Files: visible, Bytes: inv.size, Projection: "protected-absent-v1", Omitted: omitted}, nil
}

// projectedCheckBlobHeaders 仅确认受保护对象可用且为 blob，不输出文件内容。
func projectedCheckBlobHeaders(ctx context.Context, root string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	out, err := deliveryGitQuery(ctx, root, strings.Join(ids, "\n")+"\n", len(ids)*64, "--batch-check=%(objectname) %(objecttype)")
	if err != nil {
		return err
	}
	for _, id := range ids {
		line, rest, ok := bytes.Cut(out, []byte{'\n'})
		if !ok || string(line) != id+" blob" {
			return errDeliveryMismatch
		}
		out = rest
	}
	if len(out) != 0 {
		return errDeliveryLayout
	}
	return nil
}
