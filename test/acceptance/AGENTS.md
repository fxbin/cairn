# test/acceptance/
> L2 | Parent: ../../AGENTS.md

acceptance_test.go: 显式启用 acceptance 标签。验证审批恢复、拒绝、取消链及 Docker 清理。
Docker 用例只用本地已有镜像。默认 cairn-acceptance:test，可用 CAIRN_ACCEPTANCE_IMAGE 指定。镜像须提供 sleep。

[PROTOCOL]: Update this header on change, then check AGENTS.md
