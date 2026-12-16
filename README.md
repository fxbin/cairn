# Cairn

Cairn 是用 Go 实现的事件溯源编码 Agent。运行 `cairn --help` 查看完整命令和参数。

## 从 Issue 到 PR：人工验收前的核对

以下均为 `cairn task` 子命令。先确认目标仓库、任务和候选提交，再按需核对。**证据一致不等于验收通过。**

| 要核对什么 | 命令与边界 |
| --- | --- |
| 公开记录 | `issue-observe` 只读查询 `fxbin/cairn` 的 Issue 元数据，不证明正文版本。`pr-ci-observe` 按 PR、运行编号和预期头提交查询 CI 状态。 |
| 本地计划 | `plan` 预览，`save-plan` **写入本地计划**，`plan-ready` 按修订号和摘要复核。`plan-admission` 仅预检，不启动执行。 |
| 计划来源 | 对尚未分配且已保存计划的任务，`issue-plan-check` 用创建时的五项来源和已审计划参数，匿名复查公开 Issue 元数据。须指定工作区和状态目录；匹配不证明历史正文，也不触发执行。 |
| 本地交付 | `delivery-check` 按完整提交 SHA 和工作流序号，对照待人工验收的任务、程序检查和独立审查记录。 |
| 离线材料 | `pr-checkout-inspect` 核对四项作业的检出声明。`pr-snapshot-check` 对照本地交付检查独立的 PR 快照。两者从标准输入读取不同的 JSON，不能直接串接。 |

需要同时对照已复核的工作流内容和同一次 CI 的四项检出制品时，给 `pr-checkout-inspect` 加 `--expect-workflow` 和 `--reviewed-workflow-sha256`。两项都由操作者独立指定：标准输入另外提供工作流 Git 对象、检查记录及原 v2 包。组合模式只报告各份离线证据是否一致，不能当成 GitHub 实际检出的证明。格式见 `cairn --help`。

CI 失败或取消时，用普通 `pr-ci-observe` 查看运行状态。已结束的失败、超时、启动失败、取消或需人工处理的作业会附 GitHub 直达链接；跳过的作业不会列成故障。链接供人工排查，不证明失败原因。只有核对成功运行中的作业关联时才加 `--check-runs`。合并前如须同时确认 PR 未关闭、非草稿、目标是 main，且运行和检查套件均明确关联该 PR，再加 `--premerge`。该模式不认证 CI 实际检出的提交，也不授予合并权限。

查看成功运行中四项检出制品的编号和摘要时，在 `--check-runs` 之外加 `--checkout-catalog`（只支持 `--expect-attempt 1`，也可加 `--premerge`）。此模式对照公开作业步骤与完整目录，多余、过期或身份不符的条目会使核对失败。它不下载归档，也不能证明实际检出。`--json` 输出 `check_runs` 和 `artifacts` 两部分，不能直接用作离线归档输入。需要留存同次作业步骤时，再显式加 `--checkout-evidence`（要求 `--checkout-catalog --json`），输出会增加与离线 v2 的 `checkout.jobs` 兼容的四项作业记录，每项只含原始前五步和相应的检查编号，无额外网络读取。仍须另行取得四份原始 ZIP，并从独立记录固定 PR、运行、尝试、两端与集成提交；组合核对另需已复核的工作流对象和摘要。

要把留存的目录也纳入离线核对，给组合模式加 `--require-catalog`。可以直接把完整的 `--checkout-evidence --json` 输出放进 `capture`，再单独提供四份 ZIP（只需编号和 Base64 字节）以及已复核的工作流 Git 对象，不必手工拆分作业和目录或重抄名称、摘要。原 `catalog` + `checkout` 格式继续支持。两种格式都按编号匹配，不按顺序，也不把离线目录当作最新状态。

需要连同任务创建时冻结的 Issue 来源一起核对时，使用 `pr-snapshot-check` 的严格模式（完整参数见 `cairn --help`）。Issue 修订摘要、PR、工作流、运行、尝试次数和集成提交须从独立可信记录取得，不能从待核对的 JSON 反填。省略全部严格参数只核对交付快照，不核对冻结来源。

如果任务创建时已冻结公开 Issue 的来源，可以先用 `delivery-check` 的离线 Issue 绑定留存候选摘要。之后在同一组参数加入 `--issue-repository-id`、`--issue-id` 和 `--expect-binding`，才会匿名向 GitHub 复查当前元数据。它只报告复查时是否与冻结来源一致，不证明历史正文，也不建立或核实 PR 链接；不能与 `--projected-base` 同用。

要确认 PR 复核的仍是先前那份交付，在任务已冻结 Issue 来源时，先用带 Issue 参数的 `delivery-check --json` 独立留存 `task_digest`（不是 `binding_digest`）。把这个值作为 `--expect-task-digest` 加到 `pr-snapshot-check` 的完整严格参数中，不要从待验快照抄取。快照中的任务摘要和从本地交付重新计算的摘要都必须与它相同。该选项不替代冻结来源、当前人工门检查或 GitHub 关联证明；省略时仍按原规则核对。

投影计划仅适用于受保护文件从未落盘的独立副本。预览和保存时须指定同一 `--projected-base`。复核后在此停止：投影执行尚未开放，当前副本也不能证明过去的执行环境。

即使 CI 全绿且离线材料一致，也不能据此认定 CI 实际检出了预期的合并提交。未独立核实检出时，不放行。接受本地交付与合并 PR 是两次独立的人工决定，以上命令都不会自动批准或合并。
