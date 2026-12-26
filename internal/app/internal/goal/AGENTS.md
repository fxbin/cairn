# internal/app/internal/goal/
> L2 | Parent: ../AGENTS.md

接收已核验的任务进度和目标修订。只读投影不查库，不授权派发或验收。

## 成员
progress.go: 验证清单、检查点和最大项数。按已核前缀生成进度。
criteria.go: 按合同顺序累计逐标准状态及必需缺项。
progress_test.go: 覆盖异版拒绝、已验收前缀、阻塞及未读后缀。

[PROTOCOL]: Update this header on change, then check AGENTS.md
