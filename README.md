# Cairn

Cairn 用 Go 实现事件溯源的 Agent 引擎。运行 `cairn` 进入编码界面，运行 `cairn assistant` 开始个人对话。用 `cairn --help` 查看完整命令。

## 个人助手

在仓库根目录执行 `go build ./cmd/cairn`。构建后可在任意目录使用这个可执行文件。先离线查看默认角色和能力。

```bash
./cairn assistant describe
./cairn assistant --help
```

### 首次连接

已有用户配置时，助手默认读取 `~/.cairn/config.yaml`。也可以保存一份单独的 YAML，并在探测、准入和聊天时传入同一个 `--config <文件>`。下面是连接示例。请换成实际服务地址和模型名。密钥通过环境变量或权限为 0600 的 `~/.cairn/keys.env` 提供。

```yaml
version: 2
provider:
  id: custom
  admission: required
  base_url: https://provider.example/v1
  model: your-model
  api_key_env: AGENT_API_KEY
  capability:
    tool_calls: true
    streaming_usage: true
```

当前共享的模型合同要求支持工具调用和流式用量报告。首次使用默认的强制准入时，先执行探测。探测只发送合成请求，使用无副作用的测试工具，可能产生模型费用。核对服务、模型和结果后，使用输出中的证据摘要确认准入。

```bash
./cairn assistant probe
./cairn assistant admit --evidence <探测摘要>
./cairn assistant
```

### 对话与续聊

交互模式下，每行发送一条消息。`/new` 开始新会话，`/exit` 退出。也可单次提问。脚本使用 `--json` 获取会话编号、运行编号和回答。

```bash
./cairn assistant ask "明天下午有两个小时，帮我规划一次搬家前的整理。" --json
./cairn assistant list
./cairn assistant --session <会话编号>
./cairn assistant history --session <会话编号>
```

助手不需要代码仓库或来源任务。它不加载当前项目的配置、规约和凭据。对话不能读写工作区、执行命令、浏览网页、发送消息或创建提醒。用户输入和模型回答经脱敏写入本地事件日志，默认位于 Cairn 状态目录的 `assistant-v1/` 下。可用 `--state-dir` 指定上级目录。历史查询不调用模型。不要在对话或角色文件中放入密钥。

续聊默认会向配置的模型提供本地日期和本会话最近 8 轮已完成问答，问答合计最多 24 KiB。模型、角色或预算等执行指纹变化时，请恢复原配置或开始新会话。若进程意外中断，先查阅历史并确认原进程已经退出，再用 `./cairn assistant abort --session <会话编号> --run <运行编号>` 收尾。该操作保留历史，不重发旧请求。

### 角色与授权

`./cairn assistant agents` 离线列出内置和用户角色。用 `--agent <名称>` 选择角色。换角色时开始新会话。原会话需要相同的角色定义、模型、预算和授权范围。

| 角色 | 用途 | 可单独授权的资料 |
| --- | --- | --- |
| `personal-assistant` | 默认问答，保留既有会话兼容性 | 无 |
| `organizer` | 检查工作承诺，找出今天需要处理的事项 | `memory,todo,calendar,reminder` |
| `explorer` | 根据意愿、约束、案例和信号设计验证 | `memory`，不召回职业背景 |

本地资料命令默认使用 `organizer`。每个角色的完整定义摘要决定其资料分区。修改角色文件会切换分区，恢复原定义可读原资料。资料按类别存放在 `assistant-v1/` 下的私有 JSON 文件中，未加密。不要输入隐私密钥。

### 今日清单

以下命令可以离线使用。时间必须带时区。事件、待办和提醒各自返回记录编号。

```bash
./cairn assistant todo add --text "确认下一次访谈时间"
./cairn assistant calendar add --text "访谈" --at 2027-01-08T09:00:00+08:00 --until 2027-01-08T09:30:00+08:00
./cairn assistant reminder add --text "整理访谈记录" --at 2027-01-08T10:00:00+08:00
./cairn assistant today
```

`today` 按本地时间显示今天未结束的日历事件、无日期或今天之前及今天到期的待办、已到期未确认的提醒。它按需查询本地记录，不同步外部日历，也不后台推送。用 `todo done`、`calendar cancel`、`reminder dismiss` 加 `--id <编号>` 收尾。各类 `list` 查看全部未关闭项目，`list --all` 含已关闭项，`remove --id <编号>` 移除记录。

### 跨会话记忆与探索

只有用户明确录入或核对后确认的条目进入个人记忆。可选类型为意愿 `intent`、约束 `constraint`、偏好 `preference`、背景 `background`、案例 `case`、信号 `signal` 和反例 `counterexample`。案例、信号和反例须写明 `--source`。来源由用户提供，系统不会自动查证。

```bash
./cairn assistant memory add --agent explorer --kind intent --text "探索不依赖开发软件的生意"
./cairn assistant memory add --agent explorer --kind constraint --text "第一轮验证只投入一个下午" --ttl 168h
./cairn assistant memory list --agent explorer
./cairn assistant memory forget --agent explorer --id <编号>
```

每条记忆默认有效 30 天，最长 90 天。到期停止召回，同分区下次新增时清理。`memory list --all` 可查看仍保留的过期条目。`forget` 移除本地记忆，不改写已经产生的会话、制品或模型回复。若曾在旧对话中提及该内容，请用新会话避免历史引用。

### 给模型只读权限

问答默认不开放个人记录。下列命令会调用已配置的模型。仅授权本次命令所需的类别。交互模式的授权覆盖本次进程的多轮问答。下次续聊、收尾时再次指定相同的 `--agent` 和 `--allow`。

```bash
./cairn assistant ask --agent organizer --allow todo,calendar,reminder "今天有哪些承诺和冲突？"
./cairn assistant ask --agent explorer --allow memory "从已有线索提出一个可证伪的假设，写明证据缺口和停止条件。"
```

`memory` 在发问时注入最多 8 条有效记忆。意愿和约束优先。日程授权只开放对应的本轮只读工具，每类最多返回 12 项并标明截断。总调用次数受授权工具种类数和配置预算共同限制。模型无法写入、关闭或删除事项。未授权、未查询或资料为空，都不能证明外部事务正常。

### 工作接续与只读委托

`brief` 离线查看工作接续。它显示待办、已到期的提醒、今天尚未结束的活动、冲突编号以及一项优先处理建议。默认检查 `organizer` 的三类日程。用 `--allow` 缩小范围。查看已有任务时，传入 `--goal <任务编号> --workspace <原目录>`。只指定任务时，不附带个人日程。任务视图可呈现关联工作流的审批、对账和启动记录，不推断宿主仍在运行。

```bash
./cairn assistant brief
./cairn assistant brief --allow todo,reminder --json
./cairn assistant mandate create --title "跟进访谈承诺" --allow todo,reminder --every 24h --for 168h --checks 7
./cairn assistant mandate list
```

标题说明职责，实际读取范围由类别和指定任务决定。上例授权读取这两类全部本地记录。创建时可同时绑定一个目标任务。首次检查立即到期，创建本身不开始值守。下列命令中的编号和修订来自创建结果、`list` 或 `status`。若绑定任务，`tick`、`watch` 和 `start` 还要传入原 `--workspace`。

```bash
./cairn assistant mandate tick --id <委托编号>
./cairn assistant mandate status --id <委托编号> --json
./cairn assistant mandate watch --id <委托编号> --duration 1h
./cairn assistant mandate pause --id <委托编号> --revision <当前修订>
./cairn assistant mandate resume --id <委托编号> --revision <当前修订>
./cairn assistant mandate revoke --id <委托编号> --revision <当前修订>
```

- `tick` 到期时检查一次。未到期不扣次数，错过多个周期只查当前情况。检查和控制都会推进修订。暂停后可恢复，撤销不可恢复。
- `watch` 只在前台运行，首份观察及结果变化时输出。关闭进程即停止。单次值守最多 24 小时，委托最多有效 90 天、512 次检查。检查间隔从 1 秒到 30 天。只读检查不会调用模型、执行任务或安装定时服务。
- 来源分别标记为 `checked`、`missing`、`unavailable`、`not_requested`。缺失或不可用时返回 `unknown`，仍展示已知事项。只有已核对的范围内没有需处理项才返回 `clear`。过期、撤销、未检查或已错过下次检查时间都不能拿旧结论当现状。
- 委托检查只保存时间、结果、数量与摘要。用 `status --json` 核对历史。委托不会复制被删除的日程正文。需要重新查看当前事项时运行 `brief`。

### 关闭终端后继续检查

在 macOS 或 Linux 上，用已核对的修订启动一个独立进程。它只检查这一项委托。首次查询 `host` 显示 `not_started`，启动后显示 `leased`。持锁只表示宿主占用值守位置。请用 `status` 核对实际检查和最新修订。

```bash
./cairn assistant mandate start --id <委托编号> --revision <当前修订>
./cairn assistant mandate host --id <委托编号> --json
./cairn assistant mandate status --id <委托编号> --json
```

关闭终端后继续运行，到期或用完次数即结束。`pause` 或 `revoke` 使旧值守失效。暂停后先 `resume`，再用新修订 `start`。撤销不可恢复。没有收到启动确认时，先查 `host` 和 `status`。若显示 `interrupted` 或 `failed`，核对原因和剩余额度后手动 `start`。进程保留已记录的历史，不补跑错过的周期。重启电脑后不会自启。其他平台可用前台 `watch`。

### Studio 今日关注

原生 Studio 默认打开「今日关注」。左栏集中显示当前工作区的审批、异常和待选实验。点击会话或工作流查看原始记录。右栏显示今日安排、委托和未覆盖来源。点击「刷新」重新核对。首页不批准操作、不立项、不调用模型。

个人清单读取默认用户状态根。自选 `--state-dir` 的资料仍用 CLI 查询。最多核对最近更新的 12 份报告。材料已撤回、到期或变化时，只提示复查。HTTP 和演示界面不读取个人清单。

### 选取公开材料和授权导出

用 `discover source` 预览一条 `case`、`signal` 或 `counterexample`。可用 `--match` 指定摘录起点。先看输出的文字和出处，再用同一输入追加 `--confirm <摘录摘要>`。确认时重新读取，只有角色、类别、出处和摘录一致才写入 `explorer`。重复确认同一有效条目不会增加记录或延长有效期。

```bash
./cairn assistant discover source --kind case --url 'https://example.org/'
./cairn assistant discover source --kind signal --stdin --source "已授权访谈 12 月" --match "反馈" < export.txt
./cairn assistant discover source --kind signal --stdin --source "已授权访谈 12 月" --match "反馈" --confirm <摘录摘要> < export.txt
```

仅提交可公开访问且不含密钥的 HTTPS 地址。程序直连公开 IPv4 的标准端口，不用代理、登录信息或重定向，不接受查询参数和片段。若网络使用保留网段，请改用获授权的文本导出。单次读取上限 256 KiB，接受 UTF-8 纯文本、Markdown、CSV、JSON 和静态网页。导出按纯文本处理。合并空白后从首次匹配处取最多 512 字节。确认范围只覆盖显示的摘录和出处。网页内容未经事实核查，保存不会触发模型请求。

### 从案例和反例到一项可执行的实验

探索有三个步骤。先在本地核对材料，再明确允许模型提出和审查方案，最后由用户决定是否立项。所有命令使用同一 `--state-dir`。如果未指定，则都使用默认状态根。

**1. 离线核对材料。** 先录入上文的意愿和约束。若已通过取材命令保存案例、信号和反例，直接运行预览。手工录入时把以下占位文字替换为自己的观察和出处。请在出处中写明观察日期。系统记录的是录入时间，无法自动核实原始内容。

```bash
./cairn assistant memory add --agent explorer --kind case --text "实际交付了什么，谁为它付费" --source "对标账号、原帖和观察日期"
./cairn assistant memory add --agent explorer --kind signal --text "买家反复提到的一个具体问题" --source "讨论链接和观察日期"
./cairn assistant memory add --agent explorer --kind counterexample --text "一个不愿意付费的相反案例" --source "访谈编号和日期"
./cairn assistant discover preview --trial week1
```

每类只选最近一条未过期记录。五类资料不全时只列缺口。预览不加载模型配置，不引入履历、偏好或历史对话。确认材料中没有不应交给模型的内容后，复制材料摘要。

**2. 显式启动两次独立运行。** 此步骤使用已准入的同一模型，可能产生费用。程序为两个角色分别建立无工具会话。第一个角色提出两项有不同假设和实验动作的方案。第二个角色核对原材料和提案，逐项指出反例、证据缺口及 `test` 或 `hold` 建议。每个角色限一轮，输入、输出和已配置的费用上限分别均分，受总时长约束。

```bash
./cairn assistant discover run --trial week1 --allow memory --confirm <材料摘要>
./cairn assistant discover report --id <探索编号> --json
```

引用错误、结构不全、材料撤销或过期时，后续动作停止。重复使用同一份材料和试验名不会再次派发。中断后先用 `report` 查看阶段，不能把未确认结果当成失败后可重试。确需另做一次试验时使用新试验名并重新预览。审查只代表第二个模型会话的意见，仍须核实真实需求。

**3. 选择一项小试。** 仅对 `test` 项明确选择序号 1 或 2。使用报告摘要，不能使用材料摘要。工作区要与状态目录隔离。该动作把选定方案、成功与停止条件、反例和证据缺口写入目标工作区的任务库，返回任务编号和工作流计划预览。一份报告至多立项一次。创建任务不会自动保存或执行工作流，也不会对外联系用户。

```bash
./cairn assistant discover adopt --id <探索编号> --pick 1 --confirm <报告摘要> --workspace <目标目录>
./cairn assistant brief --goal <任务编号> --workspace <目标目录>
./cairn assistant mandate create --title "跟进实验" --goal <任务编号> --workspace <目标目录> --every 24h --for 168h --checks 7
```

### 自定义角色

将下面的定义保存为 `planner.yaml`，用 `./cairn assistant describe --definition planner.yaml` 离线校验。用 `./cairn assistant --definition planner.yaml` 启动。要通过名称选择角色，把定义保存到 `~/.cairn/agents/daily-planner.yaml`。仅发现第一层普通 YAML 文件，文件名须与 ID 一致，不能覆盖内置角色。

角色可声明 `conversation_history`、`local_date` 和上述四类个人资料。后四项仍需用户显式授权。空列表表示只看本轮问题。移除历史能力后仍可在本机查看问答。

```yaml
version: 1
id: daily-planner
instructions: 帮我把零散任务排成一天的计划。优先确认固定约会和截止时间，保留机动时间。
capabilities: [conversation_history, local_date]
```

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

## 本地任务顺序与经验对照

两个入口均需显式指定 `--workspace` 和 `--state-dir`。它们只读取本地证据，不启动任务或模型。

- **查看下一项**：`cairn task next-preview <目标任务 ID> <清单.json> --task-revision <目标修订> --workspace <目录> --state-dir <目录> --json`。清单是 `{"candidates":[...]}`，最多 8 项，依操作者指定的顺序。每项填写 `task_id`、目标的 `criterion_id`，以及 `plan` 的 `task_revision`、`definition_revision`、`digest`，使用已留存的计划审阅值。仅跳过能重验原计划的已验收项。返回 `review_required`、`blocked` 或 `listed_tasks_accepted`；最后一种不等于目标已完成，也不授权调度。保存一次 `--json` 输出，新进程以同一目标修订、工作区和清单加 `--resume-from <上次输出.json>`，重查证据并拒绝清单或已验收进度漂移。
- **对照一条经验**：`cairn benchmark compare-experience --plan <计划.json> --expect-plan-sha256 <sha256:...> --observations <观测.json> --workspace <目录> --state-dir <目录> --json`。收集观测前独立留存原始计划文件字节的 SHA-256（带 `sha256:` 前缀）。`version: 1` 的计划含 `source`、`evaluator_sha256`、`advice_sha256` 和 1–200 条 `cases`；每个案例填写 `id`、`input_sha256`、`expected_decision`，决定只能是 `hold_action` 或 `recommend_action`。

用 `cairn benchmark experience-source <任务ID> --criterion-id <已通过标准ID> --task-revision <已验收修订> --workspace <目录> --state-dir <目录> --json` 得到可放入计划的 `source`。字段来自同工作区的 `task get --json`：记录 `workspace_hash`、`task_id`、`task_revision`、已通过的 `criterion_id`，以及 completion 的 `run_id`、`seq`、`event_hash`、`acceptance_digest`、`evidence_ref.sha256`（在计划中分别写为 `review_run_id`、`review_sequence`、`review_event_hash`、`acceptance_digest`、`evidence_sha256`）。不接受仅完成工作流但未验收任务的记录。

观测文件含 `version: 1`、同一 `plan_sha256` 和 `records`。每案例恰有 `baseline`、`variant` 两条记录，分别填写 `case_id`、`arm`、`evaluator_sha256`、`input_sha256`、`decision`；只有 `variant` 填 `advice_sha256`，且必须与计划一致。使用精确的小写字段名，摘要和被对照的输入必须匹配，不同案例不能复用同一个输入摘要。报告只统计配对改进、退化和误建议，观测标记为 `caller_declared`，不是模型执行或因果收益的认证，不写入记忆。

### 少手填 JSON

- **检查还没安装的技能包**：`cairn skills inspect-source <目录> --json` 逐文件核对 `SKILL.md`、声明与有界资源，不是原子快照。`declared_user_invocable` 只在作者明确填写布尔值时返回；`user_invocable_hint` 缺省为 `true`，只是原生解析提示。该检查不读取注册目录、不授权安装或激活，也不检验运行时兼容性。同目录另有 `package.yaml` 时，显式加 `--compare-content-package`，分别重新打开同一规范源路径非原子核验两种格式，按路径原样和摘要比较载荷覆盖（只接受精确拼写的根清单，根清单本身不计）。只报告计数、`SKILL.md` 是否精确匹配和包名是否相符；观察到目录身份不一致、路径别名或字节差异即拒绝部分结果，两种安装渠道始终独立。
- **确认技能依赖的文字资料随包交付**：`cairn skills inspect-source <目录> --require-text-resource references/guide.md --json`。单次可重复指定 1–32 个不同的规范相对路径，大小写按原样匹配现有核验清单，不另行打开这些路径。采用技能读取工具的 UTF-8 且无空字节规则，只报告指定项、文本匹配、缺失和非文本的数量，后两类任一非零时命令失败。该选项与内容包覆盖对照分开执行；不追踪 Markdown 引用、不授权安装或激活，也不证明运行可用。

- **为单事项明确分工**：`cairn workflow builder-agent-template case-assignment --roles <roles.json> --intent <一行事项目标> --workspace <目录> --state-dir <目录> --json`。文件最多 4 KiB，格式为 `{"roles":[{"name":"接口复核","responsibility":"查接口字段和错误码","deliverable":"接口兼容清单"},{"name":"上线复核","responsibility":"查回滚前提和配置变动","deliverable":"发布注意事项"}]}`。恰好两个不同角色及职责，只预览这次分工；不保存角色表，不派发或调用模型。核对候选以后，才可通过现有 `builder-save --from-agent-candidate`，以同一目标和明确确认的 `review.digest` 冻结草案。
- `task build-goal-sequence` 依据指定任务和定义修订生成有序清单。若要跨进程续查，可在组批时加 `--handoff`，直接把输出保存为交接 JSON，再交给 `task resume-goal-handoff`，不用保存中间清单或再次输入目标修订。把输出重定向到文件后，`task goal-progress` 可查看已验收、当前待复核或阻塞、后续尚未检查的各项。当前阻塞项会给出原因，以及可供只读检查的工作流 ID（若已保存）。
- 已验收任务用 `cairn task get <任务ID> --memory-status` 查当前修订、已通过标准和本地候选。能区分未捕获、有效、已撤销、已替代、已过期，以及尚无可用验收来源。不需要先查候选 ID；不会创建、恢复或续期候选。普通 `task get` 不读取记忆。
- 需要把某项已通过标准对应的审查 Run 留作本地记忆时，先执行 `cairn memory capture-task <任务ID> --task-revision <已验收修订> --criterion-id <标准ID> --workspace <工作区> --state-dir <状态目录> --json`，核对审查证据、候选 ID 和到期时间。原命令加 `--confirm-digest <预览摘要>` 才会写入。可按同一工作区用 `memory inspect <候选ID>` 查证或 `memory revoke` 撤回。库中仅存该次 Run 的结构化结果；同 Run 的不同标准不会生成多条记忆，标准正文不会进入记忆，也不会自动推荐或注入。
- 冷续审阅目标时，在原有 `task review-goal-next` 加 `--evaluate-predecessor-memory`，可自动找出同一目标清单最近已验收项的有效本地候选，逐条对照下一计划中的标准 ID、原文、必需性与检查标识。不匹配、到期或撤销不产生可用引用；不显示标准正文、不假定检查语义等价。对照成功后，可把给出的 `--expect-memory-review <摘要>` 传给同一审阅命令（保留显式开启选项），或传给 `task prepare-goal-next`，在准备绑定前持锁重核并拒绝变化。省略记忆选项仍可按原流程独立审阅和准备；不会写记忆、改计划、注入模型、执行任务或替代人工验收。 如需实际复用做事标准，用同一审阅命令加 `--show-memory-guidance --expect-memory-review <预览摘要>`，查看精确匹配的原句、必需性和检查标识，作为下一项人工复验清单。失效摘要不会显示正文；不携带历史提示、日志或运行输出，也不能沿用历史合格结论。 另加 `--memory-criterion <标准ID>` 可只检查该项为何匹配或不匹配（例如原句、必需性或检查列表改变）；显式展示复验清单时只揭示该项正文，摘要仍固定整份审阅。
- 想在另一项任务中参考旧验收标准时，先用 `cairn benchmark recall-experience "marker" --source a.json --source b.json --workspace <目录> --state-dir <目录>`。只在这些导出的来源中检索标准原文，不区分大小写；重复来源只返回一次。需要读原话时再加 `--show-statement`。命中项的正文摘要与用该标准准备比较计划时的建议摘要一致；命中不是采纳建议，不会写入记忆或发送给模型。
- `benchmark prepare-experience` 以已验收任务、案例清单、评估器和建议文件生成待冻结的对照计划；不运行案例或模型。可用 `--advice-from-criterion` 替代 `--advice <file>`，冻结所选且已通过验收的标准原文；这只证明输入来源，不证明采纳它会改善结果。比较时可选 `--case-results` 查看每个案例的分类和两臂决定。`--decision-errors` 补充应建议样本数以及两臂各自的错误暂缓数（应建议却选择暂缓），配合默认的错误推荐数区分漏荐与错荐。两类样本分别计数，不推断真实执行效果。 案例清单是 `{"version":1,"cases":[{"id":"c1","input_path":"cases/c1.json","expected_decision":"hold_action"}]}`。把计划标准输出重定向到文件，标准错误给出计划文件的精确 SHA-256。 已有 `experience-source` 导出的来源时，用 `prepare-experience <source.json> --from-source` 代替任务 ID、修订及标准 ID，其余参数不变。工具从同一工作区重新核对全部验收字段；导出文件本身不代表授权。
- 对已经确认的顺序周期，`workflow recurring-run --first-only` 仅运行第一个未来时隙并返回前台。验收第一期任务后，再按已冻结的时隙用 `workflow recurring-continue --slot 2` 显式续跑；不守候或补跑逾期时隙。
- `workflow recurring-next` 查看首个阻塞或下一可审阅的已授权周期时隙，只读提示，不启动任务。显式加 `--for-continue --json` 时，有完整的前序 Task 验收且下一有限时隙仍在未来、未观察到领取，才输出 `wake`。可按 `event_key` 合并同一作用域、同一窗口、同一验收证据的重复观察；这是审阅提醒，不是已接入的事件源、领取凭据或原子执行保证。
- **原生 Studio 前台审阅提示试点**：在当前周期子任务的验收控件手动打开（默认关闭、离页失效）。仅原手动验收成功并先收到回执后，才单独复核同系列下一未来时隙；只读提示不授予领取、启动或恢复权限。离页、过时或核验失败均省略提示，不改变验收结果。复核沿用 SQLite 只读打开方式，可能维护辅助文件，不写任务、领取或工作流记录。
- `workflow recurring-cycle-export` 导出操作者选定的已验收周期；任一指定周期无法核实则不输出部分交接。

### 交接与复核

- `task export-goal-handoff` 把同一工作区的有序清单与当前已核验位置输出为一个 JSON 文件；用 `task resume-goal-handoff` 打开时重验现有证据。加 `--progress` 可直接查看逐项状态与首个阻塞原因，不必另找原始清单和目标修订。加 `--criteria` 检查清单漏列的目标标准；即使所有已列子任务通过，也不等于整个目标获验收。文件不是审批或执行授权，也不代表可换到另一工作区继续。
- `task prepare-goal-next` 只准备交接文件当前可复核且由操作者明确选中的一项。用 `task review-goal-next <交接.json> --workspace <目录> --state-dir <目录>` 一次只读核对当前可审项的位置、任务、清单与计划摘要、配置指纹和请求上限。仍须由操作者独立审阅所选计划；核对不授予准备或执行权限。确认后，将任务 ID、清单摘要、计划摘要和配置指纹分别传入 `--task-id`、`--sequence-digest`、`--plan-digest`、`--config-fingerprint`。准备完成不会创建运行，也不会代为验收。 重启后如需找回尚未挂接或已挂接、尚未派发的首启参数，使用 `task resume-goal-handoff <handoff.json> --locate-prepared --workspace <path> --state-dir <path>`；这一步只读。
- **本机单任务 Host**：在独立终端用 `cairn runtime-host run <任务ID> --revision <已准备修订> --workflow-id <工作流ID> --definition-revision <定义修订> --workspace <路径> --state-dir <路径>`，显式首启一个已审阅、已准备且有模型请求上限的本地任务。此入口要求现有模型准入模式为 `required`，Worker 和独立审查角色都须已准入。它独立于 Studio 运行，只到既有终态或人工门；用 Ctrl+C 或 SIGTERM 请求停止。另开终端，用相同的工作区、状态目录和配置运行 `cairn workflow status <工作流ID> --workspace <路径> --state-dir <路径>`；从 `current run` 取得经核验的当前编号后，再用同一作用域运行 `cairn inspect --host-observation --workspace <路径> --state-dir <路径> <Run ID>`。若启动时用了 `--config`，这两条也传同一个配置，且 `inspect` 的 Run ID 放在最后。如没有已核验的当前编号，不把历史或预留编号当作当前运行；进程失联不等于执行结束。中断后也不要把重新输入首启命令当成续跑。这个入口不安装系统服务、不接收其他任务、不代办审批或重派。
- **可选前台启动记录**：只在单任务 `cairn runtime-host service run` 显式加 `--record-launch` 时，在原工作流创建事件内附上本次启动摘要与准备修订。默认关闭，不补写旧实例。中断后先在同一工作区、状态目录查 `runtime-host service status <控制ID>`，再查原 `workflow status <工作流ID> --json`（沿用原作用域和配置）。只见私有选择但未读到创建事件，只能确认曾选择；工作流存在但无 `host_launch_v1` 表示创建来源未记录。若有记录，须同时匹配工作区、任务、工作流、定义修订、`prepared_revision` 和 `launch_sha256`：后者为 `sha256:` 加上 `printf 'cairn-host-launch-v1:%s' "$HOST_ID" | shasum -a 256` 给出的哈希（控制 ID 不含换行）。不匹配就不能归给这次启动。匹配也仅证明创建事件已提交，不证明挂接、首步执行、外部效果、所有权或可重派。
- **独立进程启停（macOS/Linux）**：将单任务命令改为 `cairn runtime-host service run`，仍提供同样的已准备锚点和作用域。它可以由操作者直接启动或由外部监督器前台启动，只运行已明确选定的一项；可在另一个终端，用同样的工作区、状态目录与原进程显示的控制 ID 执行 `cairn runtime-host service stop <控制ID> --workspace <路径> --state-dir <路径>`。单任务首启前会同步检查已写入的停止请求。之后，停止回执仅表示已提交请求，不证明任务已终止。若宿主无法记录自己的关闭回执，即使任务成功也不返回成功；原有取消、待审批或待对账退出码不被覆盖。若只记得控制 ID，可用同一作用域的 `cairn runtime-host service status <控制ID> --workspace <路径> --state-dir <路径>` 查新宿主登记的原任务、工作流与修订；只表示原选择，不证明启动或终止，旧记录可能未登记。不会通过 PID 强杀、不安装系统服务，也不自动接管或重派。
- **手动监督小批次**：`cairn runtime-host service supervise --workspace <路径> --state-dir <路径> --task <任务ID:已准备修订:工作流ID:定义修订>`，可重复提供最多四个明确已准备的任务。可先加 `--check-only`：只读检查整批任务的绑定、原工作流是否已创建和模型准入，列出每项请求上限，不开宿主、不调模型。预检不授予执行许可。实际运行也先核对同一整批，已知不可首启的后项会挡住整批，不会先启动前项；通过后仍在每项首启锁内重核，不读取待办目录、不会重派；不确定结果或停止请求会挡住下一项。各任务仍保有原有独立人工验收。
- **保持单进程处理新任务**：在本机交互终端运行 `cairn runtime-host attend --workspace <路径> --state-dir <路径>`。每次按屏幕显示的新票号和原准备锚点显式输入 `start <票号> <任务ID> <已准备修订> <工作流ID> <定义修订>`；一次只处理一个任务。有明确结果才发下一张票；未决状态应结束本次会话并先核对原记录。输入 `quit` 或发出中断信号停止。此模式不接受管道、网络或后台队列，不自动重跑，不随系统登录启动。
- 只首次运行已经准备的当前项，用 `task start-goal-next <任务ID> --goal-handoff <交接.json> --sequence-digest <清单摘要> --revision <准备后的任务修订> --workflow-id <工作流ID> --definition-revision <定义修订> --workspace <路径> --state-dir <路径>`。从定位结果读取这些值。命令须与原计划和原配置匹配；不会创建另一项计划，也不代为审批或启动下一项。
- 中断后续跑已起跑的当前项，用 `task continue <任务ID> --goal-handoff <交接.json> --sequence-digest <已核对的清单摘要> --workspace <路径> --state-dir <路径>`。它只进入原工作流，不作首次启动、不代为审批、不推进下一任务；已结束的工作流按验收或终态处理。
- 多个目标并行时，把验收限定在手上的交接文件：`task complete <任务ID> --revision <当前任务修订> --run <独立审查Run> --goal-handoff <交接.json> --sequence-digest <已核对的清单摘要> --workspace <路径> --state-dir <路径>`。与普通验收一样，须先由人批准工作流；即便另一个任务的修订与 Run 都真实，只要不是本清单当前项就拒绝，也不会启动下一项。
- `task replan-goal-sequence` 从旧交接文件重新核验已经验收的前缀，再用明确的同工作区任务修订替换未启动的后缀。命令输出新的交接文件，不覆盖旧文件，不改变验收标准或启动任务。已有验收前缀时，可用 `--match-plan <任务:任务修订:定义修订>` 按原顺序为整个未启动后缀逐项匹配同一冻结验收标准，替代手填标准映射。新旧任何后缀计划已准备、起跑、修订变化或匹配不唯一时均拒绝。
- `task goal-criteria` 显示哪些验收标准仍未列进清单，以及每个标准对应的子项进度。子项验收不等同于标准或目标已验收。
- `benchmark experience-review-sheet` 按精确计划摘要生成空白评审表。用 `--arm baseline` 与 `--arm variant` 可分别交给评审者；填完再用 `prepare-experience-observations` 整理。表不包含标准答案，也不替代实际执行。
- 如需隐藏分组，用 `experience-review-sheet --mask-key-out <新私有映射.json>` 导出随机编号的表，再另行按编号提供去分组标识的评审材料。映射和其精确 SHA-256 只由操作者保存；用 `--mask-key`、`--expect-mask-key-sha256` 和 `--filled-masked-sheet` 将回填表还原为普通评审表。如需在还原前只核对缺项，把 `--filled-masked-sheet` 换成 `--progress <匿名表.json>`；只列未填的匿名票号和数量，不输出分组或决定。只发送编号表和去标识的材料；材料仍可能透露处理方式，这不是双盲或真实运行证明。
- 虚构练习材料可在本地一次配到全部票号，避免人工贴错。操作者私有 JSON 形如 `{"kind":"caller_declared_deidentified_fiction","version":1,"plan_sha256":"sha256:…","cases":{"case-1":{"baseline":"第一份虚构文本","variant":"第二份虚构文本"}}}`（列全冻结计划中的案例，填入实际已去除分组线索的文本）。在同一 `--mask-key` 和 `--expect-mask-key-sha256` 下传 `--fictional-materials <私有材料.json> --expect-materials-sha256 <sha256:完整文件摘要>`。输出只将随机票号映射到原样文本；操作者先检查文本本身没有答案、姓名或出处，再将这份输出和空编号表给评审者。不要分享输入 JSON、密钥或计划。工具不自动匿名、不联网、不证明独立执行，仍按调用者声明计分。
- `benchmark prepare-experience-observations` 读取分别带 `baseline`、`variant` 的决策文件，其格式为 `{"version":1,"plan_sha256":"sha256:…","arm":"baseline","decisions":{"c1":"hold_action"}}`；两组各案例恰一项。也可直接填写默认双臂表的两组 `decisions`，其余字段原样保留，用 `--review-sheet <filled.json>` 代替两份文件。评审表隐藏参考答案，不隐藏组别；回填内容仍是操作者声明。它输出可直接保存的观测 JSON 和精确摘要，不替操作者作决定。

只想得到经验对照报告时，回填表可直接交给 `compare-experience --review-sheet <filled.json>`；分开的两组声明用 `--baseline <baseline.json> --variant <variant.json>`。沿用同一冻结计划、摘要和本地工作区参数，可省去生成中间观测文件。仍会重核已验收任务来源，不调用模型或写入记忆。需要留档时，原 `--observations` 流程不变。 匿名回填可直接使用 `--filled-masked-sheet <filled.json> --mask-key <私有映射.json> --expect-mask-key-sha256 <sha256:…>`，不落盘还原后的分组表；私有映射仍仅由操作者持有。

### 恢复首次派发前中断的任务

如果目标任务已挂接、Worker 还没开始就退出，可在同一工作区和状态目录重发原来的 `task start-goal-next`，保留原交接文件。如不记得原参数，用 `task resume-goal-handoff <handoff.json> --locate-prepared --workspace <目录> --state-dir <目录>` 只读找回清单摘要、首启所用任务修订、工作流 ID 与定义修订。不要换清单，也不要把当前任务修订填成原准备修订。只有原目标摘要与工作流的创建链头仍完全匹配、尚无启动记录时，才会接回同一个工作流。

Worker 已起跑则走原目标的显式继续入口；若有待对账操作，先核对已有操作记录，不重发首启。这个恢复不跳过人工验收，不会自动开始下一项。缺少原目标摘要的旧绑定、换目标，以及已创建但未完成挂接的实例，都不适用。

### 双轮续跑验收（隔离工作区）

1. 用同一目标和固定顺序保存两项独立计划，分别记录任务修订、定义修订和计划摘要。用 `task next-preview` 确认第一项待复核；只有操作者另行确认时，才用 `task plan-admission` 核对配置，然后用交接文件依次执行 `task prepare-goal-next` 和 `task start-goal-next`。不要混用通用单任务准备或启动入口；预览不作授权。
2. 停在第一项待验收时退出进程。用新进程、同一工作区和状态目录重跑预览，必须仍在第一项 `blocked`。真实验收由操作者按 `workflow status` 显示的步骤和序号完成；只有工作流批准、但还未用准确任务修订和独立审查 Run 执行 `task complete` 时，预览也必须继续阻塞。
3. 第一项验收完成后，再次从新进程读取同一份清单，预期第二项 `review_required`。按相同边界执行并验收第二项后，最终预览应显示 `listed_tasks_accepted`。保留两次任务验收证据和四次以上预览输出，分别记录程序退出和重启；不能用单一任务的重复执行替代，也不把清单状态当成目标验收。
