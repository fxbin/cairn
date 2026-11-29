# internal/runtime/processowner/
> L2 | Parent: ../../../AGENTS.md

提供宿主进程范围和明确缺席的只读证据。App 将证据与 Journal 的命令启动身份匹配。

AGENTS.md: 宿主进程探测入口。
scope.go: 组合当前平台和内核身份，只输出范围摘要。
scope_linux.go: 读取 boot ID 和调用进程的 PID 命名空间。
scope_darwin.go: 读取当前 Darwin 启动会话 UUID。
scope_other.go: 缺少可核实范围的平台返回未知。
probe_unix.go: 使用零号信号检查精确 PID，仅 ESRCH 证明缺席。

[PROTOCOL]: Update this header on change, then check AGENTS.md
