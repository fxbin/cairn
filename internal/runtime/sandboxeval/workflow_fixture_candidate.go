// [INPUT]: 私有排练根、首轮冻结的候选标识和独立推导的验收绑定。
// [OUTPUT]: 仅在原候选对象和实际文件仍一致时返回物化视图路径。
// [POS]: 只认识内建单文件排练的松散对象；不调用 Git，不加载配置或外部对象。
// Author: fxbin
package sandboxeval

import (
	"bytes"
	"compress/zlib"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// 仅限内建固定提交、单文件树、短文件和引用；压缩前后分别限长。
const fixtureObjectLimit = 2048

// fixtureCommitIdentity 限定内建提交的两行身份，禁止额外父链、头字段或消息。
var fixtureCommitIdentity = regexp.MustCompile("^author Cairn WorkflowFixture <fixture@example[.]invalid> [0-9]+ [+-][0-9]{4}\ncommitter Cairn WorkflowFixture <fixture@example[.]invalid> [0-9]+ [+-][0-9]{4}$")

// VerifyFixtureCandidate 校验首轮已保存的确切候选，不以当前 HEAD 反推当时提交。
// 只核对内建排练的固定目录；不接受外传视图或任意引用，也不接通通用 Git。
func VerifyFixtureCandidate(bundle string, want FixtureCandidate, binding [32]byte) (string, error) {
	root, err := os.OpenRoot(bundle)
	if err != nil {
		return "", errors.New("cannot open isolated candidate bundle")
	}
	defer root.Close()
	for _, dir := range []string{"candidate", "candidate/objects.git", "candidate/view"} {
		st, err := root.Lstat(dir)
		if err != nil || !st.IsDir() || st.Mode().Perm() != 0700 {
			return "", errors.New("invalid private candidate directory")
		}
	}
	repo, err := root.OpenRoot("candidate/objects.git")
	if err != nil {
		return "", errors.New("cannot open isolated candidate repository")
	}
	defer repo.Close()
	head, _, err := fixtureReadSmall(repo, "HEAD")
	if err != nil || string(head) != "ref: refs/heads/reviewed\n" {
		return "", errors.New("isolated candidate HEAD changed")
	}
	ref, _, err := fixtureReadSmall(repo, "refs/heads/reviewed")
	if err != nil || string(ref) != want.Commit+"\n" {
		return "", errors.New("isolated candidate reference changed")
	}
	message := fmt.Sprintf("offline fixture candidate sha256:%x", binding)
	if want.Tree == "" || !verifyFixtureCommit(repo, want.Commit, want.Tree, want.Parent, message, WorkflowFixtureReviewed) ||
		!verifyFixtureCommit(repo, want.Parent, "", "", "seed offline fixture", WorkflowFixtureBaseline) {
		return "", errors.New("isolated candidate objects or lineage changed")
	}
	if want.FileMode != "0600" && want.FileMode != "0644" {
		return "", errors.New("invalid isolated candidate file mode")
	}
	for _, dir := range []string{"candidate/view", "worktree"} {
		if !verifyFixtureMaterialization(root, dir, want.FileMode) {
			return "", errors.New("isolated candidate materialization changed")
		}
	}
	return filepath.Join(bundle, "candidate", "view"), nil
}

// verifyFixtureMaterialization 限定物化视图仅一件文件；原检出另有 Git 指针，不读取它。
func verifyFixtureMaterialization(root *os.Root, dir, mode string) bool {
	file, err := root.Open(dir)
	if err != nil {
		return false
	}
	defer file.Close()
	entries, err := file.ReadDir(3)
	if err != nil || (dir == "worktree" && len(entries) != 2) || (dir != "worktree" && len(entries) != 1) {
		return false
	}
	for _, item := range entries {
		if item.Name() != WorkflowFixtureFile && !(dir == "worktree" && item.Name() == ".git" && item.Type().IsRegular()) {
			return false
		}
	}
	data, st, err := fixtureReadSmall(root, filepath.Join(dir, WorkflowFixtureFile))
	return err == nil && string(data) == WorkflowFixtureReviewed && fmt.Sprintf("%04o", st.Mode()) == mode
}

// verifyFixtureCommit 严格匹配树、唯一父提交及绑定消息，跟随散列读取实际树和文件。
func verifyFixtureCommit(repo *os.Root, id, tree, parent, message, content string) bool {
	data, ok := readFixtureObject(repo, id, "commit")
	if !ok {
		return false
	}
	first, rest, ok := strings.Cut(string(data), "\n")
	actualTree, valid := strings.CutPrefix(first, "tree ")
	if !ok || !valid || len(actualTree) != len(id) || tree != "" && actualTree != tree {
		return false
	}
	if parent != "" {
		rest, ok = strings.CutPrefix(rest, "parent "+parent+"\n")
		if !ok || len(parent) != len(id) {
			return false
		}
	}
	identity, subject, ok := strings.Cut(rest, "\n\n")
	if !ok || !fixtureCommitIdentity.MatchString(identity) || subject != message+"\n" {
		return false
	}
	body, ok := readFixtureObject(repo, actualTree, "tree")
	blobID, match := bytes.CutPrefix(body, []byte("100644 "+WorkflowFixtureFile+"\x00"))
	if !ok || !match || len(blobID)*2 != len(id) {
		return false
	}
	blob, ok := readFixtureObject(repo, hex.EncodeToString(blobID), "blob")
	return ok && string(blob) == content
}

// readFixtureObject 仅读有界松散对象，复算对应格式的 Git 身份；SHA-1 仅用于 Git 兼容寻址。
func readFixtureObject(repo *os.Root, id, kind string) ([]byte, bool) {
	if (len(id) != 2*sha1.Size && len(id) != 2*sha256.Size) || strings.Trim(id, "0123456789abcdef") != "" {
		return nil, false
	}
	raw, _, err := fixtureReadSmall(repo, filepath.Join("objects", id[:2], id[2:]))
	if err != nil {
		return nil, false
	}
	compressed := bytes.NewReader(raw)
	reader, err := zlib.NewReader(compressed)
	if err != nil {
		return nil, false
	}
	data, err := io.ReadAll(io.LimitReader(reader, fixtureObjectLimit+1))
	if closeErr := reader.Close(); err != nil || closeErr != nil || len(data) > fixtureObjectLimit || compressed.Len() != 0 {
		return nil, false
	}
	header, body, ok := bytes.Cut(data, []byte{0})
	if !ok || string(header) != fmt.Sprintf("%s %d", kind, len(body)) {
		return nil, false
	}
	if len(id) == 2*sha1.Size {
		return body, fmt.Sprintf("%x", sha1.Sum(data)) == id
	}
	return body, fmt.Sprintf("%x", sha256.Sum256(data)) == id
}

// fixtureReadSmall 在根句柄下逐层拒绝链接；打开前后均核对同一普通文件与长度。
func fixtureReadSmall(root *os.Root, path string) ([]byte, os.FileInfo, error) {
	invalid := errors.New("invalid isolated candidate file")
	for parent := filepath.Dir(path); parent != "."; parent = filepath.Dir(parent) {
		st, err := root.Lstat(parent)
		if err != nil || !st.IsDir() {
			return nil, nil, invalid
		}
	}
	info, err := root.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > fixtureObjectLimit {
		return nil, nil, invalid
	}
	f, err := root.Open(path)
	if err != nil {
		return nil, nil, invalid
	}
	defer f.Close()
	current, err := f.Stat()
	if err != nil || !os.SameFile(info, current) || current.Mode() != info.Mode() {
		return nil, nil, invalid
	}
	raw, err := io.ReadAll(io.LimitReader(f, fixtureObjectLimit+1))
	if err != nil || int64(len(raw)) != info.Size() {
		return nil, nil, invalid
	}
	return raw, info, nil
}
