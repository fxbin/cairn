// [INPUT]: 已落盘工作流库、工作区和定义 ID。
// [OUTPUT]: 当前最新定义制品索引；不允许热日志或读取期间的变化。
// [POS]: 仅供只读观察，不用于运行准入、写入或通用快照。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

// ReadColdDefinition 只查最新定义。普通 mode=ro 仍可能创建 WAL 边车，
// 故只在两端都确认没有待回放日志时使用 immutable，并拒绝文件变化。
func ReadColdDefinition(ctx context.Context, path, hash string, id workflow.DefinitionID) (workflow.DefinitionRef, error) {
	var zero workflow.DefinitionRef
	before, err := coldDefinitionFile(path)
	if err != nil {
		return zero, err
	}
	db, err := sql.Open("sqlite", sqliteDSN(path, "mode=ro&immutable=1"))
	if err != nil {
		return zero, err
	}
	db.SetMaxOpenConns(1)
	store := Store{db: db}
	ref, err := store.ReadDefinition(ctx, hash, id, 0)
	if err = errors.Join(err, store.Close()); err != nil {
		return zero, err
	}
	after, err := coldDefinitionFile(path)
	if err != nil || !os.SameFile(before, after) || before.Size() != after.Size() || before.Mode() != after.Mode() || !before.ModTime().Equal(after.ModTime()) {
		return zero, errors.New("workflow definition index changed")
	}
	return ref, nil
}

// coldDefinitionFile 拒绝回滚日志和任何非空 WAL；空边车不参与读取。
func coldDefinitionFile(path string) (os.FileInfo, error) {
	invalid := errors.New("checkpointed workflow database required")
	if !filepath.IsAbs(path) {
		return nil, invalid
	}
	if _, err := os.Lstat(path + "-journal"); !os.IsNotExist(err) {
		return nil, invalid
	}
	if wal, err := os.Lstat(path + "-wal"); !os.IsNotExist(err) && (err != nil || !wal.Mode().IsRegular() || wal.Size() != 0) {
		return nil, invalid
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return nil, invalid
	}
	return info, nil
}
