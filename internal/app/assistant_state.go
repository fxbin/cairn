// [INPUT]: 助手专用状态根、受限文件名和类型化数据。
// [OUTPUT]: 有界私有文件、原子替换、独占锁与带摘要的版本化检查点。
// [POS]: 资料、委托及探索共用存储边界。模型执行事实仍由 Journal 核验。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/domain"
	"github.com/fxbin/cairn/internal/runtime/lock"
)

// readAssistantData 核对权限及打开前后的同一文件身份。缺失与损坏分别报告。
func readAssistantData(root *os.Root, name string) ([]byte, error) {
	info, err := root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil, os.ErrNotExist
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > personalFileLimit || (runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0) {
		return nil, ErrStateCorrupt
	}
	file, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return nil, ErrStateCorrupt
	}
	raw, err := io.ReadAll(io.LimitReader(file, personalFileLimit+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > personalFileLimit {
		return nil, ErrStateCorrupt
	}
	return raw, nil
}

// writeAssistantData 只替换同根普通文件，禁止覆盖链接。
func writeAssistantData(root *os.Root, name string, data []byte) error {
	if len(data) > personalFileLimit {
		return errors.New("assistant data exceeds size limit")
	}
	if info, err := root.Lstat(name); err == nil {
		if !info.Mode().IsRegular() {
			return ErrStateCorrupt
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	tmp := domain.NewID("personal") + ".tmp"
	file, err := root.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer root.Remove(tmp)
	if _, err = file.Write(data); err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close()); err != nil {
		return err
	}
	return root.Rename(tmp, name)
}

// assistantCheckpoint 保存有限状态与身份摘要。原始会话和模型响应不写入此文件。
type assistantCheckpoint[T any] struct {
	Version int    `json:"version"`
	Name    string `json:"name"`
	Value   T      `json:"value"`
	Digest  string `json:"digest,omitempty"`
}

// checkpointBytes 将文件名纳入摘要，拒绝跨身份复制。
func checkpointBytes[T any](name string, value T) ([]byte, error) {
	envelope := assistantCheckpoint[T]{Version: personalFormat, Name: name, Value: value}
	digest, err := canonicaljson.Fingerprint("cairn-assistant-checkpoint-v1", envelope)
	if err != nil {
		return nil, err
	}
	envelope.Digest = digest
	return json.Marshal(envelope)
}

// loadCheckpoint 只接受本入口的精确规范编码。
func loadCheckpoint[T any](root *os.Root, name string) (T, error) {
	var envelope assistantCheckpoint[T]
	raw, err := readAssistantData(root, name)
	if err != nil {
		return envelope.Value, err
	}
	if json.Unmarshal(raw, &envelope) != nil {
		return envelope.Value, ErrStateCorrupt
	}
	expected, err := checkpointBytes(name, envelope.Value)
	if err != nil || !bytes.Equal(raw, expected) {
		return envelope.Value, ErrStateCorrupt
	}
	return envelope.Value, nil
}

// saveCheckpoint 仅在持有独占锁时执行。
func saveCheckpoint[T any](root *os.Root, name string, value T) error {
	raw, err := checkpointBytes(name, value)
	if err != nil {
		return err
	}
	return writeAssistantData(root, name, raw)
}

// withAssistantState 只读操作不创建目录。写操作持有同一身份的非阻塞进程锁。
func withAssistantState(stateDir, name string, write bool, fn func(*os.Root) error) (err error) {
	dir, err := assistantRoot(stateDir)
	if err != nil {
		return err
	}
	if write {
		if err = os.MkdirAll(dir, 0700); err != nil {
			return err
		}
		path := filepath.Join(dir, name+".lock")
		if err = checkSidePathType(path, false); err != nil {
			return err
		}
		lease, err := lock.Acquire(path)
		if err != nil {
			return err
		}
		defer func() { err = errors.Join(err, lease.Release()) }()
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	return fn(root)
}
