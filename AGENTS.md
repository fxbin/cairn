# Cairn 开发指南

Cairn 以 Go 事件溯源引擎驱动编码 Agent、个人助手、旁路讨论和受控工作流。依赖版本见 `go.mod` 和前端锁文件，命令见 `cairn --help`。

## 日常协作

- 用中文沟通、写注释和提交说明。先看 `git status`，保留已有改动。
- 目标明确就直接推进。涉及不可逆操作、扩大权限或对外发布时，先核对授权。
- 实现和回归测试一起维护。允许直接新增、调整测试，不得为通过检查而削弱断言或跳过失败。
- 优先沿用现有接口和错误处理。注释解释约束和取舍。职责、接口或目录变化时同步文件头和模块指南。
- 按任务记录重要变更、验证和外部副作用。使用系统时间，写入忽略的 `.vidt/operation-log.jsonl`。不记录密钥、提示词或源码。
- `docs/`、`.vidt/`、`benchmarks/`、`.agent/` 和构建产物留在本地。提交只包含本次变更，格式为 `<type>(<scope>): <中文说明>`。

## 代码入口

| 目录 | 职责 |
| --- | --- |
| `cmd/cairn`、`internal/cli`、`internal/tui`、`studio` | 命令行、终端与 Wails 桌面交互。业务动作调用应用层 |
| `internal/app` | 装配、运行、恢复、宿主、任务、目标及工作流 |
| `internal/core/agent`、`internal/domain`、`internal/contract` | 单写入者执行循环、事件回放和只读投影 |
| `internal/config`、`internal/runtime` | 配置、凭据、模型准入、策略、工具、沙箱和工作区锁 |
| `internal/ports`、`internal/adapters` | 窄接口、SQLite 事件存储与外部协议 |
| `internal/capabilities` | 编码与助手工作台、任务、工作流、记忆、决策、Skills、MCP、Hooks 与遥测 |
| `internal/benchmark`、`test` | 隔离评测、架构、故障注入与端到端验收 |

## 执行引擎与用例边界

- Core 只引用共享合同。宿主经 NewLoop 注入模型、角色与执行环境。文件宿主使用完整验证观察。无工具讨论通过 TextEnvironment 绑定原观察摘要。补丁规划和验证命令必须经同一策略实例的专用端口。编码工作台提供默认角色及检查点。
- AgentDefinition 描述版本、身份、角色和能力。App 按宿主限定可用能力。定义不能授予权限。助手定义摘要进入运行指纹与清单。工作区 YAML 不得选择助手宿主。
- 个人助手使用独立状态根和无工具环境。只从用户配置或显式文件解析连接。会话前情由已核验的本会话问答和本地日期组成。当前项目规约、凭据与工具不参与装配。
- App 根组合运行资源与用例。子包不得引用根包或交互层。审阅用例可读取交付合同。目标用例复用任务规划锚点。验收判定只依赖共享合同和领域事件。专属试点和兼容分流留在 App 私有目录。
- CLI、TUI 和 Studio 通过 App 进入业务用例。桌面各平台的生产导入统一接受架构检查。

## 保持不变的边界

- Run 事实以 Event Journal 为准。修改事件或存储时核对写入、回放、兼容性、哈希链和冷恢复。Domain 不依赖外部设施。`--json` 标准输出只写 NDJSON。
- 副作用依次经过提议、策略、必要审批、记录启动、结果或对账。写入、命令和回退默认询问。结果未知时禁止自动重派。诊断只读。
- 内置模型调用按尝试单次发送。普通 HTTP 意图与回执见状态目录 `model-sends-v1/`。专属试点沿用各自的独占领取。HTTP 状态不证明服务端计费。
- 工具路径走 `Workspace.Resolve`。保留沙箱、符号链接、环境白名单和原子写入保护。隔离失败时拒绝执行。验证器独立核对目标和证据。
- 规约、上下文、记忆、Skills、MCP 和 Hooks 均不能自行授予权限。历史回放使用已冻结的材料。遥测默认关闭且不参与结果判定。
- 保持配置优先级、严格校验及执行指纹。凭据用环境变量引用或受限凭据文件。密钥不得进入配置正文、日志、事件、制品或提交。
- 任务完成、工作流批准和目标验收分别核实。评测用独立工作区、冻结配置和私有验证器，不继承宿主凭据。真实模型和外部操作遵守用户授权及预算。

## 验证与交付

文档改动核对事实和链接。代码执行 `gofmt`、`git diff --check` 和受影响的测试。核心、跨模块或发布改动执行完整矩阵。桌面改动另查绑定、类型、前端测试、构建和原生端。

```bash
go test ./...
go test -race ./...
go vet ./...
go build ./cmd/cairn
go test ./internal/adapters/provider/openaicompat -run Contract -count=1
go test ./test/fault -tags=faultinject -count=1
go test ./test/e2e -tags=e2e -count=1
```

交付说明实际验证范围、失败和跳过项。区分离线测试、真实模型、原生交互和发布结果。

## 分层文档入口

- [进程入口](cmd/cairn/AGENTS.md)、[配置解析](internal/config/AGENTS.md) 与 [个人助手工作台](internal/capabilities/workbench/assistant/AGENTS.md)。
- [桌面入口](studio/AGENTS.md)、[编码工作台](internal/capabilities/workbench/coding/AGENTS.md) 与 [应用私有用例](internal/app/internal/AGENTS.md)。

- [模型协议](internal/adapters/provider/AGENTS.md) 与 [端口](internal/ports/AGENTS.md)。
- [事件持久化](internal/adapters/journal/sqlite/AGENTS.md)。
- [领域事件](internal/domain/AGENTS.md)、[共享合同](internal/contract/AGENTS.md)、[Core 执行合同](internal/core/agent/AGENTS.md) 与 [应用装配](internal/app/AGENTS.md)。
- [工具基础设施](internal/runtime/tools/AGENTS.md)、[基础授权](internal/runtime/policy/AGENTS.md) 与 [MCP 协议适配](internal/adapters/mcpclient/AGENTS.md)。
- [记忆能力](internal/capabilities/memory/AGENTS.md)、[决策能力](internal/capabilities/decision/AGENTS.md) 与 [隔离评测](internal/benchmark/AGENTS.md)。
- [钩子能力](internal/capabilities/hooks/AGENTS.md) 与 [遥测能力](internal/capabilities/telemetry/AGENTS.md)。
- [持久任务能力](internal/capabilities/task/AGENTS.md)。
- [MCP 能力](internal/capabilities/mcp/AGENTS.md)、[技能能力](internal/capabilities/skills/AGENTS.md) 与 [工作流能力](internal/capabilities/workflow/AGENTS.md)。
- [CLI 入口](internal/cli/AGENTS.md)、[依赖守卫](test/arch/AGENTS.md) 与 [故障注入](test/fault/AGENTS.md) 与 [端到端验收](test/e2e/AGENTS.md)。
- 文件头说明 INPUT、OUTPUT 与 POS。变更后检查模块地图和上级入口。
