# internal/app/internal/
> L2 | Parent: ../AGENTS.md

仅允许 App 及其子包引用。各用例独立，不反向引用组合根。

## 成员

[host/](host/AGENTS.md) 负责宿主身份、私有目录、停止互斥和回执。
[pilot/](pilot/AGENTS.md) 负责试点专属领取和匿名传输观测。
[parallelcompat/](parallelcompat/AGENTS.md) 按原始工作流身份选择历史回放协议。

[PROTOCOL]: Update this header on change, then check AGENTS.md
