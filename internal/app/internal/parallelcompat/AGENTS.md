# internal/app/internal/parallelcompat/
> L2 | Parent: ../AGENTS.md

先判定第二项的保留前缀。拒绝缺失或跨世代混用制品。后续存储仍须验证完整事件链。

## 成员

mode.go: 选择已有的回放协议，或拒绝损坏及混合的输入。
mode_test.go: 约束版本选择、缺失、混用及损坏后缀的失败类别。

[PROTOCOL]: Update this header on change, then check AGENTS.md
