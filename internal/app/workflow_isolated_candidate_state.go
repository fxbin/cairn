// [INPUT]: 仅限已验证的私有合成排练，固定两库、边车和内容寻址工件。
// [OUTPUT]: 冷查专用的有界快照及重放结果；原包不交给 SQLite 打开。
// [POS]: 非通用数据库备份；不读热日志，不创建源文件，不更改执行入口。
// Author: fxbin
package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
)

// isolatedCandidateFile 仅在本次查询内保留字节和文件身份，跨视图变化即拒绝。
type isolatedCandidateFile struct {
	info os.FileInfo
	data []byte
}

// sameCandidateFile 比较内容、文件身份及常规属性，不用可能只精确到秒的时间代替摘要。
func sameCandidateFile(a, b isolatedCandidateFile) bool {
	return os.SameFile(a.info, b.info) && a.info.Mode() == b.info.Mode() &&
		a.info.ModTime().Equal(b.info.ModTime()) && bytes.Equal(a.data, b.data)
}

// captureCandidateState 仅接受已落盘且 WAL 为空的固定合成包；不猜测热库的提交边界。
func captureCandidateState(scope WorkflowScope, hash string) (map[string]isolatedCandidateFile, error) {
	invalid := errors.New("isolated candidate requires intact, checkpointed synthetic state")
	dir := filepath.Dir(workflowDBPath(scope.StateDir, hash))
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, invalid
	}
	defer root.Close()
	files := map[string]isolatedCandidateFile{}
	remaining := int64(4 << 20)
	read := func(name string) error {
		st, err := root.Lstat(name)
		if err != nil || !st.Mode().IsRegular() || st.Size() > remaining || len(files) >= 128 ||
			(st.Size() == 0) != strings.HasSuffix(name, "-wal") {
			return invalid
		}
		f, err := root.Open(name)
		if err != nil {
			return invalid
		}
		defer f.Close()
		current, err := f.Stat()
		if err != nil || !os.SameFile(st, current) || !current.Mode().IsRegular() {
			return invalid
		}
		data, err := io.ReadAll(io.LimitReader(f, st.Size()+1))
		if err != nil || int64(len(data)) != st.Size() {
			return invalid
		}
		files[name] = isolatedCandidateFile{info: st, data: data}
		remaining -= st.Size()
		return nil
	}
	for _, db := range []string{"workflow.db", "runs.db"} {
		if _, err := root.Lstat(db + "-journal"); !os.IsNotExist(err) {
			return nil, invalid
		}
		for _, suffix := range []string{"", "-wal", "-shm"} {
			if err := read(db + suffix); err != nil {
				return nil, err
			}
		}
	}
	const base = "artifacts/sha256"
	err = fs.WalkDir(root.FS(), base, func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.Type()&os.ModeSymlink != 0 {
			return invalid
		}
		if entry.IsDir() {
			if name == base || (len(name) == len(base)+3 && strings.Trim(name[len(base)+1:], "0123456789abcdef") == "") {
				return nil
			}
			return invalid
		}
		if !entry.Type().IsRegular() || len(name) != len(base)+68 || read(name) != nil {
			return invalid
		}
		id := fmt.Sprintf("%x", sha256.Sum256(files[name].data))
		if name != base+"/"+id[:2]+"/"+id {
			return invalid
		}
		return nil
	})
	if err != nil {
		return nil, invalid
	}
	return files, nil
}

// replayCandidateState 将 SQLite 可能更新的共享内存严格留在私有临时副本。
// Workspace 身份不变；源文件不由 SQLite 打开，也不从临时视图补回任何状态。
func replayCandidateState(ctx context.Context, scope WorkflowScope, receipt isolatedRehearsalReceipt, files map[string]isolatedCandidateFile) (status IsolatedRehearsalStatus, err error) {
	temp, err := os.MkdirTemp(filepath.Dir(filepath.Dir(scope.StateDir)), ".candidate-read-")
	if err != nil {
		return status, err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(temp)) }()
	scope.StateDir = temp
	dir := filepath.Dir(workflowDBPath(temp, receipt.Permit.WorkspaceHash))
	for name, file := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return status, err
		}
		if err := os.WriteFile(path, file.data, 0600); err != nil {
			return status, err
		}
	}
	return readIsolatedRehearsal(ctx, scope, receipt)
}

// requireUnchangedCandidateState 复核读前读后采样；不把观察结果当作跨进程锁或发布许可。
func requireUnchangedCandidateState(scope WorkflowScope, hash string, before map[string]isolatedCandidateFile) error {
	after, err := captureCandidateState(scope, hash)
	if err != nil || !maps.EqualFunc(before, after, sameCandidateFile) {
		return errors.New("isolated candidate state changed during verification")
	}
	return nil
}
