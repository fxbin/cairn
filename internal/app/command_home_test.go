// 本文件回归受控 HOME 的装配生命周期：随装配创建、随关闭回收；命令实际拿到的就是装配
// 创建的目录，释放之后再启动命令失败关闭，下一次装配得到全新的目录。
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

// TestBootOwnsCommandHomeAndReleasesIt 验证受控 HOME 随装配创建、随关闭回收：命令实际
// 拿到的就是装配创建的目录，关闭后目录被删除，之后再启动命令失败关闭，下一次装配得到
// 全新的目录。
func TestBootOwnsCommandHomeAndReleasesIt(t *testing.T) {
	configuration := withTestProvider(config.Defaults())
	workspace, stateDir := t.TempDir(), t.TempDir()
	service := Service{NewProvider: func(config.Config) (ports.Provider, error) { return finalProvider{}, nil }}
	probe, err := json.Marshal(tools.ExecArguments{Argv: []string{"/bin/sh", "-c", `printf %s "$HOME"`}, TimeoutMS: 10_000, MaxOutputBytes: 4096})
	if err != nil {
		t.Fatal(err)
	}
	homeSeen := func(boot *Boot) string {
		t.Helper()
		result := boot.ExecTool.Execute(context.Background(), probe)
		if !result.OK || result.Code != "ok" {
			t.Fatalf("探测 HOME 的命令失败: %#v", result)
		}
		var data struct {
			Stdout string `json:"stdout"`
		}
		if err := json.Unmarshal(result.Data, &data); err != nil {
			t.Fatal(err)
		}
		return data.Stdout
	}
	boot, err := service.assembleBoot(workspace, stateDir, configuration, nil)
	if err != nil {
		t.Fatal(err)
	}
	home := boot.ExecTool.Home
	dir := home.Dir()
	if dir == "" {
		boot.Close()
		t.Fatal("装配没有创建受控 HOME")
	}
	if directory := filepath.Dir(filepath.Clean(dir)); directory != filepath.Clean(os.TempDir()) {
		boot.Close()
		t.Fatalf("受控 HOME %q 不在当前进程的临时目录 %q 下", dir, os.TempDir())
	}
	if seen := homeSeen(boot); seen != dir {
		boot.Close()
		t.Fatalf("命令拿到的 HOME %q 不是装配创建的 %q", seen, dir)
	}
	if err := boot.Close(); err != nil {
		t.Fatalf("关闭装配: %v", err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("关闭后受控 HOME 仍然存在: %v", err)
	}
	if home.Dir() != "" {
		t.Fatal("释放后仍返回目录")
	}
	released := boot.ExecTool.Execute(context.Background(), probe)
	if released.OK || released.Code != "command_home_unavailable" || !strings.Contains(released.Preview, "released") {
		t.Fatalf("受控 HOME 释放后命令没有失败关闭: %#v", released)
	}
	second, err := service.assembleBoot(workspace, stateDir, configuration, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	if next := second.ExecTool.Home.Dir(); next == "" || next == dir {
		t.Fatalf("下一次装配没有得到全新的受控 HOME: %q（上一次 %q）", next, dir)
	}
}
