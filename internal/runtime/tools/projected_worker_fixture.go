//go:build darwin || linux

// [INPUT]: 调用方独占的控制工作区和临时父目录，以及固定合成输入的完整冻结 Git 基线。
// [OUTPUT]: 清理临时副本之后返回合成前后摘要；错误不回显路径、正文或内容。
// [POS]: 仅验证固定文件操作，不启动 Worker 进程、Workflow、Provider 或外部命令。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package tools

import (
	"context"
	"crypto/sha256"
	"errors"
	"os"
)

const (
	projectedWorkerFixtureInput   = "cairn-worker-input.txt"
	projectedWorkerFixtureSeed    = "cairn synthetic input\n"
	projectedWorkerFixtureOutput  = "cairn-worker-result.txt"
	projectedWorkerFixtureResult  = "cairn synthetic result\n"
	projectedWorkerFixtureChecked = "synthetic_file_fixture_checked"
)

var errProjectedWorkerFixture = errors.New("projected synthetic file fixture unavailable")

// ProjectedWorkerFixtureCheck 只表示一次固定合成文件操作，不是运行、阶段或授权回执。
type ProjectedWorkerFixtureCheck struct {
	Status string
	Before string
	After  string
}

// CheckProjectedWorkerFixture 在已验 Git-free 临时视图中读取固定标记并以排他创建写入固定结果。
// 调用者持有源工作区锁并独占私有父目录。不会改变源、接收任意路径/内容或暴露视图。
func (workspace Workspace) CheckProjectedWorkerFixture(ctx context.Context, privateParent string, expected ProjectedGitBaseline) (result ProjectedWorkerFixtureCheck, err error) {
	if expected.Files != 1 || expected.Bytes != int64(len(projectedWorkerFixtureSeed)) || expected.Omitted != 0 {
		return ProjectedWorkerFixtureCheck{}, errProjectedWorkerFixture
	}
	before := observationDigest([]string{fixtureFileDigest(0600, projectedWorkerFixtureInput, projectedWorkerFixtureSeed)})
	if expected.Observation != before {
		return ProjectedWorkerFixtureCheck{}, errProjectedWorkerFixture
	}
	view, err := workspace.MaterializeProjectedRunView(ctx, privateParent, expected)
	if err != nil {
		if errors.Is(err, errProjectedViewCleanup) {
			return ProjectedWorkerFixtureCheck{}, errProjectedViewCleanup
		}
		if err := ctx.Err(); err != nil {
			return ProjectedWorkerFixtureCheck{}, err
		}
		return ProjectedWorkerFixtureCheck{}, errProjectedWorkerFixture
	}
	defer func() {
		if closeProjectedWorkerFixture(view) != nil {
			result, err = ProjectedWorkerFixtureCheck{}, errProjectedViewCleanup
		}
	}()
	root, err := view.parent.OpenRoot(view.name)
	if err != nil {
		return ProjectedWorkerFixtureCheck{}, errProjectedWorkerFixture
	}
	defer root.Close()
	dir, err := root.Stat(".")
	if err != nil || !os.SameFile(dir, view.info) {
		return ProjectedWorkerFixtureCheck{}, errProjectedWorkerFixture
	}
	initial, err := verifyWorkerFixtureFiles(root, false)
	if err != nil || initial != before {
		return ProjectedWorkerFixtureCheck{}, errProjectedWorkerFixture
	}
	if err := ctx.Err(); err != nil {
		return ProjectedWorkerFixtureCheck{}, err
	}
	f, err := root.OpenFile(projectedWorkerFixtureOutput, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return ProjectedWorkerFixtureCheck{}, errProjectedWorkerFixture
	}
	n, writeErr := f.WriteString(projectedWorkerFixtureResult)
	if closeErr := f.Close(); writeErr != nil || closeErr != nil || n != len(projectedWorkerFixtureResult) {
		return ProjectedWorkerFixtureCheck{}, errProjectedWorkerFixture
	}
	after, err := verifyWorkerFixtureFiles(root, true)
	if err != nil || after == initial {
		return ProjectedWorkerFixtureCheck{}, errProjectedWorkerFixture
	}
	if err := ctx.Err(); err != nil {
		return ProjectedWorkerFixtureCheck{}, err
	}
	return ProjectedWorkerFixtureCheck{Status: projectedWorkerFixtureChecked, Before: initial, After: after}, nil
}

// closeProjectedWorkerFixture 尝试按身份清理视图；失败后关闭本诊断不再重试的父句柄。
func closeProjectedWorkerFixture(view *ProjectedRunView) error {
	if view.Close() == nil {
		return nil
	}
	view.mu.Lock()
	defer view.mu.Unlock()
	if view.parent != nil {
		_ = view.parent.Close()
		view.parent = nil
	}
	return errProjectedViewCleanup
}

// verifyWorkerFixtureFiles 限定目录内容及两次读回的字节和权限，拒绝任何多余输入。
func verifyWorkerFixtureFiles(root *os.Root, withResult bool) (string, error) {
	remaining, count := 2, 1
	if withResult {
		count++
	}
	items, err := deliveryEntries(root, ".", &remaining)
	if err != nil || len(items) != count {
		return "", errProjectedWorkerFixture
	}
	entries := make([]string, 0, count)
	for _, item := range items {
		name, expected := item.Name(), projectedWorkerFixtureSeed
		if withResult && name == projectedWorkerFixtureOutput {
			expected = projectedWorkerFixtureResult
		} else if name != projectedWorkerFixtureInput {
			return "", errProjectedWorkerFixture
		}
		info, err := item.Info()
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
			return "", errProjectedWorkerFixture
		}
		actual, err := deliveryRead(root, name, int64(len(expected)))
		if err != nil || string(actual) != expected {
			return "", errProjectedWorkerFixture
		}
		entries = append(entries, fixtureFileDigest(info.Mode().Perm(), name, string(actual)))
	}
	return observationDigest(entries), nil
}

// fixtureFileDigest 使用与投影一致的稳定文件条目编码，不输出文件正文。
func fixtureFileDigest(mode os.FileMode, name, body string) string {
	digest := sha256.Sum256([]byte(body))
	return observationFile(mode, name, digest[:])
}
