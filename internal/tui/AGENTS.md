# TUI 包规约
> L2 | Parent: ../../AGENTS.md

本包是 Cairn 的薄终端交互层：只做展示与输入，事实来自 Event Journal 与
`internal/app` 的应用层服务。改动本包前先读根目录 `AGENTS.md`。

## 开始工作

- 先跑 `go test ./internal/tui/...` 看基线，再动手；只读命令的展示改动优先补用例。
- 展示词（终态、阶段、可信度、等待对账）一律取自 `internal/contract` 的统一词表，
  本包不另造第二套说法。

## 边界

- 本包不直接读写 Journal、不直接落盘配置、不自己判断运行终态；一切事实经
  `internal/app` 的服务获取，界面只投影。
- 展示不能反向决定事实：界面上的"已完成""已回退"必须对应事件里已持久化的状态，
  读不到就显示未知，不补零、不猜测。
- 密钥永不显示；凭据只以环境变量名出现。
- 只读命令（`/status`、`/cost`、`/config`、`/plan`、`/review`、`/diff`、
  `/approvals`、`/tools`、`/models`、`/search`、`/subagents` 等）不得改变持久状态。
  `/init` 写入项目规约骨架，`/export` 导出会话。队列变更与 `/rewind*`、`/undo` 沿用各自的应用层入口。

## 导航

| 文件 | 职责 |
| --- | --- |
| `acceptance_approval_test.go` | 验证审批按键调用真实审批入口。 |
| `config.go` | 配置向导（复用 `internal/app` 的 SetupService） |
| `config_test.go` | 验证配置向导、候选与凭据写入。 |
| `diff.go` | 补丁差异视图（before 不可用时如实降级） |
| `diff_test.go` | 验证差异行、补丁渲染与输出上限。 |
| `latest_diff_bounds_test.go` | 验证 Git 差异输出上限与取消。 |
| `latest_diff_dispatch_test.go` | 验证 Git 差异异步分发及过期回执拒绝。 |
| `reference.go` | 任务输入的 `@文件` 引用展开 |
| `review_doctor_delivery_test.go` | 验证诊断回执进入会话记录。 |
| `review_regression_test.go` | 验证队列保存失败后只恢复未写入项。 |
| `run.go` | 主控制台模型、输入态与运行态的按键分发、运行生命周期接线 |
| `run_approval.go` | 审批详情与 Diff 预览 |
| `run_cmds.go` | 前台取消域、运行事件通道和异步查询 |
| `run_display.go` | 展示词表接线、命令清单 `consoleCommands`、Tab 补全与候选提示 |
| `run_display_test.go` | 验证统一阶段词、验证可信度和对账提示。 |
| `run_queue_session.go` | 会话链、队列与历史类命令（`/sessions`、`/queue`、`/history`、`/fork`、`/rewind*`） |
| `run_status.go` | `/status`、预算与运行状态展示 |
| `run_test.go` | 验证控制台状态转移、事件投影和命令入口。 |
| `run_wizard_event.go` | 配置向导与事件输出装配 |
| `skills_test.go` | 验证点名技能的任务到达 Agent。 |
| `slash_config.go` | 展示配置与批量计划。转交显式配置修改。 |
| `slash_context_doctor.go` | 展示上下文预算、安全事件和健康诊断。 |
| `slash_export.go` | 将会话文本写入导出文件。 |
| `slash_help_test.go` | 验证帮助分发、登记项覆盖、命令候选和子运行查询。 |
| `slash_init.go` | 提供已有项目规约检查与首次写入。 |
| `slash_init_compact.go` | 写入项目规约骨架。读取用量与压缩检查点。 |
| `slash_init_compact_test.go` | 验证项目规约写入与压缩状态投影。 |
| `slash_init_test.go` | 验证首次创建、拒绝覆盖与空工作区行为。 |
| `slash_models.go` | 按 Provider 读取和筛选模型目录。 |
| `slash_more.go` | 展示计划、审查、审批和工作区 Git 差异；只读 Git 查询同时服从调用方取消和控制台退出，不改变持久运行收尾。 |
| `slash_side.go` | 主任务执行期间启动或恢复旁路。旁路回复和取消独立。 |
| `slash_side_merge.go` | 选择旁路并分页预览原文。显式提交单段摘录，读取持久回执。 |
| `slash_search.go` | 搜索当前会话记录。 |
| `slash_subagents.go` | 按运行标识读取子运行摘要与详情。 |
| `slash_tools.go` | 展示当前工具目录。 |
| `slash_trust.go` | 展示运行验证可信度。 |
| `slash_undo.go` | 通过应用层请求逆转最近操作。 |
| `slash_usage.go` | 展示用量、诊断和优化入口。 |
| `slash_workload.go` | 持久任务、只读上下文和工作流接线。审批传递操作身份和实例链头。 |
| `slash_workload_control.go` | 解析任务修订、实例链头和精确对账身份 |
| `subagent_view.go` | 子运行只读展示投影 |
| `theme.go` | 语义化文本样式与主题切换（会话内生效，不落盘） |
| `user_directory_test.go` | 验证用户级配置读取与编辑目标一致。 |

## 命令清单

`run_display.go` 的 `consoleCommands` 是命令的唯一登记表，候选提示、Tab 补全与
`/help` 都从这张表生成。**新增命令必须先登记在此**，否则候选提示与帮助里看不到它；
`slash_help_test.go` 检查 `/help` 分发、登记项覆盖和命令候选。

`/help` 不维护手写副本：命令名与说明一律从该表渲染。

## 验证

```bash
go test ./internal/tui/...
go build ./cmd/cairn
```

slash_context_inspect.go: 只读展示历史输入用量和检查点，不发送消息给模型。
slash_context_recall.go: 只读检索当前 Run 的可见历史，不自动注入上下文。
slash_manual_compaction.go: 手动压缩与只读预览，不改审批。
slash_context_pin.go: 用户显式固定、列出和撤销主 Run 约束；不改审批。

[PROTOCOL]: Update this header on change, then check AGENTS.md
