// 本文件回归受控 HOME 的装配生命周期：装配只选定位置、不创建目录；命令实际拿到的就是
// 第一次使用时创建的目录，关闭后目录被删除；目录被外部删除或释放之后再启动命令都
// 失败关闭；下一次装配得到全新的位置。
// Author: fxbin
package app

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/ports"
	"github.com/fxbin/cairn/internal/runtime/tools"
)

// TestBootOwnsCommandHomeAndReleasesIt 验证受控 HOME 随装配选定、第一次使用时创建、
// 随关闭回收：命令实际拿到的就是装配选定的目录，关闭后目录被删除，目录被外部删除或
// 释放之后再启动命令都失败关闭，下一次装配得到全新的位置。
func TestBootOwnsCommandHomeAndReleasesIt(t *testing.T) {
	configuration := withTestProvider(config.Defaults())
	workspace, stateDir := t.TempDir(), t.TempDir()
	service := Service{NewProvider: func(config.Config) (ports.Provider, error) { return finalProvider{}, nil }}
	probe, err := json.Marshal(tools.ExecArguments{Argv: []string{"/bin/sh", "-c", `printf %s "$HOME"`}, TimeoutMS: 10_000, MaxOutputBytes: 4096})
	if err != nil {
		t.Fatal(err)
	}
	// homeSeen 启动探测命令，返回它看到的主目录与实际使用的后端。
	homeSeen := func(boot *Boot) (string, string) {
		t.Helper()
		result := boot.ExecTool.Execute(context.Background(), probe)
		if !result.OK || result.Code != "ok" {
			t.Fatalf("探测 HOME 的命令失败: %#v", result)
		}
		var data struct {
			Backend string `json:"backend"`
			Stdout  string `json:"stdout"`
		}
		if err := json.Unmarshal(result.Data, &data); err != nil {
			t.Fatal(err)
		}
		return data.Stdout, data.Backend
	}
	// assertRejected 断言启动命令因受控 HOME 不可用而失败关闭，并带有原因片段。
	assertRejected := func(boot *Boot, reason string) {
		t.Helper()
		released := boot.ExecTool.Execute(context.Background(), probe)
		if released.OK || released.Code != "command_home_unavailable" || !strings.Contains(released.Preview, reason) {
			t.Fatalf("受控 HOME 不可用时命令没有失败关闭: %#v", released)
		}
	}
	boot, err := service.assembleBoot(workspace, stateDir, configuration, nil)
	if err != nil {
		t.Fatal(err)
	}
	home := boot.ExecTool.Home
	if home == nil {
		boot.Close()
		t.Fatal("当前平台没有为装配提供受控 HOME 的位置")
	}
	dir, err := home.Ensure()
	if err != nil || dir == "" {
		boot.Close()
		t.Fatalf("首次使用没有创建受控 HOME: %q %v", dir, err)
	}
	if directory := filepath.Dir(filepath.Clean(dir)); directory != filepath.Clean(os.TempDir()) {
		boot.Close()
		t.Fatalf("受控 HOME %q 不在当前进程的临时目录 %q 下", dir, os.TempDir())
	}
	if seen, backend := homeSeen(boot); seen != dir || backend != string(tools.ExecBackendSeatbeltHost) {
		boot.Close()
		t.Fatalf("命令拿到的 HOME %q（后端 %q）不是装配选定的 %q", seen, backend, dir)
	}
	if err := boot.Close(); err != nil {
		t.Fatalf("关闭装配: %v", err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("关闭后受控 HOME 仍然存在: %v", err)
	}
	if _, err := home.Ensure(); err == nil || !strings.Contains(err.Error(), "released") {
		t.Fatalf("释放后再次使用没有失败关闭: %v", err)
	}
	assertRejected(boot, "released")
	// 目录被外部删除：不悄悄重建，失败关闭。
	second, err := service.assembleBoot(workspace, stateDir, configuration, nil)
	if err != nil {
		t.Fatal(err)
	}
	next, err := second.ExecTool.Home.Ensure()
	if err != nil || next == "" || next == dir {
		second.Close()
		t.Fatalf("下一次装配没有得到全新的受控 HOME: %q（上一次 %q），%v", next, dir, err)
	}
	if err := os.RemoveAll(next); err != nil {
		t.Fatal(err)
	}
	assertRejected(second, "no longer available")
	if err := second.Close(); err != nil {
		t.Fatalf("关闭装配: %v", err)
	}
}

// TestBootDoesNotCreateCommandHomeUntilFirstCommand 验证装配只选定位置：从不启动命令
// 的装配（例如 Docker 后端或不含命令的只读预设）不会在临时目录里留下任何东西。
func TestBootDoesNotCreateCommandHomeUntilFirstCommand(t *testing.T) {
	base := t.TempDir()
	t.Setenv("TMPDIR", base)
	configuration := withTestProvider(config.Defaults())
	workspace, stateDir := t.TempDir(), t.TempDir()
	service := Service{NewProvider: func(config.Config) (ports.Provider, error) { return finalProvider{}, nil }}
	boot, err := service.assembleBoot(workspace, stateDir, configuration, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer boot.Close()
	if entries, _ := os.ReadDir(base); len(entries) != 0 {
		t.Fatalf("装配时就创建了受控 HOME: %v", entries)
	}
	if boot.ExecTool.Home == nil {
		t.Skip("当前平台没有为装配提供受控 HOME 的位置")
	}
	dir, err := boot.ExecTool.Home.Ensure()
	if err != nil || dir == "" {
		t.Fatalf("首次使用没有创建受控 HOME: %q %v", dir, err)
	}
	if filepath.Dir(filepath.Clean(dir)) != base {
		t.Fatalf("受控 HOME %q 不在指定的临时目录 %q 下", dir, base)
	}
}
