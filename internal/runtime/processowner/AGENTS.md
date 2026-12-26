# internal/runtime/processowner/
> L2 | Parent: ../../../AGENTS.md

提供宿主进程范围和明确缺席的只读证据。App 将证据与 Journal 的命令启动身份匹配。

AGENTS.md: 宿主进程探测入口。
scope.go: 组合当前平台和内核身份，只输出范围摘要。
scope_linux.go: 读取 boot ID 和调用进程的 PID 命名空间。
scope_darwin.go: 读取当前 Darwin 启动会话 UUID。
scope_other.go: 缺少可核实范围的平台返回未知。
probe_unix.go: 使用零号信号检查精确 PID，仅 ESRCH 证明缺席。
birth.go: 双读同一启动范围和 PID 的出生身份摘要，明确区分缺席、匹配、不同与未知，不证明锁的归属。
birth_darwin.go: Darwin 内核 kern.proc.pid 出生时间，只用已核实进程号。
birth_other.go: 非 macOS 对居民宿主出生身份失败关闭。

[PROTOCOL]: Update this header on change, then check AGENTS.md
