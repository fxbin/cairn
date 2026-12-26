// [INPUT]: 进程入口的凭据预加载判断。
// [OUTPUT]: 个人助手完整命名空间的隔离回归。
// [POS]: 保留其他运行入口的凭据装载规则。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package main

import "testing"

func TestAssistantSkipsProjectCredentials(t *testing.T) {
	for _, args := range [][]string{{"assistant"}, {"assistant", "ask", "hi"}, {"assistant", "probe"}, {"assistant", "history"}, {"assistant", "--help"}} {
		if !credentialFreeCommand(args) {
			t.Fatalf("project credential preload: %v", args)
		}
	}
	if credentialFreeCommand([]string{"assistant-other"}) {
		t.Fatal("unrelated command matched")
	}
}
