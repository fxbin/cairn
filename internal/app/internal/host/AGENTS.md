# internal/app/internal/host/
> L2 | Parent: ../AGENTS.md

应用根保留命令门面。宿主控制不装配模型，不以本机回执认定业务终态。

## 成员

control_receipt_unix.go: 只读非阻塞句柄；不跟随最后一段符号链接。
control_receipt_unsupported.go: 明确拒绝，不降级读取文件。
control_scope.go: 固定原工作区和状态目录，核对底层对象身份并独占写入标记。
dispatch_gate_unix.go: 用私有锁串行化派发检查和停止请求。
dispatch_gate_unsupported.go: 明确拒绝而非退化为无锁运行。
selection.go: 与本次宿主绑定的私有选择记录；不证明任务已准备、启动或完成。
service_status.go: 双读有界回执，核对文件同一性并区分条件停止状态。
service_stop.go: 单次取消请求；不证明进程存活、任务终态或成功取消。

[PROTOCOL]: Update this header on change, then check AGENTS.md
