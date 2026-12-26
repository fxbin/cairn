# internal/app/review/
> L2 | Parent: ../AGENTS.md

命令或 App 显式调用。网络观察只读固定公开仓库。离线快照不能签发合并、执行或验收权限。

## 成员

issue_github.go: 匿名复读 Cairn 公开 Issue 身份与状态摘要，不证明正文、创建任务或授权。
pr_check_runs.go: 匿名 GitHub 元数据中的作业与检查关联；不认证检出提交、工作流内容或合并资格。
pr_checkout.go: 有界核对同次四门检出制品的声明，不认证来源、不授予权限。
pr_checkout_catalog.go: 仅离线比对同次四门的固定检出、上传步骤和单次完整制品目录，不下载或认证制品。
pr_checkout_catalog_observe.go: 显式在同一只读观察窗口对照第一次尝试的作业、检查关联和制品目录；可留存原始五步，不下载制品。
pr_checkout_join.go: 核对公开检查关联与同轮 v2 检出制品，不认证来源或运行。
pr_checkout_v2.go: 仅离线核对 v2 检查编号、工作流提交与独立观测的上传步骤，不回退或签发权限。
pr_ci_evidence.go: 在同一锚点核对工作流字节与检出证据，只报告离线一致性。 可选目录模式也离线核对 ZIP 摘要、编号与大小。
pr_evidence.go: 将离线 PR/CI 快照与严格任务回执核对，只返回人工复核提示。
pr_evidence_frozen_issue.go: 仅在 Issue 语义和原有严格交付条件都一致时返回待人工复核提示。
pr_github.go: 显式读取 Cairn 公共 PR/Actions 元数据，验证运行与尝试，不授权合并。
pr_premerge.go: 显式双次核对开放 PR、公开主线和运行套件关联，不认证检出或合并资格。
pr_recovery.go: 核对同轮任务、PR 和 CI 记录，丢弃不匹配回包，仅给出只读复核状态。
pr_workflow_source.go: 离线核对集成提交双亲和固定工作流字节与独立复核摘要，不认证运行。

[PROTOCOL]: Update this header on change, then check AGENTS.md
