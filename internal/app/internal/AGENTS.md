# internal/app/internal/
> L2 | Parent: ../AGENTS.md

仅允许 App 及其子包引用。用例不得反向引用组合根。目标进度只复用任务规划的锚点和输入限制。

## 成员

[taskplan/](taskplan/AGENTS.md) 解码任务规划候选和审阅锚点。
[goal/](goal/AGENTS.md) 生成清单进度与标准缺口。
[verification/](verification/AGENTS.md) 核对任务和工作流的证据绑定。

[host/](host/AGENTS.md) 负责宿主身份、私有目录、停止互斥和回执。
[pilot/](pilot/AGENTS.md) 负责试点专属领取和匿名传输观测。
[parallelcompat/](parallelcompat/AGENTS.md) 按原始工作流身份选择历史回放协议。

[PROTOCOL]: Update this header on change, then check AGENTS.md
